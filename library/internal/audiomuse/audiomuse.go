// Package audiomuse asks AudioMuse-AI for other apps: OpenSubsonic's
// sonicSimilarity, which Navidrome answers through its AudioMuse plugin.
// Beacon itself does not come through here, connect asks AudioMuse
// directly (connect/core/audiomuse.py).
//
// Address and key are connect's, set once in Beacon's settings: the
// library fetches them from connect instead of keeping a copy. Which of
// AudioMuse's servers is this library is found by asking it for a few
// songs and looking them up here, as connect does for a session.
package audiomuse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// ConfigPath is connect's route for address and key.
const ConfigPath = "/library-audiomuse"

// TokenHeader is playreport's: the token start.sh hands both processes.
const TokenHeader = "X-Library-Token"

// Settings change rarely and are asked at every getOpenSubsonicExtensions;
// the mapping to AudioMuse's server, as connect keeps it, five minutes.
// A failure is kept shorter, so a restarted connect or a fixed AudioMuse
// is picked up soon.
const (
	configTTL  = time.Minute
	serverTTL  = 5 * time.Minute
	failureTTL = 30 * time.Second
)

// ErrNotConfigured means AudioMuse is not set up in Beacon: the endpoints
// are not there, as in a Navidrome without the plugin.
var ErrNotConfigured = errors.New("AudioMuse-AI is not set up in Beacon")

// tooOld is what a missing /api/servers means: connect's MIN_VERSION, the
// first AudioMuse that keeps several servers apart.
const tooOld = "too old, version 3.7.0 or newer is needed"

// Error is an answer AudioMuse gave or failed to give, said to the app.
// Away is AudioMuse not reached or the key refused: no other question
// would fare better. NotFound is its 404, which means something else for
// each question.
type Error struct {
	Msg      string
	Away     bool
	NotFound bool
}

func (e *Error) Error() string { return "AudioMuse-AI: " + e.Msg }

// Match is a song AudioMuse named, with its similarity: 1 the same song,
// 0 the most different, -1 not known (a path's steps).
type Match struct {
	ID         string
	Similarity float64
}

// Config is what connect lends.
type Config struct {
	URL string `json:"url"`
	Key string `json:"key"`
}

// Service asks AudioMuse.
type Service struct {
	// Config fetches the address and key; empty ones mean not set up.
	Config func(ctx context.Context) (Config, error)
	// TitleOf is the title of the library's song of this id, "" for none.
	TitleOf func(ctx context.Context, id string) string
	Client  *http.Client
	Log     *slog.Logger
	now     func() time.Time

	// One fetch of each at a time, the others waiting for its answer.
	flight singleflight.Group

	mu        sync.Mutex
	cfg       Config
	cfgUntil  time.Time
	server    string
	serverErr error
	serverFor Config
	srvUntil  time.Time
}

// New asks connect at connectURL for the settings.
func New(connectURL, token string, titleOf func(ctx context.Context, id string) string, log *slog.Logger) *Service {
	s := &Service{TitleOf: titleOf, Client: &http.Client{Timeout: 10 * time.Second}, Log: log}
	s.Config = func(ctx context.Context) (Config, error) {
		return fetchConfig(ctx, s.Client, strings.TrimRight(connectURL, "/")+ConfigPath, token)
	}
	return s
}

func fetchConfig(ctx context.Context, client *http.Client, address, token string) (Config, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return Config{}, err
	}
	req.Header.Set(TokenHeader, token)
	resp, err := client.Do(req)
	if err != nil {
		return Config{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Config{}, fmt.Errorf("connect answered %d", resp.StatusCode)
	}
	var c Config
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&c); err != nil {
		return Config{}, err
	}
	c.URL = strings.TrimRight(c.URL, "/")
	return c, nil
}

