package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tags"
)

// The steps for tidying up a collection (docs/plans/tagging-steps.md): what
// each has found, and what an administrator leaves as it is. The work itself
// is done by the tools the steps lead to.

var tidyStepNames = []string{store.TidySound, store.TidyTags, store.TidyArtists, store.TidyDuplicates, store.TidyNames}

const (
	// tidyFinds is how many of what was found a step shows.
	tidyFinds = 3
	// tidyNamed is how many artists a search answers.
	tidyNamed = 8
)

// namesRetry is how long a failed look at the files' names holds.
var namesRetry = time.Minute

// TidyStep is a step's numbers.
type TidyStep struct {
	Right int `json:"right"`
	Fine  int `json:"fine"`
	Open  int `json:"open"`
	Left  int `json:"left"`
	// NothingMore lack what nobody has, the albums only.
	NothingMore int `json:"nothingMore"`
	// Fresh are those of Open that came with new music.
	Fresh int `json:"fresh"`
}

// TidySongs is the step for songs that sound like another one.
type TidySongs struct {
	TidyStep
	Unheard int `json:"unheard"`
	// Versions have the tags of another file too, with nothing better known.
	Versions int         `json:"versions"`
	Finds    []OtherSong `json:"finds"`
}

// TidyAlbums is the step for incomplete tags.
type TidyAlbums struct {
	TidyStep
	Finds []AlbumGap `json:"finds"`
}

// TidyArtist is an artist whose songs are scattered over many albums, or who
// has albums that are there twice.
type TidyArtist struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CoverArt  string `json:"coverArt"`
	Albums    int    `json:"albums"`
	Single    int    `json:"single"` // with one song each
	Doubles   int    `json:"doubles"`
	Scattered bool   `json:"scattered"`
	Songs     int    `json:"songs"`
}

// TidyArtists is the step for sorting them.
type TidyArtists struct {
	TidyStep
	Finds []TidyArtist `json:"finds"`
}

// TidyDuplicates is the step for duplicates.
type TidyDuplicates struct {
	TidyStep
	Searched bool `json:"searched"`
}

// TidyLibrary is a library with files to rename.
type TidyLibrary struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Files   int    `json:"files"`
	Stays   int    `json:"stays"` // that have another place but cannot go there
	Pattern string `json:"pattern"`
}

// TidyMissed is a library whose files could not be looked at, and why.
type TidyMissed struct {
	Name    string `json:"name"`
	Failure string `json:"failure"` // a tagging key
}

// TidyNames is the step for renaming. Looking takes a while: Counting says
// that the numbers are older ones, or none with Known false.
type TidyNames struct {
	TidyStep
	Known     bool          `json:"known"`
	Counting  bool          `json:"counting"`
	Failure   string        `json:"failure"` // a tagging key
	Libraries []TidyLibrary `json:"libraries"`
	Stays     int           `json:"stays"`
	Lacking   int           `json:"lacking"` // of Stays, for want of a value in their tags
	Missed    []TidyMissed  `json:"missed"`
}

func tidyArtistsOf(all []store.ScatteredArtist) []TidyArtist {
	out := []TidyArtist{}
	for _, a := range all {
		out = append(out, TidyArtist{ID: a.ID, Name: a.Name, CoverArt: a.CoverArt, Albums: a.Albums, Single: a.Single, Doubles: len(a.Doubles), Scattered: a.Scattered(), Songs: a.Songs})
	}
	return out
}

// tidyArtistsNamed is GET /tagging/steps/artists?q=: any artist can be sorted.
// With ?open=true it is all that need it.
func (s *Server) tidyArtistsNamed(r *http.Request, _ *caller) (any, error) {
	q := r.URL.Query()
	if q.Get("open") == "true" {
		// Counted now: this may be the first page after a start or a sorting.
		doubles, err := s.countDoubles(r.Context())
		if err != nil {
			return nil, err
		}
		_, open, err := s.store.TidyArtistsCount(r.Context(), 0, doubles)
		return map[string]any{"artists": tidyArtistsOf(open)}, err
	}
	found, err := s.store.ArtistsNamed(r.Context(), strings.Fields(tags.Fold(q.Get("q"))), tidyNamed, s.names.doublesNow())
	return map[string]any{"artists": tidyArtistsOf(found)}, err
}

