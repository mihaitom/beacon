package api

import (
	"errors"
	"net/http"
	"slices"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagbulk"
)

// Many albums of the library matched and tagged at once (tagbulk.Job).
// Administrators only.

// KeyNoMusicBrainz: nobody to ask, as the library runs without connect.
const KeyNoMusicBrainz = "musicbrainz_unreachable"

// WithTagBulk gives the API the run, and the run the API's rules for
// writing into files.
func (s *Server) WithTagBulk(j *tagbulk.Job) *Server {
	s.bulk = j.WithRules(tagbulk.Rules{Guard: s.runGuard, Busy: isBusy, Name: tagRefusalName})
	return s
}

// bulkAnswer is the run after a request, all of it but for ?since=.
func (s *Server) bulkAnswer(r *http.Request, since string, err error) (any, error) {
	switch {
	case errors.Is(err, tagbulk.ErrBusy):
		return nil, &Error{Status: http.StatusConflict, Key: KeyBusy}
	case errors.Is(err, tagbulk.ErrNothing):
		return nil, &Error{Status: http.StatusConflict, Key: KeyNothing}
	case err != nil:
		return nil, err
	}
	run, err := s.bulk.Status(r.Context(), since)
	return map[string]any{"run": run}, err
}

func (s *Server) bulkStatus(r *http.Request, _ *caller) (any, error) {
	return s.bulkAnswer(r, r.URL.Query().Get("since"), nil)
}

// bulkSearch takes the albums named, or all that GET /tagging/albums would
// list for a filter.
func (s *Server) bulkSearch(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Albums []string `json:"albums"`
		Lacks  string   `json:"lacks"`
		Q      string   `json:"q"`
		Listen string   `json:"listen"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if !slices.Contains([]string{"", tagbulk.ListenKnown, tagbulk.ListenAll}, req.Listen) {
		return nil, badBody("no such way to listen")
	}
	if !s.bulk.Available() {
		return nil, &Error{Status: http.StatusServiceUnavailable, Key: KeyNoMusicBrainz}
	}
	all, err := s.store.AlbumGaps(r.Context())
	if err != nil {
		return nil, err
	}
	if req.Albums == nil {
		all = gapsListed(all, req.Lacks, req.Q)
	} else {
		named := map[string]bool{}
		for _, id := range req.Albums {
			named[id] = true
		}
		all = slices.DeleteFunc(all, func(a store.AlbumGap) bool { return !named[a.ID] })
	}
	return s.bulkAnswer(r, "", s.bulk.Search(r.Context(), all, req.Listen))
}

func (s *Server) bulkStop(r *http.Request, _ *caller) (any, error) {
	return s.bulkAnswer(r, "", s.bulk.Stop(r.Context()))
}

func (s *Server) bulkResume(r *http.Request, _ *caller) (any, error) {
	return s.bulkAnswer(r, "", s.bulk.Resume(r.Context()))
}

func (s *Server) bulkWrite(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Albums []string `json:"albums"`
		Mode   string   `json:"mode"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Mode != tagbulk.Missing && req.Mode != tagbulk.All {
		return nil, badBody("no such mode")
	}
	return s.bulkAnswer(r, "", s.bulk.Write(r.Context(), req.Albums, req.Mode))
}

// bulkHardlinks says whether the run writes files with a second name too.
func (s *Server) bulkHardlinks(r *http.Request, _ *caller) (any, error) {
	var req struct {
		On bool `json:"on"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.bulkAnswer(r, "", s.bulk.SetHardlinks(r.Context(), req.On))
}

func (s *Server) bulkUndo(r *http.Request, _ *caller) (any, error) {
	return s.bulkAnswer(r, "", s.bulk.Undo(r.Context()))
}

func (s *Server) bulkDone(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Albums []string `json:"albums"`
		// Back takes that back.
		Back bool `json:"back"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Back {
		return s.bulkAnswer(r, "", s.bulk.Back(r.Context(), req.Albums))
	}
	return s.bulkAnswer(r, "", s.bulk.Done(r.Context(), req.Albums))
}

// bulkSplit takes a joined album apart, before it is written.
func (s *Server) bulkSplit(r *http.Request, _ *caller) (any, error) {
	var req struct {
		Album string `json:"album"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return s.bulkAnswer(r, "", s.bulk.Split(r.Context(), req.Album))
}

func (s *Server) bulkDiscard(r *http.Request, _ *caller) (any, error) {
	return s.bulkAnswer(r, "", s.bulk.Discard(r.Context()))
}

func (s *Server) bulkAlbum(r *http.Request, _ *caller) (any, error) {
	release, err := s.bulk.Release(r.Context(), r.PathValue("id"))
	return map[string]any{"release": release}, err
}
