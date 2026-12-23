package subsonic

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/artwork"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/similar"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

const (
	owner          = "owner"
	ownerAccountPw = "s3cret"
	stranger       = "stranger"
)

// The generated passwords /rest/ takes, made anew by newEnv.
var ownerPw, strangPw string

// testKey seals the generated passwords in tests.
var testKey = make([]byte, 32)

type env struct {
	t       *testing.T
	srv     *httptest.Server
	api     *Server
	store   *store.Store
	root    string
	ids     map[string]string // title -> song id
	otherPw string            // asOther's, once made
	albums  map[string]string // name -> album id
	// services fakes Deezer and ListenBrainz: path -> JSON answer.
	services *fakeServices
}

// fakeServices answers what it was given, 404 to anything else.
type fakeServices struct {
	mu      sync.Mutex
	url     string
	answers map[string]string
	// handlers answer a path themselves, for answers that depend on the
	// question.
	handlers map[string]http.HandlerFunc
}

func (f *fakeServices) answer(path, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[path] = body
}

func (f *fakeServices) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	body, ok := f.answers[r.URL.Path]
	handler := f.handlers[r.URL.Path]
	f.mu.Unlock()
	if handler != nil {
		handler(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/pic/") {
		img := image.NewRGBA(image.Rect(0, 0, 4, 4))
		img.Set(0, 0, color.RGBA{R: 200, A: 255})
		jpeg.Encode(w, img, nil)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	io.WriteString(w, body)
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWith(t, defaultMusic)
}

// defaultMusic is the suite's library: two artists, three albums, four
// formats, a lyrics file and a cover.
func defaultMusic(t *testing.T, root string) {
	rg := testmusic.Song("Gain", "Alpha", "First", 2)
	rg["REPLAYGAIN_TRACK_GAIN"] = []string{"-7.25 dB"}
	rg["BPM"] = []string{"120"}
	rg["GENRE"] = []string{"Rock"}
	testmusic.Write(t, root, "Alpha/First/01.mp3", testmusic.Song("Opening", "Alpha", "First", 1))
	testmusic.Write(t, root, "Alpha/First/02.flac", rg)
	testmusic.Write(t, root, "Beta/Second/01.opus", testmusic.Song("Björk Cover", "Beta", "Second", 1))
	testmusic.Write(t, root, "Beta/Third/01.m4a", testmusic.Song("Closing", "Beta", "Third", 1))
	os.WriteFile(filepath.Join(root, "Alpha/First/01.lrc"), []byte("[00:01.00]Hello\n[00:02.50]World\n"), 0o644)
	writeJPEG(t, filepath.Join(root, "Alpha/First/cover.jpg"), 800, 600)
}

// newEnvWith is newEnv over the music write puts into the library folder.
func newEnvWith(t *testing.T, write func(t *testing.T, root string)) *env {
	t.Helper()
	testmusic.Require(t)
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	write(t, root)

	if err := st.UseKey(testKey); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureLibrary(ctx, "Music", root); err != nil {
		t.Fatal(err)
	}
	o, err := st.EnsureUser(ctx, owner, ownerAccountPw, true)
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.EnsureUser(ctx, stranger, "other", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ownerPw, err = st.CreateAppPassword(ctx, o.ID, store.KindSignIn, "test"); err != nil {
		t.Fatal(err)
	}
	if _, strangPw, err = st.CreateAppPassword(ctx, u.ID, store.KindApp, "test"); err != nil {
		t.Fatal(err)
	}
	// An account that may see no library at all.
	if _, err := st.DB().Exec(`DELETE FROM user_library WHERE user_id = ?`, u.ID); err != nil {
		t.Fatal(err)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sc := scanner.New(st, 2, log)
	if err := sc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	services := &fakeServices{answers: map[string]string{}}
	fakeSrv := httptest.NewServer(services)
	t.Cleanup(fakeSrv.Close)
	services.url = fakeSrv.URL
	lookups := similar.NewAt(st, "test", log, similar.Addresses{
		Labs: fakeSrv.URL + "/labs", ListenBrainz: fakeSrv.URL + "/lb", Deezer: fakeSrv.URL + "/dz", PictureHosts: []string{"127.0.0.1"},
	})
	covers := artwork.New(st, t.TempDir())
	covers.Fetch = lookups.FetchPicture
	api := New(st, sc, covers, "test", log).WithSimilar(lookups)
	mux := http.NewServeMux()
	mux.Handle("/rest/", api.Handler())
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	e := &env{t: t, srv: srv, api: api, store: st, root: root, ids: map[string]string{}, albums: map[string]string{},
		services: services}
	rows, _ := st.DB().Query(`SELECT id, title FROM song`)
	for rows.Next() {
		var id, title string
		rows.Scan(&id, &title)
		e.ids[title] = id
	}
	rows.Close()
	rows, _ = st.DB().Query(`SELECT id, name FROM album`)
	for rows.Next() {
		var id, name string
		rows.Scan(&id, &name)
		e.albums[name] = id
	}
	rows.Close()
	return e
}

func writeJPEG(t *testing.T, path string, w, h int) {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		for y := range h {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 100, 255})
		}
	}
	var buf bytes.Buffer
	jpeg.Encode(&buf, img, nil)
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *env) raw(method string, params url.Values) *http.Response {
	e.t.Helper()
	resp, err := http.Get(e.srv.URL + "/rest/" + method + "?" + params.Encode())
	if err != nil {
		e.t.Fatal(err)
	}
	return resp
}

func auth(user, pw string, extra ...string) url.Values {
	v := url.Values{"u": {user}, "p": {pw}, "v": {APIVersion}, "c": {"test"}, "f": {"json"}}
	for i := 0; i+1 < len(extra); i += 2 {
		v.Add(extra[i], extra[i+1])
	}
	return v
}

// call returns the subsonic-response object.
func (e *env) call(method string, params url.Values) map[string]any {
	e.t.Helper()
	resp := e.raw(method, params)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	var body map[string]map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		e.t.Fatalf("%s: %v", method, err)
	}
	checkSchema(e.t, method, raw)
	return body["subsonic-response"]
}

func (e *env) ok(method string, extra ...string) map[string]any {
	e.t.Helper()
	r := e.call(method, auth(owner, ownerPw, extra...))
	if r["status"] != "ok" {
		e.t.Fatalf("%s failed: %v", method, r["error"])
	}
	return r
}

