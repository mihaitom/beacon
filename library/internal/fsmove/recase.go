package fsmove

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// recasing begins the name a file has between its old and its new one. The
// dot hides it from the scanner.
const recasing = ".beacon-case-"

// For how long an SMB mount may still show the old name after a rename: it
// remembers a file's attributes for a second, unless set up otherwise.
var (
	oldNameGone  = 5 * time.Second
	oldNameAsked = 100 * time.Millisecond
)

// lstat finds a file by its name in another case too where the disk does; a
// test puts such a disk in its place.
var lstat = os.Lstat

// Recase renames a file to a name that differs from its own in case only.
// Where the disk takes the two for one, it goes by a third: the new name
// looks taken, by the file itself.
func Recase(from, to string) error {
	if _, err := lstat(to); errors.Is(err, os.ErrNotExist) {
		return Rename(from, to)
	}
	if listed, err := isListed(to); err != nil {
		return err
	} else if listed {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: os.ErrExist}
	}
	if err := Rename(from, byName(to)); err != nil {
		return err
	}
	return finish(from, to)
}

// FinishRecase ends a Recase that was cut off halfway, if there is one. An
// error leaves the file under its third name, to be tried again.
func FinishRecase(from, to string) error {
	if _, err := os.Lstat(byName(to)); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := finish(from, to); err != nil {
		if _, still := os.Lstat(byName(to)); still == nil {
			return err
		}
	}
	return nil
}

// IsHalfway: a Recase was cut off, and the file is under its third name.
func IsHalfway(to string) bool {
	_, err := os.Lstat(byName(to))
	return err == nil
}

// finish gives the file its new name, or else its old one back.
func finish(from, to string) error {
	by := byName(to)
	err := fromBy(by, to)
	if err == nil {
		return nil
	}
	if back := fromBy(by, from); back != nil {
		return errors.Join(err, fmt.Errorf("left as %s: %w", by, back))
	}
	return err
}

func byName(to string) string { return filepath.Join(filepath.Dir(to), recasing+filepath.Base(to)) }

func fromBy(by, to string) error {
	// Renamed onto a name still remembered, the file would stay where it is
	// and the kernel report success.
	for until := time.Now().Add(oldNameGone); time.Now().Before(until); time.Sleep(oldNameAsked) {
		if _, err := lstat(to); errors.Is(err, os.ErrNotExist) {
			break
		}
	}
	return Rename(by, to)
}

// isListed: a file has exactly this name.
func isListed(p string) (bool, error) {
	entries, err := os.ReadDir(filepath.Dir(p))
	for _, e := range entries {
		if e.Name() == filepath.Base(p) {
			return true, nil
		}
	}
	return false, err
}

// CaseOnly: two paths in one folder whose names differ in case only.
func CaseOnly(a, b string) bool {
	return a != b && filepath.Dir(a) == filepath.Dir(b) && strings.EqualFold(filepath.Base(a), filepath.Base(b))
}
