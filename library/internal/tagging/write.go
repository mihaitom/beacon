package tagging

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

// manner is how a change is written: see Request.
type manner struct {
	hardlinks, later, partly bool
	// decided are the songs of Request.Decided.
	decided []string
}

// start plans under the guard, answers once the change is recorded, and
// goes on writing with the guard held.
func (j *Job) start(ctx, asked context.Context, guard Guard, c store.TagChange, confirm, together []string, how manner,
	plan func() ([]step, []picture, error)) (string, error) {
	return j.begin(ctx, asked, guard, c, func(c store.TagChange) (int, func(), error) {
		steps, images, err := plan()
		if err != nil {
			return 0, nil, err
		}
		total := len(images)
		for _, s := range steps {
			if !s.idle {
				total++
			}
		}
		if total == 0 {
			return 0, nil, allRefused(steps)
		}
		if err := j.regroupFirst(ctx, steps); err != nil {
			return 0, nil, err
		}
		warnings, err := j.warnings(ctx, steps, together)
		if err != nil {
			return 0, nil, err
		}
		if slices.ContainsFunc(warnings, func(w Warning) bool { return !slices.Contains(confirm, w.Kind) }) {
			return 0, nil, &ConfirmError{warnings}
		}
		return total, func() { j.write(ctx, c.ID, steps, images, how) }, nil
	})
}

// begin is start for any change: plan answers how many files it is about
// and what writes them.
// asked ends when nobody waits for the plan any more: nothing is begun then.
// ctx is what the change itself runs in.
func (j *Job) begin(ctx, asked context.Context, guard Guard, c store.TagChange,
	plan func(store.TagChange) (int, func(), error)) (string, error) {
	c.ID, c.CreatedAt = store.NewID(), time.Now().Unix()
	accepted := make(chan error, 1)
	go func() {
		started := false
		err := guard(func() error {
			total, write, err := plan(c)
			switch {
			case err != nil:
				return err
			case asked.Err() != nil:
				return asked.Err()
			case total == 0 && c.Kind == store.TagUndo:
				return ErrNothingLeft
			case total == 0:
				return ErrNothing
			}
			if err := j.store.BeginTagChange(ctx, c); err != nil {
				return err
			}
			j.setProgress(c.ID, &Progress{Total: total})
			defer j.setProgress(c.ID, nil)
			started = true
			accepted <- nil
			if c.Batch != "" { // the run tells of itself
				write()
				return nil
			}
			j.listed(c)
			write()
			j.unlisted(ctx, c, total)
			return nil
		})
		if !started {
			accepted <- err
		}
	}()
	if err := <-accepted; err != nil {
		return "", err
	}
	return c.ID, nil
}

// refusalOf is why the first song left out is, nil where none is.
func refusalOf(steps []step) error {
	for _, s := range steps {
		if s.refused != nil {
			return s.refused
		}
	}
	return nil
}

// RefusedError: every song of a change was left out (Request.Partly), each
// for a reason of its own, by its id. It reads as the first one's.
type RefusedError struct {
	Songs map[string]error
	first error
}

func (e *RefusedError) Error() string { return e.first.Error() }
func (e *RefusedError) Unwrap() error { return e.first }

func allRefused(steps []step) error {
	first := refusalOf(steps)
	if first == nil {
		return nil
	}
	e := &RefusedError{Songs: map[string]error{}, first: first}
	for _, s := range steps {
		if s.refused != nil {
			e.Songs[s.song.ID] = s.refused
		}
	}
	return e
}

// spareSpace is left free beyond the next copy: Beacon's own database may be
// on the same disk.
const spareSpace = 64 << 20

// hasRoom is asked before each copy rather than for all at once: where the
// file system copies by reference, they take next to nothing.
func (j *Job) hasRoom(abs string, size int64) error {
	if free, err := j.free(filepath.Dir(abs)); err == nil && free < uint64(max(size, 0))+spareSpace {
		return ondisk.ErrNoSpace
	}
	return nil
}