// refusalMessage is what a refusal says.
func refusalMessage(resp map[string]any) string {
	msg, _ := resp["error"].(map[string]any)["message"].(string)
	return msg
}

func errorCode(r map[string]any) int {
	if errObj, ok := r["error"].(map[string]any); ok {
		return int(errObj["code"].(float64))
	}
	return -1
}

func TestLoginByPasswordHexPasswordAndToken(t *testing.T) {
	e := newEnv(t)
	if r := e.call("ping", auth(owner, ownerPw)); r["status"] != "ok" || r["type"] != ServerType || r["openSubsonic"] != true {
		t.Fatalf("plain password: %v", r)
	}
	if r := e.call("ping.view", auth(owner, "enc:"+hex.EncodeToString([]byte(ownerPw)))); r["status"] != "ok" {
		t.Fatalf("enc: password: %v", r)
	}
	sum := md5.Sum([]byte(ownerPw + "salty"))
	v := url.Values{"u": {owner}, "t": {hex.EncodeToString(sum[:])}, "s": {"salty"}, "f": {"json"}}
	if r := e.call("ping", v); r["status"] != "ok" {
		t.Fatalf("token: %v", r)
	}
	v.Set("t", strings.Repeat("0", 32))
	if r := e.call("ping", v); errorCode(r) != ErrWrongLogin {
		t.Fatalf("wrong token: %v", r)
	}
	if r := e.call("ping", auth(owner, "nope")); errorCode(r) != ErrWrongLogin {
		t.Fatalf("wrong password: %v", r)
	}
	if r := e.call("ping", auth("nobody", ownerPw)); errorCode(r) != ErrWrongLogin {
		t.Fatalf("unknown user: %v", r)
	}
	if r := e.call("ping", url.Values{"f": {"json"}}); errorCode(r) != ErrMissingParam {
		t.Fatalf("no user: %v", r)
	}
}

// Neither the answer nor the time it takes may tell whether an account
// of that name exists.
func TestAFailedLoginDoesNotTellWhetherTheNameExists(t *testing.T) {
	e := newEnv(t)
	for _, name := range []string{owner, "nobody"} {
		if r := e.call("ping", url.Values{"u": {name}, "f": {"json"}}); errorCode(r) != ErrMissingParam {
			t.Errorf("%s without a password: %v", name, r)
		}
		if r := e.call("ping", auth(name, "enc:zz")); errorCode(r) != ErrWrongLogin {
			t.Errorf("%s with a broken enc: password: %v", name, r)
		}
	}
}

// The account password only gets a generated one (the own API's sign-in);
// /rest/ takes the generated ones, and none once it is revoked.
func TestOnlyGeneratedPasswordsSignIn(t *testing.T) {
	e := newEnv(t)
	if r := e.call("ping", auth(owner, ownerAccountPw)); errorCode(r) != ErrWrongLogin {
		t.Fatalf("the account password got in: %v", r)
	}
	// Another app's user is told what to use instead.
	if msg := refusalMessage(e.call("ping", auth(owner, ownerAccountPw))); !strings.Contains(msg, "app password") {
		t.Errorf("the refusal says %q", msg)
	}
	sum := md5.Sum([]byte(ownerAccountPw + "salty"))
	v := url.Values{"u": {owner}, "t": {hex.EncodeToString(sum[:])}, "s": {"salty"}, "f": {"json"}}
	if r := e.call("ping", v); errorCode(r) != ErrWrongLogin {
		t.Fatalf("the account password got in as a token: %v", r)
	}
	ctx := context.Background()
	u, _ := e.store.UserByName(ctx, owner)
	p, second, err := e.store.CreateAppPassword(ctx, u.ID, store.KindApp, "phone")
	if err != nil {
		t.Fatal(err)
	}
	if r := e.call("ping", auth(owner, second)); r["status"] != "ok" {
		t.Fatalf("a second password: %v", r)
	}
	// Another account's password is not this one's.
	if r := e.call("ping", auth(owner, strangPw)); errorCode(r) != ErrWrongLogin {
		t.Fatalf("another account's password got in: %v", r)
	}
	if err := e.store.RevokeAppPassword(ctx, u.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if r := e.call("ping", auth(owner, second)); errorCode(r) != ErrWrongLogin {
		t.Fatalf("a revoked password got in: %v", r)
	}
	if r := e.call("ping", auth(owner, ownerPw)); r["status"] != "ok" {
		t.Fatalf("revoking one took the other too: %v", r)
	}
}

func TestAnAPIKeyIsAGeneratedPasswordOnItsOwn(t *testing.T) {
	e := newEnv(t)
	key := func(k string, extra ...string) url.Values {
		v := url.Values{"apiKey": {k}, "v": {APIVersion}, "c": {"test"}, "f": {"json"}}
		for i := 0; i+1 < len(extra); i += 2 {
			v.Add(extra[i], extra[i+1])
		}
		return v
	}
	r := e.call("tokenInfo", key(strangPw))
	if info, _ := r["tokenInfo"].(map[string]any); info["username"] != stranger {
		t.Fatalf("whose key: %v", r)
	}
	// Signed in as that account, with its libraries: none.
	if r := e.call("getMusicFolders", key(strangPw)); r["status"] != "ok" || len(r["musicFolders"].(map[string]any)) != 0 {
		t.Errorf("the key's account's folders: %v", r)
	}
	for _, other := range []string{"u", "p", "t", "s"} {
		if r := e.call("ping", key(ownerPw, other, "x")); errorCode(r) != ErrConflictingAuth {
			t.Errorf("apiKey with %s: %v", other, r)
		}
	}
	// An empty key is no key: the usual login decides.
	if r := e.call("ping", key("")); errorCode(r) != ErrMissingParam {
		t.Errorf("an empty key alone: %v", r)
	}
	if r := e.call("ping", auth(owner, ownerPw, "apiKey", "")); r["status"] != "ok" {
		t.Errorf("an empty key beside a password: %v", r)
	}
	if r := e.call("ping", key(strings.ToUpper(ownerPw))); errorCode(r) != ErrInvalidAPIKey {
		t.Errorf("a key not quite right: %v", r)
	}

	// Made before keys existed: found once the start gave it its hash.
	ctx := context.Background()
	if _, err := e.store.DB().Exec(`UPDATE app_password SET key_hash = NULL`); err != nil {
		t.Fatal(err)
	}
	if r := e.call("ping", key(ownerPw)); errorCode(r) != ErrInvalidAPIKey {
		t.Fatalf("without its hash: %v", r)
	}
	if err := e.store.HashKeys(ctx); err != nil {
		t.Fatal(err)
	}
	if r := e.call("ping", key(ownerPw)); r["status"] != "ok" {
		t.Fatalf("after HashKeys: %v", r)
	}
	// The hash finds the row, the sealed password decides.
	if _, err := e.store.DB().Exec(`UPDATE app_password SET sealed = 'AAAA'`); err != nil {
		t.Fatal(err)
	}
	if r := e.call("ping", key(ownerPw)); errorCode(r) != ErrInvalidAPIKey {
		t.Fatalf("a password the key no longer opens: %v", r)
	}
}

func TestAnAPIKeyRevokedOpensNothing(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	u, _ := e.store.UserByName(ctx, owner)
	p, secret, err := e.store.CreateAppPassword(ctx, u.ID, store.KindApp, "phone")
	if err != nil {
		t.Fatal(err)
	}
	v := url.Values{"apiKey": {secret}, "f": {"json"}}
	if r := e.call("ping", v); r["status"] != "ok" {
		t.Fatalf("a new key: %v", r)
	}
	if err := e.store.RevokeAppPassword(ctx, u.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if r := e.call("ping", v); errorCode(r) != ErrInvalidAPIKey {
		t.Fatalf("a revoked key: %v", r)
	}
	// A form post: the body's u is a conflict as much as the query's.
	resp, err := http.PostForm(e.srv.URL+"/rest/ping.view?apiKey="+url.QueryEscape(ownerPw), url.Values{"u": {owner}, "f": {"json"}})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]map[string]any
	json.NewDecoder(resp.Body).Decode(&body)
	if errorCode(body["subsonic-response"]) != ErrConflictingAuth {
		t.Errorf("u in the form: %v", body)
	}
}

func TestAFormPostIsReadLikeAQuery(t *testing.T) {
	e := newEnv(t)
	resp, err := http.PostForm(e.srv.URL+"/rest/getSong.view", auth(owner, ownerPw, "id", e.ids["Opening"]))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]map[string]any
	json.NewDecoder(resp.Body).Decode(&body)
	if body["subsonic-response"]["status"] != "ok" {
		t.Fatalf("%v", body)
	}
}

