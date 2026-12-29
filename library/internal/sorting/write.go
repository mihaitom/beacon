package sorting

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagbulk"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tagrun"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/task"
)

// agreed: taking albums apart and filling others is what a run is for.
var agreed = []string{tagging.WarnSplit, tagging.WarnMerge}

// outcome is what became of songs; without a key they are written.
type outcome struct {
	songs       []string
	change      string
	key, detail string
}

// batch is the next songs that go to one album.
type batch struct {
	run     string
	name    string // the album's
	release string // "" for songs set aside
	songs   []Song
	// hardlinks is Run.Hardlinks.
	hardlinks bool
	// leaving are songs of the run still to be moved elsewhere.
	leaving map[string]bool
}

func (j *Job) next() *batch {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.run == nil || j.run.State != Writing {
		return nil
	}
	var b *batch
	var to string
	for _, s := range j.run.Songs {
		if s.State != Queued {
			continue
		}
		goal, target := s.goal()
		if b == nil {
			b, to = &batch{run: j.run.ID, name: j.run.Options.Alone, hardlinks: j.run.Hardlinks, leaving: map[string]bool{}}, goal
			if target != nil {
				b.name, b.release = target.Album, target.Release
			}
		}
		b.leaving[s.ID] = true
		if goal == to && len(b.songs) < j.atOnce {
			b.songs = append(b.songs, *s)
		}
	}
	if j.active = b != nil; j.active {
		j.batch = len(b.songs)
	}
	return b
}

// write moves the songs of one album. An error is one to wait for; asking is
// over with Stop.
func (j *Job) write(ctx, asking context.Context) error {
	b := j.next()
	if b == nil {
		j.over(ctx)
		return nil
	}
	defer j.idle()
	j.fetchAhead(ctx, b)
	outcomes, err := j.move(ctx, asking, b)
	j.forgetAlbum(b.release) // refused before its cover was wanted
	if errors.Is(err, tagrun.ErrHalted) {
		return nil
	}
	if err != nil {
		return err
	}
	j.record(ctx, outcomes, Written)
	j.regroup(ctx, false)
	return nil
}

func (j *Job) idle() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.active = false
	j.tell()
}

