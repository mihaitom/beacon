package similar

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// fixture is a library of a few artists, and the services as fakes.
type fixture struct {
	t      *testing.T
	ctx    context.Context
	st     *store.Store
	userID string
	libs   store.Libraries
	lib    int64
	songs  map[string]string // "Artist/Title" -> id
	svc    *Service
	fake   *services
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
	fake := &services{answers: map[string]string{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	svc := NewAt(st, "1.2.3", slog.New(slog.NewTextHandler(io.Discard, nil)), Addresses{
		Labs: srv.URL + "/labs", ListenBrainz: srv.URL + "/lb", Deezer: srv.URL + "/dz", PictureHosts: []string{"127.0.0.1"},
	})
	f := &fixture{t: t, ctx: ctx, st: st, userID: u.ID, libs: store.Libraries{lib.ID}, lib: lib.ID,
		songs: map[string]string{}, svc: svc, fake: fake}
	f.fake.root = srv.URL
	f.exec(`INSERT INTO user_library (user_id, library_id) VALUES (?, ?) ON CONFLICT DO NOTHING`, u.ID, lib.ID)
	f.exec(`INSERT INTO genre (id, name) VALUES (1, 'Rock'), (2, 'Jazz')`)
	return f
}

func (f *fixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.st.DB().Exec(q, args...); err != nil {
		f.t.Fatalf("%s: %v", q, err)
	}
}

// artist adds an artist; mbid may be empty.
func (f *fixture) artist(name, mbid string) string {
	id := store.NewID()
	f.exec(`INSERT INTO artist (id, key, name, order_name, mbz_artist_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 0, 0)`, id, "k:"+name+mbid, name, strings.ToLower(name), mbid)
	return id
}

type song struct {
	title, album, recording string
	compilation             bool
	genre                   int
}

// add adds songs of an artist, each on its own album unless named.
func (f *fixture) add(artistID, artistName string, songs ...song) {
	for _, sg := range songs {
		id := store.NewID()
		album := sg.album
		if album == "" {
			album = sg.title + " (single)"
		}
		f.exec(`INSERT INTO album (id, library_id, key, name, order_name, compilation, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, 0, 0) ON CONFLICT DO NOTHING`, "al:"+album, f.lib, "al:"+album, album, album, sg.compilation)
		f.exec(`INSERT INTO song (id, library_id, path, mtime, size, title, order_title, artist, album, album_id,
			mbz_recording_id, compilation, created_at, updated_at) VALUES (?, ?, ?, 0, 1, ?, ?, ?, ?, ?, ?, ?, 0, 0)`,
			id, f.lib, id+".mp3", sg.title, strings.ToLower(sg.title), artistName, album, "al:"+album, sg.recording, sg.compilation)
		f.exec(`INSERT INTO song_artist (song_id, artist_id, position) VALUES (?, ?, 0)`, id, artistID)
		f.exec(`INSERT INTO album_artist (album_id, artist_id, position) VALUES (?, ?, 0) ON CONFLICT DO NOTHING`, "al:"+album, artistID)
		genre := sg.genre
		if genre == 0 {
			genre = 1
		}
		f.exec(`INSERT INTO song_genre (song_id, genre_id, position) VALUES (?, ?, 0)`, id, genre)
		key := artistName + "/" + sg.title
		if _, dup := f.songs[key]; dup {
			key += "/" + album
		}
		f.songs[key] = id
	}
}

// titles are songs as "Artist/Title".
func (f *fixture) titles(songs []*store.Song) []string {
	var out []string
	for _, sg := range songs {
		out = append(out, sg.Artist+"/"+sg.Title)
	}
	return out
}

// services fakes ListenBrainz and Deezer: answers maps a path with its
// query to a JSON answer; anything else is 404. Every request is noted.
type services struct {
	mu      sync.Mutex
	root    string
	answers map[string]string
	status  map[string]int
	asked   []string
	delay   time.Duration
}

func (s *services) answer(path, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers[path] = body
}

func (s *services) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	key := r.URL.Path
	if q := r.URL.Query(); q.Get("q") != "" {
		key += "?q=" + q.Get("q")
	} else if q.Get("recording_mbids") != "" {
		key += "?" + q.Get("recording_mbids")
	} else if q.Get("artist_mbids") != "" {
		key += "?" + q.Get("artist_mbids")
	}
	noted := r.Method + " " + key
	if strings.Contains(key, "/lb-radio/") {
		noted += "?" + r.URL.RawQuery
	}
	s.asked = append(s.asked, noted)
	body, ok := s.answers[key]
	status := s.status[key]
	delay := s.delay
	s.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/pic/") {
		if r.URL.Path == "/pic/empty.jpg" {
			http.Redirect(w, r, "/images/artist/d41d8cd98f00b204e9800998ecf8427e/x.jpg", http.StatusFound)
			return
		}
		if r.URL.Path == "/pic/moved.jpg" {
			http.Redirect(w, r, "/pic/there.jpg", http.StatusFound)
			return
		}
		io.WriteString(w, "picture")
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	io.WriteString(w, body)
}

func (s *services) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

func js(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// deezerArtist answers Deezer's search for name with an artist of id.
func (f *fixture) deezerArtist(name string, id int, picture string, related ...string) {
	f.fake.answer("/dz/search/artist?q="+name, js(map[string]any{"data": []map[string]any{
		{"id": id + 1000, "name": name + " Tribute Band", "nb_fan": 1_000_000},
		{"id": id, "name": name, "nb_fan": 10, "picture_xl": picture},
	}}))
	var rel []map[string]any
	for _, r := range related {
		rel = append(rel, map[string]any{"name": r})
	}
	f.fake.answer("/dz/artist/"+itoa(id)+"/related", js(map[string]any{"data": rel}))
}

func (f *fixture) deezerTop(id int, titles ...string) {
	var top []map[string]any
	for _, t := range titles {
		top = append(top, map[string]any{"title": t, "album": map[string]any{"title": ""}})
	}
	f.fake.answer("/dz/artist/"+itoa(id)+"/top", js(map[string]any{"data": top}))
}

func itoa(i int) string { return strings.TrimSpace(strings.ReplaceAll(js(i), `"`, "")) }

func TestMatchingFindsWhatTheServicesNameInTheLibrary(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "mb-alpha")
	f.add(alpha, "Alpha",
		song{title: "Opening", recording: "rec-opening"},
		song{title: "Closing", album: "Best Of", compilation: true},
		song{title: "Closing", album: "Closing Time"},
		song{title: "Interlude"})
	f.add(alpha, "Alpha", song{title: "Hits", album: "Hits (Live)"}, song{title: "Hits", album: "Hits"})
	the := f.artist("The Beta", "")
	f.add(the, "The Beta", song{title: "Café"})

	got, err := f.svc.match(f.ctx, []Wanted{
		{Title: "Something else", RecordingMBID: "rec-opening"},        // the id decides
		{Title: "Closing (Remastered 2011)", Artist: "Alpha"},          // additions left out
		{Title: "Interlude - Remastered", Artist: "Alpha feat. Gamma"}, // first of a credit
		{Title: "cafe", Artist: "Beta"},                                // folded, without article
		{Title: "Opening", Artist: "Alpha"},                            // the same song again
		{Title: "Not here", Artist: "Alpha"},                           // left out
		{Title: "Closing", Artist: "Alpha", Album: "Closing Time"},     // the album named
	}, f.libs)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Alpha/Opening", "Alpha/Closing", "Alpha/Interlude", "The Beta/Café"}
	if !slices.Equal(f.titles(got), want) {
		t.Fatalf("matched %v", f.titles(got))
	}
	// Without an album named, not the compilation's copy.
	if got[1].Album != "Closing Time" {
		t.Errorf("closing from %q", got[1].Album)
	}
	// The album as spelled before one that only shares its core, either way round.
	for _, album := range []string{"Hits (Live)", "Hits"} {
		got, _ := f.svc.match(f.ctx, []Wanted{{Title: "Hits", Artist: "Alpha", Album: album}}, f.libs)
		if len(got) != 1 || got[0].Album != album {
			t.Errorf("hits from %q: %v", album, got)
		}
	}
	// Only what the user may see.
	if none, _ := f.svc.match(f.ctx, []Wanted{{RecordingMBID: "rec-opening"}}, store.Libraries{}); len(none) != 0 {
		t.Errorf("seen without libraries: %v", f.titles(none))
	}
}

func TestSimilarToASongStartsWithListenBrainzAndTopsUpFromTheArtists(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "mb-alpha")
	// The artists' songs sit in another genre than the seed: only the
	// similar artists lead to them.
	f.add(alpha, "Alpha", song{title: "Seed", recording: "rec-seed"}, song{title: "Alpha Hit", genre: 2})
	beta := f.artist("Beta", "")
	f.add(beta, "Beta", song{title: "Beta Hit", recording: "rec-beta"}, song{title: "Beta Deep Cut", genre: 2})
	jazz := f.artist("Zed", "")
	f.add(jazz, "Zed", song{title: "Rock Neighbour"}, song{title: "Jazz Far Away", genre: 2})

	f.fake.answer("/labs/similar-recordings/json?rec-seed", js([]map[string]any{
		{"recording_mbid": "rec-unknown", "recording_name": "Elsewhere", "score": 90},
		{"recording_mbid": "rec-beta", "recording_name": "Beta Hit", "score": 80},
		{"recording_mbid": "rec-beta", "recording_name": "Beta Hit", "score": 80},
	}))
	f.deezerArtist("Alpha", 1, "", "Beta", "Nobody Here")
	f.deezerTop(1, "Alpha Hit")
	f.deezerArtist("Beta", 2, "")
	f.deezerTop(2, "Beta Deep Cut")

	got, err := f.svc.SimilarSongs(f.ctx, f.songs["Alpha/Seed"], 10, f.userID, f.libs)
	if err != nil {
		t.Fatal(err)
	}
	titles := f.titles(got)
	if len(titles) == 0 || titles[0] != "Beta/Beta Hit" {
		t.Fatalf("ListenBrainz's first: %v", titles)
	}
	for _, want := range []string{"Alpha/Alpha Hit", "Beta/Beta Deep Cut", "Zed/Rock Neighbour"} {
		if !slices.Contains(titles, want) {
			t.Errorf("%s missing from %v", want, titles)
		}
	}
	if slices.Contains(titles, "Alpha/Seed") || slices.Contains(titles, "Zed/Jazz Far Away") {
		t.Errorf("the seed or another genre in %v", titles)
	}
	if got, _ := f.svc.SimilarSongs(f.ctx, f.songs["Alpha/Seed"], 2, f.userID, f.libs); len(got) != 2 {
		t.Errorf("asked for 2, got %d", len(got))
	}
}