// Every route, as an account that may see no library. Nothing of the
// library may show, and a route missing from this table fails the test,
// so a new one cannot arrive without its access being thought about.
func TestAnAccountWithoutLibrariesSeesNothingAnywhere(t *testing.T) {
	e := newEnv(t)
	song, album := e.ids["Opening"], e.albums["First"]
	var artist string
	e.store.DB().QueryRow(`SELECT id FROM artist WHERE name = 'Alpha'`).Scan(&artist)
	// The owner's public playlist, favourites and queue: none of what is
	// in them may reach the stranger.
	created := e.ok("createPlaylist", "name", "Shared", "songId", song)
	playlist := created["playlist"].(map[string]any)["id"].(string)
	e.ok("updatePlaylist", "playlistId", playlist, "public", "true")
	e.ok("star", "id", song, "albumId", album, "artistId", artist)
	e.ok("savePlayQueue", "id", song)
	// A ticket made out to the stranger for the owner's song: the stream
	// still asks whether the song may be seen.
	strangerID, _ := e.store.UserByName(context.Background(), stranger)
	var size int64
	e.store.DB().QueryRow(`SELECT size FROM song WHERE id = ?`, song).Scan(&size)
	// AudioMuse names the owner's songs to anyone who asks.
	e.withAudioMuse()
	e.similarOnAudioMuse(e.row("Opening", "0.1"))
	e.services.answer("/am/api/find_path", `{"path": [`+e.row("Opening", "0.1")+`]}`)
	ticketFor, err := e.api.issue(ticket{User: strangerID.ID, Song: song, Size: size, Expires: time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	params := map[string][]string{
		"ping": nil, "getLicense": nil, "getOpenSubsonicExtensions": nil, "getMusicFolders": nil, "tokenInfo": nil,
		"getIndexes": nil, "getMusicDirectory": {"id", album}, "getAlbumList": {"type", "alphabeticalByName", "size", "50"},
		"search2": {"query", ""}, "getStarred": nil, "getBookmarks": nil, "getAvatar": {"username", owner},
		"reportPlayback":       {"mediaId", song, "mediaType", "song", "positionMs", "0", "state", "playing"},
		"getTranscodeDecision": {"mediaId", song, "mediaType", "song"},
		"getTranscodeStream":   {"mediaId", song, "mediaType", "song", "transcodeParams", ticketFor},
		"createBookmark":       {"id", song, "position", "1000"}, "deleteBookmark": {"id", song},
		"getArtists": nil, "getArtist": {"id", artist}, "getAlbum": {"id", album}, "getSong": {"id", song},
		"getGenres": nil, "getArtistInfo2": {"id", artist}, "getAlbumInfo2": {"id", album},
		"getSimilarSongs2": {"id", song}, "getTopSongs": {"artist", "Alpha"},
		"getSonicSimilarTracks": {"id", song}, "findSonicPath": {"startSongId", song, "endSongId", song},
		"getArtistInfo": {"id", artist}, "getAlbumInfo": {"id", album}, "getSimilarSongs": {"id", song},
		"getAlbumList2": {"type", "alphabeticalByName", "size", "50"}, "getRandomSongs": {"size", "50"},
		"getSongsByGenre": {"genre", "Rock"}, "getStarred2": nil, "getNowPlaying": nil,
		"search3": {"query", ""}, "stream": {"id", song}, "download": {"id", song},
		"getCoverArt": {"id", "al-" + album}, "getLyrics": {"title", "Opening"},
		"getLyricsBySongId": {"id", song}, "getUser": {"username", owner}, "getUsers": nil,
		"getScanStatus": nil, "startScan": nil, "getPlaylists": nil, "getPlayQueue": nil,
		"getPlayQueueByIndex": nil, "getInternetRadioStations": nil, "scrobble": {"id", song},
		"getPlaylist": {"id", playlist}, "star": {"id", song}, "unstar": {"id", song},
		"setRating": {"id", song, "rating", "5"}, "createPlaylist": {"name", "x", "songId", song},
		"updatePlaylist": {"playlistId", playlist, "songIdToAdd", song}, "deletePlaylist": {"id", playlist},
		"savePlayQueue": {"id", song}, "savePlayQueueByIndex": {"id", song},
		"createInternetRadioStation": {"name", "x", "streamUrl", "http://x"},
		"updateInternetRadioStation": {"id", "x"}, "deleteInternetRadioStation": {"id", "x"},
	}
	var routes []string
	for name := range e.api.routes() {
		routes = append(routes, name)
	}
	sort.Strings(routes)
	secrets := []string{song, album, artist, "Opening", "First", "Alpha", "Hello"}
	for _, route := range routes {
		extra, ok := params[route]
		if !ok {
			t.Errorf("route %s is not in this table: add it with how it must answer a stranger", route)
			continue
		}
		resp := e.raw(route, auth(stranger, strangPw, extra...))
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		for _, s := range secrets {
			if bytes.Contains(body, []byte(s)) {
				t.Errorf("%s shows %q to an account without libraries: %s", route, s, body)
			}
		}
		if bytes.HasPrefix(body, []byte("ID3")) || bytes.HasPrefix(body, []byte{0xff, 0xd8}) {
			t.Errorf("%s sends a file to an account without libraries", route)
		}
	}
}

func TestAnEmptySearchPagesThroughEverySongOnce(t *testing.T) {
	e := newEnv(t)
	seen := map[string]int{}
	for offset := 0; offset < 10; offset += 3 {
		r := e.ok("search3", "query", `""`, "songCount", "3", "songOffset", itoa(offset), "artistCount", "0", "albumCount", "0")
		res, _ := r["searchResult3"].(map[string]any)
		songs, _ := res["song"].([]any)
		for _, s := range songs {
			seen[s.(map[string]any)["id"].(string)]++
		}
	}
	if len(seen) != 4 {
		t.Fatalf("songs seen: %d", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Fatalf("%s seen %d times", id, n)
		}
	}
}

func TestSearchMatchesPrefixesWithoutDiacritics(t *testing.T) {
	e := newEnv(t)
	r := e.ok("search3", "query", "bjo cov", "artistCount", "0", "albumCount", "0")
	songs := r["searchResult3"].(map[string]any)["song"].([]any)
	if len(songs) != 1 || songs[0].(map[string]any)["title"] != "Björk Cover" {
		t.Fatalf("%v", songs)
	}
	// FTS syntax in a query is taken as text, not as an operator.
	e.ok("search3", "query", `NOT "("`)
}

func TestAlbumListsPageInOrder(t *testing.T) {
	e := newEnv(t)
	var names []string
	for offset := 0; offset < 4; offset += 2 {
		r := e.ok("getAlbumList2", "type", "alphabeticalByName", "size", "2", "offset", itoa(offset))
		list, _ := r["albumList2"].(map[string]any)["album"].([]any)
		for _, a := range list {
			names = append(names, a.(map[string]any)["name"].(string))
		}
	}
	if strings.Join(names, ",") != "First,Second,Third" {
		t.Fatalf("%v", names)
	}
	r := e.call("getAlbumList2", auth(owner, ownerPw, "type", "nonsense"))
	if r["status"] != "failed" {
		t.Fatal("an unknown list type was accepted")
	}
}

func TestASongCarriesWhatBeaconReads(t *testing.T) {
	e := newEnv(t)
	s := e.ok("getSong", "id", e.ids["Gain"])["song"].(map[string]any)
	if s["replayGain"].(map[string]any)["trackGain"] != -7.25 {
		t.Fatalf("replayGain %v", s["replayGain"])
	}
	if s["bpm"] != 120.0 || s["genre"] != "Rock" || s["suffix"] != "flac" || s["albumId"] != e.albums["First"] {
		t.Fatalf("%v", s)
	}
	if !strings.HasPrefix(s["coverArt"].(string), "al-"+e.albums["First"]+"_") {
		t.Fatalf("cover id carries no version: %v", s["coverArt"])
	}
	for _, list := range []string{"artists", "albumArtists", "genres", "isrc", "moods"} {
		if _, isList := s[list].([]any); !isList {
			t.Errorf("%s is %v, not a list", list, s[list])
		}
	}
}

func TestStreamServesRanges(t *testing.T) {
	e := newEnv(t)
	v := auth(owner, ownerPw, "id", e.ids["Opening"])
	req, _ := http.NewRequest("GET", e.srv.URL+"/rest/stream.view?"+v.Encode(), nil)
	req.Header.Set("Range", "bytes=0-9")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || len(body) != 10 || resp.Header.Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("%d %d %s", resp.StatusCode, len(body), resp.Header.Get("Content-Type"))
	}
}

func TestCoversAreScaledAndMissingOnesAre404(t *testing.T) {
	e := newEnv(t)
	resp := e.raw("getCoverArt", auth(owner, ownerPw, "id", "al-"+e.albums["First"], "size", "64"))
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	cfg, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || cfg.Width != 64 || cfg.Height != 48 {
		t.Fatalf("scaled cover: %v %+v", err, cfg)
	}
	resp = e.raw("getCoverArt", auth(owner, ownerPw, "id", "al-"+e.albums["Third"]))
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("no cover: %d", resp.StatusCode)
	}
}

