package sorting

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/task"
)

// look has the next songs looked up, or all placed once they are.
func (j *Job) look(ctx context.Context, epoch int) error {
	var ids []string
	j.mu.Lock()
	for _, s := range j.run.Songs {
		if !s.looked && len(ids) < lookedUpAtOnce {
			ids = append(ids, s.ID)
		}
	}
	j.mu.Unlock()
	if len(ids) == 0 {
		return j.place(ctx, epoch)
	}
	songs, err := j.store.SortSongs(ctx, ids)
	if err != nil {
		return err
	}
	var ask []Asked
	for _, s := range songs {
		if !s.Other && s.Recording != "" {
			ask = append(ask, asked(s))
		}
	}
	failed, err := j.lookUp(ctx, ask)
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.epoch != epoch {
		return nil
	}
	var changed []*Song
	for _, id := range ids {
		if s := j.at[id]; s != nil {
			s.looked, s.unknowable = true, failed[id]
			changed = append(changed, s)
		}
	}
	return j.save(ctx, changed...)
}

// lookUp gives the songs connect fails on.
func (j *Job) lookUp(ctx context.Context, ask []Asked) (map[string]bool, error) {
	if len(ask) == 0 {
		return nil, nil
	}
	err := j.sorter.LookUp(ctx, ask)
	if !errors.Is(err, ErrFailed) {
		return nil, unanswered(err)
	}
	failed := map[string]bool{}
	for _, one := range ask {
		switch err := j.sorter.LookUp(ctx, []Asked{one}); {
		case errors.Is(err, ErrFailed):
			j.log.Warn("a song cannot be looked up", "song", one.ID, "err", err)
			failed[one.ID] = true
		case err != nil:
			return nil, unanswered(err)
		}
	}
	return failed, nil
}

// place decides about all songs not written, together.
func (j *Job) place(ctx context.Context, epoch int) error {
	j.mu.Lock()
	o := j.run.Options
	var ids []string
	inRun, unknowable := map[string]bool{}, map[string]bool{}
	for _, s := range j.run.Songs {
		inRun[s.ID] = true
		if s.State != Written {
			ids = append(ids, s.ID)
			unknowable[s.ID] = s.unknowable
		}
	}
	j.mu.Unlock()
	songs, err := j.store.SortSongs(ctx, ids)
	if err != nil {
		return err
	}
	now, in := map[string]store.SortSong{}, map[int64][]Asked{}
	req := PlacesRequest{Compilations: o.Compilations, Whole: o.Whole, Alone: o.Alone != "", Fresh: o.Fresh, Join: o.Join}
	for _, s := range songs {
		now[s.ID] = s
		if !s.Other && !unknowable[s.ID] {
			in[s.Library] = append(in[s.Library], asked(s))
		}
	}
	there, err := j.store.ReleaseTracks(ctx, "")
	if err != nil {
		return err
	}
	thereIn := map[int64][]There{}
	for _, r := range there {
		thereIn[r.Library] = append(thereIn[r.Library], There(r))
	}
	if req.Groups, err = j.store.ReleaseGroups(ctx); err != nil {
		return err
	}
	if req.TagPreferences, err = importing.TagPreferences(ctx, j.store); err != nil {
		return err
	}
	// Each library for itself: an album is never in two, so a song that joined
	// one elsewhere would only have its tags.
	placed := &Places{Compilations: o.Compilations, Places: map[string]Place{}}
	for _, library := range slices.Sorted(maps.Keys(in)) {
		// Never nil: connect wants a list, and takes no null.
		req.Songs, req.There = in[library], append([]There{}, thereIn[library]...)
		some, err := j.sorter.Places(ctx, req)
		if err != nil {
			return unanswered(err)
		}
		placed.Compilations = some.Compilations
		maps.Copy(placed.Places, some.Places)
	}
	left, err := j.store.SortedLeft(ctx)
	if err != nil {
		return err
	}
	loose, err := j.store.SongsWithoutRelease(ctx)
	if err != nil {
		return err
	}
	type shelf struct {
		library int64
		album   string
	}
	have, others := map[shelf]int{}, map[string]int{}
	onRelease := map[shelf]int{} // others, by release
	for song, album := range loose {
		if !inRun[song] {
			others[album]++
		}
	}
	for _, r := range there {
		if !inRun[r.Song] {
			onRelease[shelf{r.Library, r.Release}]++
		}
		if p, sorted := placed.Places[r.Song]; !sorted || p.Why != moves {
			have[shelf{r.Library, r.Release}]++
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.epoch != epoch {
		return nil
	}
	var changed []*Song
	for _, id := range ids {
		s := j.at[id]
		n, there := now[id]
		switch {
		case !there:
			s.Place = Place{Why: Gone}
		case n.Other:
			s.describe(n)
			s.Place = Place{Why: Strange}
		case unknowable[id]:
			s.describe(n)
			s.Place = Place{Why: Unknown}
		default:
			s.describe(n)
			s.Place = placed.Places[id]
			for _, t := range []*Target{s.To, s.Maybe, s.Now} {
				if t != nil {
					at := shelf{n.Library, t.Release}
					t.Have, t.Others = have[at], onRelease[at]
				}
			}
		}
		if s.Others = others[s.AlbumID]; s.Release != "" {
			s.Others = onRelease[shelf{s.Library, s.Release}]
		}
		if s.Choice == Take && s.Maybe == nil {
			s.Choice = ""
		}
		if t := s.suggested(); s.Choice == "" && t != nil && left[store.SortPlace{Song: s.ID, Release: t.Release}] {
			s.Choice = Skip
		}
		changed = append(changed, s)
	}
	j.run.State, j.run.Compilations = Ready, placed.Compilations
	j.ends.Add(task.Finished{Kind: task.Sorting, Phase: task.Looking, Name: j.run.Artist, Total: j.run.Total, Unit: task.Songs}, j.since)
	j.log.Info("songs are sorted", "artist", j.run.Artist, "songs", len(ids))
	return j.save(ctx, changed...)
}
