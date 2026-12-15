// Package fsmove moves files Beacon puts aside (duplicates, deleted songs)
// without ever overwriting one.
package fsmove

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// NoReplace renames from to to, refusing to overwrite: the name was free
// when planned, and only Beacon writes there. Folders on the way are made.
func NoReplace(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return Rename(from, to)
}

// Rename renames from to to and refuses a taken name, as one error that
// errors.Is os.ErrExist: something else may have taken the name in the
// moment it was free.
func Rename(from, to string) error {
	err := renameat2(from, to)
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EOPNOTSUPP) {
		// A file system without RENAME_NOREPLACE (SMB among them): look
		// first. Callers let one change through at a time.
		if _, err := os.Lstat(to); err == nil {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: os.ErrExist}
		}
		return os.Rename(from, to)
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

// renameat2 is the system call; a test puts a file system without
// RENAME_NOREPLACE in its place.
var renameat2 = func(from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}

// FreeName is to, or "name_1.ext" and on where to is taken on disk or
// among taken, the names already planned.
func FreeName(to string, taken map[string]bool) (string, error) {
	ext := filepath.Ext(to)
	base := strings.TrimSuffix(to, ext)
	for i := range 1000 {
		dst := to
		if i > 0 {
			dst = fmt.Sprintf("%s_%d%s", base, i, ext)
		}
		if taken[dst] {
			continue
		}
		if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
			return dst, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("no free name for %s", to)
}

// Inside reports whether p lies below root, never root itself.
func Inside(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) &&
		!filepath.IsAbs(rel)
}
