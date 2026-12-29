package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/trash"
)

// The keys of a refused decision.
const (
	KeyGone        = "gone"
	KeyNotInGroup  = "not_in_group"
	KeyChanged     = "changed"
	KeyMoveFailed  = "move_failed"
	KeyApart       = "libraries_apart"
	duplicatesPage = 20
	maxPage        = 100
)

// WithDuplicates gives the API the duplicate search.
func (s *Server) WithDuplicates(j *duplicates.Job) *Server {
	s.duplicates = j
	return s
}

// DuplicateSearch is GET /duplicates/search: the running search, or the
// last one.
type DuplicateSearch struct {
	Running  bool       `json:"running"`
	Phase    string     `json:"phase"`
	Done     int        `json:"done"`
	Total    int        `json:"total"`
	Error    string     `json:"error,omitempty"`
	Started  *time.Time `json:"started"`
	Finished *time.Time `json:"finished"`
	// Searched within each library: the one being searched, of how many.
	Part  int `json:"part"`
	Parts int `json:"parts"`
}

func (s *Server) duplicateSearch(*http.Request, *caller) (any, error) {
	st := s.duplicates.Status()
	return DuplicateSearch{Running: st.Running, Phase: st.Phase, Done: st.Done, Total: st.Total,
		Error: st.Err, Started: timeOrNil(st.Started), Finished: timeOrNil(st.Finished),
		Part: st.Part, Parts: st.Parts}, nil
}

// SearchScope is what a search takes in: the libraries by id, all of them
// when empty, and whether copies were compared only within each one, which is
// a setting (store.LibrariesApart) and not up to who starts one.
type SearchScope struct {
	Libraries []int64 `json:"libraries"`
	Within    bool    `json:"within"`
	// In a listing: the last search took in every library. Libraries
	// empty without it: the ones it took in were deleted since.
	All bool `json:"all"`
}

// duplicateSearchStart starts a search of what the body asks for; without
// a body, of every library.
func (s *Server) duplicateSearchStart(r *http.Request, c *caller) (any, error) {
	var scope SearchScope
	if r.ContentLength != 0 {
		if err := decode(r, &scope); err != nil {
			return nil, err
		}
	}
	known, err := s.store.Libraries(r.Context())
	if err != nil {
		return nil, err
	}
	ids := map[int64]bool{}
	for _, l := range known {
		ids[l.ID] = true
	}
	picked := []int64{}
	for _, id := range scope.Libraries {
		if !ids[id] {
			return nil, badBody("unknown library")
		}
		if !slices.Contains(picked, id) {
			picked = append(picked, id)
		}
	}
	// All of them picked is all of them, libraries added later included.
	if len(picked) == len(known) {
		picked = []int64{}
	}
	// Within a single library is no choice.
	within := s.store.LibrariesApart(r.Context()) && (len(picked) > 1 || (len(picked) == 0 && len(known) > 1))
	if err := s.duplicates.Start(s.ctx, store.DuplicateScope{Libraries: picked, Within: within}); errors.Is(err, duplicates.ErrRunning) {
		return nil, &Error{Status: http.StatusConflict, Key: KeyRunning}
	}
	return s.duplicateSearch(r, c)
}

func (s *Server) duplicateSearchStop(r *http.Request, c *caller) (any, error) {
	s.duplicates.Stop()
	return s.duplicateSearch(r, c)
}

// DuplicateList is GET /duplicates: a page of the last search's groups.
type DuplicateList struct {
	// When the last search ended; null before the first.
	SearchedAt *time.Time `json:"searchedAt"`
	// What the last search took in, which the next one starts from.
	Scope SearchScope `json:"scope"`
	Total int         `json:"total"`
	// Whether songs were kept apart, which DELETE /duplicates/apart undoes.
	Apart bool `json:"apart"`
	// Hidden: a new search would find duplicates the last one has only
	// together with copies of other libraries (store.HiddenDuplicates).
	Hidden bool             `json:"hidden"`
	Groups []DuplicateGroup `json:"groups"`
	// The copies moved into the duplicates folders and still there.
	Trash TrashWaiting `json:"trash"`
}