func TestSwitchedOffNothingIsAskedAndTheGenreAnswers(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "mb-alpha")
	f.add(alpha, "Alpha", song{title: "Seed", recording: "rec-seed"}, song{title: "Neighbour"},
		song{title: "Far", genre: 2})
	if err := f.st.SetSetting(f.ctx, store.SettingExternalInfo, "off"); err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.SimilarSongs(f.ctx, f.songs["Alpha/Seed"], 10, f.userID, f.libs)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.titles(got), []string{"Alpha/Neighbour"}) {
		t.Errorf("got %v", f.titles(got))
	}
	a, _, _ := f.st.Artist(f.ctx, alpha, f.libs)
	if top, _ := f.svc.TopSongs(f.ctx, a, 5, f.userID, f.libs); len(top) != 0 {
		t.Errorf("top without plays: %v", f.titles(top))
	}
	f.svc.refresh(f.ctx)
	if asked := f.fake.requests(); len(asked) != 0 {
		t.Errorf("asked %v", asked)
	}
}

func TestAnArtistIsLookedUpOnceAndKept(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "mb-alpha")
	f.add(alpha, "Alpha", song{title: "Seed"})
	f.deezerArtist("Alpha", 1, f.fake.root+"/pic/alpha.jpg", "Beta", "Gamma")
	f.fake.answer("/labs/similar-artists/json?mb-alpha", js([]map[string]any{
		{"artist_mbid": "mb-gamma", "name": "gamma", "score": 9},
		{"artist_mbid": "mb-delta", "name": "Delta", "score": 5},
	}))
	a, _, _ := f.st.Artist(f.ctx, alpha, f.libs)

	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f.svc.Info(f.ctx, a)
		}()
	}
	wg.Wait()
	info := f.svc.Info(f.ctx, a)
	if info == nil || info.DeezerID != 1 || info.ImageURL != f.fake.root+"/pic/alpha.jpg" {
		t.Fatalf("info %+v", info)
	}
	want := []store.SimilarArtist{{Name: "Beta"}, {Name: "Gamma", MBID: "mb-gamma"}, {Name: "Delta", MBID: "mb-delta"}}
	if !slices.Equal(info.Similar, want) {
		t.Errorf("similar %+v", info.Similar)
	}
	searches := 0
	for _, r := range f.fake.requests() {
		if strings.Contains(r, "/search/artist") {
			searches++
		}
	}
	if searches != 1 {
		t.Errorf("searched %d times: %v", searches, f.fake.requests())
	}
	// Its picture is the artist's cover from now on.
	artists, _ := f.st.Artists(f.ctx, f.libs)
	if len(artists) != 1 || !strings.HasPrefix(artists[0].CoverArt, "ar-"+alpha+"_") {
		t.Errorf("cover %q", artists[0].CoverArt)
	}
}

