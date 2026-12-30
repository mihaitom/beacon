package tagging

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/fsmove"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// Undo starts putting back what a change replaced, wherever the files
// still hold what it wrote. It is a change of its own, so it can be taken
// back too. A hardlinked file was allowed to be written once already. One that
// left values alone, as they were changed since, can be made again for them,
// and only for them: the others may have been set anew on purpose.
//
// Planning ends with asked, the undo itself with ctx. batch and
// later are as in Request.
func (j *Job) Undo(ctx, asked context.Context, guard Guard, id string, confirm []string, batch string, later bool) (string, error) {
	target, err := j.store.TagChangeByID(ctx, id)
	if err != nil {
		return "", err
	}
	switch {
	case target.State == store.TagRunning:
		return "", ErrRunning
	case target.Undone && !target.Rest:
		return "", ErrUndone
	case target.Written == 0:
		return "", ErrNothingLeft
	}
	if target.What == store.ChangePaths {
		return j.begin(ctx, asked, guard, store.TagChange{Kind: store.TagUndo, What: store.ChangePaths, TargetID: id, Name: target.Name},
			func(c store.TagChange) (int, func(), error) {
				moves, err := j.planUndoPaths(asked, id)
				return j.moving(ctx, c, moves, err)
			})
	}
	undo, err := j.start(ctx, asked, guard, store.TagChange{Kind: store.TagUndo, TargetID: id, Name: target.Name, Batch: batch}, confirm, nil, manner{hardlinks: true, later: later},
		func() ([]step, []picture, error) { return j.planUndo(asked, target) })
	if target.Undone && batch != "" && errors.Is(err, ErrNothingLeft) {
		return "", ErrUndone // for a run it is as good as undone
	}
	return undo, err
}

// SkippedSong stands for a whole file that is gone.
const SkippedSong = "song"

func (j *Job) planUndo(ctx context.Context, target store.TagChange) ([]step, []picture, error) {
	files, err := j.store.TagChangeFiles(ctx, target.ID)
	if err != nil {
		return nil, nil, err
	}
	var before store.PutBack
	if target.Undone {
		if before, err = j.store.PutBackOf(ctx, target.ID); err != nil {
			return nil, nil, err
		}
	}
	// open: what the last undo left alone of a file, all of it without one.
	open := func(f store.TagChangeFile, key string) bool {
		return !target.Undone || leftAlone(before.Last, f, key)
	}
	var ids []string
	for _, f := range files {
		if f.Written && f.SongID != "" {
			ids = append(ids, f.SongID)
		}
	}
	songs, err := j.store.TagSongs(ctx, ids, nil)
	if err != nil {
		return nil, nil, err
	}
	byID := map[string]store.TagSong{}
	for _, s := range songs {
		byID[s.ID] = s
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return nil, nil, err
	}

	var steps []step
	var images []picture
	releaseChanged := false
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if !f.Written {
			continue
		}
		if f.SongID == "" && f.Cover && len(f.Before) == 0 {
			i := slices.IndexFunc(libs, func(l store.Library) bool { return l.ID == f.LibraryID })
			if i < 0 || f.CoverBefore == "" || before.Images[f.LibraryID][f.Path] {
				continue
			}
			img, same, err := imageAt(libs[i], f.Path, f.CoverAfter)
			if err != nil || !same {
				continue // gone or replaced since: theirs now
			}
			old, err := j.covers.load(f.CoverBefore)
			if err != nil {
				return nil, nil, err
			}
			img.cover = tagedit.Cover{Data: old, Undo: true}
			images = append(images, img)
			continue
		}
		if !open(f, "") {
			continue
		}
		song, there := byID[f.SongID]
		if !there {
			steps = append(steps, step{song: store.TagSong{LibraryID: f.LibraryID, Path: f.Path, Title: f.Title},
				skipped: []string{SkippedSong}, idle: true, gone: true})
			continue
		}
		s := step{song: song, abs: ondisk.Path(song.LibraryPath, song.Path)}
		fi, err := os.Lstat(s.abs)
		if errors.Is(err, os.ErrNotExist) && ondisk.Reachable(song.LibraryPath) {
			// Deleted by hand, and no scan since.
			steps = append(steps, step{song: song, skipped: []string{SkippedSong}, idle: true, gone: true})
			continue
		}
		if err != nil {
			return nil, nil, &FileError{song.Path, err}
		}
		s.expect = tagwrite.Expect{ModTime: fi.ModTime(), Size: fi.Size()}
		read, err := tagedit.Read(s.abs)
		if err != nil {
			return nil, nil, &FileError{song.Path, err}
		}
		s.after = read.Tags
		s.edit.Raw = map[string][]string{}
		for key := range union(f.Before, f.After) {
			if !open(f, key) {
				continue
			}
			now := read.Tags[key]
			switch {
			case same(now, f.Before[key]):
			case same(now, f.After[key]):
				s.edit.Raw[key] = f.Before[key]
			default:
				s.skipped = append(s.skipped, key)
				releaseChanged = releaseChanged || isRelease(key)
			}
		}
		if f.Cover && open(f, "cover") {
			now, err := tagedit.FrontCover(s.abs)
			if err != nil {
				return nil, nil, &FileError{song.Path, err}
			}
			switch idOf(now) {
			case f.CoverBefore:
			case f.CoverAfter:
				old, err := j.covers.load(f.CoverBefore)
				if err != nil {
					return nil, nil, err
				}
				s.edit.Cover = &tagedit.Cover{Data: old, Undo: true}
				if old == nil {
					s.edit.Cover.All = len(f.CoverMore) > 0 // an undo had put them back
					break
				}
				for _, m := range f.CoverMore {
					data, err := j.covers.load(m.ID)
					if err != nil {
						return nil, nil, err
					}
					s.edit.Cover.More = append(s.edit.Cover.More, tagedit.Picture{Data: data, Type: m.Type, Description: m.Description})
				}
			default:
				s.skipped = append(s.skipped, "cover")
			}
		}
		steps = append(steps, s)
	}
	for i := range steps {
		s := &steps[i]
		if s.idle {
			continue
		}
		if releaseChanged {
			for key := range s.edit.Raw {
				if isRelease(key) {
					delete(s.edit.Raw, key)
					s.skipped = append(s.skipped, key)
				}
			}
		}
		sort.Strings(s.skipped)
		s.idle = len(s.edit.Raw) == 0 && s.edit.Cover == nil
		if !s.idle {
			if s.after, err = tagedit.Result(s.abs, s.after, s.edit); err != nil {
				return nil, nil, &FileError{s.song.Path, err}
			}
		}
	}
	return steps, images, nil
}

