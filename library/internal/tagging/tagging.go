// Package tagging edits the tags of songs for an administrator: reading
// them for the editor, saving a set of songs as one change, and taking a
// change back for 30 days (docs/plans/tagging.md). How a file is written is
// tagedit's.
package tagging

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/task"
)

// Kept is how long a change can be taken back, as long as a deleted song
// is kept.
const Kept = 30 * 24 * time.Hour

var (
	ErrNothing     = errors.New("nothing to change")
	ErrUndone      = errors.New("already taken back")
	ErrNothingLeft = errors.New("every value has changed since")
	ErrRunning     = errors.New("the change is still being written")
)

// Why a file cannot be written, for the editor.
const (
	LockedReadOnly    = "read_only"
	LockedHardlinked  = "hardlinked"
	LockedUnsupported = "unsupported"
	LockedUnreadable  = "unreadable"
	LockedBroken      = "broken" // tagwrite.ErrBroken
)

// What saving would do to the albums, asked about first.
const (
	WarnSplit = "split"
	WarnMerge = "merge"
)

// Warning is one album a change would tear apart or join with another.
type Warning struct{ Kind, Album string }

// ConfirmError: a change the administrator has to agree to first.
type ConfirmError struct{ Warnings []Warning }

func (e *ConfirmError) Error() string { return "the change regroups albums" }

// FileError names the file a change stopped at.
type FileError struct {
	Path string
	Err  error
}

func (e *FileError) Error() string { return e.Path + ": " + e.Err.Error() }
func (e *FileError) Unwrap() error { return e.Err }

// Detail is what the app tells beside an error's key: where one has words
// of its own there, the file, the field and the reason on a line each,
// either of the last two possibly empty. Else the error as it is.
func Detail(err error) string {
	var file *FileError
	if !errors.As(err, &file) || ErrorKey(err) == KeyFailed {
		return err.Error()
	}
	var field *tagedit.FieldError
	name, reason := "", ""
	switch ErrorKey(err) {
	case KeyBroken, KeyTaken, KeyDenied, KeyUnreachable, KeyInterrupted, KeyNoSpace:
		return strings.ReplaceAll(file.Path, "\n", " ") + "\n\n" // the key says it all
	}
	if errors.As(err, &field) {
		name, reason = field.Field, field.Reason
	} else {
		reason = file.Err.Error()
		for _, known := range []error{tagwrite.ErrUnsupported, tagedit.ErrCheck, tagwrite.ErrChanged, tagwrite.ErrHardlinked, tagwrite.ErrReadOnly} {
			reason = strings.TrimPrefix(strings.TrimPrefix(reason, known.Error()), ": ")
		}
	}
	lines := []string{file.Path, name, reason}
	for i := range lines {
		lines[i] = strings.ReplaceAll(lines[i], "\n", " ")
	}
	return strings.Join(lines, "\n")
}

// Job saves and takes back changes, one at a time.
type Job struct {
	store   *store.Store
	scanner *scanner.Scanner
	covers  covers
	log     *slog.Logger

	mu       sync.Mutex
	progress map[string]Progress // of the changes being written
	// writing are those of them that are no part of a run, for the list of
	// tasks.
	writing map[string]*listing
	failed  task.Failures
	free    func(root string) (uint64, error)
	// afterProgress is for tests only.
	afterProgress func()
	// ungrouped is what was written since its library was regrouped
	// (Request.Later). Lost with a stop, so a library not in regrouped,
	// those regrouped since the start, may have some nobody knows of: the
	// scan at the start fails if its folder is not there yet.
	ungrouped map[int64]*ungrouped
	regrouped map[int64]bool
}

// ungrouped are the songs written, and the folders they lie in.
type ungrouped struct {
	songs []string
	dirs  map[string]bool
}

// Progress is how far a running change is.
type Progress struct{ Done, Total int }

// New is a job keeping replaced pictures in coverDir.
func New(s *store.Store, sc *scanner.Scanner, coverDir string, log *slog.Logger) *Job {
	return &Job{store: s, scanner: sc, covers: covers{coverDir}, log: log, free: ondisk.Free, progress: map[string]Progress{},
		ungrouped: map[int64]*ungrouped{}, regrouped: map[int64]bool{}}
}