// write makes every copy before the first original is replaced, so a file
// that cannot take the change leaves all of them as they were, or itself
// alone (Request.Partly).
func (j *Job) write(ctx context.Context, id string, steps []step, images []picture, how manner) {
	total := len(images)
	for _, s := range steps {
		if !s.idle {
			total++
		}
	}
	end := func(state string, err error) { j.end(ctx, id, state, err) }

	// The images' after the songs'.
	prepared := make([]*tagedit.Prepared, len(steps)+len(images))
	defer func() {
		for _, p := range prepared {
			if p == nil {
				continue
			}
			if err := p.Discard(context.WithoutCancel(ctx)); err != nil {
				j.log.Warn("a copy was not cleared away", "err", err)
			}
		}
	}()
	// Before the copies below, which are in the journal too.
	unfinished, err := tagwrite.UnfinishedIn(ctx, j.store.Journal())
	if err != nil {
		end(store.TagFailed, err)
		return
	}
	files := make([]store.TagChangeFile, 0, len(steps)+len(images))
	done := 0
	for i := range steps {
		s := &steps[i]
		var p *tagedit.Prepared
		if !s.idle {
			err := unfinished.Check(s.abs)
			if err == nil {
				err = j.hasRoom(s.abs, s.expect.Size)
			}
			if err == nil {
				p, err = tagedit.Prepare(ctx, j.store.Journal(), s.abs, s.expect, s.edit, tagedit.Options{Hardlinks: how.hardlinks})
			}
			if err != nil {
				if !how.partly || !ofOneFile(ctx, s.song, err) {
					end(store.TagFailed, &FileError{s.song.Path, err})
					return
				}
				p = nil
				s.refuse(err)
				total--
			}
		}
		file := store.TagChangeFile{SongID: s.song.ID, LibraryID: s.song.LibraryID, Path: s.song.Path,
			Title: s.song.Title, Skipped: s.skipped, Before: map[string][]string{}, After: map[string][]string{}}
		if p != nil {
			prepared[i] = p
			file.Before, file.After = p.Before, p.After
			if p.CoverChanged {
				var err error
				file.Cover, file.CoverAfter = true, idOf(s.edit.Cover.Data)
				if file.CoverBefore, err = j.covers.keep(p.CoverBefore); err != nil {
					end(store.TagFailed, err)
					return
				}
				for _, m := range append(p.CoverMore, s.edit.Cover.More...) {
					kept := store.CoverPicture{Type: m.Type, Description: m.Description}
					if kept.ID, err = j.covers.keep(m.Data); err != nil {
						end(store.TagFailed, err)
						return
					}
					file.CoverMore = append(file.CoverMore, kept)
				}
			}
			// The copies are most of the work, the swaps the rest.
			done++
			j.setProgress(id, &Progress{Done: done * 9 / 10, Total: total})
		}
		files = append(files, file)
	}
	kept := images[:0]
	for _, img := range images {
		if !besideRefused(img, steps) {
			kept = append(kept, img)
		}
	}
	total -= len(images) - len(kept)
	images = kept
	for i, img := range images {
		err := unfinished.Check(img.abs)
		if err == nil {
			err = j.hasRoom(img.abs, int64(len(img.cover.Data)))
		}
		var p *tagedit.Prepared
		if err == nil {
			p, err = tagedit.PrepareImage(ctx, j.store.Journal(), img.abs, img.expect, img.cover, tagedit.Options{Hardlinks: how.hardlinks})
		}
		if err != nil {
			end(store.TagFailed, &FileError{img.path, err})
			return
		}
		prepared[len(steps)+i] = p
		file := store.TagChangeFile{LibraryID: img.library.ID, Path: img.path, Title: path.Base(img.path),
			Before: map[string][]string{}, After: map[string][]string{}, Cover: true, CoverAfter: idOf(img.cover.Data)}
		if file.CoverBefore, err = j.covers.keep(p.CoverBefore); err != nil {
			end(store.TagFailed, err)
			return
		}
		files = append(files, file)
	}
	if err := j.store.PlanTagChange(ctx, id, files); err != nil {
		end(store.TagFailed, err)
		return
	}

	written, failure := j.commit(ctx, id, steps, prepared, images, how)
	if failure == nil {
		failure = refusalOf(steps)
	}
	switch {
	case errors.Is(failure, errUnrecorded):
		// The files know better than the history, now or at the next start.
		j.log.Error("a written file is not in the history", "change", id, "err", failure)
		if err := j.settle(context.WithoutCancel(ctx), id); err != nil {
			j.log.Error("a tag change not settled", "change", id, "err", err)
		}
	case failure == nil:
		j.log.Info("tags written", "change", id, "files", written)
		end(store.TagDone, nil)
	case written > 0:
		end(store.TagPartial, failure)
	default:
		end(store.TagFailed, failure)
	}
}

