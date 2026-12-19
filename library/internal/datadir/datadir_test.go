package datadir

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func expect(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != content {
			t.Errorf("%s: %q, %v, want %q", name, got, err, content)
		}
	}
}

func prepare(t *testing.T, data string) Dir {
	t.Helper()
	d, err := Prepare(data, quiet)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestTheFilesMoveIntoTheLibrarysFolder(t *testing.T) {
	data := t.TempDir()
	write(t, data, map[string]string{
		"library.db": "db", "library.db-wal": "wal", "library.db-journal": "journal",
		"library-secret.key": "key", "library-backups/library-1.db": "backup",
		"library-cache/artwork/a.webp": "cover", "beacon.json": "connect's",
	})
	for range 2 { // the second start finds nothing to do
		d := prepare(t, data)
		expect(t, data, map[string]string{
			"library/library.db": "db", "library/library.db-wal": "wal", "library/library.db-journal": "journal",
			"library/library-secret.key": "key", "library/backups/library-1.db": "backup",
			"library/cache/artwork/a.webp": "cover", "beacon.json": "connect's",
		})
		expect(t, "", map[string]string{d.Database(): "db", d.Key(): "key",
			filepath.Join(d.Backups(), "library-1.db"): "backup", filepath.Join(d.Covers(), "a.webp"): "cover"})
	}
	if left, _ := filepath.Glob(filepath.Join(data, "library*")); len(left) != 1 {
		t.Errorf("left beside the folder: %v", left)
	}
}

func TestAnInterruptedMoveGoesOn(t *testing.T) {
	data := t.TempDir()
	write(t, data, map[string]string{
		"library/library-secret.key": "key", "library/library.db-wal": "wal", "library.db": "db",
	})
	prepare(t, data)
	expect(t, data, map[string]string{
		"library/library.db": "db", "library/library.db-wal": "wal", "library/library-secret.key": "key",
	})
}

// An older version started again makes a new database at the old place. Its
// journal next to the one in use would be replayed into it.
func TestFilesOfAnOlderVersionDoNotTouchTheDatabaseInUse(t *testing.T) {
	data := t.TempDir()
	write(t, data, map[string]string{
		"library/library.db": "in use", "library/library-secret.key": "key",
		"library.db": "other", "library.db-wal": "other's wal", "library-secret.key": "other key",
	})
	prepare(t, data)
	expect(t, data, map[string]string{
		"library/library.db": "in use", "library/library-secret.key": "key",
		"library.db": "other", "library.db-wal": "other's wal", "library-secret.key": "other key",
	})
	if exists(filepath.Join(data, "library/library.db-wal")) {
		t.Error("the other database's journal lies next to the one in use")
	}
}

func TestADatabaseThatWillNotMoveStopsTheStart(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may move anything")
	}
	data := t.TempDir()
	write(t, data, map[string]string{"library.db": "db", "library/keep": ""})
	os.Chmod(data, 0o500)
	defer os.Chmod(data, 0o700)
	if _, err := Prepare(data, quiet); err == nil {
		t.Error("went on without the accounts and playlists")
	}
}

func TestACacheThatWillNotMoveStopsNothing(t *testing.T) {
	data := t.TempDir()
	write(t, data, map[string]string{"library-cache/a": "old", "library/cache/b": "new"})
	prepare(t, data)
	expect(t, data, map[string]string{"library-cache/a": "old", "library/cache/b": "new"})
}
