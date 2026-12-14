package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
)

// MissingSong is one song in GET /library/v1/missing.
type MissingSong struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Title     string `json:"title"`
	Artist    string `json:"artist"`
	Album     string `json:"album"`
	LibraryID int64  `json:"libraryId"`
	Library   string `json:"library"`
	// Unix seconds.
	MissingSince int64 `json:"missingSince"`
	// Plays of it are still to be sent on; it cannot be removed till then.
	Waiting bool `json:"waiting"`
}

// MissingList is GET /library/v1/missing: a page and how many in all.
type MissingList struct {
	Total int `json:"total"`
	// Of Total, the songs that wait for their plays to be sent on.
	Waiting int           `json:"waiting"`
	Songs   []MissingSong `json:"songs"`
}

// MissingRemove is the body of POST /library/v1/missing/remove: the songs
// to remove, or with all every missing one (of a library, if given). All
// is never implied: no ids is no song.
type MissingRemove struct {
	IDs     []string `json:"ids"`
	All     bool     `json:"all"`
	Library int64    `json:"library"`
}

// MissingRemoved answers it.
type MissingRemoved struct {
	Removed int `json:"removed"`
	Waiting int `json:"waiting"`
}

const missingPage = 200

func (s *Server) missingList(r *http.Request, _ *caller) (any, error) {
	q := r.URL.Query()
	library, _ := strconv.ParseInt(q.Get("library"), 10, 64)
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 || limit > missingPage {
		limit = missingPage
	}
	songs, total, waiting, err := s.store.MissingSongs(r.Context(), library, max(offset, 0), limit)
	if err != nil {
		return nil, err
	}
	out := MissingList{Total: total, Waiting: waiting, Songs: make([]MissingSong, len(songs))}
	for i, m := range songs {
		out.Songs[i] = MissingSong{ID: m.ID, Path: m.Path, Title: m.Title, Artist: m.Artist, Album: m.Album,
			LibraryID: m.LibraryID, Library: m.Library, MissingSince: m.MissingSince, Waiting: m.Waiting}
	}
	return out, nil
}

// missingRemove forgets missing songs for good, never while a scan runs:
// it holds the songs it found by id and would write over the removal.
func (s *Server) missingRemove(r *http.Request, _ *caller) (any, error) {
	var req MissingRemove
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	var out MissingRemoved
	remove := func() (err error) {
		out.Removed, out.Waiting, err = s.store.RemoveMissing(r.Context(), req.IDs, req.All, req.Library)
		return err
	}
	var err error
	if s.setup.WhileIdle != nil {
		err = s.setup.WhileIdle(remove)
	} else {
		err = remove()
	}
	// A scan, or the duplicates resolver moving one of the songs: both
	// are over in a moment.
	if errors.Is(err, scanner.ErrBusy) || errors.Is(err, store.ErrMoving) {
		return nil, &Error{Status: http.StatusConflict, Key: KeyBusy}
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}