func (s *Service) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// config is the settings, asked again after a minute. connect away counts
// as not set up: the extension goes until it answers again, which is asked
// sooner. The fetch is not tied to the request that started it, so an app
// that hangs up cannot leave "not set up" behind for the others.
func (s *Service) config(ctx context.Context) Config {
	s.mu.Lock()
	if s.clock().Before(s.cfgUntil) {
		defer s.mu.Unlock()
		return s.cfg
	}
	s.mu.Unlock()
	v, _, _ := s.flight.Do("config", func() (any, error) {
		c, err := s.Config(context.WithoutCancel(ctx))
		ttl := configTTL
		if err != nil {
			s.Log.Debug("AudioMuse-AI settings not fetched from connect", "err", err)
			c, ttl = Config{}, failureTTL
		}
		if c.URL == "" || c.Key == "" {
			c = Config{}
		}
		s.mu.Lock()
		s.cfg, s.cfgUntil = c, s.clock().Add(ttl)
		s.mu.Unlock()
		return c, nil
	})
	return v.(Config)
}

// Available is whether AudioMuse is set up: what announces the extension.
func (s *Service) Available(ctx context.Context) bool {
	return s != nil && s.config(ctx) != Config{}
}

func (s *Service) get(ctx context.Context, c Config, path string, query url.Values, into any) error {
	address := c.URL + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	resp, err := s.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &Error{Msg: "not reachable", Away: true}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return &Error{Msg: "the key set in Beacon is refused", Away: true}
	case resp.StatusCode == http.StatusNotFound:
		return &Error{Msg: "not found", NotFound: true}
	case resp.StatusCode != http.StatusOK:
		return &Error{Msg: "answered " + strconv.Itoa(resp.StatusCode)}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(into); err != nil {
		return &Error{Msg: "unreadable answer"}
	}
	return nil
}

// serverID is AudioMuse's id for this library, found once and kept: one
// search at a time per address and key, not tied to the request that
// started it. Kept only while those are still the settings, so a search
// begun before a change cannot overwrite what was found after it.
func (s *Service) serverID(ctx context.Context, c Config) (string, error) {
	s.mu.Lock()
	if s.serverFor == c && s.clock().Before(s.srvUntil) {
		defer s.mu.Unlock()
		return s.server, s.serverErr
	}
	s.mu.Unlock()
	type found struct {
		id  string
		err error
	}
	v, _, _ := s.flight.Do("server\x00"+c.URL+"\x00"+c.Key, func() (any, error) {
		id, err := s.findServer(context.WithoutCancel(ctx), c)
		ttl := serverTTL
		if err != nil {
			ttl = failureTTL
		}
		s.mu.Lock()
		if s.cfg == c {
			s.server, s.serverErr, s.serverFor, s.srvUntil = id, err, c, s.clock().Add(ttl)
		}
		s.mu.Unlock()
		return found{id, err}, nil
	})
	f := v.(found)
	return f.id, f.err
}

type server struct {
	ID      string `json:"server_id"`
	Name    string `json:"name"`
	Type    string `json:"server_type"`
	Default bool   `json:"is_default"`
}

type track struct {
	ItemID   string   `json:"item_id"`
	Title    string   `json:"title"`
	Distance *float64 `json:"distance"`
}