// File is a song's file as the editor gets it.
type File struct {
	store.TagSong
	Revision string
	Fields   map[string][]string
	HasCover bool
	Locked   string
	// Links is how many names the file has.
	Links uint64
	// Sound is what was heard in it before, if anything.
	Sound store.Sound
}

// revision is a file's state: another one means somebody else wrote it.
func revision(fi os.FileInfo) string { return fmt.Sprintf("%d-%d", fi.ModTime().UnixNano(), fi.Size()) }

// Read reads the files of songs, and of albums, as they are on disk.
func (j *Job) Read(ctx context.Context, songs, albums []string) ([]File, error) {
	rows, err := j.store.TagSongs(ctx, songs, albums)
	if err != nil {
		return nil, err
	}
	sounds, err := j.store.Sounds(ctx, idsOf(rows))
	if err != nil {
		return nil, err
	}
	out := make([]File, len(rows))
	readOnly := map[string]bool{}
	for _, r := range rows {
		if _, known := readOnly[r.LibraryPath]; !known {
			ro, err := tagwrite.ReadOnly(r.LibraryPath)
			readOnly[r.LibraryPath] = err != nil || ro
		}
	}
	var wg sync.WaitGroup
	limit := make(chan struct{}, 4)
	for i, r := range rows {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			if ctx.Err() != nil {
				return
			}
			out[i] = j.readOne(r, readOnly[r.LibraryPath])
			out[i].Sound = sounds[r.ID]
		})
	}
	wg.Wait()
	return out, ctx.Err()
}

func idsOf(songs []store.TagSong) []string {
	out := make([]string, len(songs))
	for i, s := range songs {
		out[i] = s.ID
	}
	return out
}

func (j *Job) readOne(r store.TagSong, readOnly bool) File {
	f := File{TagSong: r, Fields: map[string][]string{}}
	abs := ondisk.Path(r.LibraryPath, r.Path)
	fi, err := os.Lstat(abs)
	if err == nil {
		f.Revision, f.Links = revision(fi), tagwrite.Links(fi)
		var read tagedit.File
		if read, err = tagedit.Read(abs); err == nil {
			f.Fields, f.HasCover = read.Fields, read.HasFront()
		}
	}
	switch {
	case err != nil:
		j.log.Warn("file not readable for the tag editor", "path", r.Path, "err", err)
		f.Locked = LockedUnreadable
	case readOnly:
		f.Locked = LockedReadOnly
	case !tagedit.Supported(r.Path):
		f.Locked = LockedUnsupported
	case tagwrite.Broken(abs):
		f.Locked = LockedBroken
	case tagwrite.Links(fi) > 1:
		f.Locked = LockedHardlinked
	}
	return f
}

// Change is what to do to one song's file.
type Change struct {
	ID       string
	Revision string
	Fields   map[string][]string
	// Loose are the fields nobody typed, from MusicBrainz or following from
	// a typed one: written as far as the file's format holds them, where a
	// typed one it cannot hold is refused.
	Loose []string
	// Whole: it is another song than its tags say, so what no field is
	// about goes as well (tagedit.OfTheSong).
	Whole bool
}

// Request is one saving.
type Request struct {
	Name    string
	Changes []Change
	// Cover is the id KeepCover gave, "" for leaving pictures alone. With
	// CoverMissing only files without one get it, and no folder's image
	// is touched.
	Cover        string
	CoverMissing bool
	// CoverRemove takes the pictures out instead: those of another album, in
	// songs whose own is not known. A folder's image stays, as it may be
	// the album's of the songs beside them.
	CoverRemove bool
	Hardlinks   bool
	// Partly leaves out songs whose file refuses, and writes the others: for
	// songs that have nothing to do with each other.
	Partly bool
	// Confirm are the kinds of Warning agreed to.
	Confirm []string
	// Together are songs that become one album, with no other song in it:
	// that much is agreed to, and refused if it is not what would happen.
	Together []string
	// Later leaves regrouping the library to Regroup, or to the next change
	// without it: for many in a row, as each takes a second or so in a
	// library of 36,000 songs, more than writing a file does.
	Later bool
	// Batch is the run of many albums the saving belongs to, if any.
	Batch string
}