func TestLyricsComeFromTheSidecarFile(t *testing.T) {
	e := newEnv(t)
	r := e.ok("getLyricsBySongId", "id", e.ids["Opening"])
	list := r["lyricsList"].(map[string]any)["structuredLyrics"].([]any)
	l := list[0].(map[string]any)
	lines := l["line"].([]any)
	if l["synced"] != true || len(lines) != 2 || lines[1].(map[string]any)["start"] != 2500.0 {
		t.Fatalf("%v", l)
	}
}

func TestArtistsAreIndexedByLetter(t *testing.T) {
	e := newEnv(t)
	idx := e.ok("getArtists")["artists"].(map[string]any)["index"].([]any)
	if len(idx) != 2 || idx[0].(map[string]any)["name"] != "A" {
		t.Fatalf("%v", idx)
	}
}

func TestOnlyAnAdministratorMayScanOrListAccounts(t *testing.T) {
	e := newEnv(t)
	if _, err := e.store.DB().Exec(`INSERT INTO user_library SELECT u.id, l.id FROM user u, library l WHERE u.username = ?`, stranger); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"startScan", "getUsers"} {
		if r := e.call(m, auth(stranger, strangPw)); errorCode(r) != ErrNotAuthorized {
			t.Errorf("%s: %v", m, r)
		}
	}
	if r := e.call("getUser", auth(stranger, strangPw, "username", owner)); errorCode(r) != ErrNotAuthorized {
		t.Errorf("getUser of someone else: %v", r)
	}
}