// leftAlone: an undo with these files left a key of f as it was, or with "" for
// one, any. A song that was gone altogether is there without its id.
func leftAlone(undo []store.TagChangeFile, f store.TagChangeFile, key string) bool {
	return slices.ContainsFunc(undo, func(u store.TagChangeFile) bool {
		if u.SongID != "" && u.SongID != f.SongID || u.SongID == "" && (u.LibraryID != f.LibraryID || u.Path != f.Path) {
			return false
		}
		return len(u.Skipped) > 0 && (key == "" || slices.Contains(u.Skipped, key) || slices.Contains(u.Skipped, SkippedSong))
	})
}

func same(a, b []string) bool { return len(a)+len(b) == 0 || slices.Equal(a, b) }

func union(a, b map[string][]string) map[string]bool {
	out := map[string]bool{}
	for _, m := range []map[string][]string{a, b} {
		for k := range m {
			out[k] = true
		}
	}
	return out
}

// Recover settles the changes a stop cut off, after tagwrite.Recover has
// left every file whole: what a file holds says whether it was written. It
// also finishes what a renaming that is over left halfway.
func (j *Job) Recover(ctx context.Context) error {
	ids, err := j.store.UnfinishedTagChanges(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if err := j.settle(ctx, id); err != nil {
			errs = append(errs, err)
		}
	}
	halfway, err := j.halfway(ctx)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, f := range halfway {
		if err := j.finishRecase(ctx, f); err != nil {
			errs = append(errs, &FileError{f.Path, err})
		}
	}
	return errors.Join(errs...)
}

// Unsettled: there is something for Recover, or a change is being written.
func (j *Job) Unsettled(ctx context.Context) (bool, error) {
	running, err := j.store.UnfinishedTagChanges(ctx)
	if err != nil || len(running) > 0 {
		return true, err
	}
	halfway, err := j.halfway(ctx)
	return len(halfway) > 0, err
}

// recased is a file between two names that differ in case only.
type recased struct {
	store.NotMoved
	root, from, to string // the last two on disk in full
}

