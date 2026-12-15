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

// chown records instead: a test does not run as root.
func fakeChown(t *testing.T, script string) string {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "chown"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin + ":/usr/bin:/bin"
}

func TestTheLibraryIsHandedItsDataFilesAndNothingElse(t *testing.T) {
	data := t.TempDir()
	for _, name := range []string{"library.db", "library-secret.key", "library-cache/artwork/a.webp", "settings.json", "logs/connect.log"} {
		os.MkdirAll(filepath.Dir(filepath.Join(data, name)), 0o755)
		os.WriteFile(filepath.Join(data, name), []byte("x"), 0o644)
	}
	calls := filepath.Join(t.TempDir(), "calls")
	path := fakeChown(t, `echo "$@" >> "`+calls+`"`)
	user := "4242:" + strconv.Itoa(os.Getgid())

	if _, err := runStart(t, `library_give_data "`+user+`" "`+data+`"`, nil, path); err != nil {
		t.Fatal(err)
	}
	given, _ := os.ReadFile(calls)
	for _, name := range []string{"library.db", "library-secret.key", "library-cache/artwork/a.webp"} {
		if !strings.Contains(string(given), filepath.Join(data, name)) {
			t.Errorf("%s not handed over: %s", name, given)
		}
	}
	if strings.Contains(string(given), "settings.json") {
		t.Errorf("connect's file handed over: %s", given)
	}
	logs, _ := os.Stat(filepath.Join(data, "logs"))
	if logs.Mode()&os.ModeSetgid == 0 || logs.Mode()&0o020 == 0 {
		t.Errorf("logs: %v", logs.Mode())
	}
	if log, _ := os.Stat(filepath.Join(data, "logs/connect.log")); log.Mode()&0o020 == 0 {
		t.Errorf("connect.log: %v", log.Mode())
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
