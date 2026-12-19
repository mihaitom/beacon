package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mihaitom/beacon/library/internal/store"
)

// An account's marks moved in from another server: connect reads them
// there and sends them here, once to see what is new (check), once to add it
// to what the account has. See store.MoveInAccount.

// maxMoveIn bounds what one account brings: the songs with marks or in a
// playlist, some hundred bytes each, for the largest libraries.
const maxMoveIn = 64 << 20

func (s *Server) moveInCheck(r *http.Request, c *caller) (any, error) {
	return s.moveIn(r, c, true)
}

func (s *Server) moveInDo(r *http.Request, c *caller) (any, error) {
	return s.moveIn(r, c, false)
}

func (s *Server) moveIn(r *http.Request, c *caller, dryRun bool) (any, error) {
	var in store.MoveIn
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxMoveIn))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, badBody(err.Error())
	}
	libs, err := s.store.UserLibraries(r.Context(), c.user.ID)
	if err != nil {
		return nil, err
	}
	return s.store.MoveInAccount(r.Context(), c.user.ID, libs, c.user.IsAdmin, in, dryRun)
}

// moveInPlays are the plays that came from each server moved in from, so the
// stats do not count them there as well.
func (s *Server) moveInPlays(r *http.Request, c *caller) (any, error) {
	servers, err := s.store.MovedInPlays(r.Context(), c.user.ID)
	return map[string]any{"servers": servers}, err
}

// moveInLast is the account's last moving in; null before the first.
func (s *Server) moveInLast(r *http.Request, c *caller) (any, error) {
	rep, err := s.store.LastMoveIn(r.Context(), c.user.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return rep, err
}
