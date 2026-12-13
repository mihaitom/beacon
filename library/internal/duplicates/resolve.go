package duplicates

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
)

// Folder is where a library's duplicates go, at the top of its own folder:
// on the same file system as the copy, so moving is a rename, and skipped
// by the scanner as every folder starting with a dot is.
const Folder = ".beacon-duplicates"

// The refusals of Resolve.
var (
	// The group is gone, or fewer than two of its copies are left.
	ErrGone = errors.New("the group is gone")
	// keep is not one of the group's copies.
	ErrNotInGroup = errors.New("not one of the group's copies")
	// A copy changed since the last scan: the decision was made on
	// something that no longer holds.
	ErrChanged = errors.New("a copy changed since the last scan")
	// A file could not be moved; none was, and nothing was carried.
	ErrMove = errors.New("could not move a copy")
)

// Resolved is what a decision did: the copy kept, and the songs whose
// files were moved away, whose history went to it.
type Resolved struct {
	Kept  store.DuplicateSong
	Moved []string
}

// Resolve keeps one copy of a group and moves the others' files into their
// library's duplicates folder. whileIdle runs it with no scan going.
func (j *Job) Resolve(ctx context.Context, groupID, keep string, whileIdle func(func() error) error) (Resolved, error) {
	if j.Status().Running {
		return Resolved{}, ErrRunning
	}
	var out Resolved
	err := whileIdle(func() error {
		g, err := j.store.DuplicateGroupByID(ctx, groupID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && len(g.Songs) < 2) {
			return ErrGone
		}
		if err != nil {
			return err
		}
		var kept *store.DuplicateSong
		var others []store.DuplicateSong
		for i, s := range g.Songs {
			if s.ID == keep {
				kept = &g.Songs[i]
			} else {
				others = append(others, s)
			}
		}
		if kept == nil {
			return ErrNotInGroup
		}
		for _, s := range g.Songs {
			fi, err := os.Lstat(ondisk.Path(s.LibraryPath, s.Path))
			if err != nil || fi.ModTime().Unix() != s.Mtime || fi.Size() != s.Size {
				return fmt.Errorf("%w: %s", ErrChanged, s.Path)
			}
		}
		ids := make([]string, len(others))
		for i, s := range others {
			ids[i] = s.ID
		}
		err = j.store.ResolveDuplicates(ctx, g.ID, keep, ids, func() (func(), error) {
			return moveAway(others)
		})
		if err != nil {
			return err
		}
		out = Resolved{Kept: *kept, Moved: ids}
		for _, s := range others {
			j.log.Info("duplicate moved", "path", s.Path, "kept", kept.Path)
		}
		return nil
	})
	return out, err
}

// moveAway moves every copy's file into its library's duplicates folder,
// at the same path below it. If one fails, those moved already go back.
func moveAway(songs []store.DuplicateSong) (undo func(), err error) {
	type move struct{ from, to string }
	var done []move
	undo = func() {
		for i := len(done) - 1; i >= 0; i-- {
			os.Rename(done[i].to, done[i].from)
		}
	}
	for _, s := range songs {
		from := ondisk.Path(s.LibraryPath, s.Path)
		rel, err := filepath.Rel(s.LibraryPath, from)
		if err != nil || strings.HasPrefix(rel, "..") {
			undo()
			return nil, fmt.Errorf("%w: %s is not inside its library", ErrMove, s.Path)
		}
		to, err := moveNoReplace(from, filepath.Join(s.LibraryPath, Folder, rel))
		if err != nil {
			undo()
			return nil, fmt.Errorf("%w: %s: %w", ErrMove, s.Path, err)
		}
		done = append(done, move{from, to})
	}
	return undo, nil
}

// moveNoReplace renames from to to, or to "name_1.ext", "name_2.ext", ...
// where a name is taken: nothing in the duplicates folder is overwritten.
// Answers where it went.
func moveNoReplace(from, to string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return "", err
	}
	ext := filepath.Ext(to)
	base := strings.TrimSuffix(to, ext)
	for i := 0; i < 1000; i++ {
		dst := to
		if i > 0 {
			dst = fmt.Sprintf("%s_%d%s", base, i, ext)
		}
		err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
		switch {
		case err == nil:
			return dst, nil
		case errors.Is(err, unix.EEXIST):
			continue
		case errors.Is(err, unix.EINVAL), errors.Is(err, unix.ENOSYS), errors.Is(err, unix.EOPNOTSUPP):
			// A file system without RENAME_NOREPLACE (some network ones):
			// look first. Only Beacon writes into this folder, and
			// whileIdle lets one decision through at a time.
			if _, err := os.Lstat(dst); err == nil {
				continue
			}
			if err := os.Rename(from, dst); err != nil {
				return "", err
			}
			return dst, nil
		default:
			return "", err
		}
	}
	return "", fmt.Errorf("no free name for %s", to)
}