// TrashWaiting is how many files of a kind wait to be deleted, and when
// the first of them goes (Unix seconds, 0 with none).
type TrashWaiting struct {
	Files  int   `json:"files"`
	NextAt int64 `json:"nextAt"`
}

// DuplicateGroup is one group; songs[0] is not necessarily the one
// suggested, which suggested names.
type DuplicateGroup struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	Suggested string          `json:"suggested"`
	Songs     []DuplicateCopy `json:"songs"`
}

// DuplicateCopy is a copy with what the accounts keep about it.
type DuplicateCopy struct {
	ID         string  `json:"id"`
	LibraryID  int64   `json:"libraryId"`
	Library    string  `json:"library"`
	Path       string  `json:"path"`
	Suffix     string  `json:"suffix"`
	Bitrate    int     `json:"bitrate"`
	SampleRate int     `json:"sampleRate"`
	BitDepth   int     `json:"bitDepth"`
	Size       int64   `json:"size"`
	Duration   float64 `json:"duration"`
	Title      string  `json:"title"`
	Artist     string  `json:"artist"`
	Album      string  `json:"album"`
	AlbumID    string  `json:"albumId"`
	Favourites int     `json:"favourites"`
	Ratings    int     `json:"ratings"`
	Plays      int     `json:"plays"`
	Playlists  int     `json:"playlists"`
	// The accounts that see another copy of the group but not this one:
	// kept, it takes what they had on the others out of their reach. In
	// a group listing only.
	LosingIfKept []string `json:"losingIfKept"`
	// Damaged (tagwrite.ErrBroken), so not the one to keep. In a group
	// listing only.
	Damaged bool `json:"damaged"`
	// It sounds like another song than its tags name.
	Misnamed bool `json:"misnamed"`
}

func copyOf(d store.DuplicateSong) DuplicateCopy {
	return DuplicateCopy{LosingIfKept: []string{}, ID: d.ID, LibraryID: d.LibraryID, Library: d.LibraryName, Path: d.Path, Suffix: d.Suffix,
		Bitrate: d.Bitrate, SampleRate: d.SampleRate, BitDepth: d.BitDepth, Size: d.Size,
		Duration: d.Duration, Title: d.Title, Artist: d.Artist, Album: d.Album, AlbumID: d.AlbumID,
		Favourites: d.Favourites, Ratings: d.Ratings, Plays: d.Plays, Playlists: d.Playlists, Misnamed: d.Misnamed}
}