func TestDeezersPlaceholderIsNoPicture(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "")
	f.add(alpha, "Alpha", song{title: "Seed"})
	beta := f.artist("Beta", "")
	f.add(beta, "Beta", song{title: "Other"})
	f.deezerArtist("Alpha", 1, f.fake.root+"/pic/empty.jpg")
	f.deezerArtist("Beta", 2, "https://e-cdns-images.dzcdn.net/images/artist//1000x1000-000000-80-0-0.jpg")
	for _, id := range []string{alpha, beta} {
		a, _, _ := f.st.Artist(f.ctx, id, f.libs)
		if info := f.svc.Info(f.ctx, a); info == nil || info.ImageURL != "" {
			t.Errorf("%s: %+v", a.Name, info)
		}
	}
}

func TestAServiceThatIsBusyIsAskedAgainLater(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "")
	f.add(alpha, "Alpha", song{title: "Seed"})
	f.fake.mu.Lock()
	f.fake.status = map[string]int{"/dz/search/artist?q=Alpha": http.StatusTooManyRequests}
	f.fake.mu.Unlock()
	if wait := f.svc.refresh(f.ctx); wait < time.Minute {
		t.Errorf("tries again after %v", wait)
	}
	if _, err := f.st.ArtistInfo(f.ctx, alpha); err == nil {
		t.Error("a busy answer was kept")
	}
	f.fake.mu.Lock()
	f.fake.status = nil
	f.fake.mu.Unlock()
	f.deezerArtist("Alpha", 1, "")
	f.svc.refresh(f.ctx)
	if _, err := f.st.ArtistInfo(f.ctx, alpha); err != nil {
		t.Errorf("not kept once it answered: %v", err)
	}
	// Known now: nothing left to ask until it is old.
	before := len(f.fake.requests())
	if wait := f.svc.refresh(f.ctx); wait < time.Minute || len(f.fake.requests()) != before {
		t.Errorf("asked again: wait %v", wait)
	}
	f.exec(`UPDATE artist_info SET fetched_at = ?`, time.Now().Add(-8*24*time.Hour).Unix())
	f.svc.refresh(f.ctx)
	if len(f.fake.requests()) == before {
		t.Error("an old answer was not asked again")
	}
}

