package playreport

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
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
	songID string
}

func newFixture(t *testing.T) *fixture {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	lib, err := st.EnsureLibrary(ctx, "Music", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(ctx, "ann", "pw", false)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, ctx: ctx, st: st, userID: u.ID, libs: store.Libraries{lib.ID}, songID: store.NewID()}
	db := st.DB()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO user_library (user_id, library_id) VALUES (?, ?) ON CONFLICT DO NOTHING`, []any{u.ID, lib.ID}},
		{`INSERT INTO artist (id, key, name, order_name, created_at, updated_at)
			VALUES ('ar1', 'alpha', 'Alpha', 'alpha', 0, 0)`, nil},
		{`INSERT INTO album (id, library_id, key, name, order_name, album_artist, created_at, updated_at)
			VALUES ('al1', ?, 'first', 'First', 'first', 'Alpha', 0, 0)`, []any{lib.ID}},
		{`INSERT INTO song (id, library_id, path, mtime, size, title, order_title, artist, album, album_id,
			genres, duration, created_at, updated_at, suffix) VALUES (?, ?, 'a.mp3', 0, 1, 'Opening', 'opening',
			'Alpha', 'First', 'al1', '["Rock","Pop"]', 181.5, 0, 0, 'mp3')`, []any{f.songID, lib.ID}},
		{`INSERT INTO song_artist (song_id, artist_id, position) VALUES (?, 'ar1', 0)`, []any{f.songID}},
	} {
		if _, err := db.Exec(q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	return f
}

func (f *fixture) play(at time.Time, forConnect bool) {
	f.t.Helper()
	n, err := f.st.RecordPlays(f.ctx, f.userID, []store.Play{{SongID: f.songID, At: at}}, "app", forConnect, f.libs)
	if err != nil || n != 1 {
		f.t.Fatalf("recorded %d: %v", n, err)
	}
}

// connect is a fake connect: it answers with status and keeps what it got.
type connect struct {
	mu     sync.Mutex
	status int
	got    []wirePlay
	tokens []string
}

func (c *connect) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tokens = append(c.tokens, r.Header.Get(TokenHeader))
	if r.URL.Path != Path {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if c.status != http.StatusOK {
		w.WriteHeader(c.status)
		return
	}
	var body struct{ Plays []wirePlay }
	json.NewDecoder(r.Body).Decode(&body)
	c.got = append(c.got, body.Plays...)
	io.WriteString(w, `{"stored": 1}`)
}

func newReporter(t *testing.T, st *store.Store, c *connect) *Reporter {
	srv := httptest.NewServer(c)
	t.Cleanup(srv.Close)
	return New(st, srv.URL, "secret", slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestOtherAppsPlaysReachConnectWithTheSong(t *testing.T) {
	f := newFixture(t)
	at := time.UnixMilli(1_700_000_000_123)
	f.play(at, true)
	f.play(at.Add(time.Minute), false) // Beacon's own: connect has it
	c := &connect{status: http.StatusOK}
	if err := newReporter(t, f.st, c).DeliverAll(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(c.got) != 1 {
		t.Fatalf("delivered %+v", c.got)
	}
	want := wirePlay{ID: c.got[0].ID, Username: "ann", TS: 1_700_000_000, SongID: f.songID, Title: "Opening",
		Artist: "Alpha", ArtistID: "ar1", Album: "First", AlbumID: "al1", CoverArtID: c.got[0].CoverArtID,
		Genre: "Rock", Duration: 181.5}
	if c.got[0] != want || c.got[0].CoverArtID == "" {
		t.Errorf("delivered %+v", c.got[0])
	}
	if c.tokens[0] != "secret" {
		t.Errorf("token %q", c.tokens[0])
	}
	// Delivered once: taken, not sent again.
	if err := newReporter(t, f.st, c).DeliverAll(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(c.got) != 1 {
		t.Errorf("sent again: %d", len(c.got))
	}
}

func TestAPlayConnectRefusedIsSentAgain(t *testing.T) {
	f := newFixture(t)
	f.play(time.Now(), true)
	c := &connect{status: http.StatusServiceUnavailable}
	r := newReporter(t, f.st, c)
	if err := r.DeliverAll(f.ctx); err == nil {
		t.Fatal("no error for a refusal")
	}
	c.status = http.StatusOK
	if err := r.DeliverAll(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(c.got) != 1 {
		t.Errorf("delivered %d after the refusal", len(c.got))
	}
}

func TestManyPlaysGoInBatches(t *testing.T) {
	f := newFixture(t)
	start := time.Now().Add(-time.Hour)
	for i := range batch + 3 {
		f.play(start.Add(time.Duration(i)*time.Second), true)
	}
	c := &connect{status: http.StatusOK}
	if err := newReporter(t, f.st, c).DeliverAll(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(c.got) != batch+3 || len(c.tokens) != 2 {
		t.Errorf("%d plays in %d requests", len(c.got), len(c.tokens))
	}
	// Oldest first.
	if c.got[0].TS > c.got[len(c.got)-1].TS {
		t.Error("not oldest first")
	}
}

func TestRunDeliversWhenWoken(t *testing.T) {
	f := newFixture(t)
	c := &connect{status: http.StatusOK}
	r := newReporter(t, f.st, c)
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	go r.Run(ctx)
	f.play(time.Now(), true)
	r.Wake()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		n := len(c.got)
		c.mu.Unlock()
		if n == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("not delivered after waking")
}
