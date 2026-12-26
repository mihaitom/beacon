package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/mihaitom/beacon/library/internal/sorting"
	"github.com/mihaitom/beacon/library/internal/store"
)

// The songs of an artist put onto the albums they belong on (sorting.Job).
// Administrators only.

const maxAlbumName = 200

// WithSorting gives the API the run, and the run the API's rules for writing
// into files.
func (s *Server) WithSorting(j *sorting.Job) *Server {
	s.sorting = j.WithRules(sorting.Rules{Guard: s.tagGuard, Busy: isBusy, Name: tagRefusalName})
	return s
}

// tagRefusalName is how a refusal to write tags is named to the app.
func tagRefusalName(err error) (key, detail string) {
	var refused *Error
	if errors.As(tagRefusal(err), &refused) {
		return refused.Key, refused.Detail
	}
	return KeyInternal, err.Error()
}

// sortingAnswer is the run after a request, all of it but for ?since=.
func (s *Server) sortingAnswer(r *http.Request, err error) (any, error) {
	switch {
	case errors.Is(err, sorting.ErrBusy):
		return nil, &Error{Status: http.StatusConflict, Key: KeyBusy}
	case errors.Is(err, sorting.ErrNothing):
		return nil, &Error{Status: http.StatusConflict, Key: KeyNothing}
	case errors.Is(err, sorting.ErrUnavailable):
		return nil, &Error{Status: http.StatusServiceUnavailable, Key: KeyNoMusicBrainz}
	case err != nil:
		return nil, err
	}
	run, err := s.sorting.Status(r.Context(), r.URL.Query().Get("since"))
	return map[string]any{"run": run}, err
}

func (s *Server) sortingStatus(r *http.Request, _ *caller) (any, error) {
	return s.sortingAnswer(r, nil)
}

func checkSortOptions(o *sorting.Options) error {
	if !slices.Contains([]string{"", "dissolve", "equal", "gather"}, o.Compilations) {
		return badBody("no such way with compilations")
	}
	if o.Alone = strings.TrimSpace(o.Alone); len(o.Alone) > maxAlbumName {
		return badBody("the album's name is too long")
	}
	return nil
}

func (s *Server) sortingStart(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Artist  string          `json:"artist"`
		Options sorting.Options `json:"options"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if err := checkSortOptions(&req.Options); err != nil {
		return nil, err
	}
	name, err := s.store.ArtistName(r.Context(), req.Artist)
	if errors.Is(err, store.ErrNotFound) {
		return nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	}
	if err != nil {
		return nil, err
	}
	return s.sortingAnswer(r, s.sorting.Start(r.Context(), req.Artist, name, req.Options))
}

func (s *Server) sortingOptions(r *http.Request, _ *caller) (any, error) {
	var o sorting.Options
	if err := decode(r, &o); err != nil {
		return nil, err
	}
	if err := checkSortOptions(&o); err != nil {
		return nil, err
	}
	return s.sortingAnswer(r, s.sorting.SetOptions(r.Context(), o))
}

func (s *Server) sortingChoose(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Songs  []string `json:"songs"`
		Choice string   `json:"choice"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if !slices.Contains([]string{"", sorting.Skip, sorting.Take}, req.Choice) {
		return nil, badBody("no such choice")
	}
	return s.sortingAnswer(r, s.sorting.Choose(r.Context(), req.Songs, req.Choice))
}

func (s *Server) sortingStop(r *http.Request, _ *caller) (any, error) {
	return s.sortingAnswer(r, s.sorting.Stop(r.Context()))
}

func (s *Server) sortingResume(r *http.Request, _ *caller) (any, error) {
	return s.sortingAnswer(r, s.sorting.Resume(r.Context()))
}

func (s *Server) sortingWrite(r *http.Request, _ *caller) (any, error) {
	return s.sortingAnswer(r, s.sortedThen(r, s.sorting.Write, true))
}

func (s *Server) sortingUndo(r *http.Request, _ *caller) (any, error) {
	return s.sortingAnswer(r, s.sortedThen(r, s.sorting.Undo, false))
}

// sortedThen writes or takes back, and tells the steps (tidySteps) that the
// artist is sorted or no longer is.
func (s *Server) sortedThen(r *http.Request, do func(context.Context) error, sorted bool) error {
	run, err := s.sorting.Status(r.Context(), "")
	if err != nil {
		return err
	}
	if err := do(r.Context()); err != nil || run == nil {
		return err
	}
	return s.store.ArtistSorted(r.Context(), run.ArtistID, sorted)
}

func (s *Server) sortingDiscard(r *http.Request, _ *caller) (any, error) {
	return s.sortingAnswer(r, s.sorting.Discard(r.Context()))
}
