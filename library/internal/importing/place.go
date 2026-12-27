package importing

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// place gives every file its name, each written down before, then removes
// the originals. If one finds no place all go back.
func (j *Job) place(ctx context.Context, lib store.Library, items []*item) (err error) {
	// From here on it is done or undone as a whole.
	whole := context.WithoutCancel(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	_ = syncFolder(filepath.Join(lib.Path, Folder)) // the copies' own names
	var done []*item
	defer func() {
		if err != nil {
			j.takeBack(whole, lib, done)
		}
	}()
	var rows []string
	for _, it := range items {
		if it.same || it.twin != nil {
			continue
		}
		if it.with != nil {
			it.target = stem(below(lib.Path, it.with.dst)) + it.after
		}
		if err := j.placeOne(whole, lib, it); err != nil {
			if it.from != nil {
				err = &tagging.FileError{Path: it.from.shown, Err: err}
			}
			return err
		}
		done = append(done, it)
		if it.from != nil {
			rows = append(rows, it.from.rel)
		}
	}
	if err := j.store.SetImportState(whole, store.ImportPlaced, rows...); err != nil {
		return err
	}
	var settled []store.ImportFile
	for _, it := range items {
		if it.twin != nil {
			it.dst = it.twin.dst
		}
		if it.from != nil {
			settled = append(settled, rowOf(lib, it, store.ImportPlaced))
		}
	}
	j.finish(whole, lib, settled)
	return nil
}

func rowOf(lib store.Library, it *item, state string) store.ImportFile {
	to, _ := filepath.Rel(lib.Path, it.dst)
	return store.ImportFile{Path: it.from.rel, Size: it.from.size, MtimeNS: it.from.mod.UnixNano(), LibraryID: lib.ID,
		State: state, ToPath: to, ToSize: it.size, ToSHA256: it.sum}
}

// placeTries: another file may take the name that was free, or be there in
// another case on a share that knows no difference.
const placeTries = 20

func (j *Job) placeOne(ctx context.Context, lib store.Library, it *item) error {
	taken := map[string]bool{}
	for try := 1; ; try++ {
		dst, err := fsmove.FreeName(ondisk.Path(lib.Path, it.target), taken)
		if err != nil {
			return err
		}
		it.dst = dst
		if it.from != nil {
			if err := j.store.SaveImportFile(ctx, rowOf(lib, it, store.ImportPlacing)); err != nil {
				return err
			}
		}
		replacing := store.ImportReplacement{LibraryID: lib.ID, Path: below(lib.Path, dst)}
		if it.old != nil {
			replacing.OldSongID = it.old.ID
			if err := j.store.SaveImportReplacement(ctx, replacing); err != nil {
				return err
			}
		}
		err = fsmove.Place(it.tmp, dst)
		if err == nil {
			return nil
		}
		if it.old != nil {
			j.forgetReplacement(ctx, replacing)
		}
		if !errors.Is(err, os.ErrExist) || try == placeTries {
			if it.from != nil {
				err = errors.Join(err, j.store.ForgetImportFiles(ctx, it.from.rel))
			}
			return err
		}
		taken[dst] = true
	}
}

// takeBack moves files put in place back beside the music, to be cleared
// away there. One that does not go stays written down for later.
func (j *Job) takeBack(ctx context.Context, lib store.Library, items []*item) {
	for _, it := range items {
		if it.old != nil {
			j.forgetReplacement(ctx, store.ImportReplacement{LibraryID: lib.ID, Path: below(lib.Path, it.dst)})
		}
		if err := fsmove.Rename(it.dst, it.tmp); err != nil {
			j.log.Error("a file of an album not taken in stays in the library for now", "path", below(lib.Path, it.dst), "err", err)
			continue
		}
		tagging.RemoveEmpty(lib.Path, path.Dir(below(lib.Path, it.dst)))
		if it.from == nil {
			continue
		}
		if err := j.store.ForgetImportFiles(ctx, it.from.rel); err != nil {
			j.log.Error("a file of an album not taken in stays written down", "path", it.from.shown, "err", err)
		}
	}
}

// finish removes the originals whose copies are in place, once the disk has
// those for good. Where it does not say so, the originals stay.
func (j *Job) finish(ctx context.Context, lib store.Library, files []store.ImportFile) {
	var at []string
	for _, f := range files {
		at = append(at, filepath.Join(lib.Path, f.ToPath))
	}
	if err := syncAbove(lib.Path, at); err != nil {
		j.log.Error("originals stay: the disk does not confirm their copies", "library", lib.Name, "err", err)
		for _, f := range files {
			j.keep(ctx, f)
		}
		return
	}
	for _, f := range files {
		j.finishOne(ctx, lib, f)
	}
}

// keep has an original that stays not offered again.
func (j *Job) keep(ctx context.Context, f store.ImportFile) {
	f.State = store.ImportKept
	if err := j.store.SaveImportFile(ctx, f); err != nil {
		j.log.Error("an original that stays is not remembered", "path", f.Path, "err", err)
	}
}

// finishOne removes one, or keeps it in mind where it has to stay.
func (j *Job) finishOne(ctx context.Context, lib store.Library, f store.ImportFile) {
	from, to := filepath.Join(j.root, f.Path), filepath.Join(lib.Path, f.ToPath)
	there, err := os.Lstat(to)
	if err != nil || there.Size() != f.ToSize {
		// Never without its copy.
		j.log.Error("an original stays: its copy is not where it was put", "path", f.Path, "to", f.ToPath, "err", err)
		j.forget(ctx, f.Path)
		return
	}
	now, err := os.Lstat(from)
	switch {
	case errors.Is(err, os.ErrNotExist):
		j.forget(ctx, f.Path)
		return
	case err == nil && (now.Size() != f.Size || now.ModTime().UnixNano() != f.MtimeNS):
		j.forget(ctx, f.Path) // written since: another file
		return
	case err == nil && tagwrite.Links(now) == 1:
		if err = os.Remove(from); err == nil {
			j.forget(ctx, f.Path)
			j.removeEmpty(path.Dir(f.Path))
			return
		}
	}
	if err != nil {
		j.log.Info("an original cannot be removed and stays", "path", f.Path, "err", err)
	}
	j.keep(ctx, f)
}

func (j *Job) forget(ctx context.Context, rel string) {
	if err := j.store.ForgetImportFiles(ctx, rel); err != nil {
		j.log.Error("a file taken in stays written down", "path", rel, "err", err)
	}
}

// removeEmpty removes folders of the import folder nothing is left in but
// what a system put there by itself.
func (j *Job) removeEmpty(dir string) {
	for ; dir != "."; dir = path.Dir(dir) {
		abs := filepath.Join(j.root, dir)
		entries, err := os.ReadDir(abs)
		if err != nil || slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.IsDir() || !junk[strings.ToLower(e.Name())] }) {
			return
		}
		for _, e := range entries {
			_ = os.Remove(filepath.Join(abs, e.Name()))
		}
		if os.Remove(abs) != nil {
			return
		}
	}
}