// step is one file of a change, ready to be written.
type step struct {
	song   store.TagSong
	abs    string
	expect tagwrite.Expect
	edit   tagedit.Edit
	// What the file's tags will say.
	after   map[string][]string
	changes bool
	skipped []string
	// What Loose fields became, see tagedit.Fit.
	fitted []tagedit.Fitted
	// An undo of a file with nothing to put back is kept for its skipped.
	idle bool
	// refused is why it is left out (Request.Partly); it is idle then.
	refused error
}

// refuse leaves a song out.
func (s *step) refuse(err error) {
	s.refused, s.idle, s.skipped = err, true, []string{errorKey(err)}
}

// plan checks a request against the files as they are.
func (j *Job) plan(ctx context.Context, req Request) ([]step, error) {
	var cover []byte
	if req.Cover != "" {
		var err error
		if cover, err = j.covers.load(req.Cover); err != nil {
			return nil, err
		}
	}
	wanted := map[string]Change{}
	ids := make([]string, 0, len(req.Changes))
	for _, c := range req.Changes {
		wanted[c.ID] = c
		ids = append(ids, c.ID)
	}
	songs, err := j.store.TagSongs(ctx, ids, nil)
	if err != nil {
		return nil, err
	}
	if len(songs) != len(wanted) {
		return nil, tagwrite.ErrChanged // one is gone since the editor opened
	}
	sounds, err := j.store.SoundsAsTagged(ctx, ids)
	if err != nil {
		return nil, err
	}
	var steps []step
	for _, song := range songs {
		s, err := planOne(req, cover, song, wanted[song.ID], sounds[song.ID].ID)
		if err != nil {
			if !req.Partly || !ofOneFile(ctx, song, err) {
				return nil, &FileError{song.Path, err}
			}
			s = step{song: song}
			s.refuse(err)
		}
		if s.changes || len(s.fitted) > 0 || s.refused != nil {
			s.idle = !s.changes
			steps = append(steps, s)
		}
	}
	return steps, nil
}

// ofOneFile: an error says nothing about the other files of a change.
func ofOneFile(ctx context.Context, song store.TagSong, err error) bool {
	return ctx.Err() == nil && !ondisk.IsFull(err) && !errors.Is(err, tagwrite.ErrReadOnly) && ondisk.Reachable(song.LibraryPath)
}

// planOne checks one song of a request, sound being what it was heard as.
func planOne(req Request, cover []byte, song store.TagSong, c Change, sound string) (step, error) {
	s := step{song: song, abs: ondisk.Path(song.LibraryPath, song.Path), edit: tagedit.Edit{Fields: c.Fields}}
	fi, err := os.Lstat(s.abs)
	if err != nil {
		return s, err
	}
	if revision(fi) != c.Revision {
		return s, tagwrite.ErrChanged
	}
	s.expect = tagwrite.Expect{ModTime: fi.ModTime(), Size: fi.Size()}
	read, err := tagedit.Read(s.abs)
	if err != nil {
		return s, err
	}
	s.edit.Fields, s.fitted = tagedit.Fit(s.abs, read.Tags, c.Fields, c.Loose)
	if c.Whole {
		s.edit.Raw = map[string][]string{}
		for _, key := range tagedit.OfTheSong(read.Tags) {
			s.edit.Raw[key] = nil
		}
	}
	if s.after, err = tagedit.Result(s.abs, read.Tags, s.edit); err != nil {
		return s, err
	}
	s.changes = !sameTags(read.Tags, s.after)
	if cover != nil && (!req.CoverMissing || !read.HasFront()) {
		old, err := tagedit.FrontCover(s.abs)
		if err != nil {
			return s, err
		}
		if idOf(old) != req.Cover {
			s.edit.Cover = &tagedit.Cover{Data: cover}
			s.changes = true
		}
	}
	if req.CoverRemove && read.HasFront() {
		s.edit.Cover = &tagedit.Cover{All: true}
		s.changes = true
	}
	if s.changes && !c.Whole {
		s.addSound(read, sound)
	}
	return s, nil
}

