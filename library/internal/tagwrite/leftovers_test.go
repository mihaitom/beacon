package tagwrite

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// inUse has the file system refuse to remove files until the test lets go.
func inUse(t *testing.T, dir string) (letGo func()) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	was := removeFile
	t.Cleanup(func() { removeFile = was })
	removeFile = func(string) error { return errors.New("in use") }
	return func() { removeFile = was }
}

// names are the files of a folder, but for the one that keeps it from being
// empty: that would count as a share not mounted.
func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.Name() != "keep.txt" {
			out = append(out, e.Name())
		}
	}
	return out
}

// TestABackupLeftBehindNeverComesBack: the file has moved on by the time its
// backup can be removed, and its old name is free.
func TestABackupLeftBehindNeverComesBack(t *testing.T) {
	ctx, j := context.Background(), newJournal()
	path, c, expect := aCopy(t, j)
	dir := filepath.Dir(path)
	letGo := inUse(t, filepath.Dir(path))
	if err := c.Swap(ctx, expect); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, filepath.Join(dir, "renamed.mp3")); err != nil {
		t.Fatal(err)
	}
	if err := Recover(ctx, j, []string{dir}); err == nil || len(j.entries) != 1 {
		t.Errorf("still in use: %v, %d entries", err, len(j.entries))
	}
	letGo()
	if err := Recover(ctx, j, []string{dir}); err != nil || len(j.entries) != 0 {
		t.Errorf("%v, %d entries", err, len(j.entries))
	}
	if left := names(t, dir); len(left) != 1 || left[0] != "renamed.mp3" {
		t.Errorf("%v", left)
	}
}

func TestACopyLeftBehindNeverTakesTheName(t *testing.T) {
	ctx, j := context.Background(), newJournal()
	path, c, _ := aCopy(t, j)
	letGo := inUse(t, filepath.Dir(path))
	if err := c.Discard(ctx); err == nil {
		t.Error("it is still there")
	}
	letGo()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := Recover(ctx, j, []string{filepath.Dir(path)}); err != nil || len(j.entries) != 0 {
		t.Errorf("%v, %d entries", err, len(j.entries))
	}
	if left := names(t, filepath.Dir(path)); len(left) != 0 {
		t.Errorf("%v", left)
	}
}

// TestWhatARecoveryCouldNotClearIsOnlyCleared is a stop between the two
// steps of a swap, found by a start that cannot remove the backup either.
func TestWhatARecoveryCouldNotClearIsOnlyCleared(t *testing.T) {
	ctx, j := context.Background(), newJournal()
	path, c, _ := aCopy(t, j)
	dir := filepath.Dir(path)
	if err := errors.Join(os.Rename(path, backupOf(c.Name())), os.Rename(c.Name(), path)); err != nil {
		t.Fatal(err)
	}
	letGo := inUse(t, filepath.Dir(path))
	if err := Recover(ctx, j, []string{dir}); err == nil {
		t.Error("the backup is still there")
	}
	letGo()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := Recover(ctx, j, []string{dir}); err != nil || len(j.entries) != 0 {
		t.Errorf("%v, %d entries", err, len(j.entries))
	}
	if left := names(t, dir); len(left) != 0 {
		t.Errorf("%v", left)
	}
}