func TestTopSongsFromDeezerThenTheUsersOwn(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "mb-alpha")
	f.add(alpha, "Alpha", song{title: "One"}, song{title: "Two"}, song{title: "Three"})
	a, _, _ := f.st.Artist(f.ctx, alpha, f.libs)
	f.deezerArtist("Alpha", 1, "")
	f.deezerTop(1, "Two", "Not Here")
	f.exec(`INSERT INTO annotation (user_id, item_type, item_id, play_count) VALUES (?, 'song', ?, 7), (?, 'song', ?, 2)`,
		f.userID, f.songs["Alpha/Three"], f.userID, f.songs["Alpha/One"])
	got, err := f.svc.TopSongs(f.ctx, a, 3, f.userID, f.libs)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.titles(got), []string{"Alpha/Two", "Alpha/Three", "Alpha/One"}) {
		t.Errorf("top %v", f.titles(got))
	}
	if byName, err := f.svc.ArtistByName(f.ctx, "alpha", f.libs); err != nil || byName.ID != alpha {
		t.Errorf("by name: %v", err)
	}
}

func TestSimilarArtistsTheLibraryHoldsAndTheOthersByName(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "")
	f.add(alpha, "Alpha", song{title: "One"})
	beta := f.artist("Beta", "")
	f.add(beta, "Beta", song{title: "Two"})
	f.deezerArtist("Alpha", 1, "", "Nobody Here", "Beta", "Alpha")
	a, _, _ := f.st.Artist(f.ctx, alpha, f.libs)
	present, others, err := f.svc.SimilarArtists(f.ctx, a, 10, true, f.libs)
	if err != nil || len(present) != 1 || present[0].ID != beta || !slices.Equal(others, []string{"Nobody Here"}) {
		t.Errorf("present %v others %v: %v", present, others, err)
	}
	if _, others, _ := f.svc.SimilarArtists(f.ctx, a, 10, false, f.libs); len(others) != 0 {
		t.Errorf("not asked for, but %v", others)
	}
}

func TestASlowServiceDoesNotHoldTheAnswerUp(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "mb-alpha")
	f.add(alpha, "Alpha", song{title: "Seed", recording: "rec-seed"}, song{title: "Neighbour"})
	f.fake.mu.Lock()
	f.fake.delay = 2 * time.Second
	f.fake.mu.Unlock()
	f.svc.Budget = 200 * time.Millisecond
	start := time.Now()
	got, err := f.svc.SimilarSongs(f.ctx, f.songs["Alpha/Seed"], 10, f.userID, f.libs)
	if err != nil || !slices.Equal(f.titles(got), []string{"Alpha/Neighbour"}) {
		t.Errorf("got %v: %v", f.titles(got), err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("took %v", took)
	}
}

