package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// start-library.sh's PUID/PGID: the user the library writes into the
// music as, and the data files it is handed. A wrong value must stop the
// start rather than leave the library writing as root.

var startScript, _ = filepath.Abs("../../../start-library.sh")

func runStart(t *testing.T, snippet string, env []string, path string) (string, error) {
	t.Helper()
	if path == "" {
		path = "/usr/bin:/bin"
	}
	cmd := exec.Command("sh", "-c", `. "`+startScript+`"; `+snippet)
	cmd.Env = append([]string{"PATH=" + path}, env...)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func TestTheLibraryRunsAsPUIDAndPGID(t *testing.T) {
	for _, c := range []struct {
		env  []string
		user string
	}{
		{nil, ""},
		{[]string{"PUID=1000", "PGID=100"}, "1000:100"},
		{[]string{"PUID=1000"}, "1000:1000"},
	} {
		user, err := runStart(t, "library_user", c.env, "")
		if err != nil || user != c.user {
			t.Errorf("%v: %q, %v", c.env, user, err)
		}
	}
}

func TestAUserThatIsNotANumberStopsTheStart(t *testing.T) {
	for _, env := range [][]string{{"PUID=thomas"}, {"PUID=thomas", "PGID=100"}, {"PUID=1000", "PGID=users"}, {"PGID=100"}, {"PUID=-1"}} {
		if user, err := runStart(t, "library_user", env, ""); err == nil || user != "" {
			t.Errorf("%v: %q, %v", env, user, err)
		}
	}
}

// chown and chgrp record instead: a test does not run as root.
func fakeChown(t *testing.T, script string) string {
	t.Helper()
	bin := t.TempDir()
	for _, name := range []string{"chown", "chgrp"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bin + ":/usr/bin:/bin"
}

// handOver gives a data folder like the image's, with the cover cache on
// another volume, to user, and answers the paths chown was called for.
func handOver(t *testing.T, data, dirArg, user string) string {
	t.Helper()
	elsewhere := t.TempDir()
	os.MkdirAll(filepath.Join(elsewhere, "artwork"), 0o755)
	os.WriteFile(filepath.Join(elsewhere, "artwork", "a.webp"), []byte("x"), 0o644)
	if err := os.Symlink(elsewhere, filepath.Join(data, "library-cache")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"library.db", "library-backups/library-1.db", "library-secret.key", "library/library.db", "library/backups/library-1.db", "beacon.json", "secrets.json", "servers/a/server.json", "logs/connect.log"} {
		os.MkdirAll(filepath.Dir(filepath.Join(data, name)), 0o755)
		os.WriteFile(filepath.Join(data, name), []byte("x"), 0o644)
	}
	// Made before by somebody for themselves alone.
	os.Chmod(filepath.Join(data, "logs"), 0o700)
	os.Chmod(filepath.Join(data, "logs", "connect.log"), 0o600)
	calls := filepath.Join(t.TempDir(), "calls")
	path := fakeChown(t, `[ "$1" = "`+user+`" ] && shift; echo "$@" >> "`+calls+`"`)
	if _, err := runStart(t, `library_give_data "`+user+`" "`+dirArg+`"`, nil, path); err != nil {
		t.Fatal(err)
	}
	given, _ := os.ReadFile(calls)
	return strings.ReplaceAll(string(given), "//", "/")
}

func TestTheLibraryIsHandedItsDataFilesAndNothingElse(t *testing.T) {
	for _, c := range []struct{ name, folder, arg string }{
		{"plain", "data", ""},
		{"trailing slash", "data", "/"},
		{"a pattern in its name", "da[ta]*", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := filepath.Join(t.TempDir(), c.folder)
			os.Mkdir(data, 0o755)
			given := handOver(t, data, data+c.arg, "4242:"+strconv.Itoa(os.Getgid()))
			for _, name := range []string{"library.db", "library-backups/library-1.db", "library-secret.key", "library-cache/artwork/a.webp", "library/library.db", "library/backups/library-1.db"} {
				if !strings.Contains(given, filepath.Join(data, name)) {
					t.Errorf("%s not handed over: %s", name, given)
				}
			}
			for _, name := range []string{"beacon.json", "secrets.json", "servers"} {
				if strings.Contains(given, name) {
					t.Errorf("connect's %s handed over: %s", name, given)
				}
			}
			logs, _ := os.Stat(filepath.Join(data, "logs"))
			if logs.Mode()&os.ModeSetgid == 0 || logs.Mode()&0o070 != 0o070 {
				t.Errorf("logs: %v", logs.Mode())
			}
			if log, _ := os.Stat(filepath.Join(data, "logs/connect.log")); log.Mode()&0o060 != 0o060 {
				t.Errorf("connect.log: %v", log.Mode())
			}
		})
	}
}

// The same user with another group gets its files in that group.
func TestANewGroupIsHandedOverToo(t *testing.T) {
	data := t.TempDir()
	given := handOver(t, data, data, strconv.Itoa(os.Getuid())+":4242")
	if !strings.Contains(given, filepath.Join(data, "library.db")) {
		t.Errorf("not handed over: %s", given)
	}
}

// Each step counts: the data folder refused alone stops it too.
func TestAFailedHandOverStopsTheStart(t *testing.T) {
	data := t.TempDir()
	path := fakeChown(t, `[ "$2" != "`+data+`" ]`)
	if _, err := runStart(t, `library_give_data "4242:`+strconv.Itoa(os.Getgid())+`" "`+data+`"`, nil, path); err == nil {
		t.Error("went on")
	}
}
