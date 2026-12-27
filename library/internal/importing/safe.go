package importing

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/task"
)

// What keeps a song through a power cut: a file's name can still be on its
// way to the disk when the next command runs, and the original may be on
// another disk that is faster.

// syncFolder has a folder's names written to the disk; a test puts a failing
// one in its place.
var syncFolder = func(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	err = d.Sync()
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTSUP) {
		// Not every file system syncs a folder by itself.
		return unix.Syncfs(int(d.Fd()))
	}
	return err
}

// syncAbove syncs the folder of each file and those above it, which may be
// new, up to root.
func syncAbove(root string, files []string) error {
	done := map[string]bool{}
	for _, f := range files {
		for dir := filepath.Dir(f); !done[dir]; dir = filepath.Dir(dir) {
			if err := syncFolder(dir); err != nil {
				return err
			}
			done[dir] = true
			if dir == root || !store.Within(dir, root) {
				break
			}
		}
	}
	return nil
}

// copyName is what the copy of a file is called in Folder: it says which file
// it is of, so that clean() can look whether that is still there.
func copyName(f *file, suffix string) string {
	return copyKey(f.rel, f.size, f.mod.UnixNano()) + "-" + store.NewID() + suffix
}

func copyKey(rel string, size, mtime int64) string {
	return idOf("copy", rel, naturals(int(size), int(mtime)))
}

// A complete copy; one being made, or a tag editor's, is called otherwise.
var completeCopy = regexp.MustCompile(`^([0-9a-f]{32})-[0-9A-Za-z]+(` + besideSuffix + `)?(\.[a-z0-9]+)?$`)

// besideSuffix marks the copy of a file that goes along with songs; its own
// suffix follows.
const besideSuffix = "-beside"

var plain = regexp.MustCompile(`^\.[a-z0-9]+$`)

// plainSuffix is a file's suffix, "" for one that could be taken for a copy
// not yet complete.
func plainSuffix(name string) string {
	if s := strings.ToLower(path.Ext(name)); plain.MatchString(s) && s != ".part" {
		return s
	}
	return ""
}

// RescueFolder is where in the import folder a copy goes whose original is
// gone.
const RescueFolder = "Beacon recovered"

// settleOpen makes up for a stop and finishes what waits for a scan; not
// while an album is taken in.
func (j *Job) settleOpen(ctx context.Context) {
	if !j.working.TryLock() {
		return
	}
	defer j.working.Unlock()
	j.recover(ctx)
	j.replaceOld(ctx)
	j.clean(ctx)
}

// clean empties the folders copies are made in. A copy is only extra while
// its original is there: after a power cut it can be all there is, and the
// journal may have lost its last lines too.
func (j *Job) clean(ctx context.Context) {
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return
	}
	var originals map[string]bool
	for _, l := range libs {
		folder := filepath.Join(l.Path, Folder)
		entries, err := os.ReadDir(folder)
		if err != nil {
			continue
		}
		for _, e := range entries {
			abs := filepath.Join(folder, e.Name())
			if m := completeCopy.FindStringSubmatch(e.Name()); m != nil && path.Ext(e.Name()) != ".part" {
				if originals == nil {
					if originals, err = j.originals(ctx); err != nil {
						j.log.Warn("copies made for an import stay: whether their originals are there is not known", "library", l.Name, "err", err)
						return
					}
				}
				if !originals[m[1]] {
					if err := j.rescue(ctx, l, abs); err != nil {
						j.log.Error("a song is only left as a copy made for an import", "path", abs, "err", err)
					}
					continue
				}
			}
			if err := os.Remove(abs); err != nil {
				j.log.Warn("a copy made for an import is not cleared away", "path", abs, "err", err)
			}
		}
		_ = os.Remove(folder)
	}
}

// originals are all files of the import folder, by copyKey.
func (j *Job) originals(ctx context.Context) (map[string]bool, error) {
	if !j.holdsAnything() {
		return nil, errors.New("the import folder is empty or not there")
	}
	out := map[string]bool{}
	err := filepath.WalkDir(j.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		if d.Type().IsRegular() {
			fi, err := d.Info()
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(j.root, p)
			if err != nil {
				return err
			}
			out[copyKey(rel, fi.Size(), fi.ModTime().UnixNano())] = true
		}
		return nil
	})
	return out, err
}

// rescue puts a copy back into the import folder, to be taken in again.
func (j *Job) rescue(ctx context.Context, lib store.Library, abs string) error {
	fi, err := os.Lstat(abs)
	if err != nil {
		return err
	}
	name := stem(filepath.Base(abs))
	if read, err := scanner.ReadFile(lib.Path, path.Join(Folder, filepath.Base(abs))); err == nil && read.Track.Title != "" {
		name = strings.Trim(strings.ReplaceAll(read.Track.DisplayArtist+" - "+read.Track.Title, "/", "_"), " .-")
	}
	folder := filepath.Join(j.root, RescueFolder)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	to, err := fsmove.FreeName(filepath.Join(folder, name+filepath.Ext(abs)), nil)
	if err != nil {
		return err
	}
	// Named as arriving until it is whole.
	part := to + ".part"
	_ = os.Remove(part) // this one's, from a try before
	if err := copyChecked(ctx, &file{abs: abs, size: fi.Size(), mod: fi.ModTime()}, part); err != nil {
		_ = os.Remove(part) // or the folder would count as arriving
		return err
	}
	if err := fsmove.NoReplace(part, to); err != nil {
		_ = os.Remove(part)
		return err
	}
	if err := syncAbove(j.root, []string{to}); err != nil {
		return err
	}
	j.log.Warn("a song whose original is gone is back in the import folder", "path", to)
	return os.Remove(abs)
}