func TestAPictureIsFetchedOnlyFromDeezer(t *testing.T) {
	f := newFixture(t)
	if data, err := f.svc.FetchPicture(f.ctx, f.fake.root+"/pic/alpha.jpg"); err != nil || string(data) != "picture" {
		t.Errorf("%q %v", data, err)
	}
	// Not where Deezer's host would send it either.
	if _, err := f.svc.FetchPicture(f.ctx, f.fake.root+"/pic/moved.jpg"); err == nil {
		t.Error("followed a redirect")
	}
	for _, elsewhere := range []string{"http://169.254.169.254/latest", "http://127.0.0.1.evil.example/x.jpg", "file:///etc/passwd"} {
		if _, err := f.svc.FetchPicture(f.ctx, elsewhere); err == nil {
			t.Errorf("fetched %s", elsewhere)
		}
	}
	f.st.SetSetting(f.ctx, store.SettingExternalInfo, "off")
	if _, err := f.svc.FetchPicture(f.ctx, f.fake.root+"/pic/alpha.jpg"); err == nil {
		t.Error("fetched while off")
	}
}

func TestAnArtistsMixWeighsTheArtistItselfFirst(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "")
	f.add(alpha, "Alpha", song{title: "A1"}, song{title: "A2"})
	beta := f.artist("Beta", "")
	f.add(beta, "Beta", song{title: "B1"}, song{title: "B2"})
	f.deezerArtist("Alpha", 1, "", "Beta")
	f.deezerTop(1, "A1", "A2")
	f.deezerArtist("Beta", 2, "")
	f.deezerTop(2, "B1", "B2")
	firstAlpha := 0
	for range 50 {
		got, err := f.svc.SimilarSongs(f.ctx, alpha, 4, f.userID, f.libs)
		if err != nil || len(got) != 4 {
			t.Fatalf("%v: %v", f.titles(got), err)
		}
		if got[0].Artist == "Alpha" {
			firstAlpha++
		}
	}
	// Alpha's weight is 3.5 times Beta's: it leads far more often.
	if firstAlpha < 30 {
		t.Errorf("Alpha first %d of 50", firstAlpha)
	}
}

