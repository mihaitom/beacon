package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/mihaitom/beacon/library/internal/smart"
	"github.com/mihaitom/beacon/library/internal/store"
)

// The keys of a refused smart playlist change.
const (
	// KeySmartRules: rules that cannot run; Detail says why.
	KeySmartRules = "smart_rules"
	KeyNotOwner   = "not_owner"
	// KeyNotSmart: rules for a playlist of chosen songs.
	KeyNotSmart = "not_smart"
)

// SmartPlaylist is a playlist as the smart playlist editor reads it, in
// the shape of Navidrome's own API, which the editor speaks to as well.
type SmartPlaylist struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Comment string          `json:"comment"`
	Public  bool            `json:"public"`
	Rules   json.RawMessage `json:"rules"`
	// Path is always empty: no playlist here comes from a file.
	Path    string `json:"path"`
	OwnerID string `json:"ownerId"`
}

// SmartPlaylistChange is the body of POST and PATCH
// /library/v1/playlists: what is not given stays as it is.
type SmartPlaylistChange struct {
	Name    *string         `json:"name"`
	Comment *string         `json:"comment"`
	Public  *bool           `json:"public"`
	Rules   json.RawMessage `json:"rules"`
}

func (s *Server) playlist(r *http.Request, c *caller) (any, error) {
	p, err := s.store.GetSmartPlaylist(r.Context(), r.PathValue("id"), c.user.ID)
	if err != nil {
		return nil, playlistError(err)
	}
	rules := json.RawMessage("null")
	if p.Rules != nil {
		rules = p.Rules
	}
	return SmartPlaylist{ID: p.ID, Name: p.Name, Comment: p.Comment, Public: p.Public, Rules: rules, OwnerID: p.OwnerID}, nil
}

// createPlaylist makes a smart playlist; one of chosen songs is made
// through Subsonic.
func (s *Server) createPlaylist(r *http.Request, c *caller) (any, error) {
	var req SmartPlaylistChange
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Name == nil || strings.TrimSpace(*req.Name) == "" {
		return nil, badBody("the name is empty")
	}
	if len(req.Rules) == 0 || string(req.Rules) == "null" {
		return nil, badBody("rules are missing")
	}
	if err := checkRules(req.Rules); err != nil {
		return nil, err
	}
	comment := ""
	if req.Comment != nil {
		comment = *req.Comment
	}
	id, err := s.store.CreateSmartPlaylist(r.Context(), c.user.ID, strings.TrimSpace(*req.Name), comment,
		req.Public != nil && *req.Public, req.Rules)
	if err != nil {
		return nil, err
	}
	return struct {
		ID string `json:"id"`
	}{id}, nil
}

func (s *Server) changePlaylist(r *http.Request, c *caller) (any, error) {
	var req SmartPlaylistChange
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	var change store.PlaylistChange
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return nil, badBody("the name is empty")
		}
		change.Name = &name
	}
	change.Comment, change.Public = req.Comment, req.Public
	if len(req.Rules) > 0 && string(req.Rules) != "null" {
		if err := checkRules(req.Rules); err != nil {
			return nil, err
		}
		change.Rules = req.Rules
	}
	// The libraries only narrow which songs an index counts, and no index
	// is given here.
	if err := s.store.ChangePlaylist(r.Context(), r.PathValue("id"), c.user.ID, nil, change); err != nil {
		return nil, playlistError(err)
	}
	return struct{}{}, nil
}

func checkRules(raw json.RawMessage) error {
	if _, err := smart.Parse(raw); err != nil {
		return &Error{Status: http.StatusBadRequest, Key: KeySmartRules, Detail: err.Error()}
	}
	return nil
}

func playlistError(err error) error {
	switch {
	case errors.Is(err, store.ErrNotOwner):
		return &Error{Status: http.StatusForbidden, Key: KeyNotOwner}
	case errors.Is(err, store.ErrSmartSongs):
		return &Error{Status: http.StatusConflict, Key: KeyNotSmart}
	}
	return storeError(err)
}