// recover makes up for a stop: an album all in place loses its originals,
// one in place only in part leaves the library again. With j.working held.
func (j *Job) recover(ctx context.Context) {
	known, err := j.store.ImportFiles(ctx)
	if err != nil {
		return
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return
	}
	for _, f := range known {
		i := slices.IndexFunc(libs, func(l store.Library) bool { return l.ID == f.LibraryID })
		if f.State == store.ImportKept || i < 0 {
			continue
		}
		// Neither says anything while its share is away.
		if !ondisk.Reachable(libs[i].Path) || !j.holdsAnything() {
			continue
		}
		to := filepath.Join(libs[i].Path, f.ToPath)
		sum, _, err := sumOf(to)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			continue // later
		}
		isCopy := err == nil && sum == f.ToSHA256
		if f.State == store.ImportPlaced && isCopy {
			j.finish(ctx, libs[i], []store.ImportFile{f})
			continue
		}
		fi, err := os.Lstat(filepath.Join(j.root, f.Path))
		original := err == nil && fi.Size() == f.Size && fi.ModTime().UnixNano() == f.MtimeNS
		if f.State == store.ImportPlacing && isCopy && original {
			if err := os.Remove(to); err != nil {
				continue // later
			}
			tagging.RemoveEmpty(libs[i].Path, path.Dir(below(libs[i].Path, to)))
			j.log.Warn("an album was not taken in before the stop: its file left the library again", "path", f.ToPath)
		}
		j.forget(ctx, f.Path)
	}
}