// halfway are the files a renaming left there as the share went away: hidden,
// so the next scan would take their songs for gone.
func (j *Job) halfway(ctx context.Context) ([]recased, error) {
	files, err := j.store.NotMoved(ctx)
	if err != nil {
		return nil, err
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	var out []recased
	// One name may be that of several renamings: the last one left the file.
	seen := map[string]bool{}
	for _, f := range files {
		i := slices.IndexFunc(libs, func(l store.Library) bool { return l.ID == f.LibraryID })
		if i < 0 || !fsmove.CaseOnly(f.Path, f.ToPath) {
			continue
		}
		dir := ondisk.Path(libs[i].Path, path.Dir(f.ToPath))
		r := recased{f, libs[i].Path, filepath.Join(dir, path.Base(f.Path)), filepath.Join(dir, path.Base(f.ToPath))}
		if name := strings.ToLower(r.to); !seen[name] && fsmove.IsHalfway(r.to) {
			seen[name] = true
			out = append(out, r)
		}
	}
	return out, nil
}

// finishRecase has the change count the file, if it got its new name. With its
// old one back, all is as the change says already.
func (j *Job) finishRecase(ctx context.Context, f recased) error {
	if err := fsmove.FinishRecase(f.from, f.to); err != nil {
		return err
	}
	if !f.There || !hasMoved(f.root, f.TagChangeFile) {
		return nil
	}
	if err := errors.Join(j.store.FileMoved(ctx, f.Change, f.TagChangeFile), j.store.TagFileSkipped(ctx, f.Change, f.Position)); err != nil {
		return err
	}
	files, err := j.store.TagChangeFiles(ctx, f.Change)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(files, func(f store.TagChangeFile) bool { return f.ToPath != "" && !f.Written }) {
		return j.store.EndTagChange(ctx, f.Change, store.TagDone, "", "")
	}
	c, err := j.store.TagChangeByID(ctx, f.Change)
	if err != nil {
		return err
	}
	return j.store.EndTagChange(ctx, f.Change, store.TagPartial, c.Error, c.Detail)
}

func (j *Job) settle(ctx context.Context, id string) error {
	files, err := j.store.TagChangeFiles(ctx, id)
	if err != nil {
		return err
	}
	change, err := j.store.TagChangeByID(ctx, id)
	if err != nil {
		return err
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return err
	}
	written, planned := 0, 0
	for _, f := range files {
		if len(union(f.Before, f.After)) == 0 && !f.Cover && f.ToPath == "" {
			if change.Kind == store.TagSave && len(f.Skipped) > 0 {
				planned++ // left out as its file refused
			}
			continue // or an undo's file with nothing to put back
		}
		planned++
		i := slices.IndexFunc(libs, func(l store.Library) bool { return l.ID == f.LibraryID })
		if i < 0 {
			continue
		}
		if !ondisk.Reachable(libs[i].Path) {
			return nil // not mounted yet: settled at a later try
		}
		if !f.Written && f.ToPath != "" {
			if fsmove.CaseOnly(f.Path, f.ToPath) {
				dir := ondisk.Path(libs[i].Path, path.Dir(f.ToPath))
				if err := fsmove.FinishRecase(filepath.Join(dir, path.Base(f.Path)), filepath.Join(dir, path.Base(f.ToPath))); errors.Is(err, fsmove.ErrBeside) {
					j.log.Warn("a file cut off while it was renamed is beside another one now", "change", id, "file", f.Path, "err", err)
					continue // whoever has the new name is not it
				} else if err != nil {
					return err
				}
			}
			if !hasMoved(libs[i].Path, f) {
				continue
			}
			if err := j.store.FileMoved(ctx, id, f); err != nil {
				return err
			}
			f.Written = true
		}
		if !f.Written && holds(ondisk.Path(libs[i].Path, f.Path), f) {
			if err := j.store.TagFileWritten(ctx, id, f.Position); err != nil {
				return err
			}
			f.Written = true
		}
		if f.Written {
			written++
		}
	}
	state := store.TagPartial
	switch {
	case written == 0:
		state = store.TagFailed
	case written == planned:
		return j.store.EndTagChange(ctx, id, store.TagDone, "", "")
	}
	return j.store.EndTagChange(ctx, id, state, KeyInterrupted, "")
}

// KeyInterrupted: the service stopped halfway through a change.
const KeyInterrupted = "interrupted"

func holds(abs string, f store.TagChangeFile) bool {
	if f.SongID == "" && f.Cover {
		now, err := os.ReadFile(abs)
		return err == nil && idOf(now) == f.CoverAfter
	}
	read, err := tagedit.Read(abs)
	if err != nil {
		return false
	}
	for key := range union(f.Before, f.After) {
		if !same(read.Tags[key], f.After[key]) {
			return false
		}
	}
	if f.Cover {
		now, err := tagedit.FrontCover(abs)
		return err == nil && idOf(now) == f.CoverAfter
	}
	return true
}

// ForgetDaily drops changes and pictures past their time, now and once a
// day.
func (j *Job) ForgetDaily(ctx context.Context) {
	for {
		if err := j.forget(ctx, time.Now()); err != nil && ctx.Err() == nil {
			j.log.Warn("old tag changes not cleared", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}

func (j *Job) forget(ctx context.Context, now time.Time) error {
	needed, err := j.store.ForgetTagChanges(ctx, now.Add(-Kept))
	if err != nil {
		return err
	}
	return j.covers.clear(needed, now)
}