// replaceOld gives songs that came in for an old one its history and place,
// once a scan has read them.
func (j *Job) replaceOld(ctx context.Context) {
	open, err := j.store.ImportReplacements(ctx)
	if err != nil || len(open) == 0 || j.copies == nil {
		if err == nil {
			j.replacing(0)
		}
		j.setWaiting(false, false)
		return
	}
	moving, err := j.store.ImportFiles(ctx)
	if err != nil {
		return
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return
	}
	waiting, refused, changed := false, false, false
	waits := task.ForFolder // unless one waits for something else
	j.replacing(len(open))
	for _, r := range open {
		var lib store.Library
		for _, l := range libs {
			if l.ID == r.LibraryID {
				lib = l
			}
		}
		if !ondisk.Reachable(lib.Path) {
			continue
		}
		unsettled := false
		for _, f := range moving {
			unsettled = unsettled || (f.State == store.ImportPlacing && f.LibraryID == r.LibraryID)
		}
		if unsettled {
			continue
		}
		if _, err := os.Lstat(ondisk.Path(lib.Path, r.Path)); errors.Is(err, os.ErrNotExist) {
			j.forgetReplacement(ctx, r) // it was taken back
			j.oneLess(0)
			continue
		}
		song, err := j.store.ImportReplacementSong(ctx, r)
		if err != nil || song == "" {
			waiting = true
			if waits == task.ForFolder {
				waits = task.ForScan
			}
			continue
		}
		at, err := j.copies.Replace(ctx, song, r.OldSongID, j.replacingIdle)
		switch {
		case errors.Is(err, scanner.ErrBusy), errors.Is(err, duplicates.ErrRunning):
			waiting, refused, waits = true, true, task.ForFiles
			continue
		case err != nil:
			j.log.Warn("an old song stays beside the one that came in for it", "path", r.Path, "err", err)
			// With the old one gone there is nothing to replace.
			if ctx.Err() == nil && !errors.Is(err, duplicates.ErrGone) {
				j.staysBeside(err)
			}
		default:
			changed = true
			j.log.Info("an old song was replaced", "path", at)
			j.mu.Lock()
			for i := range j.taken {
				if j.taken[i].LibraryID == r.LibraryID && j.taken[i].Path == r.Path {
					j.taken[i].Path = at
				}
			}
			j.mu.Unlock()
		}
		j.forgetReplacement(ctx, r)
		j.oneLess(1)
	}
	j.replaced(waits)
	j.setWaiting(waiting, refused)
	if changed {
		j.written()
	}
}

// replacing notes how many old songs there are to replace.
func (j *Job) replacing(n int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.old.left == 0 && n > 0 {
		j.old = replacing{since: time.Now()}
	}
	j.old.left = n
}

// replacingIdle is whileIdle, with the list of tasks told when it lets in.
func (j *Job) replacingIdle(f func() error) error {
	at := func(files bool) {
		j.mu.Lock()
		defer j.mu.Unlock()
		if j.old.atFiles = files; files {
			j.old.waits = ""
		}
	}
	return j.whileIdle(func() error {
		at(true)
		defer at(false)
		if j.afterEntering != nil {
			j.afterEntering()
		}
		return f()
	})
}

func (j *Job) oneLess(done int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.old.left, j.old.done = j.old.left-1, j.old.done+done
}

func (j *Job) staysBeside(err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.old.failed, j.old.why = j.old.failed+1, ErrorKey(err)
}

// replaced is after a round: what those left wait for, and how it went once
// there is nothing more to come soon.
func (j *Job) replaced(waits string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.old.waits = waits
	if j.old.failed == 0 && j.old.left == 0 && j.old.done > 0 {
		j.ends.Add(task.Finished{Kind: task.Import, Phase: task.Replacing, Total: j.old.done, Unit: task.Songs}, j.old.since)
	}
	if j.old.failed == 0 || (j.old.left > 0 && waits != task.ForFolder) {
		return
	}
	f := task.Failure{Kind: task.Import, Phase: task.Replacing, Failed: j.old.failed, Total: j.old.done, Unit: task.Songs}
	if f.Failed == 1 {
		f.Error = j.old.why
	}
	j.failures.Add(f)
	j.old.failed = 0
}

func (j *Job) setWaiting(on, refused bool) {
	j.mu.Lock()
	j.waiting, j.refused = on, refused
	j.mu.Unlock()
}

func (j *Job) forgetReplacement(ctx context.Context, r store.ImportReplacement) {
	if err := j.store.ForgetImportReplacement(ctx, r); err != nil {
		j.log.Error("a song that replaced another stays written down", "path", r.Path, "err", err)
	}
}

// ErrDamaged: a file that does not play to its end replaces nothing.
var ErrDamaged = errors.New("the new file is damaged")

var _ Copies = (*duplicates.Job)(nil)
