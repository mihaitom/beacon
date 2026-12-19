package scrobbling

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

type fixture struct {
	t      *testing.T
	ctx    context.Context
	st     *store.Store
	userID string
	libs   store.Libraries
	songs  map[string]string // title -> id
}

func newFixture(t *testing.T) *fixture {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.UseKey(make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	lib, err := st.EnsureLibrary(ctx, "Music", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(ctx, "ann", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, ctx: ctx, st: st, userID: u.ID, libs: store.Libraries{lib.ID}, songs: map[string]string{}}
	f.exec(`INSERT INTO user_library (user_id, library_id) VALUES (?, ?) ON CONFLICT DO NOTHING`, u.ID, lib.ID)
	f.exec(`INSERT INTO artist (id, key, name, order_name, mbz_artist_id, created_at, updated_at)
		VALUES ('ar1', 'alpha', 'Alpha', 'alpha', 'mb-artist', 0, 0), ('ar2', 'beta', 'Beta', 'beta', '', 0, 0)`)
	f.exec(`INSERT INTO album (id, library_id, key, name, order_name, created_at, updated_at)
		VALUES ('al1', ?, 'first', 'First', 'first', 0, 0)`, lib.ID)
	for i, title := range []string{"Opening", "Closing", "Broken"} {
		id := store.NewID()
		f.songs[title] = id
		f.exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title, artist, album_id, track,
			duration, mbz_recording_id, mbz_album_id, created_at, updated_at) VALUES (?, ?, ?, 0, 1, ?, ?,
			'Alpha feat. Beta', 'al1', ?, 200.5, 'mb-rec', 'mb-release', 0, 0)`, id, lib.ID, title+".mp3", title, title, i+1)
		f.exec(`INSERT INTO song_artist (song_id, artist_id, position) VALUES (?, 'ar1', 0), (?, 'ar2', 1)`, id, id)
	}
	return f
}

func (f *fixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.st.DB().Exec(q, args...); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
}

func (f *fixture) play(title string, at time.Time) {
	f.t.Helper()
	if n, err := f.st.RecordPlays(f.ctx, f.userID, []store.Play{{SongID: f.songs[title], At: at}}, "app", false, f.libs); err != nil || n != 1 {
		f.t.Fatalf("recorded %d: %v", n, err)
	}
}

func (f *fixture) target(root, token string) store.ScrobbleTarget {
	f.t.Helper()
	t, err := f.st.SaveScrobbleTarget(f.ctx, f.userID, store.ScrobbleCustom, root, token, "")
	if err != nil {
		f.t.Fatal(err)
	}
	return *t
}

func (f *fixture) waiting(targetID string) int {
	f.t.Helper()
	targets, err := f.st.ScrobbleTargets(f.ctx, f.userID)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, t := range targets {
		if t.ID == targetID {
			return t.Waiting
		}
	}
	f.t.Fatalf("no target %s", targetID)
	return 0
}

// service is a fake ListenBrainz: answer decides each submission's status.
type service struct {
	root        string
	mu          sync.Mutex
	token       string
	answer      func(sub submission) (int, http.Header)
	submissions []submission
	auth        []string
}

func (s *service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.auth = append(s.auth, r.Header.Get("Authorization"))
	if r.Header.Get("Authorization") != "Token "+s.token {
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"code": 401, "error": "Invalid authorization token."}`)
		return
	}
	switch r.URL.Path {
	case "/1/validate-token":
		io.WriteString(w, `{"code": 200, "valid": true, "user_name": "lb-ann"}`)
	case "/1/submit-listens":
		var sub submission
		json.NewDecoder(r.Body).Decode(&sub)
		status, header := http.StatusOK, http.Header{}
		if s.answer != nil {
			status, header = s.answer(sub)
		}
		for k, v := range header {
			w.Header()[k] = v
		}
		w.WriteHeader(status)
		if status == http.StatusOK {
			s.submissions = append(s.submissions, sub)
			io.WriteString(w, `{"status": "ok"}`)
		} else {
			io.WriteString(w, `{"code": 400, "error": "refused"}`)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (s *service) listens() []listen {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []listen
	for _, sub := range s.submissions {
		if sub.ListenType != playingNow {
			out = append(out, sub.Payload...)
		}
	}
	return out
}

func startService(t *testing.T, s *service) string {
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.root = srv.URL
	return srv.URL
}

func newSender(f *fixture) *Sender {
	s := New(f.ctx, f.st, "1.2.3", slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.Client.HTTP = onLoopback()
	return s
}

// onLoopback is NewHTTP letting this machine in, where the test services
// answer.
func onLoopback() *http.Client {
	return newHTTP(func(network, address string, c syscall.RawConn) error {
		if host, _, _ := net.SplitHostPort(address); net.ParseIP(host).IsLoopback() {
			return nil
		}
		return refuseLocal(network, address, c)
	})
}

func TestValidateSaysWhoseTheTokenIs(t *testing.T) {
	s := &service{token: "secret"}
	root := startService(t, s)
	c := &Client{HTTP: http.DefaultClient}
	if user, err := c.Validate(context.Background(), root, "secret"); err != nil || user != "lb-ann" {
		t.Errorf("%q %v", user, err)
	}
	if _, err := c.Validate(context.Background(), root, "wrong"); !errors.Is(err, ErrToken) {
		t.Errorf("wrong token: %v", err)
	}
	if _, err := c.Validate(context.Background(), root+"/somewhere", "secret"); !errors.Is(err, ErrNotListenBrainz) {
		t.Errorf("another path: %v", err)
	}
	if _, err := c.Validate(context.Background(), "http://127.0.0.1:1", "secret"); !errors.Is(err, ErrUnreachable) {
		t.Errorf("nothing there: %v", err)
	}
	// ListenBrainz answers a token it does not know with valid: false.
	invalid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"code": 200, "valid": false, "message": "Token invalid."}`)
	}))
	defer invalid.Close()
	if _, err := c.Validate(context.Background(), invalid.URL, "x"); !errors.Is(err, ErrToken) {
		t.Errorf("valid false: %v", err)
	}
}

func TestPlaysGoToTheServiceWithWhatIdentifiesTheSong(t *testing.T) {
	f := newFixture(t)
	s := &service{token: "secret"}
	target := f.target(startService(t, s), "secret")
	at := time.Unix(1_790_000_000, 0)
	f.play("Opening", at)
	f.play("Closing", at.Add(time.Minute))

	if _, failed := newSender(f).SendAll(f.ctx); failed {
		t.Fatal("failed")
	}
	got := s.listens()
	if len(got) != 2 || s.submissions[0].ListenType != importMany {
		t.Fatalf("submissions %+v", s.submissions)
	}
	first := got[0]
	want := trackMetadata{ArtistName: "Alpha feat. Beta", TrackName: "Opening", ReleaseName: "First",
		AdditionalInfo: additionalInfo{MediaPlayer: "Beacon", SubmissionClient: "Beacon", SubmissionClientVersion: "1.2.3",
			TrackNumber: 1, ArtistNames: []string{"Alpha", "Beta"}, ArtistMBIDs: []string{"mb-artist"},
			RecordingMBID: "mb-rec", ReleaseMBID: "mb-release", DurationMs: 200500}}
	if first.ListenedAt != at.Unix() || !equalJSON(first.TrackMetadata, want) {
		t.Errorf("listen %+v", first)
	}
	if f.waiting(target.ID) != 0 {
		t.Error("still waiting after delivery")
	}
	targets, _ := f.st.ScrobbleTargets(f.ctx, f.userID)
	if targets[0].LastSent == 0 || targets[0].LastError != "" {
		t.Errorf("target after delivery %+v", targets[0])
	}
}

func equalJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestOnlyPlaysAfterATargetWasAddedGoToIt(t *testing.T) {
	f := newFixture(t)
	f.play("Opening", time.Now().Add(-time.Hour))
	s := &service{token: "secret"}
	target := f.target(startService(t, s), "secret")
	f.play("Closing", time.Now())
	if f.waiting(target.ID) != 1 {
		t.Errorf("waiting %d", f.waiting(target.ID))
	}
	newSender(f).SendAll(f.ctx)
	if got := s.listens(); len(got) != 1 || got[0].TrackMetadata.TrackName != "Closing" ||
		s.submissions[0].ListenType != single {
		t.Errorf("sent %+v", s.submissions)
	}
}

func TestAServiceThatIsAwayKeepsThePlaysWaiting(t *testing.T) {
	f := newFixture(t)
	down := true
	s := &service{token: "secret", answer: func(submission) (int, http.Header) {
		if down {
			return http.StatusTooManyRequests, http.Header{"X-Ratelimit-Reset-In": {"42"}}
		}
		return http.StatusOK, nil
	}}
	target := f.target(startService(t, s), "secret")
	f.play("Opening", time.Now())
	sender := newSender(f)
	retryIn, failed := sender.SendAll(f.ctx)
	if !failed || retryIn != 42*time.Second || f.waiting(target.ID) != 1 {
		t.Fatalf("failed %v, retry in %v, waiting %d", failed, retryIn, f.waiting(target.ID))
	}
	targets, _ := f.st.ScrobbleTargets(f.ctx, f.userID)
	if targets[0].LastError != ProblemBusy {
		t.Errorf("problem %q", targets[0].LastError)
	}
	down = false
	if _, failed := sender.SendAll(f.ctx); failed || f.waiting(target.ID) != 0 || len(s.listens()) != 1 {
		t.Errorf("after it came back: failed %v, waiting %d", failed, f.waiting(target.ID))
	}
	// And the settings no longer say it is busy.
	targets, _ = f.st.ScrobbleTargets(f.ctx, f.userID)
	if targets[0].LastError != "" || targets[0].LastSent == 0 {
		t.Errorf("after it came back: %+v", targets[0])
	}
}

func TestATokenThatStoppedWorkingKeepsThePlaysAndSaysSo(t *testing.T) {
	f := newFixture(t)
	s := &service{token: "new"}
	target := f.target(startService(t, s), "old")
	f.play("Opening", time.Now())
	if _, failed := newSender(f).SendAll(f.ctx); !failed {
		t.Fatal("no failure")
	}
	targets, _ := f.st.ScrobbleTargets(f.ctx, f.userID)
	if targets[0].LastError != "token" || f.waiting(target.ID) != 1 {
		t.Errorf("target %+v", targets[0])
	}
	// The token entered again: the play goes after all.
	f.target(target.URL, "new")
	if _, failed := newSender(f).SendAll(f.ctx); failed || len(s.listens()) != 1 {
		t.Errorf("after a new token: failed %v, sent %d", failed, len(s.listens()))
	}
}

func TestOnlyThePlayTheServiceCannotReadIsDropped(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity} {
		t.Run(http.StatusText(status), func(t *testing.T) { onlyTheRefusedPlayIsDropped(t, status) })
	}
}

func onlyTheRefusedPlayIsDropped(t *testing.T, status int) {
	f := newFixture(t)
	s := &service{token: "secret", answer: func(sub submission) (int, http.Header) {
		for _, l := range sub.Payload {
			if l.TrackMetadata.TrackName == "Broken" {
				return status, nil
			}
		}
		return http.StatusOK, nil
	}}
	target := f.target(startService(t, s), "secret")
	start := time.Now().Add(-time.Hour)
	f.play("Opening", start)
	f.play("Broken", start.Add(time.Minute))
	f.play("Closing", start.Add(2*time.Minute))
	if _, failed := newSender(f).SendAll(f.ctx); failed {
		t.Fatal("a refused play is not a failure to retry")
	}
	var titles []string
	for _, l := range s.listens() {
		titles = append(titles, l.TrackMetadata.TrackName)
	}
	if len(titles) != 2 || titles[0] != "Opening" || titles[1] != "Closing" || f.waiting(target.ID) != 0 {
		t.Errorf("sent %v, waiting %d", titles, f.waiting(target.ID))
	}
}

func TestAPlayOfASongGoneFromTheDatabaseIsDropped(t *testing.T) {
	f := newFixture(t)
	s := &service{token: "secret"}
	target := f.target(startService(t, s), "secret")
	f.play("Opening", time.Now())
	f.exec(`DELETE FROM song WHERE id = ?`, f.songs["Opening"])
	if _, failed := newSender(f).SendAll(f.ctx); failed {
		t.Fatal("failed")
	}
	if len(s.listens()) != 0 || f.waiting(target.ID) != 0 {
		t.Errorf("sent %d, waiting %d", len(s.listens()), f.waiting(target.ID))
	}
}

func TestABacklogGoesInBatches(t *testing.T) {
	f := newFixture(t)
	s := &service{token: "secret"}
	f.target(startService(t, s), "secret")
	start := time.Now().Add(-time.Hour)
	for i := range batch + 5 {
		f.play("Opening", start.Add(time.Duration(i)*time.Second))
	}
	newSender(f).SendAll(f.ctx)
	if len(s.submissions) != 2 || len(s.listens()) != batch+5 {
		t.Errorf("%d submissions, %d listens", len(s.submissions), len(s.listens()))
	}
	if got := s.listens(); got[0].ListenedAt > got[len(got)-1].ListenedAt {
		t.Error("not oldest first")
	}
}

func TestPlayingNowIsSaidToEveryTarget(t *testing.T) {
	f := newFixture(t)
	a, b := &service{token: "a"}, &service{token: "b"}
	f.target(startService(t, a), "a")
	f.target(startService(t, b), "b")
	newSender(f).NowPlaying(f.userID, f.songs["Opening"])
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		a.mu.Lock()
		b.mu.Lock()
		done := len(a.submissions) == 1 && len(b.submissions) == 1
		a.mu.Unlock()
		b.mu.Unlock()
		if done {
			sub := a.submissions[0]
			if sub.ListenType != playingNow || sub.Payload[0].ListenedAt != 0 ||
				sub.Payload[0].TrackMetadata.TrackName != "Opening" {
				t.Errorf("submission %+v", sub)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("not said to both")
}

func TestValidateTellsABusyServiceFromOneThatIsAway(t *testing.T) {
	c := &Client{HTTP: onLoopback()}
	for status, want := range map[int]error{
		http.StatusTooManyRequests:    ErrBusy,
		http.StatusServiceUnavailable: ErrBusy,
		http.StatusBadGateway:         ErrUnreachable,
		http.StatusGatewayTimeout:     ErrUnreachable,
		http.StatusFound:              ErrNotListenBrainz,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if status == http.StatusFound {
				// A redirect is not followed, wherever it points.
				w.Header().Set("Location", "/1/validate-token-elsewhere")
			}
			w.WriteHeader(status)
		}))
		if _, err := c.Validate(context.Background(), srv.URL, "x"); !errors.Is(err, want) {
			t.Errorf("%d: %v, want %v", status, err, want)
		}
		srv.Close()
	}
}

// Nor this machine, where connect and the library answer: an account
// could otherwise look around it. The house's network is asked, where a
// Maloja runs.
func TestLinkLocalAddressesAndThisMachineAreNeverAsked(t *testing.T) {
	for address, refused := range map[string]bool{
		"169.254.169.254:80": true,
		"[fe80::1]:80":       true,
		"[fd00:ec2::254]:80": true,
		"100.100.100.200:80": true,
		"127.0.0.1:7071":     true,
		"127.5.6.7:80":       true,
		"[::1]:80":           true,
		"0.0.0.0:7072":       true,
		"[::]:80":            true,
		"100.100.100.201:80": false,
		"192.168.1.20:42010": false,
		"10.0.0.5:80":        false,
		"[fd12::5]:80":       false,
	} {
		if err := refuseLocal("tcp", address, nil); (err != nil) != refused {
			t.Errorf("%s: %v", address, err)
		}
	}
	c := &Client{HTTP: NewHTTP()}
	if _, err := c.Validate(context.Background(), "http://169.254.169.254", "x"); !errors.Is(err, ErrUnreachable) {
		t.Errorf("metadata address: %v", err)
	}
	asked := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked = true }))
	defer srv.Close()
	if _, err := c.Validate(context.Background(), srv.URL, "x"); !errors.Is(err, ErrUnreachable) || asked {
		t.Errorf("this machine: %v, asked %v", err, asked)
	}
}

// The machine's own addresses in the network reach connect as 127.0.0.1
// does: connect listens on all of them.
func TestThisMachinesOwnAddressesAreNeverAsked(t *testing.T) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if err := refuseLocal("tcp", net.JoinHostPort(n.IP.String(), "7071"), nil); err == nil {
				t.Errorf("%s let through", n.IP)
			}
		}
	}
	machine := ownAddresses
	t.Cleanup(func() { ownAddresses = machine })
	ownAddresses = func() ([]net.IP, error) { return []net.IP{net.ParseIP("192.168.1.20")}, nil }
	if err := refuseLocal("tcp", "192.168.1.20:7071", nil); err == nil {
		t.Error("an own LAN address let through")
	}
	if err := refuseLocal("tcp", "192.168.1.21:7071", nil); err != nil {
		t.Errorf("another machine at home: %v", err)
	}
}

func TestATokenThatNoLongerOpensIsAskedForAgain(t *testing.T) {
	f := newFixture(t)
	s := &service{token: "secret"}
	target := f.target(startService(t, s), "secret")
	f.play("Opening", time.Now())
	// As after a database moved without its key.
	f.exec(`UPDATE scrobble_target SET sealed_token = 'sealed elsewhere'`)

	targets, _ := f.st.ScrobbleTargets(f.ctx, f.userID)
	if len(targets) != 1 || !targets[0].Sealed {
		t.Fatalf("listed as %+v", targets)
	}
	sender := newSender(f)
	if _, failed := sender.SendAll(f.ctx); failed {
		t.Error("nothing to try again until a new token comes")
	}
	targets, _ = f.st.ScrobbleTargets(f.ctx, f.userID)
	if targets[0].LastError != ErrToken.Error() || f.waiting(target.ID) != 1 || len(s.auth) != 0 {
		t.Errorf("problem %q, waiting %d, asked %d times", targets[0].LastError, f.waiting(target.ID), len(s.auth))
	}

	f.target(s.root, "secret")
	if _, failed := sender.SendAll(f.ctx); failed || f.waiting(target.ID) != 0 {
		t.Errorf("with the token again: failed %v, waiting %d", failed, f.waiting(target.ID))
	}
}

func TestPlaysThatStayQueuedAreNotSentOverAndOver(t *testing.T) {
	f := newFixture(t)
	s := &service{token: "secret"}
	target := f.target(startService(t, s), "secret")
	for i := range batch {
		f.play("Opening", time.Now().Add(-time.Duration(batch-i)*time.Minute))
	}
	// A queue that silently keeps what it is told to remove.
	f.exec(`CREATE TRIGGER keep BEFORE DELETE ON scrobble_queue BEGIN SELECT RAISE(IGNORE); END`)
	sender := newSender(f)
	if _, failed := sender.SendAll(f.ctx); !failed {
		t.Error("not reported")
	}
	s.mu.Lock()
	sent := len(s.submissions)
	s.mu.Unlock()
	targets, _ := f.st.ScrobbleTargets(f.ctx, f.userID)
	if sent != 1 || targets[0].LastError != ProblemFailed || f.waiting(target.ID) != batch {
		t.Errorf("sent %d times, problem %q", sent, targets[0].LastError)
	}
}

func TestPlayingNowSaysOneAtATimeAndTheLatestLast(t *testing.T) {
	f := newFixture(t)
	started, release := make(chan struct{}, 10), make(chan struct{})
	first := true
	s := &service{token: "secret", answer: func(sub submission) (int, http.Header) {
		started <- struct{}{}
		if first {
			first = false
			<-release
		}
		return http.StatusOK, nil
	}}
	f.target(startService(t, s), "secret")
	sender := newSender(f)
	sender.NowPlaying(f.userID, f.songs["Opening"])
	<-started
	sender.NowPlaying(f.userID, f.songs["Broken"])
	sender.NowPlaying(f.userID, f.songs["Closing"])
	close(release)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		sender.playingMu.Lock()
		idle := len(sender.playing) == 0
		sender.playingMu.Unlock()
		if idle {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var titles []string
	for _, sub := range s.submissions {
		titles = append(titles, sub.Payload[0].TrackMetadata.TrackName)
	}
	if len(titles) != 2 || titles[0] != "Opening" || titles[1] != "Closing" {
		t.Errorf("said %v", titles)
	}
}

func TestATokenIsCheckedBySubmittingWhereValidatingAnswersAPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<!DOCTYPE html><title>Verifying your browser</title>")
		case r.Header.Get("Authorization") != "Token good":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			var sub submission
			json.NewDecoder(r.Body).Decode(&sub)
			if sub.ListenType != importMany || len(sub.Payload) != 0 {
				t.Errorf("submitted %+v", sub)
			}
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"code": 400, "error": "No listens in payload."}`)
		}
	}))
	defer srv.Close()
	c := &Client{HTTP: onLoopback()}
	if user, err := c.Validate(context.Background(), srv.URL, "good"); err != nil || user != "" {
		t.Errorf("good: %q %v", user, err)
	}
	if _, err := c.Validate(context.Background(), srv.URL, "bad"); !errors.Is(err, ErrToken) {
		t.Errorf("bad: %v", err)
	}
	// A website: its page on GET, nothing to submit to.
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		io.WriteString(w, "<html>a website</html>")
	}))
	defer site.Close()
	if _, err := c.Validate(context.Background(), site.URL, "good"); !errors.Is(err, ErrNotListenBrainz) {
		t.Errorf("website: %v", err)
	}
	// Pages that answer every POST, and a service that says 400 about the token.
	for name, answer := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"page on POST":      {http.StatusOK, "<html>signed in?</html>", ErrNotListenBrainz},
		"bare 400":          {http.StatusBadRequest, "", ErrNotListenBrainz},
		"json, not ok":      {http.StatusOK, `{"status": "maybe"}`, ErrNotListenBrainz},
		"400 for the token": {http.StatusBadRequest, `{"code": 400, "error": "Invalid token"}`, ErrToken},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				io.WriteString(w, "<html>checking your browser</html>")
				return
			}
			w.WriteHeader(answer.status)
			io.WriteString(w, answer.body)
		}))
		if _, err := c.Validate(context.Background(), srv.URL, "good"); !errors.Is(err, answer.want) {
			t.Errorf("%s: %v", name, err)
		}
		srv.Close()
	}
}