func TestCoreTitle(t *testing.T) {
	for in, want := range map[string]string{
		"Closing (Remastered 2011)":    "closing",
		"Café [Explicit] - Radio Edit": "cafe",
		"Song feat. Someone":           "song",
		"Song (feat. Someone)":         "song",
		"Get Lucky (Radio Edit - feat. Pharrell Williams and Nile Rodgers)": "get lucky",
		"Don't Stop": "don t stop",
		// Other recordings keep what tells them apart.
		"Song (Part 2)":    "song part 2",
		"Song (Live)":      "song live",
		"Song - Remix":     "song remix",
		"Song - Live at X": "song live at x",
	} {
		if got := coreTitle(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestANamesakeOnDeezerIsNotTheArtist(t *testing.T) {
	f := newFixture(t)
	gamma := f.artist("Gamma", "")
	f.add(gamma, "Gamma", song{title: "One"})
	f.fake.answer("/dz/search/artist?q=Gamma", js(map[string]any{"data": []map[string]any{
		{"id": 9, "name": "Gamma Ray", "nb_fan": 1_000_000, "picture_xl": f.fake.root + "/pic/ray.jpg"},
	}}))
	a, _, _ := f.st.Artist(f.ctx, gamma, f.libs)
	if info := f.svc.Info(f.ctx, a); info == nil || info.DeezerID != 0 || info.ImageURL != "" {
		t.Errorf("took the namesake: %+v", info)
	}
}

func (f *fixture) deezerAlbums(id int, titles ...string) {
	var albums []map[string]any
	for _, t := range titles {
		albums = append(albums, map[string]any{"title": t})
	}
	f.fake.answer("/dz/artist/"+itoa(id)+"/albums", js(map[string]any{"data": albums}))
}

func TestArtistsOfOneNameAreToldApartByTheirTitles(t *testing.T) {
	f := newFixture(t)
	singer, dj, other := f.artist("Gamma", "m-singer"), f.artist("Gamma", "m-dj"), f.artist("gamma", "m-other")
	f.add(singer, "Gamma", song{title: "Glamour"}, song{title: "Gamma"})
	f.add(dj, "Gamma", song{title: "Noise (Someone's remix)"})
	f.add(other, "gamma", song{title: "Nowhere", album: "Gamma"})
	f.fake.answer("/dz/search/artist?q=Gamma", js(map[string]any{"data": []map[string]any{
		{"id": 1, "name": "Gamma", "nb_fan": 1000, "picture_xl": f.fake.root + "/pic/singer.jpg"},
		{"id": 2, "name": "Gamma", "nb_fan": 5, "picture_xl": f.fake.root + "/pic/dj.jpg"},
	}}))
	f.fake.answer("/dz/search/artist?q=gamma", js(map[string]any{"data": []map[string]any{
		{"id": 1, "name": "Gamma", "nb_fan": 1000, "picture_xl": f.fake.root + "/pic/singer.jpg"},
	}}))
	f.deezerAlbums(1, "Gamma")
	f.deezerTop(1, "Glamour")
	f.deezerAlbums(2, "Noise")
	f.deezerTop(2)
	// What an earlier version took for the DJ.
	f.exec(`INSERT INTO artist_info (artist_id, deezer_id, image_url, fetched_at) VALUES (?, 1, 'x', 0), (?, 1, 'x', 0)`, dj, other)
	f.svc.refresh(f.ctx)
	for id, want := range map[string]int64{singer: 1, dj: 2, other: 0} {
		info, err := f.st.ArtistInfo(f.ctx, id)
		if err != nil || info.DeezerID != want || (info.ImageURL == "") != (want == 0) {
			t.Errorf("want Deezer's %d: %+v %v", want, info, err)
		}
	}
}

func TestANameOnlyOneArtistHasCostsNoFurtherQuestions(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "m-1")
	f.add(alpha, "Alpha", song{title: "Seed"})
	f.artist("Alpha", "m-gone") // without songs
	f.deezerArtist("Alpha", 1, f.fake.root+"/pic/alpha.jpg")
	f.svc.refresh(f.ctx)
	for _, r := range f.fake.requests() {
		if strings.HasSuffix(r, "/albums") || strings.HasSuffix(r, "/top") {
			t.Errorf("asked %s", r)
		}
	}
	if info, err := f.st.ArtistInfo(f.ctx, alpha); err != nil || info.DeezerID != 1 {
		t.Errorf("%+v %v", info, err)
	}
}

func TestAPictureThatCannotBeCheckedLeavesTheRestKept(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "")
	f.add(alpha, "Alpha", song{title: "Seed"})
	f.deezerArtist("Alpha", 1, f.fake.root+"/pic/alpha.jpg", "Beta")
	f.fake.mu.Lock()
	f.fake.status = map[string]int{"/pic/alpha.jpg": http.StatusForbidden}
	f.fake.mu.Unlock()
	a, _, _ := f.st.Artist(f.ctx, alpha, f.libs)
	info := f.svc.Info(f.ctx, a)
	if info == nil || info.DeezerID != 1 || len(info.Similar) != 1 || info.ImageURL != "" {
		t.Errorf("%+v", info)
	}
	// A CDN that will not answer HEAD: the picture is kept, fetching tells.
	f.fake.mu.Lock()
	f.fake.status = map[string]int{"/pic/alpha.jpg": http.StatusMethodNotAllowed}
	f.fake.mu.Unlock()
	f.exec(`DELETE FROM artist_info`)
	if info := f.svc.Info(f.ctx, a); info == nil || info.ImageURL == "" {
		t.Errorf("405: %+v", info)
	}
}

func TestOneArtistAServiceFailsOnDoesNotHoldUpTheRest(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "")
	f.add(alpha, "Alpha", song{title: "One"})
	beta := f.artist("Beta", "")
	f.add(beta, "Beta", song{title: "Two"})
	gamma := f.artist("Gamma", "")
	f.add(gamma, "Gamma", song{title: "Three"})
	f.deezerArtist("Beta", 2, "")
	f.deezerArtist("Gamma", 3, "")
	f.fake.answer("/dz/artist/3/related", "not json")
	f.fake.mu.Lock()
	f.fake.status = map[string]int{"/dz/search/artist?q=Alpha": http.StatusInternalServerError}
	f.fake.mu.Unlock()
	f.svc.refresh(f.ctx)
	if _, err := f.st.ArtistInfo(f.ctx, alpha); err == nil {
		t.Error("a failure on the service's side was kept")
	}
	if _, err := f.st.ArtistInfo(f.ctx, beta); err != nil {
		t.Errorf("the next artist waits: %v", err)
	}
	// An answer not understood would be the same next time: kept, without it.
	if info, err := f.st.ArtistInfo(f.ctx, gamma); err != nil || info.DeezerID != 3 {
		t.Errorf("gamma: %+v %v", info, err)
	}
}

func TestOneAnswerReadsTheArtistsOnce(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "")
	f.add(alpha, "Alpha", song{title: "One"})
	ctx := f.svc.answering(f.ctx)
	first, _ := f.svc.artistIndex(ctx)
	second, _ := f.svc.artistIndex(ctx)
	other, _ := f.svc.artistIndex(f.svc.answering(f.ctx))
	if first != second || first == other {
		t.Error("not one index per answer")
	}
	if f.svc.answering(ctx) != ctx {
		t.Error("a call inside an answer starts another")
	}
}

func TestTopSongsAskDeezerOnceTheArtistIsKnown(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "")
	f.add(alpha, "Alpha", song{title: "One"}, song{title: "Two"})
	a, _, _ := f.st.Artist(f.ctx, alpha, f.libs)
	f.fake.mu.Lock()
	f.fake.status = map[string]int{"/dz/search/artist?q=Alpha": http.StatusTooManyRequests}
	f.fake.mu.Unlock()
	if _, err := f.svc.TopSongs(f.ctx, a, 1, f.userID, f.libs); err != nil {
		t.Fatal(err)
	}
	f.fake.mu.Lock()
	f.fake.status = nil
	f.fake.mu.Unlock()
	f.deezerArtist("Alpha", 1, "")
	f.deezerTop(1, "Two")
	got, err := f.svc.TopSongs(f.ctx, a, 1, f.userID, f.libs)
	if err != nil || !slices.Equal(f.titles(got), []string{"Alpha/Two"}) {
		t.Errorf("%v %v", f.titles(got), err)
	}
}

