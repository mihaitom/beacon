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
	// namesRetry is how long a failed look at the files' names holds.
	namesRetry = time.Minute
)

// TidyStep is a step's numbers.
type TidyStep struct {
	Right int `json:"right"`
	Fine  int `json:"fine"`
	Open  int `json:"open"`
	Left  int `json:"left"`
	// Fresh are those of Open that came with new music.
	Fresh int `json:"fresh"`
}

// TidySongs is the step for songs that sound like another one.
type TidySongs struct {
	TidyStep
	Unheard int         `json:"unheard"`
	Finds   []OtherSong `json:"finds"`
}

// TidyAlbums is the step for incomplete tags.
type TidyAlbums struct {
	TidyStep
	Finds []AlbumGap `json:"finds"`
}

// TidyArtist is an artist whose songs are scattered over many albums.
type TidyArtist struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	CoverArt string `json:"coverArt"`
	Albums   int    `json:"albums"`
	Single   int    `json:"single"` // with one song each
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
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Files int    `json:"files"`
}

// TidyNames is the step for renaming. Looking takes a while: Counting says
// that the numbers are older ones, or none with Known false.
type TidyNames struct {
	TidyStep
	Known     bool          `json:"known"`
	Counting  bool          `json:"counting"`
	Failure   string        `json:"failure"` // a tagging key
	Libraries []TidyLibrary `json:"libraries"`
	Examples  []PathMove    `json:"examples"`
	Pattern   string        `json:"pattern"` // of the first of the libraries
}

func tidyArtistsOf(all []store.ScatteredArtist) []TidyArtist {
	out := []TidyArtist{}
	for _, a := range all {
		out = append(out, TidyArtist{ID: a.ID, Name: a.Name, CoverArt: a.CoverArt, Albums: a.Albums, Single: a.Single})
	}
	return out
}

// tidyArtistsNamed is GET /tagging/steps/artists?q=: any artist can be sorted.
func (s *Server) tidyArtistsNamed(r *http.Request, _ *caller) (any, error) {
	found, err := s.store.ArtistsNamed(r.Context(), strings.Fields(tags.Fold(r.URL.Query().Get("q"))), tidyNamed)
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

	heard, unheard, err := s.store.TidySoundCount(ctx)
	if err != nil {
		return nil, err
	}
	others, err := s.store.OtherSongs(ctx, tidyFinds)
	if err != nil {
		return nil, err
	}
	sound := TidySongs{tidyStep(heard), unheard, []OtherSong{}}
	for _, song := range others {
		sound.Finds = append(sound.Finds, OtherSong(song))
	}

	count, gaps, err := s.store.TidyTagsCount(ctx, through)
	if err != nil {
		return nil, err
	}
	albums := TidyAlbums{tidyStep(count), []AlbumGap{}}
	for _, a := range page(gaps, 0, tidyFinds) {
		albums.Finds = append(albums.Finds, AlbumGap{ID: a.ID, Name: a.Name, Artist: a.Artist, CoverArt: a.CoverArt, Lacks: a.Lacks})
	}

	count, scattered, err := s.store.TidyArtistsCount(ctx)
	if err != nil {
		return nil, err
	}
	artists := TidyArtists{tidyStep(count), tidyArtistsOf(page(scattered, 0, tidyFinds))}

	count, err = s.store.TidyDuplicatesCount(ctx)
	if err != nil {
		return nil, err
	}
	at, _, err := s.store.DuplicateSearchedAt(ctx)
	if err != nil {
		return nil, err
	}

	names, err := s.tidyNames(ctx, through)
	if err != nil {
		return nil, err
	}
	return map[string]any{"through": through, "fresh": fresh, "skipped": skipped, "sound": sound, "tags": albums,
		"artists": artists, "duplicates": TidyDuplicates{tidyStep(count), !at.IsZero()}, "names": names}, nil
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
}

func (s *Server) tidyNames(ctx context.Context, through int64) (TidyNames, error) {
	state, err := s.store.NamesState(ctx)
	if err != nil {
		return TidyNames{}, err
	}
	s.writing.Lock()
	writing := s.tagsWriting
	s.writing.Unlock()

	n := &s.names
	n.mu.Lock()
	failed := n.found.Failure != "" && time.Since(n.at) > namesRetry
	if !n.running && !writing && (n.state != state || failed) {
		n.running = true
		go s.countNames(state)
	}
	out, open := n.found, n.open
	out.Counting = n.running || n.state != state
	n.mu.Unlock()
	if out.Libraries == nil {
		out.Libraries, out.Examples = []TidyLibrary{}, []PathMove{}
	}
	out.Fresh, err = s.store.FreshSongs(ctx, open, through)
	return out, err
}

func (s *Server) countNames(state string) {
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
	out := TidyNames{Known: true, Libraries: []TidyLibrary{}, Examples: []PathMove{}}
	libs, err := s.store.Libraries(ctx)
	if err != nil {
		return out, nil, err
	}
	var open []string
	var refused error
	looked := false
	for _, lib := range libs {
		plan, err := s.tagging.PreviewPaths(ctx, tagging.Naming{LibraryID: lib.ID})
		if err != nil {
			refused = errors.Join(refused, err)
			continue
		}
		looked = true
		out.Fine += plan.Right
		songs := slices.DeleteFunc(plan.Moves, func(m tagging.FileMove) bool { return m.SongID == "" })
		if len(songs) == 0 {
			continue
		}
		if len(out.Libraries) == 0 {
			out.Pattern = patternOf(lib)
			// From all over the library, for them to be different ones.
			for i := range min(len(songs), tidyFinds) {
				out.Examples = append(out.Examples, pathMoveOf(songs[i*len(songs)/min(len(songs), tidyFinds)]))
			}
		}
		out.Libraries = append(out.Libraries, TidyLibrary{ID: lib.ID, Name: lib.Name, Files: len(songs)})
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
	if out.Right, err = s.store.TidyNamesRight(ctx, open); err != nil {
		return out, nil, err
	}
	out.Fine = max(0, out.Fine-out.Right)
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

// tidyLeave leaves something a step found as it is, or brings it back.
func (s *Server) tidyLeave(r *http.Request, c *caller) (any, error) {
	var req struct {
		Step  string `json:"step"`
		ID    string `json:"id"`
		Leave bool   `json:"leave"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	var err error
	switch req.Step {
	case store.TidySound:
		err = s.store.AcceptSound(r.Context(), []string{req.ID}, req.Leave)
	case store.TidyTags, store.TidyArtists:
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
}

func (s *Server) tidyLeft(r *http.Request, _ *caller) (any, error) {
	list, ok := map[string]func(context.Context) ([]store.LeftItem, error){
		store.TidySound: s.store.LeftSounds, store.TidyTags: s.store.LeftAlbums,
		store.TidyArtists: s.store.LeftArtists, store.TidyDuplicates: s.store.LeftDuplicates,
	}[r.PathValue("step")]
	if !ok {
		return nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	}
	items, err := list(r.Context())
	left := []TidyLeft{}
	for _, item := range items {
		left = append(left, TidyLeft(item))
	}
	return map[string]any{"left": left}, err
}
