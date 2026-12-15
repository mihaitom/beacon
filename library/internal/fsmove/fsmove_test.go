package fsmove

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func file(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// withoutNoReplace stands in for a file system that refuses
// RENAME_NOREPLACE, as SMB does, for the length of the test.
func withoutNoReplace(t *testing.T, errno error) {
	t.Helper()
	old := renameat2
	renameat2 = func(string, string) error { return errno }
	t.Cleanup(func() { renameat2 = old })
}

// A taken name is never overwritten, with RENAME_NOREPLACE and without:
// on SMB a rename over an open file lost songs once.
func TestATakenNameIsNeverOverwritten(t *testing.T) {
	cases := map[string]func(t *testing.T){
		"RENAME_NOREPLACE": func(*testing.T) {},
		"EINVAL (SMB)":     func(t *testing.T) { withoutNoReplace(t, unix.EINVAL) },
		"ENOSYS":           func(t *testing.T) { withoutNoReplace(t, unix.ENOSYS) },
		"EOPNOTSUPP":       func(t *testing.T) { withoutNoReplace(t, unix.EOPNOTSUPP) },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			setup(t)
			dir := t.TempDir()
			from := file(t, filepath.Join(dir, "from.flac"), "moving")
			to := file(t, filepath.Join(dir, "deep", "to.flac"), "there")

			for _, move := range []func(string, string) error{Rename, NoReplace} {
				if err := move(from, to); !errors.Is(err, os.ErrExist) {
					t.Errorf("err = %v, want os.ErrExist", err)
				}
				if content(t, from) != "moving" || content(t, to) != "there" {
					t.Fatal("a file changed")
				}
			}
		})
	}
}

// A free name is moved to, folders made on the way; without
// RENAME_NOREPLACE too.
func TestAFreeNameIsMovedTo(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T){
		"RENAME_NOREPLACE": func(*testing.T) {},
		"EINVAL (SMB)":     func(t *testing.T) { withoutNoReplace(t, unix.EINVAL) },
	} {
		t.Run(name, func(t *testing.T) {
			setup(t)
			dir := t.TempDir()
			from := file(t, filepath.Join(dir, "from.flac"), "moving")
			to := filepath.Join(dir, ".beacon-deleted", "A", "to.flac")
			if err := NoReplace(from, to); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(from); !errors.Is(err, os.ErrNotExist) {
				t.Error("still where it was")
			}
			if content(t, to) != "moving" {
				t.Error("not moved")
			}
		})
	}
}

// Any other refusal is the caller's to see, with both names.
func TestOtherErrorsComeThrough(t *testing.T) {
	dir := t.TempDir()
	err := Rename(filepath.Join(dir, "gone.flac"), filepath.Join(dir, "to.flac"))
	var le *os.LinkError
	if !errors.Is(err, os.ErrNotExist) || !errors.As(err, &le) || le.Old == "" || le.New == "" {
		t.Fatalf("err = %v", err)
	}
}

func TestFreeNameSkipsNamesOnDiskAndPlanned(t *testing.T) {
	dir := t.TempDir()
	to := file(t, filepath.Join(dir, "Song.mp3"), "x")
	file(t, filepath.Join(dir, "Song_1.mp3"), "x")
	planned := map[string]bool{filepath.Join(dir, "Song_2.mp3"): true}
	got, err := FreeName(to, planned)
	if err != nil || got != filepath.Join(dir, "Song_3.mp3") {
		t.Fatalf("%q, %v", got, err)
	}
	if got, _ := FreeName(filepath.Join(dir, "Other.mp3"), planned); got != filepath.Join(dir, "Other.mp3") {
		t.Errorf("a free name: %q", got)
	}
}

func TestInsideIsStrictlyBelow(t *testing.T) {
	for p, want := range map[string]bool{
		"/music/A/song.mp3": true,
		"/music":            false,
		"/music/":           false,
		"/music/../etc":     false,
		"/musicx/song.mp3":  false,
		"/elsewhere":        false,
		"/music/..song.mp3": true,
	} {
		if got := Inside("/music", p); got != want {
			t.Errorf("%s: %v", p, got)
		}
	}
}

// A server may report a rename as failed that it made all the same (a
// timeout over SMB): the move counts as made, or its caller would forget
// a file that is in its new place.
func TestARenameMadeDespiteAnErrorIsMade(t *testing.T) {
	timedOut := func(from, to string) error {
		os.Rename(from, to)
		return unix.ETIMEDOUT
	}
	for name, setup := range map[string]func(t *testing.T){
		"RENAME_NOREPLACE": func(t *testing.T) {
			old := renameat2
			renameat2 = timedOut
			t.Cleanup(func() { renameat2 = old })
		},
		"EINVAL (SMB)": func(t *testing.T) {
			withoutNoReplace(t, unix.EINVAL)
			osRename = timedOut
			t.Cleanup(func() { osRename = os.Rename })
		},
	} {
		t.Run(name, func(t *testing.T) {
			setup(t)
			dir := t.TempDir()
			from := file(t, filepath.Join(dir, "from.flac"), "moving")
			to := filepath.Join(dir, "A", "to.flac")
			if err := NoReplace(from, to); err != nil {
				t.Fatalf("err = %v", err)
			}
			if content(t, to) != "moving" {
				t.Error("not moved")
			}
		})
	}
}

// A failure that moved nothing stays one.
func TestARenameThatFailedIsAFailure(t *testing.T) {
	old := renameat2
	renameat2 = func(string, string) error { return unix.ETIMEDOUT }
	t.Cleanup(func() { renameat2 = old })
	dir := t.TempDir()
	from := file(t, filepath.Join(dir, "from.flac"), "moving")
	if err := Rename(from, filepath.Join(dir, "to.flac")); !errors.Is(err, unix.ETIMEDOUT) {
		t.Fatalf("err = %v", err)
	}
}

// A server may answer a rename it made with "no such file" too: what
// counts is that from was there, to was free, and the file is now at to.
func TestARenameMadeDespiteNoSuchFileIsMade(t *testing.T) {
	old := renameat2
	renameat2 = func(from, to string) error {
		os.Rename(from, to)
		return unix.ENOENT
	}
	t.Cleanup(func() { renameat2 = old })
	dir := t.TempDir()
	from := file(t, filepath.Join(dir, "from.flac"), "moving")
	if err := Rename(from, filepath.Join(dir, "to.flac")); err != nil {
		t.Fatalf("err = %v", err)
	}
}

// With from gone before and to somebody else's file already there, a
// failure is never taken for the move: to would be counted as ours, and
// the trash would delete it.
func TestAFailureIsNeverTakenForAMoveOfAFileNotThere(t *testing.T) {
	old := renameat2
	renameat2 = func(string, string) error { return unix.ETIMEDOUT }
	t.Cleanup(func() { renameat2 = old })
	dir := t.TempDir()
	to := file(t, filepath.Join(dir, "to.flac"), "somebody else's")
	if err := Rename(filepath.Join(dir, "gone.flac"), to); err == nil {
		t.Fatal("taken for a move")
	}
	// A file that appears at to while the rename fails is not ours either.
	from := file(t, filepath.Join(dir, "from.flac"), "moving")
	free := filepath.Join(dir, "free.flac")
	renameat2 = func(from, to string) error {
		os.Remove(from)
		os.WriteFile(to, []byte("another"), 0o644)
		return unix.ETIMEDOUT
	}
	if err := Rename(from, free); err == nil {
		t.Fatal("taken for a move")
	}
}