func (s *Server) duplicateList(r *http.Request, _ *caller) (any, error) {
	q := r.URL.Query()
	f := store.DuplicateFilter{Kind: q.Get("kind"), Words: strings.Fields(q.Get("q")), Limit: duplicatesPage}
	if v := q.Get("library"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id < 0 {
			return nil, badBody("bad library")
		}
		f.Library = id
	}
	switch f.Kind {
	case "", duplicates.KindExact, duplicates.KindAudio, duplicates.KindTags, duplicates.KindSound:
	default:
		return nil, badBody("unknown kind")
	}
	for name, dst := range map[string]*int{"offset": &f.Offset, "limit": &f.Limit} {
		if v := q.Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return nil, badBody("bad " + name)
			}
			*dst = n
		}
	}
	f.Limit = min(max(f.Limit, 1), maxPage)
	listing, err := s.store.Duplicates(r.Context(), f)
	if err != nil {
		return nil, err
	}
	at, scope, err := s.store.DuplicateSearchedAt(r.Context())
	if err != nil {
		return nil, err
	}
	apart, err := s.store.AnyApart(r.Context())
	if err != nil {
		return nil, err
	}
	hidden, err := s.store.HiddenDuplicates(r.Context())
	if err != nil {
		return nil, err
	}
	files, earliest, err := s.store.TrashSummary(r.Context(), store.TrashDuplicate)
	if err != nil {
		return nil, err
	}
	out := DuplicateList{SearchedAt: timeOrNil(at), Scope: SearchScope{Libraries: scope.Libraries, Within: scope.Within, All: scope.All},
		Total: listing.Total, Apart: apart, Hidden: hidden,
		Groups: []DuplicateGroup{}, Trash: TrashWaiting{Files: files}}
	if files > 0 {
		out.Trash.NextAt = earliest + int64(trash.Kept/time.Second)
	}
	if out.Scope.Libraries == nil {
		out.Scope.Libraries = []int64{}
	}
	reach := reachCache{store: s.store, known: map[[2]int64][]string{}}
	for _, g := range listing.Groups {
		group := DuplicateGroup{ID: g.ID, Kind: g.Kind, Suggested: g.Suggested, Songs: []DuplicateCopy{}}
		for _, d := range g.Songs {
			c := copyOf(d)
			c.Damaged = tagwrite.Broken(ondisk.Path(d.LibraryPath, d.Path))
			group.Songs = append(group.Songs, c)
		}
		for i, kept := range group.Songs {
			for _, other := range group.Songs {
				names, err := reach.losing(r.Context(), other.LibraryID, kept.LibraryID)
				if err != nil {
					return nil, err
				}
				for _, n := range names {
					if !slices.Contains(group.Songs[i].LosingIfKept, n) {
						group.Songs[i].LosingIfKept = append(group.Songs[i].LosingIfKept, n)
					}
				}
			}
			slices.SortFunc(group.Songs[i].LosingIfKept, func(a, b string) int {
				return strings.Compare(strings.ToLower(a), strings.ToLower(b))
			})
		}
		out.Groups = append(out.Groups, group)
	}
	return out, nil
}

// ResolveRequest is POST /duplicates/{id}/resolve.
type ResolveRequest struct {
	Keep string `json:"keep"`
}

// ResolveAnswer says what went where: connect carries its own play history
// from moved to kept.
type ResolveAnswer struct {
	Kept  DuplicateCopy `json:"kept"`
	Moved []string      `json:"moved"`
}

func (s *Server) duplicateResolve(r *http.Request, _ *caller) (any, error) {
	var req ResolveRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Keep == "" {
		return nil, badBody("keep is missing")
	}
	group := r.PathValue("id")
	return s.resolved(r, func(whileIdle func(func() error) error) (duplicates.Resolved, error) {
		return s.duplicates.Resolve(s.ctx, group, req.Keep, whileIdle)
	})
}

// KeepRequest is POST /duplicates/keep.
type KeepRequest struct {
	Keep string `json:"keep"`
	Drop string `json:"drop"`
}

// duplicateKeep keeps one of two songs that are the same whatever their tags
// say, which no search has to have found.
func (s *Server) duplicateKeep(r *http.Request, _ *caller) (any, error) {
	var req KeepRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Keep == "" || req.Drop == "" || req.Keep == req.Drop {
		return nil, badBody("two songs are needed")
	}
	return s.resolved(r, func(whileIdle func(func() error) error) (duplicates.Resolved, error) {
		return s.duplicates.KeepOneOf(s.ctx, req.Keep, req.Drop, whileIdle)
	})
}

// resolved makes a decision and answers what it did, or why it could not.
func (s *Server) resolved(r *http.Request, decide func(whileIdle func(func() error) error) (duplicates.Resolved, error)) (any, error) {
	return s.inTurn(r, s.fileGuard, resolveRefusal, func(_ context.Context, guard tagging.Guard) (any, error) {
		res, err := decide(guard)
		if err != nil {
			return nil, err
		}
		// The albums the moved songs leave are regrouped by a scan, once the
		// decisions stop: a scan right away would hold up the next one.
		s.scanSoon()
		return ResolveAnswer{Kept: copyOf(res.Kept), Moved: res.Moved}, nil
	})
}