func TestXMLIsTheDefault(t *testing.T) {
	e := newEnv(t)
	v := auth(owner, ownerPw, "id", e.albums["First"])
	v.Del("f")
	resp := e.raw("getAlbum", v)
	defer resp.Body.Close()
	var doc struct {
		XMLName xml.Name
		Status  string `xml:"status,attr"`
		Album   struct {
			Name  string `xml:"name,attr"`
			Songs []struct {
				Title string `xml:"title,attr"`
			} `xml:"song"`
		} `xml:"album"`
	}
	if err := xml.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatal(err)
	}
	if doc.XMLName.Local != "subsonic-response" || doc.Status != "ok" || doc.Album.Name != "First" || len(doc.Album.Songs) != 2 {
		t.Fatalf("%+v", doc)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestAnAlbumWithAVersionIsNamedWithIt(t *testing.T) {
	e := newEnv(t)
	if _, err := e.store.DB().Exec(`UPDATE album SET version = 'debut album' WHERE id = ?`, e.albums["Third"]); err != nil {
		t.Fatal(err)
	}
	al := e.ok("getAlbum", "id", e.albums["Third"])["album"].(map[string]any)
	if al["name"] != "Third (debut album)" || al["version"] != "debut album" {
		t.Fatalf("album %v / %v", al["name"], al["version"])
	}
	if s := al["song"].([]any)[0].(map[string]any); s["album"] != "Third (debut album)" {
		t.Fatalf("song's album %v", s["album"])
	}
	if got := withVersion("Duran Duran (Debut Album)", "debut album"); got != "Duran Duran (Debut Album)" {
		t.Fatalf("named twice: %q", got)
	}
}

func TestAnUnknownMethodIsA404(t *testing.T) {
	e := newEnv(t)
	if resp := e.raw("noSuchMethod", auth(owner, ownerPw)); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("an unknown method answered HTTP %d", resp.StatusCode)
	}
}

func TestNothingScannedYetIsLastModifiedZero(t *testing.T) {
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	api := New(st, scanner.New(st, 1, log), artwork.New(st, t.TempDir()), "test", log)
	if got := api.lastModified(); got != 0 {
		t.Fatalf("lastModified %d", got)
	}
}

