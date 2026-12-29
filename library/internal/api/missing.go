package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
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
	Size      int64  `json:"size"`
	// Unix seconds.
	MissingSince int64 `json:"missingSince"`
	// Plays of it are still to be sent on; it cannot be removed till then.
	Waiting bool `json:"waiting"`
	Held
}

// Held is what the accounts keep about a song, or songs, over all of them.
type Held struct {
	Favourites int `json:"favourites"`
	Ratings    int `json:"ratings"`
	Plays      int `json:"plays"`
	Playlists  int `json:"playlists"`
}

func heldOf(h store.Held) Held {
	return Held{Favourites: h.Favourites, Ratings: h.Ratings, Plays: h.Plays, Playlists: h.Playlists}
}

// MissingList is GET /library/v1/missing: a page and how many in all.
type MissingList struct {
	Total int `json:"total"`
	// Of Total, the songs that wait for their plays to be sent on.
	Waiting int `json:"waiting"`
	// What removing all of them would take along, the waiting ones left out.
	Removable Held `json:"removable"`
	// State stands for all of them, for MissingRemove.
	State string        `json:"state"`
	Songs []MissingSong `json:"songs"`
}

// MissingRemove is the body of POST /library/v1/missing/remove: the songs
// to remove, or with all every missing one (of a library, if given). All
// is never implied: no ids is no song.
type MissingRemove struct {
	IDs     []string `json:"ids"`
	All     bool     `json:"all"`
	Library int64    `json:"library"`
	// State, with all, is the list's that was agreed to.
	State string `json:"state"`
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
	// First: a song missed in between then has the removal refused, and not
	// go unseen.
	all, err := s.store.MissingIDs(r.Context(), library)
	if err != nil {
		return nil, err
	}
	page, err := s.store.MissingSongs(r.Context(), library, max(offset, 0), limit)
	if err != nil {
		return nil, err
	}
	out := MissingList{Total: page.Total, Waiting: page.Waiting, Removable: heldOf(page.Removable),
		State: stateOf(all),
		Songs: make([]MissingSong, len(page.Songs))}
	for i, m := range page.Songs {
		out.Songs[i] = MissingSong{ID: m.ID, Path: m.Path, Title: m.Title, Artist: m.Artist, Album: m.Album,
			LibraryID: m.LibraryID, Library: m.Library, Size: m.Size, MissingSince: m.MissingSince,
			Waiting: m.Waiting, Held: heldOf(m.Held)}
	}
	return out, nil
}

// missingRemove forgets missing songs for good, never while a scan runs:
// it holds the songs it found by id and would write over the removal. All of
// them are those missing when it is asked for, never what the scan it waits
// for finds gone.
func (s *Server) missingRemove(r *http.Request, _ *caller) (any, error) {
	var req MissingRemove
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	ids := req.IDs
	settle := func() (err error) {
		if !req.All {
			return nil
		}
		if ids, err = s.store.MissingIDs(s.ctx, req.Library); err != nil {
			return err
		}
		return stillAgreed(req.State, ids)
	}
	return s.settledInTurn(r, s.whileIdle, missingRefusal, settle, func(_ context.Context, guard tagging.Guard) (any, error) {
		var out MissingRemoved
		err := guard(func() (err error) {
			out.Removed, out.Waiting, err = s.store.RemoveMissing(s.ctx, ids, false, req.Library)
			return err
		})
		return out, err
	})
}

func missingRefusal(err error) error {
	switch {
	case isBusy(err):
		return &Error{Status: http.StatusConflict, Key: KeyBusy}
	case errors.Is(err, store.ErrNotFound):
		return &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	case errors.Is(err, store.ErrSuccessorGone):
		return &Error{Status: http.StatusConflict, Key: KeySuccessorGone}
	}
	return err
}

// Successor is a present song offered to take a missing one's place.
type Successor struct {
	DuplicateCopy
	// Why it is suggested; "" for one found by words.
	Reason string `json:"reason"`
	// The accounts that see the missing song but not this one: what they
	// kept of it goes out of their reach.
	LosingReach []string `json:"losingReach"`
}