// besideRefused: a song the image is about is left out, so the image stays
// that song's too.
func besideRefused(img picture, steps []step) bool {
	dir := path.Dir(img.path)
	return slices.ContainsFunc(steps, func(s step) bool {
		return s.refused != nil && s.song.LibraryID == img.library.ID && (dir == "." || strings.HasPrefix(s.song.Path, dir+"/"))
	})
}

// end records how a change ended, err being what stopped it.
func (j *Job) end(ctx context.Context, id, state string, err error) {
	key, detail := "", ""
	if err != nil {
		key, detail = errorKey(err), Detail(err)
		j.log.Warn("files not written as asked", "change", id, "state", state, "err", err)
	}
	j.mu.Lock()
	if l := j.writing[id]; l != nil {
		l.state, l.key = state, key
	}
	j.mu.Unlock()
	// Also when the service stops: the change would otherwise wait for
	// the next start to be settled.
	if err := j.store.EndTagChange(context.WithoutCancel(ctx), id, state, key, detail); err != nil {
		j.log.Error("the end of a change not recorded", "change", id, "err", err)
	}
}

// errUnrecorded: a file was written, but not marked so in the history.
var errUnrecorded = errors.New("not recorded")

// commit swaps the copies in, then reads the files into the library.
func (j *Job) commit(ctx context.Context, id string, steps []step, prepared []*tagedit.Prepared, images []picture, how manner) (int, error) {
	written := 0
	var failure error
	touched := map[int64]map[string]bool{}
	var again []store.TagSong
	touch := func(library int64, p string) {
		if touched[library] == nil {
			touched[library] = map[string]bool{}
		}
		touched[library][path.Dir(p)] = true
	}
	for i, s := range steps {
		if s.idle || failure != nil {
			continue
		}
		if _, err := prepared[i].Commit(ctx); err != nil {
			if how.partly && ofOneFile(ctx, s.song, err) {
				steps[i].refuse(err)
				if err := j.store.TagFileSkipped(context.WithoutCancel(ctx), id, i, steps[i].skipped...); err != nil {
					j.log.Warn("why a file was left out is not recorded", "change", id, "err", err)
				}
				continue
			}
			failure = &FileError{s.song.Path, err}
			break
		}
		written++
		again = append(again, s.song)
		touch(s.song.LibraryID, s.song.Path)
		if err := j.store.TagFileWritten(context.WithoutCancel(ctx), id, i); err != nil {
			failure = fmt.Errorf("%w: %w", errUnrecorded, err)
		}
	}
	// Last, as an image without its songs' covers would be half a change.
	for i, img := range images {
		if failure != nil {
			break
		}
		if besideRefused(img, steps) {
			continue
		}
		if _, err := prepared[len(steps)+i].Commit(ctx); err != nil {
			failure = &FileError{img.path, err}
			break
		}
		written++
		touch(img.library.ID, img.path)
		if err := j.store.TagFileWritten(context.WithoutCancel(ctx), id, len(steps)+i); err != nil {
			failure = fmt.Errorf("%w: %w", errUnrecorded, err)
		}
	}
	if err := j.readIn(ctx, again, touched, how.later); err != nil {
		if failure == nil {
			// Written as asked; the next scan reads what is missing here.
			j.log.Warn("changed files not read into the library yet", "err", err)
		}
	} else if len(how.decided) > 0 {
		// Of one cut off, only what is written.
		j.decided(ctx, slices.DeleteFunc(slices.Clone(how.decided), func(id string) bool {
			at := slices.IndexFunc(steps, func(s step) bool { return s.song.ID == id })
			return at >= 0 && !slices.ContainsFunc(again, func(s store.TagSong) bool { return s.ID == id })
		}))
	}
	return written, failure
}