// addSound has a file that is written anyway get the AcoustID its song was
// heard under. One it names, or that was edited, stays, and a format that does
// not hold it goes without.
func (s *step) addSound(read tagedit.File, id string) {
	_, edited := s.edit.Fields["acoustid"]
	if id == "" || edited || len(read.Fields["acoustid"]) > 0 {
		return
	}
	edit := s.edit
	edit.Fields = map[string][]string{"acoustid": {id}}
	maps.Copy(edit.Fields, s.edit.Fields)
	if after, err := tagedit.Result(s.abs, read.Tags, edit); err == nil {
		s.edit, s.after = edit, after
	}
}

// planSave is plan with the folders' images.
func (j *Job) planSave(ctx context.Context, req Request) ([]step, []picture, error) {
	steps, err := j.plan(ctx, req)
	if err != nil || req.Cover == "" || req.CoverMissing {
		return steps, nil, err
	}
	images, err := j.folderImages(ctx, req)
	return steps, images, err
}

func sameTags(a, b map[string][]string) bool {
	for _, m := range []map[string][]string{a, b} {
		for k := range m {
			if !slices.Equal(a[k], b[k]) && len(a[k])+len(b[k]) > 0 {
				return false
			}
		}
	}
	return true
}

// tagsAfter are the songs' tags once the steps are done, by library.
func tagsAfter(steps []step) map[int64]map[string]tags.Track {
	perLibrary := map[int64]map[string]tags.Track{}
	for _, s := range steps {
		if s.refused != nil {
			continue // as it was
		}
		if perLibrary[s.song.LibraryID] == nil {
			perLibrary[s.song.LibraryID] = map[string]tags.Track{}
		}
		perLibrary[s.song.LibraryID][s.song.ID] = tags.Parse(s.after)
	}
	return perLibrary
}

func (j *Job) warnings(ctx context.Context, steps []step, together []string) ([]Warning, error) {
	out := []Warning{}
	for id, changed := range tagsAfter(steps) {
		after, err := j.store.GroupingAfter(ctx, id, changed, together, j.ungroupedSongs(id))
		if err != nil {
			return nil, err
		}
		for _, a := range after.Split {
			out = append(out, Warning{WarnSplit, a})
		}
		for _, a := range after.Merge {
			out = append(out, Warning{WarnMerge, a})
		}
	}
	return out, nil
}

// Preview is what a request would do.
type Preview struct {
	Files    int
	Warnings []Warning
	// Fitted are the fields a song's format does not hold as asked, by its
	// id.
	Fitted map[string][]tagedit.Fitted
}

// Preview writes nothing.
func (j *Job) Preview(ctx context.Context, req Request) (Preview, error) {
	steps, images, err := j.planSave(ctx, req)
	if err != nil {
		return Preview{}, err
	}
	p := Preview{Files: len(images), Fitted: map[string][]tagedit.Fitted{}}
	for _, s := range steps {
		if !s.idle {
			p.Files++
		}
		if len(s.fitted) > 0 {
			p.Fitted[s.song.ID] = s.fitted
		}
	}
	p.Warnings, err = j.warnings(ctx, steps, req.Together)
	return p, err
}

// Progress is how far a change being written is; false for any other.
func (j *Job) Progress(id string) (Progress, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	p, ok := j.progress[id]
	return p, ok
}

// Tasks are the changes being written, and those that did not get through. A
// run over many albums tells of its own itself.
func (j *Job) Tasks() ([]task.Task, []task.Failure) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []task.Task
	for id, l := range j.writing {
		t := l.task
		t.Done, t.Total = j.progress[id].Done, j.progress[id].Total
		out = append(out, t)
	}
	return out, j.failed.All()
}