// Stored composed, on disk decomposed: what a share written from a Mac
// looks like. The song, its .lrc and its album's cover file are all found.
func TestFilesAreFoundWhateverTheirUnicodeIsOnDisk(t *testing.T) {
	e := newEnv(t)
	// Decomposed on disk, as macOS and some NAS write it; composed in the
	// database, as the scanner stores every path. Escaped, since the two
	// look the same.
	const nfd, nfc = "A\u0301lpha", "\u00c1lpha"
	if err := os.Rename(filepath.Join(e.root, "Alpha"), filepath.Join(e.root, nfd)); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE song SET path = ? || substr(path, 6) WHERE path LIKE 'Alpha/%'`,
		`UPDATE album SET cover_path = ? || substr(cover_path, 6) WHERE cover_path LIKE 'Alpha/%'`,
	} {
		if _, err := e.store.DB().Exec(q, nfc); err != nil {
			t.Fatal(err)
		}
	}
	resp := e.raw("stream", auth(owner, ownerPw, "id", e.ids["Opening"]))
	resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "audio/") {
		t.Fatalf("stream: %s", ct)
	}
	lyrics := e.ok("getLyricsBySongId", "id", e.ids["Opening"])["lyricsList"].(map[string]any)
	if list, _ := lyrics["structuredLyrics"].([]any); len(list) == 0 || !list[0].(map[string]any)["synced"].(bool) {
		t.Fatalf("the .lrc was not found: %v", lyrics)
	}
	resp = e.raw("getCoverArt", auth(owner, ownerPw, "id", "al-"+e.albums["First"], "size", "50"))
	resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/") {
		t.Fatalf("cover: %s", ct)
	}
}

func TestInfoCallsCarryTheMusicBrainzIDs(t *testing.T) {
	e := newEnv(t)
	var artist string
	e.store.DB().QueryRow(`SELECT id FROM artist WHERE name = 'Alpha'`).Scan(&artist)
	e.store.DB().Exec(`UPDATE artist SET mbz_artist_id = 'artist-mbid' WHERE id = ?`, artist)
	e.store.DB().Exec(`UPDATE album SET mbz_album_id = 'album-mbid' WHERE id = ?`, e.albums["First"])
	if got := e.ok("getArtistInfo2", "id", artist)["artistInfo2"].(map[string]any)["musicBrainzId"]; got != "artist-mbid" {
		t.Fatalf("artist info %v", got)
	}
	if got := e.ok("getAlbumInfo2", "id", e.albums["First"])["albumInfo"].(map[string]any)["musicBrainzId"]; got != "album-mbid" {
		t.Fatalf("album info %v", got)
	}
}

func TestAnyoneMayAskAboutTheirOwnAccount(t *testing.T) {
	e := newEnv(t)
	r := e.call("getUser", auth(stranger, strangPw, "username", strings.ToUpper(stranger)))
	u, _ := r["user"].(map[string]any)
	if u == nil || u["username"] != stranger || u["adminRole"] != false {
		t.Fatalf("%v", r)
	}
	if folders, _ := u["folder"].([]any); len(folders) != 0 {
		t.Fatalf("an account without libraries is shown %v", folders)
	}
	if u := e.ok("getUser", "username", owner)["user"].(map[string]any); u["adminRole"] != true || len(u["folder"].([]any)) != 1 {
		t.Fatalf("owner %v", u)
	}
}

// downloadRole per account: refused, said so in getUser, and stream still
// sends the file, so it is no lock on the files.
func TestAnAccountMayBeKeptFromDownloading(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	song := e.ids["Opening"]
	answer := func(method string) (*http.Response, map[string]any) {
		t.Helper()
		resp := e.raw(method, auth(owner, ownerPw, "id", song))
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var body map[string]map[string]any
		json.Unmarshal(raw, &body)
		return resp, body["subsonic-response"]
	}
	role := func() any {
		return e.ok("getUser", "username", owner)["user"].(map[string]any)["downloadRole"]
	}
	if resp, _ := answer("download"); !strings.HasPrefix(resp.Header.Get("Content-Type"), "audio/") || role() != true {
		t.Fatalf("allowed: %s, role %v", resp.Header.Get("Content-Type"), role())
	}

	u, _ := e.store.UserByName(ctx, owner)
	no := false
	if err := e.store.ChangeUser(ctx, u.ID, store.UserChange{Download: &no}); err != nil {
		t.Fatal(err)
	}
	if _, r := answer("download"); errorCode(r) != ErrNotAuthorized {
		t.Errorf("download: %v", r)
	}
	if _, r := answer("download.view"); errorCode(r) != ErrNotAuthorized {
		t.Errorf("download.view: %v", r)
	}
	if role() != false {
		t.Errorf("downloadRole %v", role())
	}
	if resp, _ := answer("stream"); !strings.HasPrefix(resp.Header.Get("Content-Type"), "audio/") {
		t.Errorf("stream: %s", resp.Header.Get("Content-Type"))
	}
}

// Beacon pages through the catalogue 3000 songs at a time and takes a short
// page for its end: a cap below that stopped it at the cap.
func TestAnEmptySearchGivesAsManySongsAsAsked(t *testing.T) {
	e := newEnv(t)
	db := e.store.DB()
	rows, err := db.Query(`SELECT name FROM pragma_table_info('song') WHERE name NOT IN ('id', 'path')`)
	if err != nil {
		t.Fatal(err)
	}
	var cols []string
	for rows.Next() {
		var c string
		rows.Scan(&c)
		cols = append(cols, c)
	}
	rows.Close()
	list := strings.Join(cols, ", ")
	const copies = 600
	for i := 0; i < copies; i++ {
		if _, err := db.Exec(`INSERT INTO song (id, path, `+list+`) SELECT ?, ?, `+list+` FROM song LIMIT 1`,
			"copy"+itoa(i), "copies/"+itoa(i)+".mp3"); err != nil {
			t.Fatal(err)
		}
	}
	r := e.ok("search3", "query", `""`, "songCount", "3000", "artistCount", "0", "albumCount", "0")
	songs, _ := r["searchResult3"].(map[string]any)["song"].([]any)
	if len(songs) != copies+4 {
		t.Errorf("%d songs of %d", len(songs), copies+4)
	}
}

// Subsonic v1 browses by folder: here, as in Navidrome, artists hold
// albums and albums hold songs.
func TestBrowsingByFolderGoesThroughArtistsAndAlbums(t *testing.T) {
	e := newEnv(t)
	song, album := e.ids["Opening"], e.albums["First"]
	var artist string
	e.store.DB().QueryRow(`SELECT id FROM artist WHERE name = 'Alpha'`).Scan(&artist)
	e.ok("star", "id", song, "albumId", album, "artistId", artist)
	e.ok("setRating", "id", album, "rating", "4")

	idx := e.ok("getIndexes")["indexes"].(map[string]any)
	modified := int64(idx["lastModified"].(float64))
	var found map[string]any
	for _, i := range idx["index"].([]any) {
		for _, a := range i.(map[string]any)["artist"].([]any) {
			if a.(map[string]any)["id"] == artist {
				found = a.(map[string]any)
			}
		}
	}
	if found == nil || found["name"] != "Alpha" || found["starred"] == nil || found["albumCount"] != nil {
		t.Fatalf("Alpha in the index: %v", found)
	}
	since := strconv.FormatInt(modified, 10)
	if got := e.ok("getIndexes", "ifModifiedSince", since)["indexes"].(map[string]any); got["index"] != nil {
		t.Errorf("unchanged since the app's copy, still listed: %v", got)
	}
	if got := e.ok("getIndexes", "ifModifiedSince", strconv.FormatInt(modified-1, 10))["indexes"].(map[string]any); got["index"] == nil {
		t.Error("changed since, not listed")
	}

	dir := e.ok("getMusicDirectory", "id", artist)["directory"].(map[string]any)
	if dir["name"] != "Alpha" || dir["parent"] != nil || dir["starred"] == nil {
		t.Errorf("the artist's directory: %v", dir)
	}
	albums := dir["child"].([]any)
	first := albums[0].(map[string]any)
	if len(albums) != 1 || first["id"] != album || first["isDir"] != true || first["parent"] != artist ||
		first["title"] != "First" || first["starred"] == nil || first["userRating"] != float64(4) {
		t.Errorf("its albums: %v", albums)
	}

	dir = e.ok("getMusicDirectory", "id", album)["directory"].(map[string]any)
	if dir["parent"] != artist || dir["userRating"] != float64(4) || dir["songCount"] != float64(2) {
		t.Errorf("the album's directory: %v", dir)
	}
	var opening map[string]any
	for _, c := range dir["child"].([]any) {
		if c.(map[string]any)["id"] == song {
			opening = c.(map[string]any)
		}
	}
	if opening == nil || opening["isDir"] != false || opening["parent"] != album || opening["starred"] == nil {
		t.Errorf("its songs: %v", dir["child"])
	}
	if r := e.call("getMusicDirectory", auth(owner, ownerPw, "id", song)); errorCode(r) != ErrNotFound {
		t.Errorf("a song as a directory: %v", r)
	}
	if r := e.call("getMusicDirectory", auth(owner, ownerPw, "id", "nothing")); errorCode(r) != ErrNotFound {
		t.Errorf("an unknown directory: %v", r)
	}

	list := e.ok("getAlbumList", "type", "starred")["albumList"].(map[string]any)["album"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["isDir"] != true || list[0].(map[string]any)["userRating"] != float64(4) {
		t.Errorf("starred albums, v1: %v", list)
	}
	if r := e.call("getAlbumList", auth(owner, ownerPw, "type", "byYear")); errorCode(r) != ErrMissingParam {
		t.Errorf("byYear without years: %v", r)
	}

	res := e.ok("search2", "query", "Opening")["searchResult2"].(map[string]any)
	if songs := res["song"].([]any); len(songs) != 1 || songs[0].(map[string]any)["starred"] == nil {
		t.Errorf("search2: %v", res)
	}
	starred := e.ok("getStarred")["starred"].(map[string]any)
	for _, kind := range []string{"artist", "album", "song"} {
		if items, _ := starred[kind].([]any); len(items) != 1 {
			t.Errorf("getStarred %s: %v", kind, starred[kind])
		}
	}
	if starred["album"].([]any)[0].(map[string]any)["isDir"] != true {
		t.Errorf("a starred album, v1: %v", starred["album"])
	}

	// In XML, as the oldest apps read it.
	v := auth(owner, ownerPw, "id", artist)
	v.Set("f", "xml")
	resp := e.raw("getMusicDirectory", v)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Contains(body, []byte(`<directory id="`+artist+`"`)) || !bytes.Contains(body, []byte(`isDir="true"`)) {
		t.Errorf("XML: %s", body)
	}
}

func TestABookmarkIsAPlaceInASongPerAccount(t *testing.T) {
	e := newEnv(t)
	song, other := e.ids["Opening"], e.ids["Closing"]
	e.ok("createBookmark", "id", song, "position", "129000", "comment", "chapter 2")
	e.ok("createBookmark", "id", other, "position", "5000")
	if _, err := e.store.DB().Exec(`UPDATE bookmark SET updated_at = 1`); err != nil {
		t.Fatal(err)
	}
	// Again: replaced, and now the latest.
	e.ok("createBookmark", "id", song, "position", "130000")

	marks := e.ok("getBookmarks")["bookmarks"].(map[string]any)["bookmark"].([]any)
	if len(marks) != 2 {
		t.Fatalf("bookmarks: %v", marks)
	}
	first := marks[0].(map[string]any)
	entry := first["entry"].(map[string]any)
	if entry["id"] != song || first["position"] != float64(130000) || first["comment"] != "" ||
		first["username"] != owner || entry["bookmarkPosition"] != float64(130000) {
		t.Errorf("the latest: %v", first)
	}
	// Every song in any answer carries the account's place in it.
	if got := e.ok("getSong", "id", song)["song"].(map[string]any); got["bookmarkPosition"] != float64(130000) {
		t.Errorf("getSong: %v", got["bookmarkPosition"])
	}
	// Another account sees none of them, and cannot mark a song it may not see.
	if r := e.call("getBookmarks", auth(stranger, strangPw)); r["bookmarks"].(map[string]any)["bookmark"] != nil {
		t.Errorf("a stranger's bookmarks: %v", r)
	}
	if r := e.call("createBookmark", auth(stranger, strangPw, "id", song, "position", "1")); errorCode(r) != ErrNotFound {
		t.Errorf("a stranger's bookmark: %v", r)
	}
	// Without a position at the start, as Navidrome.
	e.ok("createBookmark", "id", song)
	if b := list(e.ok("getBookmarks"), "bookmarks", "bookmark")[0].(map[string]any); b["position"] != float64(0) {
		t.Errorf("without a position: %v", b)
	}
	// Nor one that is no number, or too large for one.
	for _, bad := range []string{"abc", "99999999999999999999"} {
		e.ok("createBookmark", "id", song, "position", bad)
		if b := list(e.ok("getBookmarks"), "bookmarks", "bookmark")[0].(map[string]any); b["position"] != float64(0) {
			t.Errorf("position %s: %v", bad, b["position"])
		}
	}

	// The v1 answers carry the place too.
	album := e.albums["Third"]
	inDir := func(dir map[string]any) any {
		for _, c := range dir["child"].([]any) {
			if c.(map[string]any)["id"] == other {
				return c.(map[string]any)["bookmarkPosition"]
			}
		}
		return nil
	}
	if got := inDir(e.ok("getMusicDirectory", "id", album)["directory"].(map[string]any)); got != float64(5000) {
		t.Errorf("getMusicDirectory: %v", got)
	}
	if got := e.ok("search2", "query", "Closing")["searchResult2"].(map[string]any)["song"].([]any)[0].(map[string]any); got["bookmarkPosition"] != float64(5000) {
		t.Errorf("search2: %v", got["bookmarkPosition"])
	}
	e.ok("star", "id", other)
	if got := e.ok("getStarred")["starred"].(map[string]any)["song"].([]any)[0].(map[string]any); got["bookmarkPosition"] != float64(5000) {
		t.Errorf("getStarred: %v", got["bookmarkPosition"])
	}

	// With the same library, still only its own.
	if _, err := e.store.DB().Exec(`INSERT INTO user_library SELECT u.id, l.id FROM user u, library l WHERE u.username = ?`, stranger); err != nil {
		t.Fatal(err)
	}
	if r := e.call("getBookmarks", auth(stranger, strangPw)); r["bookmarks"].(map[string]any)["bookmark"] != nil {
		t.Errorf("another account's bookmarks: %v", r)
	}
	if r := e.call("getSong", auth(stranger, strangPw, "id", song)); r["song"].(map[string]any)["bookmarkPosition"] != nil {
		t.Errorf("another account's place: %v", r["song"])
	}
	e.ok("deleteBookmark", "id", song)
	e.ok("deleteBookmark", "id", song)
	marks = e.ok("getBookmarks")["bookmarks"].(map[string]any)["bookmark"].([]any)
	if len(marks) != 1 || marks[0].(map[string]any)["entry"].(map[string]any)["id"] != other {
		t.Errorf("after deleting: %v", marks)
	}
	if got := e.ok("getSong", "id", song)["song"].(map[string]any); got["bookmarkPosition"] != nil {
		t.Errorf("a deleted bookmark's place: %v", got["bookmarkPosition"])
	}
}

// After a restart the first scan takes a while: an app asking whether
// anything changed since its copy is told by the last scan before it.
func TestTheIndexKnowsTheLastScanBeforeARestart(t *testing.T) {
	e := newEnv(t)
	modified := int64(e.ok("getIndexes")["indexes"].(map[string]any)["lastModified"].(float64))
	restarted := New(e.store, scanner.New(e.store, 1, slog.New(slog.NewTextHandler(io.Discard, nil))), artwork.New(e.store, t.TempDir()), "test", slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv := httptest.NewServer(restarted.Handler())
	defer srv.Close()
	v := auth(owner, ownerPw, "ifModifiedSince", strconv.FormatInt(modified-1000, 10))
	resp, err := http.Get(srv.URL + "/rest/getIndexes?" + v.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]map[string]any
	json.NewDecoder(resp.Body).Decode(&body)
	idx := body["subsonic-response"]["indexes"].(map[string]any)
	if idx["lastModified"] == float64(0) || idx["index"] == nil {
		t.Errorf("after a restart: %v", idx)
	}
}

// get sends a GET to the API and answers the response, read whole.
func (e *env) get(method string, params url.Values) (*http.Response, []byte) {
	e.t.Helper()
	resp := e.raw(method, params)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, body
}

func TestStreamTranscodesWhenAskedAndOtherwiseSendsTheFile(t *testing.T) {
	e := newEnv(t)
	gain, opening := e.ids["Gain"], e.ids["Opening"] // a flac, an mp3
	original, _ := os.ReadFile(filepath.Join(e.root, "Alpha/First/02.flac"))

	// Nothing asked: the file itself, as AudioMuse needs it.
	if resp, body := e.get("stream", auth(owner, ownerPw, "id", gain)); !bytes.Equal(body, original) || resp.Header.Get("Content-Type") != "audio/flac" {
		t.Errorf("unasked: %s, %d bytes", resp.Header.Get("Content-Type"), len(body))
	}
	resp, body := e.get("stream", auth(owner, ownerPw, "id", gain, "format", "mp3", "maxBitRate", "128"))
	if resp.Header.Get("Content-Type") != "audio/mpeg" || resp.Header.Get("Accept-Ranges") != "none" ||
		!(bytes.HasPrefix(body, []byte("ID3")) || (len(body) > 1 && body[0] == 0xff && body[1]&0xe0 == 0xe0)) {
		t.Errorf("mp3: %v, starts %x", resp.Header, body[:min(len(body), 4)])
	}
	if _, body := e.get("stream", auth(owner, ownerPw, "id", gain, "format", "opus")); !bytes.HasPrefix(body, []byte("OggS")) {
		t.Errorf("opus starts %q", body[:min(len(body), 4)])
	}
	// Only a bit rate the file is above: the default format.
	if resp, _ := e.get("stream", auth(owner, ownerPw, "id", gain, "maxBitRate", "64")); resp.Header.Get("Content-Type") != "audio/ogg" {
		t.Errorf("only a bit rate: %s", resp.Header.Get("Content-Type"))
	}
	// raw, and download, are the file whatever is asked.
	for _, method := range []string{"stream", "download"} {
		format := map[string]string{"stream": "raw", "download": "mp3"}[method]
		if _, body := e.get(method, auth(owner, ownerPw, "id", gain, "format", format)); !bytes.Equal(body, original) {
			t.Errorf("%s with %s: not the file", method, format)
		}
	}
	// The length, estimated when asked for.
	resp, _ = e.get("stream", auth(owner, ownerPw, "id", opening, "format", "opus", "maxBitRate", "64", "estimateContentLength", "true"))
	if n, _ := strconv.Atoi(resp.Header.Get("Content-Length")); n <= 0 {
		t.Errorf("estimated length %q", resp.Header.Get("Content-Length"))
	}

	// An app's own setting, on its password, unless the request says.
	ctx := context.Background()
	u, _ := e.store.UserByName(ctx, owner)
	app, secret, err := e.store.CreateAppPassword(ctx, u.ID, store.KindApp, "phone")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.SetAppStream(ctx, u.ID, app.ID, new("opus"), new(96)); err != nil {
		t.Fatal(err)
	}
	if resp, _ := e.get("stream", auth(owner, secret, "id", gain)); resp.Header.Get("Content-Type") != "audio/ogg" {
		t.Errorf("the app's opus: %s", resp.Header.Get("Content-Type"))
	}
	if resp, _ := e.get("stream", url.Values{"apiKey": {secret}, "id": {gain}}); resp.Header.Get("Content-Type") != "audio/ogg" {
		t.Errorf("the app's opus, signed in by key: %s", resp.Header.Get("Content-Type"))
	}
	if resp, _ := e.get("stream", url.Values{"apiKey": {secret}, "id": {gain}, "format": {"mp3"}}); resp.Header.Get("Content-Type") != "audio/mpeg" {
		t.Errorf("the request over the app: %s", resp.Header.Get("Content-Type"))
	}
	// Beacon's own sign-in has no setting: the file.
	if _, body := e.get("stream", auth(owner, ownerPw, "id", gain)); !bytes.Equal(body, original) {
		t.Error("Beacon's sign-in got a transcode")
	}
}

func TestATranscodeFfmpegCannotReadIsAnError(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile(filepath.Join(e.root, "Alpha/First/02.flac"), []byte("not audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := e.call("stream", auth(owner, ownerPw, "id", e.ids["Gain"], "format", "mp3"))
	if errorCode(r) != ErrGeneric {
		t.Errorf("%v", r)
	}
}

func TestLyricsLinkedFromOutsideTheLibraryAreNotRead(t *testing.T) {
	e := newEnv(t)
	lrc := filepath.Join(e.root, "Alpha/First/01.lrc")
	outside := filepath.Join(t.TempDir(), "secret")
	inside := filepath.Join(e.root, "words.lrc")
	for _, file := range []string{outside, inside} {
		if err := os.WriteFile(file, []byte("[00:01.00]Linked\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for target, want := range map[string]int{outside: 0, inside: 1} {
		if err := os.Remove(lrc); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, lrc); err != nil {
			t.Fatal(err)
		}
		lyrics := e.ok("getLyricsBySongId", "id", e.ids["Opening"])["lyricsList"].(map[string]any)
		if got, _ := lyrics["structuredLyrics"].([]any); len(got) != want {
			t.Errorf("linked to %s: %d lyrics, want %d", target, len(got), want)
		}
	}
}
