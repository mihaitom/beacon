package fsmove

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// withoutCase stands in for a disk that finds a file by its name in any
// case, and for a while (remembers) by the one it had before.
func withoutCase(t *testing.T, remembers int) {
	t.Helper()
	find := func(p string) (os.FileInfo, error) {
		entries, _ := os.ReadDir(filepath.Dir(p))
		for _, e := range entries {
			if strings.EqualFold(e.Name(), filepath.Base(p)) {
				return e.Info()
			}
		}
		if remembers > 0 && !strings.HasPrefix(filepath.Base(p), recasing) {
			remembers--
			return os.Lstat(filepath.Dir(p))
		}
		return nil, os.ErrNotExist
	}
	oldRename, oldWait, oldAsk := renameat2, oldNameGone, oldNameAsked
	oldNameGone, oldNameAsked = 50*time.Millisecond, time.Millisecond
	lstat = find
	renameat2 = func(from, to string) error {
		if _, err := find(to); err == nil {
			return unix.EEXIST
		}
		return os.Rename(from, to)
	}
	t.Cleanup(func() { lstat, renameat2, oldNameGone, oldNameAsked = os.Lstat, oldRename, oldWait, oldAsk })
}

func listed(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestTheCaseOfANameIsChanged(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T){
		"disk with case":    func(*testing.T) {},
		"disk without":      func(t *testing.T) { withoutCase(t, 0) },
		"old name lingers":  func(t *testing.T) { withoutCase(t, 4) },
		"without NOREPLACE": func(t *testing.T) { withoutNoReplace(t, unix.EINVAL) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			from := file(t, filepath.Join(dir, "song.mp3"), "x")
			setup(t)
			if err := Recase(from, filepath.Join(dir, "Song.mp3")); err != nil {
				t.Fatal(err)
			}
			if got := listed(t, dir); !slices.Equal(got, []string{"Song.mp3"}) {
				t.Errorf("%v", got)
			}
		})
	}
}

func TestAnotherFileInTheOtherCaseIsNotReplaced(t *testing.T) {
	dir := t.TempDir()
	from := file(t, filepath.Join(dir, "song.mp3"), "x")
	to := file(t, filepath.Join(dir, "Song.mp3"), "another")
	if err := Recase(from, to); !errors.Is(err, os.ErrExist) {
		t.Errorf("%v", err)
	}
	if content(t, from) != "x" || content(t, to) != "another" {
		t.Error("a file changed")
	}
}

func TestANameThatStaysTakenGivesTheOldOneBack(t *testing.T) {
	dir := t.TempDir()
	from := file(t, filepath.Join(dir, "song.mp3"), "x")
	withoutCase(t, 0)
	free := renameat2
	renameat2 = func(from, to string) error {
		if filepath.Base(to) == "Song.mp3" {
			return unix.EACCES
		}
		return free(from, to)
	}
	if err := Recase(from, filepath.Join(dir, "Song.mp3")); !errors.Is(err, unix.EACCES) {
		t.Errorf("%v", err)
	}
	if got := listed(t, dir); !slices.Equal(got, []string{"song.mp3"}) {
		t.Errorf("%v", got)
	}
}

func TestAChangeOfCaseCutOffIsFinished(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "song.mp3"), filepath.Join(dir, "Song.mp3")
	file(t, byName(to), "x")
	for range 2 { // nothing to do the second time
		if err := FinishRecase(from, to); err != nil {
			t.Fatal(err)
		}
		if got := listed(t, dir); !slices.Equal(got, []string{"Song.mp3"}) {
			t.Errorf("%v", got)
		}
	}
}

// Whoever took the names meanwhile has one file for both on a disk without case.
func TestAChangeOfCaseCutOffIsPutBesideWhoeverHasItsNames(t *testing.T) {
	for _, there := range []string{"song.mp3", "Song.mp3"} {
		t.Run(there, func(t *testing.T) {
			dir := t.TempDir()
			withoutCase(t, 0)
			from, to := filepath.Join(dir, "song.mp3"), filepath.Join(dir, "Song.mp3")
			file(t, byName(to), "x")
			file(t, filepath.Join(dir, there), "another")
			if err := FinishRecase(from, to); !errors.Is(err, ErrBeside) {
				t.Errorf("%v", err)
			}
			if IsHalfway(to) || content(t, filepath.Join(dir, "Song_1.mp3")) != "x" || content(t, filepath.Join(dir, there)) != "another" {
				t.Errorf("%v", listed(t, dir))
			}
		})
	}
}

func TestANameOnlyRememberedIsWaitedFor(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "song.mp3"), filepath.Join(dir, "Song.mp3")
	file(t, byName(to), "x")
	withoutCase(t, 0)
	renameat2 = func(from, to string) error {
		if strings.EqualFold(filepath.Base(to), "song.mp3") {
			return unix.EEXIST
		}
		return os.Rename(from, to)
	}
	if err := FinishRecase(from, to); err == nil || errors.Is(err, ErrBeside) || !IsHalfway(to) {
		t.Errorf("%v: %v", err, listed(t, dir))
	}
}