func phaseOf(c store.TagChange) string {
	switch {
	case c.Kind == store.TagUndo:
		return task.Undo
	case c.What == store.ChangePaths:
		return task.Paths
	}
	return task.Tags
}

func (j *Job) listed(c store.TagChange) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.writing == nil {
		j.writing = map[string]*listing{}
	}
	// Files: images beside the songs count as well, and move with them.
	j.writing[c.ID] = &listing{task: task.Task{ID: task.Change + ":" + c.ID, Kind: task.Change, Phase: phaseOf(c), Name: c.Name, Unit: task.Files,
		State: task.Running, Can: []string{}, Since: time.Now(), AtFiles: true}}
}

// unlisted is after a change ended: what the history says of it then counts.
func (j *Job) unlisted(ctx context.Context, c store.TagChange, total int) {
	now, err := j.store.TagChangeByID(ctx, c.ID)
	j.mu.Lock()
	defer j.mu.Unlock()
	f := task.Failure{Kind: task.Change, Phase: phaseOf(c), Name: c.Name, Unit: task.Files}
	state := now.State
	if err == nil {
		f.Total, f.Failed, f.Error = total, max(total-now.Written, 0), now.Error
	} else { // how many is not known then
		j.log.Warn("a change cannot be looked up after it ended", "change", c.ID, "err", err)
		state, f.Error = j.writing[c.ID].state, j.writing[c.ID].key
	}
	delete(j.writing, c.ID)
	if ctx.Err() != nil || state == store.TagDone || state == "" {
		return
	}
	if f.Error == "" {
		f.Error = KeyFailed
	}
	j.failed.Add(f)
}