// deezerFails makes Deezer's search for name answer with status.
func (f *fixture) deezerFails(name string, status int) {
	f.fake.mu.Lock()
	defer f.fake.mu.Unlock()
	f.fake.status = map[string]int{"/dz/search/artist?q=" + name: status}
}

func TestADeezerThatStartsRefusingTakesNothingAway(t *testing.T) {
	refusals := map[string]func(*fixture){
		"401": func(f *fixture) { f.deezerFails("Alpha", http.StatusUnauthorized) },
		"403": func(f *fixture) { f.deezerFails("Alpha", http.StatusForbidden) },
		"404": func(f *fixture) { f.deezerFails("Alpha", http.StatusNotFound) },
		"error object": func(f *fixture) {
			f.fake.answer("/dz/search/artist?q=Alpha", `{"error":{"type":"OAuthException","message":"token needed","code":300}}`)
		},
		"a page": func(f *fixture) { f.fake.answer("/dz/search/artist?q=Alpha", "<html>closed</html>") },
		"related and picture": func(f *fixture) {
			f.fake.mu.Lock()
			defer f.fake.mu.Unlock()
			f.fake.status = map[string]int{
				"/dz/artist/1/related": http.StatusForbidden, "/pic/alpha.jpg": http.StatusForbidden}
		},
	}
	for name, refuse := range refusals {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			alpha := f.artist("Alpha", "")
			f.add(alpha, "Alpha", song{title: "Seed"})
			picture := f.fake.root + "/pic/alpha.jpg"
			f.deezerArtist("Alpha", 1, picture, "Beta")
			f.svc.refresh(f.ctx)
			old := time.Now().Add(-8 * 24 * time.Hour).Unix()
			f.exec(`UPDATE artist_info SET fetched_at = ?`, old)

			refuse(f)
			f.svc.refresh(f.ctx)
			info, err := f.st.ArtistInfo(f.ctx, alpha)
			if err != nil {
				t.Fatal(err)
			}
			if info.DeezerID != 1 || info.ImageURL != picture || !slices.Equal(info.Similar, []store.SimilarArtist{{Name: "Beta"}}) {
				t.Errorf("lost what was known: %+v", info)
			}
			if info.FetchedAt == old {
				t.Error("asked again at once instead of a week later")
			}
		})
	}
}

// A Deezer that closes may answer every search with nothing.
func TestAnArtistDeezerNoLongerFindsKeepsItsPicture(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "")
	f.add(alpha, "Alpha", song{title: "Seed"})
	f.deezerArtist("Alpha", 1, f.fake.root+"/pic/alpha.jpg")
	f.svc.refresh(f.ctx)
	f.exec(`UPDATE artist_info SET fetched_at = 1`)
	f.fake.answer("/dz/search/artist?q=Alpha", `{"data":[]}`)
	f.svc.refresh(f.ctx)
	if info, err := f.st.ArtistInfo(f.ctx, alpha); err != nil || info.DeezerID != 1 || info.ImageURL == "" || info.FetchedAt == 1 {
		t.Errorf("%+v %v", info, err)
	}
}

func TestListenBrainzAnswersWhileDeezerIsAway(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusBadGateway, http.StatusForbidden} {
		f := newFixture(t)
		alpha := f.artist("Alpha", "mb-alpha")
		f.add(alpha, "Alpha", song{title: "Seed"})
		f.fake.answer("/labs/similar-artists/json?mb-alpha", js([]map[string]any{
			{"artist_mbid": "mb-delta", "name": "Delta", "score": 5},
		}))
		f.deezerFails("Alpha", status)
		a, _, _ := f.st.Artist(f.ctx, alpha, f.libs)
		for range 2 {
			_, others, err := f.svc.SimilarArtists(f.ctx, a, 10, true, f.libs)
			if err != nil || !slices.Equal(others, []string{"Delta"}) {
				t.Errorf("%d: %v %v", status, others, err)
			}
		}
		asked := 0
		for _, r := range f.fake.requests() {
			if strings.Contains(r, "/labs/similar-artists") {
				asked++
			}
		}
		if asked != 1 {
			t.Errorf("%d: ListenBrainz asked %d times", status, asked)
		}
		// Away for now is asked again soon, so it is not kept.
		if _, err := f.st.ArtistInfo(f.ctx, alpha); (err == nil) != (status == http.StatusForbidden) {
			t.Errorf("%d: kept: %v", status, err)
		}
	}
}