// over ends a writing or an undo with nothing left to do, and tells the steps
// for tidying up what became of the artists (settle).
func (j *Job) over(ctx context.Context) {
	// What is still scattered is counted by album.
	j.regroup(ctx, true)
	doubles, err := j.tagging.Doubles(ctx)
	if err != nil {
		j.log.Error("albums there twice are not counted", "err", err)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.run == nil || (j.run.State != Writing && j.run.State != Undoing) {
		return
	}
	if err := j.settle(ctx, doubles); err != nil {
		j.log.Error("the artists are not recorded as sorted", "err", err)
	}
	if j.unsaid == 0 && j.run.Done > 0 {
		j.ends.Add(task.Finished{Kind: task.Sorting, Phase: phases[j.run.State], Name: j.run.Artist, Total: j.run.Done, Unit: task.Songs}, j.since)
	}
	j.run.State = Ready
	j.tell()
	if err := j.save(ctx); err != nil {
		j.log.Error("the sorting is not recorded as over", "err", err)
	}
}

// settle tells the steps for tidying up what became of the artists.
func (j *Job) settle(ctx context.Context, doubles store.Doubles) error {
	if j.run.State == Undoing {
		var back []string
		for _, s := range j.run.Songs {
			if s.State == Undone {
				back = append(append(back, s.For), s.Also...)
			}
		}
		return j.store.ArtistsUnsorted(ctx, back)
	}
	did, nothing, _ := j.run.outcome()
	by := store.Settling{Joined: j.run.Options.Join, Doubles: doubles}
	return errors.Join(j.store.ArtistsSorted(ctx, did, by), j.store.ArtistsSearched(ctx, nothing, by))
}

func (j *Job) record(ctx context.Context, outcomes []outcome, done string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.run == nil {
		return
	}
	var changed []*Song
	var decided []string
	for _, o := range outcomes {
		for _, id := range o.songs {
			s := j.at[id]
			if s == nil {
				continue
			}
			s.Error, s.Detail = o.key, o.detail
			if o.key != "" {
				j.unsaid++
			}
			switch {
			case o.key == "" && done == Undone:
				s.State, s.ChangeID = Undone, ""
			case o.key == "":
				s.State, s.ChangeID = Written, o.change
			case done == Undone:
				s.State = Written
			default:
				s.State = Failed
			}
			changed = append(changed, s)
			if o.key == "" {
				decided = append(decided, s.ID)
			}
		}
	}
	// Whether the song sounds like its new place was said before.
	if err := j.store.KeepTagsHeard(ctx, decided); err != nil {
		j.log.Warn("songs sorted may be asked about again by their sound", "err", err)
	}
	j.run.Done += len(changed)
	j.batch = 0 // counted, though it is active until all is regrouped
	if err := j.save(ctx, changed...); err != nil {
		j.log.Error("songs sorted are not recorded", "err", err)
	}
}

func (j *Job) move(ctx, asking context.Context, b *batch) ([]outcome, error) {
	var ids []string
	songs := map[string]Song{}
	for _, s := range b.songs {
		ids, songs[s.ID] = append(ids, s.ID), s
	}
	if err := tagrun.Reached(ctx, j.store, ids, nil); err != nil {
		return nil, err
	}
	files, err := j.tagging.Read(ctx, ids, nil)
	if err != nil {
		return nil, err
	}
	there := map[string]tagging.File{}
	for _, f := range files {
		there[f.ID] = f
	}
	var out []outcome
	refuse := func(id, key, detail string) {
		out = append(out, outcome{songs: []string{id}, key: key, detail: detail})
	}

	chosen := map[string]Chosen{}
	for _, s := range b.songs {
		f, ok := there[s.ID]
		switch _, target := s.goal(); {
		case !ok:
			refuse(s.ID, Gone, "")
		case f.Locked != "" && !(b.hardlinks && f.Locked == tagging.LockedHardlinked):
			refuse(s.ID, KeyLocked, f.Locked)
		case target != nil:
			chosen[s.ID] = Chosen{Track: target.Track, Title: s.Title, Duration: s.Duration}
		default:
			chosen[s.ID] = Chosen{}
		}
	}
	if len(chosen) == 0 {
		return out, nil
	}

	fields := map[string]map[string][]string{}
	var release *Fields
	if b.release == "" {
		for id := range chosen {
			fields[id] = setAside(songs[id].By, b.name, there[id].Fields)
		}
	} else {
		release, err = j.sorter.Fields(asking, b.release, chosen)
		switch {
		case errors.Is(err, ErrGone):
			release = &Fields{}
		case errors.Is(err, ErrFailed) && asking.Err() == nil:
			j.log.Warn("songs not put onto their album", "album", b.name, "err", err)
			for id := range chosen {
				refuse(id, KeyNoAnswer, "")
			}
			return out, nil
		case err != nil:
			return nil, stopped(asking, unanswered(err))
		}
		fields = release.Fields
	}

	taken, err := j.taken(ctx, b)
	if err != nil {
		return nil, err
	}
	written, err := j.store.TagChangesOf(ctx, b.run, ids)
	if err != nil {
		return nil, err
	}
	req := tagging.Request{Name: b.name, Confirm: agreed, Later: true, Batch: b.run,
		Hardlinks: b.hardlinks, Partly: true}
	moved := outcome{}
	for _, id := range slices.Sorted(maps.Keys(chosen)) {
		f := there[id]
		if len(fields[id]) == 0 {
			refuse(id, KeyTrackGone, "")
			continue
		}
		changes := tagbulk.Moved(f.Fields, fields[id])
		switch {
		case len(changes) == 0: // written before a restart, or by hand
			out = append(out, outcome{songs: []string{id}, change: written[id]})
		case retagged(songs[id], f.Fields):
			refuse(id, KeyChanged, "")
		case taken[id]:
			refuse(id, KeyTaken, "")
		default:
			moved.songs = append(moved.songs, id)
			req.Changes = append(req.Changes, tagging.Change{ID: id, Revision: f.Revision, Fields: changes,
				Loose: slices.Collect(maps.Keys(changes))})
		}
	}
	if len(moved.songs) == 0 {
		return out, nil
	}

	// The old cover is another album's: none is better.
	req.CoverRemove = true
	if release != nil {
		picture, err := j.fetchedCover(asking, b.release)
		if err != nil && asking.Err() == nil {
			picture, err = j.coverOf(asking, release)
		}
		if err != nil {
			if asking.Err() != nil {
				return nil, stopped(asking, err)
			}
			j.log.Warn("an album is left as its cover cannot be had now", "album", b.name, "err", err)
			moved.key = KeyNoCover
			return append(out, moved), nil
		}
		if picture != nil {
			if req.Cover, err = j.tagging.KeepCover(picture); err != nil {
				j.log.Warn("an album is written without its cover", "album", b.name, "err", err)
			}
			req.CoverRemove = req.Cover == ""
		}
	}
	id, err := j.patiently(asking, func(guard tagging.Guard) (string, error) { return j.tagging.Save(ctx, ctx, guard, req) })
	var refused *tagging.RefusedError
	switch {
	case errors.Is(err, tagrun.ErrHalted) || ctx.Err() != nil:
		return nil, tagrun.ErrHalted
	case errors.Is(err, tagging.ErrNothing):
		return append(out, moved), nil
	case err != nil:
		j.log.Warn("songs not put onto their album", "album", b.name, "err", err)
		if errors.As(err, &refused) {
			for _, id := range moved.songs {
				if err := refused.Songs[id]; err != nil {
					key, detail := j.turn.Name(err)
					refuse(id, key, detail)
				} else { // there was nothing to change
					out = append(out, outcome{songs: []string{id}, change: written[id]})
				}
			}
			return out, nil
		}
		moved.key, moved.detail = j.turn.Name(err)
		return append(out, moved), nil
	}
	return append(out, j.settled(ctx, id, moved)...), nil
}

// retagged: the file is no longer tagged as the song that was sorted. It is
// read as a scan does, which takes the first of several ids. A file without
// a title goes by its name, which says nothing here.
func retagged(s Song, has map[string][]string) bool {
	now := tags.Parse(map[string][]string{"TITLE": has["title"], "ARTIST": has["artist"], "ARTISTS": has["artists"],
		"MUSICBRAINZ_ALBUMID": has["mb_release"], "MUSICBRAINZ_TRACKID": has["mb_recording"]})
	return !strings.EqualFold(now.MBAlbumID, s.Release) ||
		(now.Title != "" && now.Title != s.Title) ||
		(now.DisplayArtist != "" && now.DisplayArtist != s.Artist) ||
		(s.recording != "" && !strings.EqualFold(now.MBRecordingID, s.recording))
}

// taken are the songs whose track another one has: since they were sorted,
// or of the same batch.
func (j *Job) taken(ctx context.Context, b *batch) (map[string]bool, error) {
	if b.release == "" {
		return nil, nil
	}
	there, err := j.store.ReleaseTracks(ctx, b.release)
	if err != nil {
		return nil, err
	}
	out, given := map[string]bool{}, map[string]bool{}
	for _, s := range b.songs {
		_, target := s.goal()
		place := fmt.Sprint(s.Library, target.Track)
		out[s.ID] = given[place] || slices.ContainsFunc(there, func(has store.ReleaseTrack) bool {
			// A run from before does not say which library.
			return (s.Library == 0 || has.Library == s.Library) && !b.leaving[has.Song] && target.held(has)
		})
		given[place] = true
	}
	return out, nil
}

// settled is what came of a change that is over.
func (j *Job) settled(ctx context.Context, id string, all outcome) []outcome {
	if j.ungrouped.IsZero() {
		j.ungrouped = time.Now()
	}
	all.change = id
	c, err := j.store.TagChangeByID(ctx, id)
	if err == nil && c.State == store.TagDone {
		return []outcome{all}
	}
	var files []store.TagChangeFile
	if err == nil {
		files, err = j.store.TagChangeFiles(ctx, id)
	}
	if err != nil {
		all.key, all.detail = j.turn.Name(err)
		return []outcome{all}
	}
	written, left := outcome{change: id}, outcome{key: c.Error, detail: c.Detail}
	if left.key == "" {
		left.key = tagging.KeyFailed
	}
	out := []outcome{}
	of := map[string]store.TagChangeFile{}
	for _, f := range files {
		of[f.SongID] = f
	}
	for _, song := range all.songs {
		switch f, planned := of[song]; {
		case f.Written, len(files) > 0 && !planned: // or nothing to write
			written.songs = append(written.songs, song)
		case len(f.Skipped) > 0:
			out = append(out, outcome{songs: []string{song}, key: f.Skipped[0], detail: strings.Join(f.Skipped[1:], "")})
		default:
			left.songs = append(left.songs, song)
		}
	}
	return append(out, written, left)
}

func stopped(asking context.Context, err error) error {
	if asking.Err() != nil {
		return tagrun.ErrHalted
	}
	return err
}

// setAside are the tags of a song on the album of its artist's that holds
// those out on compilations only.
func setAside(artist *Artist, album string, has map[string][]string) map[string][]string {
	out := map[string][]string{"album": {album}, "albumartist": {artist.Name}, "albumartists": {artist.Name}}
	if artist.ID != "" {
		out["mb_albumartist"] = []string{artist.ID}
	}
	if artist.Sort != "" {
		out["albumartistsort"] = []string{artist.Sort}
	}
	// The year, as far as it is known: of the song, or else of the compilation.
	for _, field := range []string{"originaldate", "date"} {
		if len(has[field]) > 0 {
			out["date"] = has[field]
			break
		}
	}
	return out
}

// undo takes back one change of the run, the last one first.
func (j *Job) undo(ctx context.Context) error {
	j.mu.Lock()
	var o outcome
	run := ""
	if j.run != nil && j.run.State == Undoing {
		run = j.run.ID
		for _, s := range slices.Backward(j.run.Songs) {
			if s.State == Queued && (o.change == "" || s.ChangeID == o.change) {
				o.change, o.songs = s.ChangeID, append(o.songs, s.ID)
			}
		}
	}
	j.active, j.batch = len(o.songs) > 0, len(o.songs)
	j.mu.Unlock()
	if len(o.songs) == 0 {
		j.over(ctx)
		return nil
	}
	defer j.idle()
	if err := tagrun.Reached(ctx, j.store, o.songs, nil); err != nil {
		return err
	}
	id, err := j.patiently(ctx, func(guard tagging.Guard) (string, error) {
		return j.tagging.Undo(ctx, ctx, guard, o.change, agreed, run, true)
	})
	switch {
	case errors.Is(err, tagrun.ErrHalted) || ctx.Err() != nil:
		return nil
	case errors.Is(err, tagging.ErrUndone), errors.Is(err, tagging.ErrNothingLeft), errors.Is(err, store.ErrNotFound):
	case err != nil:
		o.key, o.detail = j.turn.Name(err)
	default:
		if j.ungrouped.IsZero() {
			j.ungrouped = time.Now()
		}
		if c, err := j.store.TagChangeByID(ctx, id); err != nil {
			o.key, o.detail = j.turn.Name(err)
		} else if c.State != store.TagDone {
			o.key, o.detail = c.Error, c.Detail
			if o.key == "" {
				o.key = tagging.KeyFailed
			}
		}
	}
	j.record(ctx, []outcome{o}, Undone)
	j.regroup(ctx, false)
	return nil
}

// regroup makes up for what writing left for later: when due, or at once
// with nothing more to write.
func (j *Job) regroup(ctx context.Context, now bool) {
	if j.ungrouped.IsZero() || ctx.Err() != nil || (!now && time.Since(j.ungrouped) < regroupWithin) {
		return
	}
	switch err := j.tagging.Regroup(ctx, j.turn.Guard); {
	case err == nil:
		j.ungrouped = time.Time{}
	case !j.turn.Busy(err):
		j.log.Warn("songs sorted are not regrouped yet", "err", err)
	}
}

// patiently is the turn's, given up with Stop.
func (j *Job) patiently(asking context.Context, start func(tagging.Guard) (string, error)) (string, error) {
	return j.turn.Take(asking, func() bool {
		j.mu.Lock()
		defer j.mu.Unlock()
		return j.run == nil || (j.run.State != Writing && j.run.State != Undoing)
	}, start)
}