func (j *Job) setProgress(id string, p *Progress) {
	if j.afterProgress != nil {
		defer j.afterProgress()
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if p == nil {
		delete(j.progress, id)
	} else {
		j.progress[id] = *p
	}
}

// listing is a change in the list of tasks, with how it ended.
type listing struct {
	task       task.Task
	state, key string
}

// Guard runs a change with nothing else touching the songs, or refuses at
// once (the API's decide).
type Guard func(func() error) error

// Save starts writing a request and answers its change's id as soon as it
// is accepted. ctx is the service's: the writing outlives the request.
func (j *Job) Save(ctx, asked context.Context, guard Guard, req Request) (string, error) {
	return j.start(ctx, asked, guard, store.TagChange{Kind: store.TagSave, Name: req.Name, Batch: req.Batch}, req.Confirm, req.Together,
		manner{hardlinks: req.Hardlinks, later: req.Later, partly: req.Partly},
		func() ([]step, []picture, error) {
			steps, images, err := j.planSave(asked, req)
			// Only an undo lists the files it leaves alone.
			return slices.DeleteFunc(steps, func(s step) bool { return s.idle && s.refused == nil }), images, err
		})
}

// manner is how a change is written: see Request.
type manner struct{ hardlinks, later, partly bool }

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
			return 0, nil, refusalOf(steps)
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
			return &FileError{s.song.Path, s.refused}
		}
	}
	return nil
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
	files := make([]store.TagChangeFile, 0, len(steps)+len(images))
	done := 0
	for i := range steps {
		s := &steps[i]
		var p *tagedit.Prepared
		if !s.idle {
			err := j.hasRoom(s.abs, s.expect.Size)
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
		err := j.hasRoom(img.abs, int64(len(img.cover.Data)))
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
				if err := j.store.TagFileSkipped(context.WithoutCancel(ctx), id, i, errorKey(err)); err != nil {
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
	if err := j.readIn(ctx, again, touched, how.later); err != nil && failure == nil {
		// Written as asked; the next scan reads what is missing here.
		j.log.Warn("changed files not read into the library yet", "err", err)
	}
	return written, failure
}

// readIn stores the written files as they now read, and regroups their
// libraries, or notes that this is still to be done.
func (j *Job) readIn(ctx context.Context, songs []store.TagSong, touched map[int64]map[string]bool, later bool) error {
	var batch []store.SongWrite
	var errs []error
	for _, s := range songs {
		w, err := scanner.ReadFile(s.LibraryPath, s.Path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		w.ID, w.LibraryID = s.ID, s.LibraryID
		batch = append(batch, w)
	}
	if len(batch) > 0 {
		if _, err := j.store.WriteSongs(ctx, batch); err != nil {
			return errors.Join(append(errs, err)...)
		}
	}
	byID := map[string]store.TagSong{}
	for _, s := range songs {
		byID[s.ID] = s
	}
	for _, w := range batch {
		// The sound is the same: what was measured stays measured.
		s := byID[w.ID]
		errs = append(errs, j.store.MarkMeasured(ctx, w.ID, w.Mtime, s.LoudnessChecked, s.TempoChecked))
	}
	// Noted in any case: a regrouping that fails is made up for by the next.
	j.note(songs, touched)
	if later {
		return errors.Join(errs...)
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, lib := range libs {
		if len(touched[lib.ID]) > 0 {
			errs = append(errs, j.regroup(ctx, lib, nil))
		}
	}
	return errors.Join(errs...)
}

func (j *Job) note(songs []store.TagSong, touched map[int64]map[string]bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for lib, dirs := range touched {
		u := j.ungrouped[lib]
		if u == nil {
			u = &ungrouped{dirs: map[string]bool{}}
			j.ungrouped[lib] = u
		}
		maps.Copy(u.dirs, dirs)
	}
	for _, s := range songs {
		if u := j.ungrouped[s.LibraryID]; u != nil {
			u.songs = append(u.songs, s.ID)
		}
	}
}

func (j *Job) ungroupedSongs(library int64) []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if u := j.ungrouped[library]; u != nil {
		return slices.Clone(u.songs)
	}
	return nil
}

// regroup is RegroupAfter for songs in dirs and all noted before. With the
// guard held, so nothing is noted meanwhile.
func (j *Job) regroup(ctx context.Context, lib store.Library, dirs []string) error {
	j.mu.Lock()
	if u := j.ungrouped[lib.ID]; u != nil {
		for d := range u.dirs {
			// One may have been renamed since.
			if _, err := os.Stat(ondisk.Path(lib.Path, d)); !slices.Contains(dirs, d) && !errors.Is(err, os.ErrNotExist) {
				dirs = append(dirs, d)
			}
		}
	}
	j.mu.Unlock()
	if err := j.scanner.RegroupAfter(ctx, lib, dirs); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.ungrouped, lib.ID)
	j.regrouped[lib.ID] = true
	return nil
}

// regroupFirst regroups the libraries of the steps where that cannot wait
// until they are written: what they join or replace would not be seen.
func (j *Job) regroupFirst(ctx context.Context, steps []step) error {
	after := tagsAfter(steps)
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return err
	}
	for _, lib := range libs {
		if after[lib.ID] == nil {
			continue
		}
		j.mu.Lock()
		due := !j.regrouped[lib.ID]
		j.mu.Unlock()
		if !due {
			if due, err = j.store.TakesOver(ctx, lib.ID, after[lib.ID], j.ungroupedSongs(lib.ID)); err != nil {
				return err
			}
		}
		if due {
			if err := j.regroup(ctx, lib, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// Regroup makes up for what changes left for later (Request.Later).
func (j *Job) Regroup(ctx context.Context, guard Guard) error {
	return guard(func() error {
		libs, err := j.store.Libraries(ctx)
		if err != nil {
			return err
		}
		var errs []error
		for _, lib := range libs {
			j.mu.Lock()
			noted := j.ungrouped[lib.ID] != nil
			j.mu.Unlock()
			if noted {
				errs = append(errs, j.regroup(ctx, lib, nil))
			}
		}
		return errors.Join(errs...)
	})
}

// The keys a failed change is recorded with.
const (
	KeyChanged     = "changed"
	KeyReadOnly    = "read_only"
	KeyHardlinked  = "hardlinked"
	KeyUnsupported = "unsupported"
	KeyBroken      = "broken"
	KeyField       = "field"
	KeyCheck       = "check"
	KeyFailed      = "failed"
	// A renaming found a file where it wanted to put one.
	KeyTaken = "taken"
	// The file system lets Beacon read there, not write.
	KeyDenied = "denied"
	// The library's folder is not there: a share not mounted.
	KeyUnreachable = "unreachable"
	KeyNoSpace     = "no_space"
)

func errorKey(err error) string {
	if ondisk.IsFull(err) {
		return KeyNoSpace
	}
	for _, k := range []struct {
		err error
		key string
	}{
		{tagwrite.ErrChanged, KeyChanged},
		{tagwrite.ErrReadOnly, KeyReadOnly},
		{tagwrite.ErrHardlinked, KeyHardlinked},
		{tagedit.ErrField, KeyField},
		{tagedit.ErrCheck, KeyCheck},
		{tagwrite.ErrBroken, KeyBroken},
		{tagwrite.ErrUnsupported, KeyUnsupported},
		{errStopped, KeyInterrupted},
		{ondisk.ErrOutOfReach, KeyUnreachable},
		{os.ErrNotExist, KeyChanged},
		{os.ErrExist, KeyTaken},
		{os.ErrPermission, KeyDenied},
	} {
		if errors.Is(err, k.err) {
			return k.key
		}
	}
	return KeyFailed
}

// ErrorKey is errorKey for the API's refusals.
func ErrorKey(err error) string { return errorKey(err) }

// picture is an album folder's image to replace.
type picture struct {
	library store.Library
	path    string
	abs     string
	expect  tagwrite.Expect
	links   uint64
	cover   tagedit.Cover
}

// folderImages are the images that would win over the new embedded cover.
// One in a folder other albums' songs are in too stays: it is theirs as
// well.
func (j *Job) folderImages(ctx context.Context, req Request) ([]picture, error) {
	data, err := j.covers.load(req.Cover)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(req.Changes))
	for i, c := range req.Changes {
		ids[i] = c.ID
	}
	songs, err := j.store.TagSongs(ctx, ids, nil)
	if err != nil {
		return nil, err
	}
	dirs := map[int64][]string{}
	for _, s := range songs {
		if d := path.Dir(s.Path); !slices.Contains(dirs[s.LibraryID], d) {
			dirs[s.LibraryID] = append(dirs[s.LibraryID], d)
		}
	}
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	var out []picture
	for _, lib := range libs {
		shared, err := j.store.SongFoldersShared(ctx, lib.ID, dirs[lib.ID], ids)
		if err != nil {
			return nil, err
		}
		for _, dir := range dirs[lib.ID] {
			if shared[dir] {
				continue
			}
			rel, err := scanner.CoverFile(lib.Path, []string{dir})
			if err != nil {
				return nil, err
			}
			if rel == "" {
				continue
			}
			img, same, err := imageAt(lib, rel, idOf(data))
			if err != nil {
				return nil, &FileError{rel, err}
			}
			if !same {
				if img.links > 1 && !req.Hardlinks {
					return nil, &FileError{rel, tagwrite.ErrHardlinked}
				}
				img.cover.Data = data
				out = append(out, img)
			}
		}
	}
	return out, nil
}

// imageAt is an image file as it is, and whether it is the picture id.
func imageAt(lib store.Library, rel, id string) (picture, bool, error) {
	img := picture{library: lib, path: rel, abs: ondisk.Path(lib.Path, rel)}
	fi, err := os.Lstat(img.abs)
	if err != nil {
		return img, false, err
	}
	img.expect = tagwrite.Expect{ModTime: fi.ModTime(), Size: fi.Size()}
	img.links = tagwrite.Links(fi)
	now, err := os.ReadFile(img.abs)
	return img, idOf(now) == id, err
}

// isRelease: a MusicBrainz id. They go back together or not at all, or a
// file would end up with the ids of two releases.
func isRelease(key string) bool {
	k := strings.ReplaceAll(strings.ToUpper(key), " ", "_")
	return strings.HasPrefix(k, "MUSICBRAINZ_") && strings.HasSuffix(k, "ID")
}
