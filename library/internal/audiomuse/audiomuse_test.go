package audiomuse

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAudioMuse knows two Navidrome servers and a Jellyfin: the default
// one holds another library's songs, "lib" this one's.
type fakeAudioMuse struct {
	mu      sync.Mutex
	asked   []*http.Request
	status  int
	similar string
	path    string
	// servers replaces the list above; missing paths answer 404.
	servers string
	missing map[string]bool
	// slow holds /api/servers back, so requests overlap.
	slow time.Duration
}

func (f *fakeAudioMuse) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.asked = append(f.asked, r)
	status, servers, missing, slow := f.status, f.servers, f.missing[r.URL.Path], f.slow
	f.mu.Unlock()
	if auth := r.Header.Get("Authorization"); auth != "Bearer am-key" && auth != "Bearer new-key" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if status != 0 || missing {
		w.WriteHeader(max(status, http.StatusNotFound))
		return
	}
	switch r.URL.Path {
	case "/api/servers":
		time.Sleep(slow)
		if servers != "" {
			io.WriteString(w, servers)
			return
		}
		io.WriteString(w, `{"servers": [
			{"server_id": "jf", "name": "Jellyfin", "server_type": "jellyfin", "is_default": false},
			{"server_id": "lib", "name": "Beacon", "server_type": "navidrome", "is_default": false},
			{"server_id": "nd", "name": "Old Navidrome", "server_type": "navidrome", "is_default": true}]}`)
	case "/api/search_tracks":
		switch r.URL.Query().Get("server") {
		case "nd":
			io.WriteString(w, `[{"item_id": "s1", "title": "Not Ours"}]`)
		case "lib":
			// A song renamed since the analysis comes before one that matches.
			io.WriteString(w, `[{"item_id": "", "title": "x"}, {"item_id": "s2", "title": "Gain (Old Name)"},
				{"item_id": "s1", "title": " opening "}]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	case "/api/similar_tracks":
		io.WriteString(w, f.similar)
	case "/api/find_path":
		io.WriteString(w, f.path)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeAudioMuse) requests(path string) []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []url.Values
	for _, r := range f.asked {
		if r.URL.Path == path {
			out = append(out, r.URL.Query())
		}
	}
	return out
}

func newService(t *testing.T, am *fakeAudioMuse) *Service {
	t.Helper()
	srv := httptest.NewServer(am)
	t.Cleanup(srv.Close)
	titles := map[string]string{"s1": "Opening", "s2": "Gain"}
	return &Service{
		Config:  func(context.Context) (Config, error) { return Config{URL: srv.URL, Key: "am-key"}, nil },
		TitleOf: func(_ context.Context, id string) string { return titles[id] },
		Client:  srv.Client(),
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func TestTheSettingsComeFromConnectWithTheLibrarysToken(t *testing.T) {
	var gotToken string
	connect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != ConfigPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		gotToken = r.Header.Get(TokenHeader)
		json.NewEncoder(w).Encode(Config{URL: "http://am.local:8000/", Key: "am-key"})
	}))
	defer connect.Close()
	s := New(connect.URL+"/", "tok", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))

	if !s.Available(t.Context()) {
		t.Fatal("not available")
	}
	if gotToken != "tok" {
		t.Errorf("token %q", gotToken)
	}
	if s.cfg.URL != "http://am.local:8000" {
		t.Errorf("address kept with its slash: %q", s.cfg.URL)
	}
}

func TestNotSetUpOrConnectAwayMeansNotAvailable(t *testing.T) {
	for name, answer := range map[string]func(context.Context) (Config, error){
		"no key":       func(context.Context) (Config, error) { return Config{URL: "http://am"}, nil },
		"nothing":      func(context.Context) (Config, error) { return Config{}, nil },
		"connect away": func(context.Context) (Config, error) { return Config{}, errors.New("refused") },
	} {
		s := &Service{Config: answer, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
		if s.Available(t.Context()) {
			t.Errorf("%s: available", name)
		}
		if _, err := s.Similar(t.Context(), "s1", 5); !errors.Is(err, ErrNotConfigured) {
			t.Errorf("%s: %v", name, err)
		}
	}
	var none *Service
	if none.Available(t.Context()) {
		t.Error("a library without connect announced it")
	}
}

func TestTheServerHoldingTheLibrarysSongsIsAskedNotTheDefault(t *testing.T) {
	am := &fakeAudioMuse{similar: `[{"item_id": "s2", "distance": 0.25}]`}
	s := newService(t, am)

	if _, err := s.Similar(t.Context(), "s1", 5); err != nil {
		t.Fatal(err)
	}
	asked := am.requests("/api/similar_tracks")
	if len(asked) != 1 || asked[0].Get("server") != "lib" {
		t.Fatalf("asked %v", asked)
	}
	// The default is tried first, the Jellyfin never.
	probes := am.requests("/api/search_tracks")
	if len(probes) != 2 || probes[0].Get("server") != "nd" || probes[1].Get("server") != "lib" {
		t.Errorf("probes %v", probes)
	}

	// Kept: the next question does not look again.
	s.Similar(t.Context(), "s1", 5)
	if n := len(am.requests("/api/servers")); n != 1 {
		t.Errorf("servers asked %d times", n)
	}
}

func TestNoServerOfThisLibraryIsSaidAndRememberedBriefly(t *testing.T) {
	am := &fakeAudioMuse{}
	s := newService(t, am)
	s.TitleOf = func(context.Context, string) string { return "" }
	now := time.Now()
	s.now = func() time.Time { return now }

	_, err := s.Similar(t.Context(), "s1", 5)
	var ae *Error
	if !errors.As(err, &ae) || ae.Away {
		t.Fatalf("err %v", err)
	}
	s.Similar(t.Context(), "s1", 5)
	if n := len(am.requests("/api/servers")); n != 1 {
		t.Errorf("asked again at once: %d", n)
	}
	now = now.Add(failureTTL + time.Second)
	s.Similar(t.Context(), "s1", 5)
	if n := len(am.requests("/api/servers")); n != 2 {
		t.Errorf("not asked again after a while: %d", n)
	}
}

func TestSimilarAsksAsTheNavidromePluginAndTurnsDistanceIntoSimilarity(t *testing.T) {
	am := &fakeAudioMuse{similar: `[
		{"item_id": "a", "distance": 0.25},
		{"item_id": "", "distance": 0.1},
		{"item_id": "b"},
		{"item_id": "c", "distance": 1.7},
		{"item_id": "d", "distance": -0.5}]`}
	s := newService(t, am)

	got, err := s.Similar(t.Context(), "s1", 7)
	if err != nil {
		t.Fatal(err)
	}
	want := []Match{{"a", 0.75}, {"b", -1}, {"c", 0}, {"d", -1}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %v, want %v", i, got[i], want[i])
		}
	}
	q := am.requests("/api/similar_tracks")[0]
	if q.Get("item_id") != "s1" || q.Get("n") != "7" || q.Get("eliminate_duplicates") != "true" ||
		q.Get("radius_similarity") != "true" {
		t.Errorf("query %v", q)
	}
}

func TestPathAsksForTheWholeLengthAndKnowsNoSimilarity(t *testing.T) {
	am := &fakeAudioMuse{path: `{"path": [{"item_id": "s1", "distance": 0}, {"item_id": "x"}, {"item_id": "s2"}]}`}
	s := newService(t, am)

	got, err := s.Path(t.Context(), "s1", "s2", 12)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != (Match{"s1", -1}) || got[2] != (Match{"s2", -1}) {
		t.Fatalf("got %v", got)
	}
	q := am.requests("/api/find_path")[0]
	if q.Get("start_song_id") != "s1" || q.Get("end_song_id") != "s2" || q.Get("max_steps") != "12" ||
		q.Get("count") != "12" || q.Get("path_fix_size") != "false" || q.Get("server") != "lib" {
		t.Errorf("query %v", q)
	}
}

func TestARefusedKeyStopsTheSearchForAServer(t *testing.T) {
	am := &fakeAudioMuse{}
	s := newService(t, am)
	srv := httptest.NewServer(am)
	defer srv.Close()
	s.Config = func(context.Context) (Config, error) { return Config{URL: srv.URL, Key: "wrong"}, nil }

	_, err := s.Similar(t.Context(), "s1", 5)
	var ae *Error
	if !errors.As(err, &ae) || !ae.Away {
		t.Fatalf("err %v", err)
	}
}

func TestASongAudioMuseHasNotAnalysedIsAnAnswerNotAnOutage(t *testing.T) {
	am := &fakeAudioMuse{}
	s := newService(t, am)
	if _, err := s.serverID(t.Context(), s.config(t.Context())); err != nil {
		t.Fatal(err)
	}
	am.mu.Lock()
	am.status = http.StatusNotFound
	am.mu.Unlock()

	_, err := s.Similar(t.Context(), "nope", 5)
	var ae *Error
	if !errors.As(err, &ae) || ae.Away {
		t.Fatalf("err %v", err)
	}
}

func TestChangedSettingsLookForTheServerAgain(t *testing.T) {
	am := &fakeAudioMuse{similar: `[]`}
	s := newService(t, am)
	now := time.Now()
	s.now = func() time.Time { return now }
	s.Similar(t.Context(), "s1", 5)

	// The same AudioMuse under another name: a new address all the same.
	first := s.Config
	s.Config = func(ctx context.Context) (Config, error) {
		c, err := first(ctx)
		c.URL = strings.Replace(c.URL, "127.0.0.1", "localhost", 1)
		return c, err
	}
	now = now.Add(configTTL + time.Second)
	s.Similar(t.Context(), "s1", 5)
	if n := len(am.requests("/api/servers")); n != 2 {
		t.Errorf("servers asked %d times after the address changed", n)
	}
}

func TestEveryNavidromeServerIsTriedNotOnlyTheFirstFew(t *testing.T) {
	am := &fakeAudioMuse{similar: `[]`, servers: `{"servers": [
		{"server_id": "a", "server_type": "navidrome"}, {"server_id": "b", "server_type": "navidrome"},
		{"server_id": "c", "server_type": "navidrome"}, {"server_id": "nd", "server_type": "navidrome"},
		{"server_id": "lib", "server_type": "Navidrome"}]}`}
	s := newService(t, am)

	if _, err := s.Similar(t.Context(), "s1", 5); err != nil {
		t.Fatal(err)
	}
	if q := am.requests("/api/similar_tracks"); len(q) != 1 || q[0].Get("server") != "lib" {
		t.Errorf("asked %v", q)
	}
}

func TestAnAudioMuseWithoutServersIsTooOld(t *testing.T) {
	am := &fakeAudioMuse{missing: map[string]bool{"/api/servers": true}}
	s := newService(t, am)

	_, err := s.Similar(t.Context(), "s1", 5)
	var ae *Error
	if !errors.As(err, &ae) || ae.Msg != tooOld {
		t.Fatalf("err %v", err)
	}
	if strings.Contains(am.asked[0].URL.String(), "?") {
		t.Errorf("a question without parameters ends in ?: %s", am.asked[0].URL)
	}
}

func TestConnectAwayIsAskedAgainSoon(t *testing.T) {
	asked := 0
	s := &Service{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.Config = func(context.Context) (Config, error) {
		asked++
		return Config{}, errors.New("refused")
	}
	now := time.Now()
	s.now = func() time.Time { return now }

	s.Available(t.Context())
	s.Available(t.Context())
	if asked != 1 {
		t.Fatalf("asked %d times at once", asked)
	}
	now = now.Add(failureTTL + time.Second)
	s.Available(t.Context())
	if asked != 2 {
		t.Errorf("not asked again %v after connect was away", failureTTL)
	}
}

func TestAnAppHangingUpLeavesNothingBehind(t *testing.T) {
	s := &Service{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.Config = func(ctx context.Context) (Config, error) {
		if err := ctx.Err(); err != nil {
			return Config{}, err
		}
		return Config{URL: "http://am", Key: "am-key"}, nil
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()

	if !s.Available(gone) {
		t.Error("the request that hung up did not get the settings")
	}
	if !s.Available(t.Context()) {
		t.Error("the next request found AudioMuse not set up")
	}
}

func TestANewKeyLooksForTheServerAgain(t *testing.T) {
	am := &fakeAudioMuse{similar: `[]`}
	s := newService(t, am)
	now := time.Now()
	s.now = func() time.Time { return now }
	s.Similar(t.Context(), "s1", 5)

	first := s.Config
	s.Config = func(ctx context.Context) (Config, error) {
		c, err := first(ctx)
		c.Key = "new-key"
		return c, err
	}
	now = now.Add(configTTL + time.Second)
	s.Similar(t.Context(), "s1", 5)
	if n := len(am.requests("/api/servers")); n != 2 {
		t.Errorf("servers asked %d times after the key changed", n)
	}
}

func TestRequestsAtOnceShareOneSearchForTheServer(t *testing.T) {
	am := &fakeAudioMuse{similar: `[]`, slow: 50 * time.Millisecond}
	s := newService(t, am)
	configs := 0
	inner := s.Config
	var mu sync.Mutex
	s.Config = func(ctx context.Context) (Config, error) {
		mu.Lock()
		configs++
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		return inner(ctx)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Similar(t.Context(), "s1", 5); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := len(am.requests("/api/servers")); n != 1 || configs != 1 {
		t.Errorf("servers asked %d times, connect %d times", n, configs)
	}
}

func TestASearchBegunUnderOldSettingsIsNotKept(t *testing.T) {
	am := &fakeAudioMuse{}
	s := newService(t, am)
	old := s.config(t.Context())
	// The settings changed while the search ran.
	s.mu.Lock()
	s.cfg = Config{URL: old.URL, Key: "new-key"}
	s.mu.Unlock()

	if _, err := s.serverID(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	if s.serverFor == old {
		t.Error("the old settings' server was kept")
	}
}
