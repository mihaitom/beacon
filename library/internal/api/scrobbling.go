package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mihaitom/beacon/library/internal/scrobbling"
	"github.com/mihaitom/beacon/library/internal/store"
)

// TokenValidator asks a service whose a token is (scrobbling.Client).
type TokenValidator interface {
	Validate(ctx context.Context, root, token string) (string, error)
}

// WithScrobbling lets accounts choose where their plays are scrobbled to.
func (s *Server) WithScrobbling(v TokenValidator) *Server {
	s.scrobbleTokens = v
	return s
}

// The keys of a target that was not saved.
const (
	KeyScrobbleToken           = "scrobble_token"
	KeyScrobbleNotListenBrainz = "scrobble_not_listenbrainz"
	KeyScrobbleUnreachable     = "scrobble_unreachable"
	KeyScrobbleBusy            = "scrobble_busy"
	KeyScrobbleAddress         = "scrobble_address"
)

// ScrobbleTarget is where an account's plays go.
type ScrobbleTarget struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	URL  string `json:"url"`
	// RemoteUser is the account there the token belongs to.
	RemoteUser string     `json:"remoteUser"`
	Created    time.Time  `json:"created"`
	LastSent   *time.Time `json:"lastSent"`
	// Problem is why the last delivery failed: token, not_listenbrainz,
	// unreachable, busy or failed; "" when it worked.
	Problem   string     `json:"problem"`
	ProblemAt *time.Time `json:"problemAt"`
	// Waiting is how many plays it has not taken yet.
	Waiting int `json:"waiting"`
}

func unixOrNil(sec int64) *time.Time {
	if sec == 0 {
		return nil
	}
	return timeOrNil(time.Unix(sec, 0))
}

func toScrobbleTarget(t store.ScrobbleTarget) ScrobbleTarget {
	if t.Sealed && t.LastError == "" {
		// Nothing was sent with it yet; it will fail the same way.
		t.LastError = scrobbling.ErrToken.Error()
	}
	return ScrobbleTarget{
		ID: t.ID, Kind: t.Kind, URL: t.URL, RemoteUser: t.RemoteUser, Created: time.Unix(t.Created, 0).UTC(),
		LastSent: unixOrNil(t.LastSent), Problem: t.LastError, ProblemAt: unixOrNil(t.LastErrorAt), Waiting: t.Waiting,
	}
}

func (s *Server) scrobbleTargets(r *http.Request, c *caller) (any, error) {
	list, err := s.store.ScrobbleTargets(r.Context(), c.user.ID)
	if err != nil {
		return nil, err
	}
	out := make([]ScrobbleTarget, 0, len(list))
	for _, t := range list {
		out = append(out, toScrobbleTarget(t))
	}
	return out, nil
}

// NewScrobbleTarget is POST /library/v1/account/scrobbling. URL is only for
// the kind custom: ListenBrainz's own is known.
type NewScrobbleTarget struct {
	Kind  string `json:"kind"`
	URL   string `json:"url"`
	Token string `json:"token"`
}

// scrobbleRoot is the API root a custom address names, which may be given
// with the API's own path after it, as services list it in their settings.
func scrobbleRoot(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || len(raw) > 500 {
		return "", &Error{Status: http.StatusUnprocessableEntity, Key: KeyScrobbleAddress}
	}
	path := strings.TrimRight(u.Path, "/")
	for _, suffix := range []string{"/1/submit-listens", "/1/validate-token", "/1"} {
		if trimmed, ok := strings.CutSuffix(path, suffix); ok {
			path = trimmed
			break
		}
	}
	u.Path = path
	return u.String(), nil
}

func (s *Server) createScrobbleTarget(r *http.Request, c *caller) (any, error) {
	if s.scrobbleTokens == nil {
		return nil, &Error{Status: http.StatusNotFound, Key: KeyNotFound}
	}
	var req NewScrobbleTarget
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	token := strings.TrimSpace(req.Token)
	if token == "" || len(token) > 500 {
		return nil, badBody("the token is empty or too long")
	}
	var root string
	switch req.Kind {
	case store.ScrobbleListenBrainz:
		root = scrobbling.ListenBrainzURL
	case store.ScrobbleCustom:
		var err error
		if root, err = scrobbleRoot(req.URL); err != nil {
			return nil, err
		}
	default:
		return nil, badBody("kind is listenbrainz or custom")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	remoteUser, err := s.scrobbleTokens.Validate(ctx, root, token)
	if err != nil {
		key := KeyScrobbleUnreachable
		switch {
		case errors.Is(err, scrobbling.ErrToken):
			key = KeyScrobbleToken
		case errors.Is(err, scrobbling.ErrNotListenBrainz):
			key = KeyScrobbleNotListenBrainz
		case errors.Is(err, scrobbling.ErrBusy):
			key = KeyScrobbleBusy
		}
		return nil, &Error{Status: http.StatusUnprocessableEntity, Key: key}
	}
	t, err := s.store.SaveScrobbleTarget(r.Context(), c.user.ID, req.Kind, root, token, remoteUser)
	if err != nil {
		return nil, err
	}
	return toScrobbleTarget(*t), nil
}

func (s *Server) deleteScrobbleTarget(r *http.Request, c *caller) (any, error) {
	if err := s.store.DeleteScrobbleTarget(r.Context(), c.user.ID, r.PathValue("id")); err != nil {
		return nil, storeError(err)
	}
	return struct{}{}, nil
}
