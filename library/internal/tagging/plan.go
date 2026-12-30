package tagging

import (
	"context"
	"errors"
	"maps"
	"os"
	"slices"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagedit"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
)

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
	// Decided: somebody chose which song each is (store.SettleTracks).
	Decided bool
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
	// gone: an undo found no file, with no scan since; it is idle then.
	gone bool
}

// refuse leaves a song out.
func (s *step) refuse(err error) {
	s.refused, s.idle, s.skipped = &FileError{s.song.Path, err}, true, reasonOf(s.song.Path, err)
}

// reasonOf is why a file was left out, for its skipped.
func reasonOf(file string, err error) []string {
	return []string{errorKey(err), Detail(&FileError{file, err})}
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
	var gone []string
	for _, s := range steps {
		if s.gone {
			gone = append(gone, s.song.ID)
		}
	}
	for id, changed := range tagsAfter(steps) {
		after, err := j.store.GroupingAfter(ctx, id, changed, together, j.ungroupedSongs(id), gone)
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
