package tagging

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// renameFile is replaced in tests.
var renameFile = fsmove.Rename

// errStopped: the service was told to stop.
var errStopped = errors.New("stopped")

// folders are those of files, by library.
type folders map[int64]map[string]bool

func (f folders) add(library int64, file string) {
	if f[library] == nil {
		f[library] = map[string]bool{}
	}
	f[library][path.Dir(file)] = true
}

func (j *Job) move(ctx context.Context, id string, moves []FileMove, total int) {
	files := make([]store.TagChangeFile, len(moves))
	for i, m := range moves {
		files[i] = store.TagChangeFile{Position: i, SongID: m.SongID, LibraryID: m.LibraryID, Path: m.From, ToPath: m.To, Title: m.Title}
		if m.skipped {
			files[i].Skipped = []string{SkippedSong}
		}
	}
	if err := j.store.PlanTagChange(ctx, id, files); err != nil {
		j.end(ctx, id, store.TagFailed, err)
		return
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		j.end(ctx, id, store.TagFailed, err)
		return
	}
	unfinished, err := tagwrite.UnfinishedIn(ctx, j.store.Journal())
	if err != nil {
		j.end(ctx, id, store.TagFailed, err)
		return
	}
	byID := map[int64]store.Library{}
	for _, l := range libs {
		byID[l.ID] = l
	}
	done, tried, failure := 0, 0, error(nil)
	// skip leaves one file where it is, for the others to go on. The first
	// reason is the one the change is ended with.
	skip := func(f store.TagChangeFile, reason string) error {
		tried++
		j.setProgress(id, &Progress{Done: tried, Total: total})
		return j.store.TagFileSkipped(context.WithoutCancel(ctx), id, f.Position, reason)
	}
	type place struct {
		library int64
		path    string
	}
	moved := map[place]int{}
	places := map[int64]*newPlaces{}
	arrived, left := folders{}, folders{}
	count := func(f store.TagChangeFile, n int) {
		done += n
		if f.SongID == "" {
			return
		}
		moved[place{f.LibraryID, f.Path}] += n
		for _, d := range scanner.AlbumFolders(path.Dir(f.Path)) {
			moved[place{f.LibraryID, d}] += n
		}
	}
	rings := ringsOf(moves)
	var swap swapped
	// back has the songs of a ring where they were: with one of them stuck,
	// the first would be left without a place.
	back := func() {
		swap.broken = true
		for _, f := range slices.Backward(swap.files) {
			err := places[f.LibraryID].move(f.ToPath, f.Path)
			if err == nil {
				count(f, -1)
				err = j.store.FileMovedBack(context.WithoutCancel(ctx), id, f, SkippedSwap)
			}
			if err != nil {
				j.log.Error("a file of a swap did not go back", "change", id, "file", f.ToPath, "err", err)
			}
		}
	}
	for i, f := range files {
		if rings[i] != swap.ring {
			swap = swapped{ring: rings[i]}
		}
		if f.ToPath == "" {
			// An undo leaves it where it only stepped aside to.
			if swap.ring.at(f.Path) && !swap.broken {
				if failure == nil {
					failure = &FileError{f.Path, tagwrite.ErrChanged}
				}
				back()
			}
			continue
		}
		if swap.broken {
			if err := skip(f, SkippedSwap); err != nil {
				failure = err
				break
			}
			continue
		}
		if ctx.Err() != nil {
			back()
			failure = &FileError{f.Path, errStopped}
			break
		}
		if with := moves[i].with; with != "" && moved[place{f.LibraryID, with}] == 0 {
			if err := skip(f, SkippedBeside); err != nil {
				failure = err
				break
			}
			continue
		}
		lib := byID[f.LibraryID]
		if places[lib.ID] == nil {
			places[lib.ID] = newFolders(lib.Path)
		}
		var err error
		if len(unfinished) > 0 {
			err = unfinished.Check(ondisk.Path(lib.Path, f.Path))
		}
		if err == nil {
			err = places[lib.ID].move(f.Path, f.ToPath)
		}
		if err != nil {
			// Not this file but all of them: no use going on.
			if whole := writable(lib); whole != nil {
				failure = &FileError{f.Path, whole}
				break
			}
			removeEmpty(lib.Path, path.Dir(f.ToPath)) // made for nothing
			j.log.Warn("a file not renamed", "change", id, "file", f.Path, "err", err)
			if failure == nil {
				failure = &FileError{f.Path, err}
			}
			reason := errorKey(err)
			if swap.ring.id > 0 {
				back()
				if f.SongID == "" {
					reason = SkippedSwap // or the next renaming has it follow
				}
			}
			if err := skip(f, reason); err != nil {
				failure = err
				break
			}
			continue
		}
		count(f, 1)
		if swap.ring.id > 0 {
			swap.files = append(swap.files, f)
		}
		arrived.add(f.LibraryID, f.ToPath)
		left.add(f.LibraryID, f.Path)
		tried++
		if err := j.store.FileMoved(context.WithoutCancel(ctx), id, f); err != nil {
			failure = fmt.Errorf("%w: %w", errUnrecorded, err)
			break
		}
		j.setProgress(id, &Progress{Done: tried, Total: total})
	}
	for lib, dirs := range left {
		for d := range dirs {
			removeEmpty(byID[lib].Path, d)
		}
	}
	for _, lib := range libs {
		if len(arrived[lib.ID]) == 0 {
			continue
		}
		dirs := []string{}
		for _, some := range []map[string]bool{arrived[lib.ID], left[lib.ID]} {
			for d := range some {
				if fi, err := os.Stat(ondisk.Path(lib.Path, d)); err == nil && fi.IsDir() && !slices.Contains(dirs, d) {
					dirs = append(dirs, d)
				}
			}
		}
		if err := j.regroup(ctx, lib, dirs); err != nil {
			// The next scan finds the covers.
			j.log.Warn("albums not read again after renaming", "err", err)
		}
	}
	switch {
	case errors.Is(failure, errUnrecorded):
		j.log.Error("a moved file is not in the history", "change", id, "err", failure)
		if err := j.settle(context.WithoutCancel(ctx), id); err != nil {
			j.log.Error("a renaming not settled", "change", id, "err", err)
		}
	case failure == nil:
		j.log.Info("files renamed", "change", id, "files", done)
		j.end(ctx, id, store.TagDone, nil)
	case done > 0:
		j.end(ctx, id, store.TagPartial, failure)
	default:
		j.end(ctx, id, store.TagFailed, failure)
	}
}

