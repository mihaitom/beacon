// Package fsmove moves files Beacon puts aside (duplicates, deleted songs)
// without ever overwriting one.
package fsmove

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// NoReplace renames from to to, refusing to overwrite: the name was free
// when planned, and only Beacon writes there. Folders on the way are made
// (MakeDirs).
func NoReplace(from, to string) error {
	if err := MakeDirs(filepath.Dir(to)); err != nil {
		return err
	}
	return Rename(from, to)
}

// Place is NoReplace for a file Beacon made itself: whoever may write into
// its folder may write the file too.
func Place(from, to string) error {
	dir := filepath.Dir(to)
	if err := MakeDirs(dir); err != nil {
		return err
	}
	if fi, err := os.Stat(dir); err == nil {
		_ = os.Chmod(from, fi.Mode().Perm()&0o666|0o600) // a share that keeps none refuses: fine
	}
	return Rename(from, to)
}

// MakeDirs makes a folder and those above it like the nearest one there is,
// so that whoever may write there may write into the new ones too.
func MakeDirs(dir string) error {
	mode := os.FileMode(0o755)
	for at := dir; ; at = filepath.Dir(at) {
		if fi, err := os.Stat(at); err == nil {
			mode = fi.Mode().Perm() | 0o700
			break
		}
		if at == filepath.Dir(at) {
			break
		}
	}
	return MakeDirsAs(dir, mode)
}

// MakeDirsAs is MakeDirs with the permissions given.
func MakeDirsAs(dir string, mode os.FileMode) error {
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
		return nil
	}
	if up := filepath.Dir(dir); up != dir {
		if err := MakeDirsAs(up, mode); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, mode); err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil // made meanwhile, or a file, which the rename says
		}
		return err
	}
	// The umask took bits away. A share that keeps none refuses: fine.
	if fi, err := os.Stat(dir); err == nil && fi.Mode().Perm() != mode {
		_ = os.Chmod(dir, fi.Mode()&^os.ModePerm|mode)
	}
	return nil
}

// Rename renames from to to and refuses a taken name, as one error that
// errors.Is os.ErrExist: something else may have taken the name in the
// moment it was free. A rename reported as failed but made all the same
// (a timeout over SMB) is made: answered with nil, so no caller forgets a
// file it moved.
func Rename(from, to string) error {
	before, fromErr := os.Lstat(from)
	_, toErr := os.Lstat(to)
	err := rename(from, to)
	if err != nil && !errors.Is(err, os.ErrExist) && fromErr == nil && errors.Is(toErr, os.ErrNotExist) &&
		madeAnyway(before, from, to) {
		return nil
	}
	return err
}

// looking is held between looking for a name and taking it.
var looking sync.Mutex

func rename(from, to string) error {
	err := renameat2(from, to)
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EOPNOTSUPP) {
		// A file system without RENAME_NOREPLACE (SMB among them): look
		// first. One at a time, so that nothing else of Beacon's takes the
		// name in between: this rename would replace it.
		looking.Lock()
		defer looking.Unlock()
		if _, err := os.Lstat(to); err == nil {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: os.ErrExist}
		}
		return osRename(from, to)
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

// madeAnyway: from, there before, is gone, and to, free before, is the
// file from was (its kind, size and modification time, which a rename
// keeps; not its inode, which an SMB mount without serverino makes up).
// Never after a taken name: to is then somebody else's file.
func madeAnyway(before os.FileInfo, from, to string) bool {
	if _, err := os.Lstat(from); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	after, err := os.Lstat(to)
	return err == nil && after.Mode().Type() == before.Mode().Type() && after.Size() == before.Size() &&
		after.ModTime().Equal(before.ModTime())
}

// osRename is the rename without RENAME_NOREPLACE; a test puts one in that
// reports a failure after renaming.
var osRename = os.Rename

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