func resolveRefusal(err error) error {
	switch {
	case errors.Is(err, scanner.ErrBusy):
		return &Error{Status: http.StatusConflict, Key: KeyBusy}
	case errors.Is(err, duplicates.ErrRunning):
		return &Error{Status: http.StatusConflict, Key: KeyRunning}
	case errors.Is(err, duplicates.ErrGone):
		return &Error{Status: http.StatusNotFound, Key: KeyGone}
	case errors.Is(err, duplicates.ErrNotInGroup):
		return &Error{Status: http.StatusBadRequest, Key: KeyNotInGroup}
	case errors.Is(err, duplicates.ErrApart):
		return &Error{Status: http.StatusConflict, Key: KeyApart}
	case errors.Is(err, duplicates.ErrChanged):
		return &Error{Status: http.StatusConflict, Key: KeyChanged, Detail: err.Error()}
	case errors.Is(err, duplicates.ErrMove):
		return &Error{Status: http.StatusConflict, Key: KeyMoveFailed, Detail: err.Error()}
	}
	return err
}

// Resolution is a decision whose plays connect has yet to carry: the
// moved songs' plays become the kept one's, its tags with them.
type Resolution struct {
	ID          string   `json:"id"`
	KeptID      string   `json:"keptId"`
	KeptAlbumID string   `json:"keptAlbumId"`
	Title       string   `json:"title"`
	Artist      string   `json:"artist"`
	Album       string   `json:"album"`
	Duration    float64  `json:"duration"`
	CoverArtID  string   `json:"coverArtId"`
	ArtistID    string   `json:"artistId"`
	Genre       string   `json:"genre"`
	Moved       []string `json:"moved"`
}

func (s *Server) duplicateResolutions(r *http.Request, _ *caller) (any, error) {
	rs, err := s.store.DuplicateResolutions(r.Context())
	if err != nil {
		return nil, err
	}
	out := []Resolution{}
	for _, x := range rs {
		out = append(out, Resolution{ID: x.ID, KeptID: x.KeptID, KeptAlbumID: x.KeptAlbumID, Title: x.Title,
			Artist: x.Artist, Album: x.Album, Duration: x.Duration, CoverArtID: x.CoverArtID, ArtistID: x.ArtistID,
			Genre: x.Genre, Moved: x.Moved})
	}
	return out, nil
}

func (s *Server) duplicateResolutionDone(r *http.Request, _ *caller) (any, error) {
	err := s.store.AcknowledgeDuplicateResolution(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		return nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	}
	if err != nil {
		return nil, err
	}
	return map[string]bool{"done": true}, nil
}

// duplicateApart is POST /duplicates/{id}/apart: the group's copies are not
// duplicates. Nothing moves, so it needs no quiet library.
func (s *Server) duplicateApart(r *http.Request, _ *caller) (any, error) {
	err := s.store.KeepApart(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		return nil, &Error{Status: http.StatusNotFound, Key: KeyGone}
	}
	if err != nil {
		return nil, err
	}
	return map[string]bool{"done": true}, nil
}

// duplicateApartForget is DELETE /duplicates/apart: the next search finds
// every group again.
func (s *Server) duplicateApartForget(r *http.Request, _ *caller) (any, error) {
	if err := s.store.ForgetApart(r.Context()); err != nil {
		return nil, err
	}
	return map[string]bool{"done": true}, nil
}

// reachCache answers LosingReach once per pair of libraries in a listing.
type reachCache struct {
	store *store.Store
	known map[[2]int64][]string
}

func (c reachCache) losing(ctx context.Context, from, to int64) ([]string, error) {
	key := [2]int64{from, to}
	if names, ok := c.known[key]; ok {
		return names, nil
	}
	names, err := c.store.LosingReach(ctx, from, to)
	if err != nil {
		return nil, err
	}
	c.known[key] = names
	return names, nil
}