func tidyStep(n store.TidyCount) TidyStep { return TidyStep(n) }

func (s *Server) tidySteps(r *http.Request, _ *caller) (any, error) {
	ctx := r.Context()
	through, err := s.store.TidyThrough(ctx)
	if err != nil {
		return nil, err
	}
	skipped, err := s.store.TidySkipped(ctx)
	if err != nil {
		return nil, err
	}
	fresh, err := s.store.FreshAlbums(ctx, through)
	if err != nil {
		return nil, err
	}
	// The new albums a step has something to do for, by step.
	pending := map[string][]string{}

	if err := s.store.SettleSounds(ctx); err != nil {
		return nil, err
	}
	heard, unheard, versions, onAlbums, err := s.store.TidySoundCount(ctx, through)
	pending[store.TidySound] = onAlbums
	if err != nil {
		return nil, err
	}
	others, err := s.store.OtherSongs(ctx, tidyFinds)
	if err != nil {
		return nil, err
	}
	sound := TidySongs{tidyStep(heard), unheard, versions, []OtherSong{}}
	for _, song := range others {
		sound.Finds = append(sound.Finds, OtherSong(song))
	}

	count, gaps, err := s.store.TidyTagsCount(ctx, fresh)
	if err != nil {
		return nil, err
	}
	albums := TidyAlbums{tidyStep(count), []AlbumGap{}}
	for _, a := range gaps {
		if fresh[a.ID] {
			pending[store.TidyTags] = append(pending[store.TidyTags], a.ID)
		}
	}
	for _, a := range page(gaps, 0, tidyFinds) {
		albums.Finds = append(albums.Finds, AlbumGap{ID: a.ID, Name: a.Name, Artist: a.Artist, CoverArt: a.CoverArt, Lacks: a.Lacks})
	}

	count, scattered, err := s.store.TidyArtistsCount(ctx, through, s.names.doublesNow())
	if err != nil {
		return nil, err
	}
	if pending[store.TidyArtists], err = s.store.FreshArtistAlbums(ctx, scattered, through); err != nil {
		return nil, err
	}
	artists := TidyArtists{tidyStep(count), tidyArtistsOf(page(scattered, 0, tidyFinds))}

	count, onAlbums, err = s.store.TidyDuplicatesCount(ctx, through)
	if err != nil {
		return nil, err
	}
	pending[store.TidyDuplicates] = onAlbums
	at, _, err := s.store.DuplicateSearchedAt(ctx)
	if err != nil {
		return nil, err
	}
	hidden, err := s.store.HiddenDuplicates(ctx)
	if err != nil {
		return nil, err
	}
	// Once the groups shown are decided on, it takes another search.
	searched := !at.IsZero() && (!hidden || count.Open > 0)

	names, onAlbums, err := s.tidyNames(ctx, through)
	if err != nil {
		return nil, err
	}
	pending[store.TidyNames] = onAlbums

	unchecked := map[string]bool{}
	for _, step := range tidyStepNames {
		if step != store.TidySound && !slices.Contains(skipped, step) {
			for _, id := range pending[step] {
				unchecked[id] = true
			}
		}
	}
	freshTagged := len(unchecked)
	if !slices.Contains(skipped, store.TidySound) {
		for _, id := range pending[store.TidySound] {
			unchecked[id] = true
		}
	}
	// Only connect knows whether there is a way to listen: both numbers.
	return map[string]any{"through": through, "fresh": len(unchecked), "freshTagged": freshTagged, "skipped": skipped, "sound": sound, "tags": albums,
		"artists": artists, "duplicates": TidyDuplicates{tidyStep(count), searched}, "names": names}, nil
}

// namesCount is the last look at how many files the libraries' patterns would
// rename. It reads folders on a disk that may be slow, so nobody waits for it.
type namesCount struct {
	mu      sync.Mutex
	running bool
	// state is the store.NamesState it was made for.
	state string
	at    time.Time
	found TidyNames
	open  []string // the songs
	// doubles are none until they are counted.
	doubles  store.Doubles
	counting sync.Mutex // held while they are
}

// countDoubles counts the albums that are there twice, for all to see.
func (s *Server) countDoubles(ctx context.Context) (store.Doubles, error) {
	// One after the other, so that the last to begin is the one that stays.
	s.names.counting.Lock()
	defer s.names.counting.Unlock()
	doubles, err := s.tagging.Doubles(ctx)
	if err != nil {
		return nil, err
	}
	s.names.mu.Lock()
	defer s.names.mu.Unlock()
	s.names.doubles = doubles
	return doubles, nil
}