func TestTopSongsComeFromListenBrainzWithoutDeezer(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "mb-alpha")
	f.add(alpha, "Alpha", song{title: "Deep Cut"}, song{title: "Hit"}, song{title: "Second"})
	f.deezerFails("Alpha", http.StatusForbidden)
	f.fake.answer("/lb/1/lb-radio/artist/mb-alpha", js(map[string]any{"mb-alpha": []map[string]any{
		{"recording_mbid": "r-second", "total_listen_count": 5},
		{"recording_mbid": "r-hit", "total_listen_count": 50},
		{"recording_mbid": "r-unknown", "total_listen_count": 9},
	}}))
	named := func(title string) map[string]any {
		return map[string]any{"recording": map[string]any{"name": title}, "artist": map[string]any{"name": "Alpha"},
			"release": map[string]any{"name": ""}}
	}
	f.fake.answer("/lb/1/metadata/recording/", js(map[string]any{"r-hit": named("Hit"), "r-second": named("Second")}))
	a, _, _ := f.st.Artist(f.ctx, alpha, f.libs)
	got, err := f.svc.TopSongs(f.ctx, a, 5, f.userID, f.libs)
	if err != nil || !slices.Equal(f.titles(got), []string{"Alpha/Hit", "Alpha/Second"}) {
		t.Errorf("top %v: %v", f.titles(got), err)
	}
	// LB Radio draws at random: only the most listened ones asked for whole,
	// and all of them where those are few, are the top.
	asked := strings.Join(f.fake.requests(), "\n")
	if !strings.Contains(asked, "pop_begin=90") || !strings.Contains(asked, "pop_begin=0&") {
		t.Errorf("asked %s", asked)
	}
}

func TestAMixAsksListenBrainzOnceForAllItsArtists(t *testing.T) {
	f := newFixture(t)
	alpha, beta := f.artist("Alpha", "mb-alpha"), f.artist("Beta", "mb-beta")
	f.add(alpha, "Alpha", song{title: "A1"}, song{title: "A2"})
	f.add(beta, "Beta", song{title: "B1"}, song{title: "B2"})
	f.deezerFails("Alpha", http.StatusForbidden)
	f.fake.answer("/labs/similar-artists/json?mb-alpha", js([]map[string]any{{"artist_mbid": "mb-beta", "name": "Beta", "score": 5}}))
	f.fake.answer("/lb/1/lb-radio/artist/mb-alpha", js(map[string]any{
		"mb-alpha": []map[string]any{{"recording_mbid": "r-a", "total_listen_count": 5}},
		"mb-beta":  []map[string]any{{"recording_mbid": "r-b", "total_listen_count": 5}},
	}))
	f.fake.answer("/lb/1/metadata/recording/", js(map[string]any{
		"r-a": map[string]any{"recording": map[string]any{"name": "A1"}, "artist": map[string]any{"name": "Alpha"}},
		"r-b": map[string]any{"recording": map[string]any{"name": "B1"}, "artist": map[string]any{"name": "Beta"}},
	}))
	a, _, _ := f.st.Artist(f.ctx, alpha, f.libs)
	got, err := f.svc.artistMix(f.svc.answering(f.ctx), a, 10, f.userID, f.libs)
	titles := f.titles(got)
	slices.Sort(titles)
	// Their top songs only: without them it would be any song of theirs.
	if err != nil || !slices.Equal(titles, []string{"Alpha/A1", "Beta/B1"}) {
		t.Errorf("mix %v: %v", titles, err)
	}
	asked := 0
	for _, r := range f.fake.requests() {
		if strings.Contains(r, "/lb/1/lb-radio/") {
			asked++
			if !strings.Contains(r, "max_similar_artists=15") {
				t.Errorf("asked for the artist alone: %s", r)
			}
		}
	}
	if asked != 1 {
		t.Errorf("ListenBrainz asked %d times", asked)
	}
}

// Deezer refuses with a 200 and an error in it: taken for an answer, the
// artist would be kept as one without anything similar.
func TestDeezersQuotaIsNotTakenForAnAnswer(t *testing.T) {
	f := newFixture(t)
	alpha := f.artist("Alpha", "")
	f.add(alpha, "Alpha", song{title: "Seed"})
	f.fake.answer("/dz/search/artist?q=Alpha", `{"error": {"type": "Exception", "message": "Quota limit exceeded", "code": 4}}`)
	if wait := f.svc.refresh(f.ctx); wait < time.Minute {
		t.Errorf("tries again after %v", wait)
	}
	if _, err := f.st.ArtistInfo(f.ctx, alpha); err == nil {
		t.Error("the refusal was kept as an answer")
	}
}