// Successors is GET /missing/{id}/successors: without q the songs
// suggested, best first; with q the present songs its words find.
type Successors struct {
	Songs []Successor `json:"songs"`
}

const maxSuccessorsFound = 20

func (s *Server) missingSuccessors(r *http.Request, _ *caller) (any, error) {
	ctx := r.Context()
	missing, _, err := s.store.MissingCandidate(ctx, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		return nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	}
	if err != nil {
		return nil, err
	}
	var songs []store.DuplicateSong
	reasons := map[string]string{}
	if words := strings.Fields(r.URL.Query().Get("q")); len(words) > 0 {
		if songs, err = s.store.FindPresentSongs(ctx, words, maxSuccessorsFound); err != nil {
			return nil, err
		}
	} else if s.duplicates != nil {
		suggested, err := s.duplicates.Successors(ctx, missing.ID)
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(suggested))
		for i, x := range suggested {
			ids[i] = x.ID
			reasons[x.ID] = x.Reason
		}
		if songs, err = s.store.PresentSongs(ctx, ids); err != nil {
			return nil, err
		}
	}
	out := Successors{Songs: []Successor{}}
	for _, d := range songs {
		losing, err := s.store.LosingReach(ctx, missing.LibraryID, d.LibraryID)
		if err != nil {
			return nil, err
		}
		out.Songs = append(out.Songs, Successor{DuplicateCopy: copyOf(d), Reason: reasons[d.ID], LosingReach: losing})
	}
	return out, nil
}

// TakeOverRequest is POST /missing/{id}/successor.
type TakeOverRequest struct {
	Song string `json:"song"`
}

// KeySuccessorGone: the song picked is not there any more.
const KeySuccessorGone = "successor_gone"

// missingTakeOver hands a missing song's history to a present song and
// removes it: never beside a scan, an album being measured, a duplicate
// search or another decision. It answers as a resolve does, so connect
// carries its plays the same way.
func (s *Server) missingTakeOver(r *http.Request, _ *caller) (any, error) {
	var req TakeOverRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Song == "" {
		return nil, badBody("song is missing")
	}
	missingID := r.PathValue("id")
	return s.inTurn(r, s.tagGuard, missingRefusal, func(_ context.Context, guard tagging.Guard) (any, error) {
		var kept store.DuplicateSong
		err := guard(func() error {
			found, err := s.store.PresentSongs(s.ctx, []string{req.Song})
			if err != nil {
				return err
			}
			if len(found) == 0 {
				return store.ErrSuccessorGone
			}
			kept = found[0]
			return s.store.TakeOver(s.ctx, missingID, kept)
		})
		if err != nil {
			return nil, err
		}
		return ResolveAnswer{Kept: copyOf(kept), Moved: []string{missingID}}, nil
	})
}

// decide runs a change to songs and their files alone: as a decision of
// the duplicates job (none beside it, no search), with no scan going.
func (s *Server) decide(f func() error) error {
	if s.duplicates == nil {
		return s.whileIdle(f)
	}
	return s.duplicates.Decide(func() error { return s.whileIdle(f) })
}

// whileIdle runs a change with no scan going.
func (s *Server) whileIdle(f func() error) error {
	change := func() error {
		s.changing.Add(1)
		defer s.changing.Add(-1)
		// At an album's files, measuring has writes of its own under way. A
		// change they are in the way of is refused then (measure.Aside).
		if s.setup.Settle != nil && !s.measure.Status().AtFiles {
			_ = s.measure.Aside(func() error { s.setup.Settle(); return nil })
		}
		return f()
	}
	if s.setup.WhileIdle == nil {
		return change()
	}
	return s.setup.WhileIdle(change)
}

// fileGuard is whileIdle with no album being measured: for a change to
// files that is a decision already, or needs to be none.
func (s *Server) fileGuard(f func() error) error {
	return s.whileIdle(func() error { return s.measure.Aside(f) })
}

// isBusy is a refusal of decide, or of a change that found a song being
// moved: all over in a moment.
func isBusy(err error) bool {
	return errors.Is(err, scanner.ErrBusy) || errors.Is(err, store.ErrMoving) || errors.Is(err, duplicates.ErrRunning)
}
