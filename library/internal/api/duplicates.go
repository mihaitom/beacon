package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/trash"
)

// The keys of a refused decision.
const (
	KeyGone        = "gone"
	KeyNotInGroup  = "not_in_group"
	KeyChanged     = "changed"
	KeyMoveFailed  = "move_failed"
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
}

func (s *Server) duplicateSearch(*http.Request, *caller) (any, error) {
	st := s.duplicates.Status()
	return DuplicateSearch{Running: st.Running, Phase: st.Phase, Done: st.Done, Total: st.Total,
		Error: st.Err, Started: timeOrNil(st.Started), Finished: timeOrNil(st.Finished)}, nil
}

func (s *Server) duplicateSearchStart(r *http.Request, c *caller) (any, error) {
	if err := s.duplicates.Start(s.ctx); errors.Is(err, duplicates.ErrRunning) {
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
	Total      int        `json:"total"`
	// Whether songs were kept apart, which DELETE /duplicates/apart undoes.
	Apart  bool             `json:"apart"`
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
}

func copyOf(d store.DuplicateSong) DuplicateCopy {
	return DuplicateCopy{ID: d.ID, LibraryID: d.LibraryID, Library: d.LibraryName, Path: d.Path, Suffix: d.Suffix,
		Bitrate: d.Bitrate, SampleRate: d.SampleRate, BitDepth: d.BitDepth, Size: d.Size,
		Duration: d.Duration, Title: d.Title, Artist: d.Artist, Album: d.Album, AlbumID: d.AlbumID,
		Favourites: d.Favourites, Ratings: d.Ratings, Plays: d.Plays, Playlists: d.Playlists}
}

func (s *Server) duplicateList(r *http.Request, _ *caller) (any, error) {
	q := r.URL.Query()
	f := store.DuplicateFilter{Kind: q.Get("kind"), Words: strings.Fields(q.Get("q")), Limit: duplicatesPage}
	switch f.Kind {
	case "", duplicates.KindExact, duplicates.KindAudio, duplicates.KindTags:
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
	at, err := s.store.DuplicateSearchedAt(r.Context())
	if err != nil {
		return nil, err
	}
	apart, err := s.store.AnyApart(r.Context())
	if err != nil {
		return nil, err
	}
	files, earliest, err := s.store.TrashSummary(r.Context(), store.TrashDuplicate)
	if err != nil {
		return nil, err
	}
	out := DuplicateList{SearchedAt: timeOrNil(at), Total: listing.Total, Apart: apart,
		Groups: []DuplicateGroup{}, Trash: TrashWaiting{Files: files}}
	if files > 0 {
		out.Trash.NextAt = earliest + int64(trash.Kept/time.Second)
	}
	for _, g := range listing.Groups {
		group := DuplicateGroup{ID: g.ID, Kind: g.Kind, Suggested: g.Suggested, Songs: []DuplicateCopy{}}
		for _, d := range g.Songs {
			group.Songs = append(group.Songs, copyOf(d))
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
	// Measuring writes into files that are about to move.
	if s.measure.Status().Running {
		return nil, &Error{Status: http.StatusConflict, Key: KeyBusy}
	}
	whileIdle := s.setup.WhileIdle
	if whileIdle == nil {
		whileIdle = func(f func() error) error { return f() }
	}
	res, err := s.duplicates.Resolve(r.Context(), r.PathValue("id"), req.Keep, whileIdle)
	switch {
	case errors.Is(err, scanner.ErrBusy):
		return nil, &Error{Status: http.StatusConflict, Key: KeyBusy}
	case errors.Is(err, duplicates.ErrRunning):
		return nil, &Error{Status: http.StatusConflict, Key: KeyRunning}
	case errors.Is(err, duplicates.ErrGone):
		return nil, &Error{Status: http.StatusNotFound, Key: KeyGone}
	case errors.Is(err, duplicates.ErrNotInGroup):
		return nil, &Error{Status: http.StatusBadRequest, Key: KeyNotInGroup}
	case errors.Is(err, duplicates.ErrChanged):
		return nil, &Error{Status: http.StatusConflict, Key: KeyChanged, Detail: err.Error()}
	case errors.Is(err, duplicates.ErrMove):
		return nil, &Error{Status: http.StatusConflict, Key: KeyMoveFailed, Detail: err.Error()}
	case err != nil:
		return nil, err
	}
	// The albums the moved songs leave are regrouped by a scan, once the
	// decisions stop: a scan right away would refuse the next one.
	s.scanSoon()
	return ResolveAnswer{Kept: copyOf(res.Kept), Moved: res.Moved}, nil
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