// doublesNow are those counted last.
func (n *namesCount) doublesNow() store.Doubles {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.doubles
}

func (s *Server) tidyNames(ctx context.Context, through int64) (TidyNames, []string, error) {
	state, err := s.store.NamesState(ctx)
	if err != nil {
		return TidyNames{}, nil, err
	}
	// A run over many albums changes the state with each: one look after it.
	writing := s.changing.Load() > 0 || s.runsWriting()

	n := &s.names
	n.mu.Lock()
	// A folder that is back changes nothing in the state.
	failed := (n.found.Failure != "" || len(n.found.Missed) > 0) && time.Since(n.at) > namesRetry
	if !n.running && !writing && (n.state != state || failed) {
		n.running = true
		go s.countNames(state)
	}
	out, open := n.found, n.open
	out.Counting = n.running || n.state != state
	n.mu.Unlock()
	if out.Libraries == nil {
		out.Libraries, out.Missed = []TidyLibrary{}, []TidyMissed{}
	}
	var albums []string
	out.Fresh, albums, err = s.store.FreshSongs(ctx, open, through)
	return out, albums, err
}

func (s *Server) runsWriting() bool {
	return s.bulk != nil && s.bulk.Writing() || s.sorting != nil && s.sorting.Writing()
}

func (s *Server) countNames(state string) {
	// First, as it needs no folder: a library may be out of reach for long.
	if _, err := s.countDoubles(s.ctx); err != nil && s.ctx.Err() == nil {
		s.log.Warn("albums there twice not counted", "err", err)
	}
	found, open, err := s.lookAtNames(s.ctx)
	if err != nil && s.ctx.Err() == nil {
		s.log.Warn("files not compared with their tags", "err", err)
	}
	if err != nil {
		key, _ := tagRefusalName(err)
		found, open = TidyNames{Failure: key}, nil
	}
	s.names.mu.Lock()
	defer s.names.mu.Unlock()
	s.names.running, s.names.state, s.names.at = false, state, time.Now()
	s.names.found, s.names.open = found, open
}

// lookAtNames plans the renaming of every library. One that cannot be written
// to is left out, unless none can.
func (s *Server) lookAtNames(ctx context.Context) (TidyNames, []string, error) {
	out := TidyNames{Known: true, Libraries: []TidyLibrary{}, Missed: []TidyMissed{}}
	libs, err := s.store.Libraries(ctx)
	if err != nil {
		return out, nil, err
	}
	var open, fits []string
	var refused error
	looked := false
	for _, lib := range libs {
		plan, err := s.tagging.PreviewPaths(ctx, tagging.Naming{LibraryID: lib.ID})
		if err != nil {
			if ctx.Err() != nil {
				return out, nil, err
			}
			refused = errors.Join(refused, err)
			key, _ := tagRefusalName(err)
			out.Missed = append(out.Missed, TidyMissed{lib.Name, key})
			continue
		}
		looked = true
		fits = append(fits, plan.Fits...)
		songs := slices.DeleteFunc(plan.Moves, func(m tagging.FileMove) bool { return m.SongID == "" })
		stays := plan.Songs - len(plan.Fits) - len(songs)
		if len(songs) == 0 && stays == 0 {
			continue
		}
		out.Stays += stays
		for _, st := range plan.Stays {
			if st.Reason == tagging.StaysMissing {
				out.Lacking++
			}
		}
		out.Libraries = append(out.Libraries, TidyLibrary{ID: lib.ID, Name: lib.Name, Files: len(songs), Stays: stays, Pattern: patternOf(lib)})
		for _, m := range songs {
			open = append(open, m.SongID)
		}
	}
	if !looked && refused != nil {
		return out, nil, refused
	}
	out.Open = len(open)
	if err := s.store.TidyFound(ctx, store.TidyNames, open); err != nil {
		return out, nil, err
	}
	if out.Right, err = s.store.TidyNamesRight(ctx, fits); err != nil {
		return out, nil, err
	}
	out.Fine = len(fits) - out.Right
	return out, open, nil
}