// findServer tries AudioMuse's Navidrome servers, the default first: the
// library is set up there as one. A server with one of its songs here
// under the same id and title is this library. Every one is tried, not
// only the first few as connect does: the library does not know the
// address AudioMuse reaches it at, so it cannot put the likely one first,
// and it searches once in five minutes, not at every sign-in.
func (s *Service) findServer(ctx context.Context, c Config) (string, error) {
	var list struct {
		Servers []server `json:"servers"`
	}
	if err := s.get(ctx, c, "/api/servers", nil, &list); err != nil {
		if ae := (*Error)(nil); errors.As(err, &ae) && ae.NotFound {
			return "", &Error{Msg: tooOld}
		}
		return "", err
	}
	var candidates []server
	for _, sv := range list.Servers {
		if sv.ID != "" && strings.EqualFold(sv.Type, "navidrome") {
			if sv.Default {
				candidates = append([]server{sv}, candidates...)
			} else {
				candidates = append(candidates, sv)
			}
		}
	}
	for _, sv := range candidates {
		var found []track
		err := s.get(ctx, c, "/api/search_tracks",
			url.Values{"search_query": {"e"}, "end": {"3"}, "server": {sv.ID}}, &found)
		if ae := (*Error)(nil); errors.As(err, &ae) && !ae.Away {
			continue
		} else if err != nil {
			return "", err
		}
		// Any of them: one renamed or deleted since the analysis is no
		// reason to pass the server over.
		for _, t := range found {
			if t.ItemID != "" && sameTitle(s.TitleOf(ctx, t.ItemID), t.Title) {
				s.Log.Info("AudioMuse-AI server found for the library", "server", sv.Name)
				return sv.ID, nil
			}
		}
	}
	return "", &Error{Msg: "none of its servers is this library; add Beacon there as a Navidrome server"}
}

// begin is the settings and the server, or why there are none.
func (s *Service) begin(ctx context.Context) (Config, string, error) {
	c := s.config(ctx)
	if c == (Config{}) {
		return c, "", ErrNotConfigured
	}
	id, err := s.serverID(ctx, c)
	return c, id, err
}

// Similar is up to n songs that sound like the song, most similar first,
// as Navidrome's plugin asks by default.
func (s *Service) Similar(ctx context.Context, id string, n int) ([]Match, error) {
	c, server, err := s.begin(ctx)
	if err != nil {
		return nil, err
	}
	var rows []track
	err = s.get(ctx, c, "/api/similar_tracks", url.Values{
		"item_id": {id}, "n": {strconv.Itoa(n)}, "server": {server},
		"eliminate_duplicates": {"true"}, "radius_similarity": {"true"},
	}, &rows)
	if err != nil {
		return nil, songError(err)
	}
	out := make([]Match, 0, len(rows))
	for _, r := range rows {
		if r.ItemID != "" {
			out = append(out, Match{ID: r.ItemID, Similarity: similarity(r.Distance)})
		}
	}
	return out, nil
}

// Path is a way of at most n songs from start to end, each close to the
// one before. AudioMuse tells no similarity for its steps.
func (s *Service) Path(ctx context.Context, start, end string, n int) ([]Match, error) {
	c, server, err := s.begin(ctx)
	if err != nil {
		return nil, err
	}
	var body struct {
		Path []track `json:"path"`
	}
	steps := strconv.Itoa(n)
	err = s.get(ctx, c, "/api/find_path", url.Values{
		"start_song_id": {start}, "end_song_id": {end}, "count": {steps}, "max_steps": {steps},
		"path_fix_size": {"false"}, "mood_pct": {"100"}, "server": {server},
	}, &body)
	if err != nil {
		return nil, songError(err)
	}
	out := make([]Match, 0, len(body.Path))
	for _, r := range body.Path {
		if r.ItemID != "" {
			out = append(out, Match{ID: r.ItemID, Similarity: -1})
		}
	}
	return out, nil
}

// songError says what AudioMuse's 404 means for a question about a song.
func songError(err error) error {
	if ae := (*Error)(nil); errors.As(err, &ae) && ae.NotFound {
		return &Error{Msg: "the song is not analysed", NotFound: true}
	}
	return err
}

// sameTitle is connect's comparison: case and surrounding spaces aside.
func sameTitle(ours, theirs string) bool {
	ours = strings.TrimSpace(ours)
	return ours != "" && strings.EqualFold(ours, strings.TrimSpace(theirs))
}

// similarity is the plugin's: one minus AudioMuse's distance, held to
// 0..1, and -1 where it sent none.
func similarity(distance *float64) float64 {
	if distance == nil || *distance < 0 {
		return -1
	}
	return min(1, max(0, 1-*distance))
}