// moveFile moves a file within a library. Folders on the way are made like
// the one it comes from, so that whoever could write there still can.
func moveFile(root, from, to string) error {
	return newFolders(root).move(from, to)
}

// newPlaces finds where files go below a library, reading each folder on
// the way once: ondisk.Path reads the one above a new folder every time,
// which on a share with thousands of artists takes longer than the move.
type newPlaces struct {
	root  string
	dirs  map[string]string            // on disk in full
	names map[string]map[string]string // by folder: as on disk, by composed name
}

func newFolders(root string) *newPlaces {
	return &newPlaces{root: root, dirs: map[string]string{".": root}, names: map[string]map[string]string{}}
}

// dir fails when a folder on the way cannot be read: made anyway, it could
// be a second one beside one written in another Unicode form.
func (n *newPlaces) dir(rel string) (string, error) {
	if abs, known := n.dirs[rel]; known {
		return abs, nil
	}
	up, name := path.Dir(rel), path.Base(rel)
	above, err := n.dir(up)
	if err != nil {
		return "", err
	}
	if n.names[up] == nil {
		entries, err := os.ReadDir(above)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		n.names[up] = map[string]string{}
		for _, e := range entries {
			composed := tags.NFC(e.Name())
			if _, there := n.names[up][composed]; !there || e.Name() == composed {
				n.names[up][composed] = e.Name()
			}
		}
	}
	if there, known := n.names[up][name]; known {
		name = there
	}
	n.dirs[rel] = filepath.Join(above, name)
	return n.dirs[rel], nil
}

func (n *newPlaces) move(from, to string) error {
	src := ondisk.Path(n.root, from)
	dir, err := n.dir(path.Dir(to))
	if err != nil {
		return err
	}
	dst := filepath.Join(dir, path.Base(to))
	if !ascii(path.Base(to)) {
		// One there in another Unicode form is in the way too.
		dst = ondisk.Path(dir, path.Base(to))
	}
	mode := os.FileMode(0o755)
	if fi, err := os.Stat(filepath.Dir(src)); err == nil {
		mode = fi.Mode().Perm() | 0o700
	}
	if err := fsmove.MakeDirsAs(filepath.Dir(dst), mode); err != nil {
		return err
	}
	if fsmove.CaseOnly(src, dst) {
		return fsmove.Recase(src, dst)
	}
	return renameFile(src, dst)
}

func ascii(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r >= utf8.RuneSelf })
}

// RemoveEmpty removes folders nothing is left in, for whoever moved files out
// of dir below root.
func RemoveEmpty(root, dir string) { removeEmpty(root, dir) }

// removeEmpty removes a folder and those above it as long as nothing is in
// them, never the library's own.
func removeEmpty(root, dir string) {
	for ; dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
		abs := ondisk.Path(root, dir)
		entries, err := os.ReadDir(abs)
		if errors.Is(err, os.ErrNotExist) {
			continue // removed on the way up from another
		}
		// Rmdir, which takes a folder only, and only an empty one.
		if err != nil || len(entries) > 0 || syscall.Rmdir(abs) != nil {
			return
		}
	}
}

// hasMoved: a file recorded for moving is at its new place and gone from
// the old one.
func hasMoved(root string, f store.TagChangeFile) bool {
	if fsmove.CaseOnly(f.Path, f.ToPath) {
		// Either name may find the file: what counts is how it is written.
		names := namesIn(ondisk.Path(root, path.Dir(f.ToPath)))
		_, from := names[path.Base(f.Path)]
		_, to := names[path.Base(f.ToPath)]
		return to && !from
	}
	_, from := os.Lstat(ondisk.Path(root, f.Path))
	_, to := os.Lstat(ondisk.Path(root, f.ToPath))
	return errors.Is(from, os.ErrNotExist) && to == nil
}