// tidyChange skips a step or takes it up again, or says that all are through:
// from then on only new music counts as new.
func (s *Server) tidyChange(r *http.Request, c *caller) (any, error) {
	var req struct {
		Step    string `json:"step"`
		Skip    bool   `json:"skip"`
		Through bool   `json:"through"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Step != "" {
		if !slices.Contains(tidyStepNames, req.Step) {
			return nil, badBody("no such step")
		}
		if err := s.store.SkipTidy(r.Context(), req.Step, req.Skip); err != nil {
			return nil, err
		}
	}
	if req.Through {
		if err := s.store.SetTidyThrough(r.Context()); err != nil {
			return nil, err
		}
	}
	return s.tidySteps(r, c)
}

// leaveAll leaves everything a step found as it is.
func (s *Server) leaveAll(ctx context.Context, step string) error {
	switch step {
	case store.TidySound:
		songs, err := s.store.SoundsToDecide(ctx)
		if err != nil {
			return err
		}
		return s.acceptSound(ctx, songs, true)
	case store.TidyTags:
		return s.store.LeaveAlbums(ctx)
	case store.TidyArtists:
		doubles, err := s.countDoubles(ctx)
		if err != nil {
			return err
		}
		return s.store.LeaveArtists(ctx, doubles)
	case store.TidyDuplicates:
		return s.store.KeepAllApart(ctx)
	}
	return badBody("no such step")
}

// tidyLeave leaves something a step found as it is, or brings it back. With
// `all` it is everything the step found, which only comes back one by one.
func (s *Server) tidyLeave(r *http.Request, c *caller) (any, error) {
	var req struct {
		Step  string `json:"step"`
		ID    string `json:"id"`
		Leave bool   `json:"leave"`
		All   bool   `json:"all"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.All {
		if !req.Leave {
			return nil, badBody("all can only be left")
		}
		if err := s.leaveAll(r.Context(), req.Step); err != nil {
			return nil, err
		}
		return s.tidySteps(r, c)
	}
	var err error
	switch req.Step {
	case store.TidySound:
		err = s.acceptSound(r.Context(), []string{req.ID}, req.Leave)
	case store.TidyTags, store.TidyArtists:
		if req.Step == store.TidyArtists && req.Leave {
			// Counted now: with too few of them the artist would soon be back.
			var doubles store.Doubles
			if doubles, err = s.countDoubles(r.Context()); err == nil {
				err = s.store.LeaveArtist(r.Context(), req.ID, doubles)
			}
			break
		}
		err = s.store.LeaveTidy(r.Context(), req.Step, req.ID, req.Leave)
	case store.TidyDuplicates:
		if req.Leave {
			err = s.store.KeepApart(r.Context(), req.ID)
		} else {
			err = s.store.TogetherAgain(r.Context(), req.ID)
		}
	default:
		return nil, badBody("no such step")
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, &Error{Status: http.StatusNotFound, Key: KeyGone}
	}
	if err != nil {
		return nil, err
	}
	return s.tidySteps(r, c)
}

// TidyLeft is something left as it is.
type TidyLeft struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Artist   string `json:"artist"`
	CoverArt string `json:"coverArt"`
	// AlbumID is that of a song.
	AlbumID string `json:"albumId"`
}

// tidyVersions lists TidySongs.Versions.
func (s *Server) tidyVersions(r *http.Request, _ *caller) (any, error) {
	items, err := s.store.OtherVersions(r.Context())
	return map[string]any{"songs": tidyLeftOf(items)}, err
}

func tidyLeftOf(items []store.LeftItem) []TidyLeft {
	out := []TidyLeft{}
	for _, item := range items {
		out = append(out, TidyLeft(item))
	}
	return out
}

func (s *Server) tidyLeft(r *http.Request, _ *caller) (any, error) {
	list, ok := map[string]func(context.Context) ([]store.LeftItem, error){
		store.TidySound: s.store.LeftSounds, store.TidyTags: s.store.LeftAlbums,
		store.TidyArtists: func(ctx context.Context) ([]store.LeftItem, error) {
			return s.store.LeftArtists(ctx, s.names.doublesNow())
		}, store.TidyDuplicates: s.store.LeftDuplicates,
	}[r.PathValue("step")]
	if !ok {
		return nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	}
	items, err := list(r.Context())
	return map[string]any{"left": tidyLeftOf(items)}, err
}
