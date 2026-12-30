package api

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/artwork"
	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/measure"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/sorting"
	"github.com/mihaitom/beacon/library/internal/soundcheck"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/subsonic"
	"github.com/mihaitom/beacon/library/internal/tagbulk"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/takein"
	"github.com/mihaitom/beacon/library/internal/testmusic"
	"github.com/mihaitom/beacon/library/internal/trash"
)

const (
	admin           = "admin"
	adminAccountPw  = "s3cret"
	member          = "member"
	memberAccountPw = "other"
)

// The generated passwords the API takes, made anew by newEnv: sign-ins to
// Beacon, as connect sends, since an app password opens only the music.
var adminPw, memberPw string

type env struct {
	t     *testing.T
	srv   *httptest.Server
	store *store.Store
	root  string
	// music is the root libraries are made from; the env's own library
	// lies outside it, so a new one never overlaps that.
	music string
	scan  func() error
	// scanning says whether the scanner is taken, by a tag change too.
	scanning func() bool
	busy     *atomic.Bool
	// scans counts the scans the API asked for.
	scans *atomic.Int32
	dupes *duplicates.Job
	own   *Server
	// takeIn is never run: what is queued stays waiting.
	takeIn *takein.Job
	// inbox is the import folder, looked at once a test runs imports.
	inbox   string
	imports *importing.Job
}

// preparedDB is a database with its tables and the two accounts, made once
// per test run: the migrations and the password hashes took more than half of
// every test, and each new migration made that longer.
var preparedDB = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "apitest-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ctx, path := context.Background(), filepath.Join(dir, "library.db")
	st, err := store.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	_, adminErr := st.EnsureUser(ctx, admin, adminAccountPw, true)
	_, memberErr := st.EnsureUser(ctx, member, memberAccountPw, false)
	// Closed before it is read: that brings everything into the one file.
	if err := errors.Join(adminErr, memberErr, st.Close()); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

func newEnv(t *testing.T) *env {
	t.Helper()
	testmusic.Require(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	root := t.TempDir()
	db, err := preparedDB()
	if err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "library.db")
	if err := os.WriteFile(dbPath, db, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.UseKey(make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureLibrary(ctx, "Music", root); err != nil {
		t.Fatal(err)
	}
	// Both are there already; this gives them the library.
	a, err := st.EnsureUser(ctx, admin, adminAccountPw, true)
	if err != nil {
		t.Fatal(err)
	}
	m, err := st.EnsureUser(ctx, member, memberAccountPw, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, adminPw, err = st.CreateAppPassword(ctx, a.ID, store.KindSignIn, "test"); err != nil {
		t.Fatal(err)
	}
	if _, memberPw, err = st.CreateAppPassword(ctx, m.ID, store.KindSignIn, "test"); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sc := scanner.New(st, 2, log)
	sub := subsonic.New(st, sc, artwork.New(st, t.TempDir()), "test", log)
	job := measure.New(st, func() bool { return sc.Status().Scanning },
		measure.Config{FFmpeg: "ffmpeg", Workers: 1}, log)
	music := t.TempDir()
	busy, scans := &atomic.Bool{}, &atomic.Int32{}
	dupes := duplicates.New(st, nil, log)
	// Room for anything, however full the disk the tests run on is.
	taking := takein.New(st, refusingServer{}, func() {}, log).
		WithFree(func(string) (uint64, error) { return 1 << 40, nil })
	tagJob := tagging.New(st, sc, t.TempDir(), log)
	inbox := t.TempDir()
	imports := importing.New(inbox, st, tagJob, nil, func() {}, func() time.Time { return sc.Status().LastScan }, log)
	bulk := tagbulk.New(st, tagJob, musicbrainz{}, log)
	own := New(ctx, sub, st, job, "test", log).WithDuplicates(dupes).WithTrash(trash.New(st, log)).WithTakeIn(taking).WithTagging(tagJob).WithTagBulk(bulk).WithSorting(sorting.New(st, tagJob, sorting.Connect{Connect: importing.NewConnect("http://127.0.0.1:1", "")}, log)).WithSoundCheck(soundcheck.New(st, importing.NewConnect("http://127.0.0.1:1", ""), log)).WithImport(imports).WithScrobbling(fakeTokens{}).WithSetup(Setup{
		MusicRoot:   music,
		StartScan:   func() { scans.Add(1) },
		Unavailable: sc.Unavailable,
		Scanning:    func() bool { return busy.Load() || sc.Status().Scanning },
		Scans:       sc.Tasks,
		WhileIdle: func(f func() error) error {
			if busy.Load() {
				return scanner.ErrBusy
			}
			return sc.WhileIdle(ctx, f)
		},
	})
	mux := http.NewServeMux()
	mux.Handle(Prefix, own.Handler())
	mux.Handle(Prefix+"/", own.Handler())
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	e := &env{t: t, srv: srv, store: st, root: root, music: music, own: own,
		scan: func() error { return sc.Run(ctx) }, scanning: func() bool { return sc.WhileIdle(ctx, func() error { return nil }) != nil }, busy: busy, scans: scans, dupes: dupes, takeIn: taking, inbox: inbox, imports: imports}
	e.song("A/1.mp3")
	if err := sc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) song(rel string) string {
	e.t.Helper()
	return e.songAt(filepath.Join(e.root, rel), rel)
}

// songAt writes a two-second song titled rel at p.
func (e *env) songAt(p, rel string) string {
	e.t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	out, err := exec.Command("ffmpeg", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "sine=duration=2",
		"-metadata", "album=A", "-metadata", "title="+rel, p).CombinedOutput()
	if err != nil {
		e.t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	return p
}

// credentials as connect sends them: a token and a salt.
func credentials(user, password string) url.Values {
	salt := "abc123"
	sum := md5.Sum([]byte(password + salt))
	return url.Values{"u": {user}, "t": {hex.EncodeToString(sum[:])}, "s": {salt}}
}

func (e *env) do(method, path string, creds url.Values, body string) (int, map[string]any) {
	e.t.Helper()
	var out map[string]any
	code := e.request(method, path, creds, body, &out)
	return code, out
}

// doList is do for an answer that is a list.
func (e *env) doList(method, path string, creds url.Values) (int, []map[string]any) {
	e.t.Helper()
	var out []map[string]any
	code := e.request(method, path, creds, "", &out)
	return code, out
}

func (e *env) request(method, path string, creds url.Values, body string, out any) int {
	e.t.Helper()
	u := e.srv.URL + Prefix + path
	if creds != nil {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		u += sep + creds.Encode()
	}
	req, _ := http.NewRequest(method, u, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	json.NewDecoder(resp.Body).Decode(out)
	return resp.StatusCode
}

// call is a request a route answers 2xx to, made fresh for each try: some
// delete what they are given.
type call func(e *env) (path, body string)

func fixed(path, body string) call { return func(*env) (string, string) { return path, body } }

// Every route with who may call it, wrong or no credentials and a
// non-admin included. A route added without a line here fails, so none is
// open by accident.
func TestEveryRouteSaysWhoMayCallIt(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	throwawayUser := func(e *env) string {
		u, err := e.store.CreateUser(ctx, "throwaway-"+store.NewID(), "pw", false)
		if err != nil {
			e.t.Fatal(err)
		}
		return u.ID
	}
	table := map[string]struct {
		access access
		call   call
	}{
		"POST /sign-in":       {anyone, fixed("/sign-in", `{"username": "admin", "password": "s3cret"}`)},
		"GET /setup":          {anyone, fixed("/setup", "")},
		"POST /setup":         {anyone, fixed("/setup", `{"code": "x", "username": "a", "password": "b"}`)},
		"POST /setup/folders": {anyone, fixed("/setup/folders", `{"code": "x"}`)},
		"POST /setup/reset":   {anyone, fixed("/setup/reset", `{"code": "x", "username": "a", "password": "b"}`)},
		"POST /sign-out":      {anyAccount, fixed("/sign-out", "")},

		"GET /account":                   {anyAccount, fixed("/account", "")},
		"PATCH /account":                 {anyAccount, nil}, // the current password differs, see below
		"GET /account/passwords":         {anyAccount, fixed("/account/passwords", "")},
		"POST /account/passwords":        {anyAccount, fixed("/account/passwords", `{"name": "phone"}`)},
		"DELETE /account/passwords/{id}": {anyAccount, nil},
		"PATCH /account/passwords/{id}":  {anyAccount, nil},
		"GET /account/scrobbling":        {anyAccount, fixed("/account/scrobbling", "")},
		"POST /account/scrobbling": {anyAccount, fixed("/account/scrobbling",
			`{"kind": "listenbrainz", "token": "good"}`)},
		"DELETE /account/scrobbling/{id}": {anyAccount, nil},
		"GET /playlists/{id}":             {anyAccount, nil}, // the caller's own, see below
		"POST /playlists": {anyAccount, fixed("/playlists",
			`{"name": "Loved", "rules": {"all": [{"is": {"loved": true}}]}}`)},
		"PATCH /playlists/{id}":      {anyAccount, nil},
		"GET /account/move-in":       {anyAccount, fixed("/account/move-in", "")},
		"GET /account/move-in/plays": {anyAccount, fixed("/account/move-in/plays", "")},
		"POST /account/move-in/check": {anyAccount, fixed("/account/move-in/check",
			`{"songs": [{"ref": "x", "title": "Nothing"}]}`)},
		"POST /account/move-in": {anyAccount, fixed("/account/move-in", `{}`)},

		"GET /users": {adminOnly, fixed("/users", "")},
		"POST /users": {adminOnly, func(*env) (string, string) {
			return "/users", `{"username": "u-` + store.NewID() + `", "password": "pw"}`
		}},
		"PATCH /users/{id}": {adminOnly, func(e *env) (string, string) {
			return "/users/" + throwawayUser(e), `{"admin": true}`
		}},
		"DELETE /users/{id}": {adminOnly, func(e *env) (string, string) { return "/users/" + throwawayUser(e), "" }},

		"GET /libraries":         {adminOnly, fixed("/libraries", "")},
		"GET /libraries/folders": {adminOnly, fixed("/libraries/folders", "")},
		"POST /libraries": {adminOnly, func(e *env) (string, string) {
			return "/libraries", `{"folder": "` + e.folder() + `"}`
		}},
		"PATCH /libraries/{id}": {adminOnly, func(e *env) (string, string) {
			return "/libraries/" + e.throwawayLibrary(), `{"name": "x"}`
		}},
		"DELETE /libraries/{id}": {adminOnly, func(e *env) (string, string) {
			return "/libraries/" + e.throwawayLibrary(), ""
		}},

		"GET /{$}":             {adminOnly, fixed("", "")},
		"GET /settings":        {adminOnly, fixed("/settings", "")},
		"PATCH /settings":      {adminOnly, fixed("/settings", `{"externalInfo": true}`)},
		"GET /measure":         {adminOnly, fixed("/measure", "")},
		"POST /measure":        {adminOnly, fixed("/measure", `{"loudness": true}`)},
		"POST /measure/pause":  {adminOnly, fixed("/measure/pause", "")},
		"POST /measure/resume": {adminOnly, fixed("/measure/resume", "")},
		"POST /measure/stop":   {adminOnly, fixed("/measure/stop", "")},
		"GET /missing":         {adminOnly, fixed("/missing", "")},
		"POST /missing/remove": {adminOnly, fixed("/missing/remove", `{"ids": ["nothing"]}`)},
		"POST /songs/delete/preview": {adminOnly, func(e *env) (string, string) {
			return "/songs/delete/preview", `{"songs": ["` + e.presentSong() + `"]}`
		}},
		"POST /songs/delete": {adminOnly, func(e *env) (string, string) {
			e.song("X-" + store.NewID() + "/keep.mp3")
			id := e.songID(e.song("X-" + store.NewID() + "/gone.mp3"))
			return "/songs/delete", `{"songs": ["` + id + `"]}`
		}},
		"GET /deleted":        {adminOnly, fixed("/deleted", "")},
		"POST /deleted/empty": {adminOnly, fixed("/deleted/empty", "")},
		"POST /deleted/{id}/restore": {adminOnly, func(e *env) (string, string) {
			return "/deleted/" + e.deletedSong() + "/restore", ""
		}},
		"GET /missing/{id}/successors": {adminOnly, func(e *env) (string, string) {
			return "/missing/" + e.missingSong() + "/successors", ""
		}},
		"POST /missing/{id}/successor": {adminOnly, func(e *env) (string, string) {
			return "/missing/" + e.missingSong() + "/successor", `{"song": "` + e.presentSong() + `"}`
		}},

		"GET /duplicates":              {adminOnly, fixed("/duplicates", "")},
		"GET /duplicates/search":       {adminOnly, fixed("/duplicates/search", "")},
		"POST /duplicates/search":      {adminOnly, fixed("/duplicates/search", "")},
		"POST /duplicates/search/stop": {adminOnly, fixed("/duplicates/search/stop", "")},
		"POST /duplicates/keep": {adminOnly, func(e *env) (string, string) {
			return "/duplicates/keep", `{"keep": "` + e.presentSong() + `", "drop": "` + e.songID(e.song("B/other.mp3")) + `"}`
		}},
		"POST /duplicates/{id}/resolve": {adminOnly, func(e *env) (string, string) {
			group, keep := e.duplicatePair()
			return "/duplicates/" + group + "/resolve", `{"keep": "` + keep + `"}`
		}},
		"POST /duplicates/{id}/apart": {adminOnly, func(e *env) (string, string) {
			group, _ := e.duplicatePair()
			return "/duplicates/" + group + "/apart", ""
		}},
		"DELETE /duplicates/apart":    {adminOnly, fixed("/duplicates/apart", "")},
		"GET /duplicates/resolutions": {adminOnly, fixed("/duplicates/resolutions", "")},
		"POST /tagging/read": {adminOnly, func(e *env) (string, string) {
			return "/tagging/read", `{"songs": ["` + e.presentSong() + `"]}`
		}},
		"POST /tagging/preview": {adminOnly, func(e *env) (string, string) {
			return "/tagging/preview", e.tagBody("TITLE")
		}},
		"POST /tagging/save": {adminOnly, func(e *env) (string, string) {
			return "/tagging/save", e.tagBody("saved " + store.NewID())
		}},
		"POST /tagging/paths/example": {adminOnly, fixed("/tagging/paths/example", `{"pattern": "{title}"}`)},
		"POST /tagging/paths/preview": {adminOnly, fixed("/tagging/paths/preview", `{"library": 1}`)},
		"POST /tagging/paths/rename": {adminOnly, func(e *env) (string, string) {
			return "/tagging/paths/rename", e.pathsBody()
		}},
		"POST /tagging/covers":           {adminOnly, fixed("/tagging/covers", onePixel)},
		"POST /tagging/fingerprints":     {adminOnly, fixed("/tagging/fingerprints", `{"songs": ["nothing"]}`)},
		"POST /tagging/sounds":           {adminOnly, fixed("/tagging/sounds", `{"songs": []}`)},
		"POST /tagging/editions":         {adminOnly, fixed("/tagging/editions", `{"releases": []}`)},
		"POST /tagging/libraries":        {adminOnly, fixed("/tagging/libraries", `{"songs": []}`)},
		"POST /tagging/editions/songs":   {adminOnly, fixed("/tagging/editions/songs", `{"release": "none"}`)},
		"POST /tagging/heard":            {adminOnly, fixed("/tagging/heard", `{"songs": []}`)},
		"GET /tagging/albums":            {adminOnly, fixed("/tagging/albums", "")},
		"GET /tagging/steps":             {adminOnly, fixed("/tagging/steps", "")},
		"POST /tagging/steps":            {adminOnly, fixed("/tagging/steps", `{"through": true}`)},
		"POST /tagging/steps/leave":      {adminOnly, fixed("/tagging/steps/leave", `{"step": "sound", "id": "none", "leave": true}`)},
		"GET /tagging/steps/artists":     {adminOnly, fixed("/tagging/steps/artists", "")},
		"GET /tagging/steps/{step}/left": {adminOnly, fixed("/tagging/steps/tags/left", "")},
		"GET /tagging/steps/versions":    {adminOnly, fixed("/tagging/steps/versions", "")},
		"GET /tagging/changes":           {adminOnly, fixed("/tagging/changes", "")},
		"GET /tagging/changes/{id}": {adminOnly, func(e *env) (string, string) {
			return "/tagging/changes/" + e.savedTags("seen "+store.NewID()), ""
		}},
		"DELETE /tagging/calls/{id}": {adminOnly, fixed("/tagging/calls/never-made", "")},
		"GET /tagging/changes/{id}/files": {adminOnly, func(e *env) (string, string) {
			return "/tagging/changes/" + e.savedTags("listed "+store.NewID()) + "/files", ""
		}},
		"GET /tagging/paths/plans/{list}": {adminOnly, func(e *env) (string, string) {
			return "/tagging/paths/plans/" + e.own.plans.keep(tagging.PathPlan{Token: "seen"}), ""
		}},
		"POST /tagging/changes/{id}/undo": {adminOnly, func(e *env) (string, string) {
			return "/tagging/changes/" + e.savedTags("undone "+store.NewID()) + "/undo", `{}`
		}},
		"GET /tagging/bulk":             {adminOnly, fixed("/tagging/bulk", "")},
		"DELETE /tagging/bulk":          {adminOnly, fixed("/tagging/bulk", "")},
		"POST /tagging/bulk/search":     {adminOnly, fixed("/tagging/bulk/search", `{"q": "A"}`)},
		"POST /tagging/bulk/stop":       {adminOnly, fixed("/tagging/bulk/stop", "")},
		"POST /tagging/bulk/resume":     {adminOnly, fixed("/tagging/bulk/resume", "")},
		"POST /tagging/bulk/write":      {adminOnly, fixed("/tagging/bulk/write", `{"albums": [], "mode": "missing"}`)},
		"POST /tagging/bulk/undo":       {adminOnly, fixed("/tagging/bulk/undo", "")},
		"POST /tagging/bulk/hardlinks":  {adminOnly, fixed("/tagging/bulk/hardlinks", `{"on": false}`)},
		"POST /tagging/bulk/done":       {adminOnly, fixed("/tagging/bulk/done", `{"albums": []}`)},
		"POST /tagging/bulk/split":      {adminOnly, func(e *env) (string, string) { return "/tagging/bulk/split", `{"album": "` + e.partsChosen() + `"}` }},
		"GET /tagging/bulk/albums/{id}": {adminOnly, fixed("/tagging/bulk/albums/x", "")},
		"GET /sound-check":              {adminOnly, fixed("/sound-check", "")},
		"GET /sound-check/songs":        {adminOnly, fixed("/sound-check/songs", "")},
		"POST /sound-check/start":       {adminOnly, fixed("/sound-check/start", `{"again": false}`)},
		"POST /sound-check/stop":        {adminOnly, fixed("/sound-check/stop", "")},
		"POST /sound-check/choose":      {adminOnly, fixed("/sound-check/choose", `{"song": "x", "choice": null}`)},
		"GET /tasks":                    {adminOnly, fixed("/tasks", "")},
		"GET /sorting":                  {adminOnly, fixed("/sorting", "")},
		"DELETE /sorting":               {adminOnly, fixed("/sorting", "")},
		"POST /sorting/start": {adminOnly, func(e *env) (string, string) {
			return "/sorting/start", `{"artist": "` + e.anArtist() + `", "options": {}}`
		}},
		"POST /sorting/options":    {adminOnly, fixed("/sorting/options", `{}`)},
		"POST /sorting/choose":     {adminOnly, fixed("/sorting/choose", `{"songs": [], "choice": "skip"}`)},
		"POST /sorting/stop":       {adminOnly, fixed("/sorting/stop", "")},
		"POST /sorting/resume":     {adminOnly, fixed("/sorting/resume", "")},
		"POST /sorting/write":      {adminOnly, fixed("/sorting/write", "")},
		"POST /sorting/undo":       {adminOnly, fixed("/sorting/undo", "")},
		"POST /sound-check/accept": {adminOnly, fixed("/sound-check/accept", `{"songs": ["x"], "accepted": true}`)},

		"GET /import":                  {adminOnly, fixed("/import", "")},
		"GET /import/albums/{id}":      {adminOnly, func(e *env) (string, string) { return "/import/albums/" + e.arriving(), "" }},
		"GET /import/songs/{id}/audio": {adminOnly, func(e *env) (string, string) { return "/import/songs/" + e.arrivingSong() + "/audio", "" }},
		"POST /import/take":            {adminOnly, fixed("/import/take", `{"albums": [{"id": "x", "library": 1}]}`)},
		"POST /import/stop":            {adminOnly, fixed("/import/stop", "")},
		"POST /import/join":            {adminOnly, func(e *env) (string, string) { return "/import/join", e.twoParts(false) }},
		"POST /import/apart":           {adminOnly, func(e *env) (string, string) { return "/import/apart", e.twoParts(false) }},
		"POST /import/split":           {adminOnly, func(e *env) (string, string) { return "/import/split", e.twoParts(true) }},
		"POST /take-in": {adminOnly, func(e *env) (string, string) {
			return "/take-in", e.takeInBody("x")
		}},
		"GET /take-in/{id}": {adminOnly, func(e *env) (string, string) {
			// A song of its own each time: one on its way is not asked for again.
			_, out := e.do("POST", "/take-in", credentials(admin, adminPw), e.takeInBody(store.NewID()))
			return "/take-in/" + out["download"].(string), ""
		}},
		"DELETE /duplicates/resolutions/{id}": {adminOnly, func(e *env) (string, string) {
			id := "r-" + store.NewID()
			if _, err := e.store.DB().Exec(`INSERT INTO duplicate_resolution (id, kept_id, kept_album_id, title,
				artist, album, duration, moved, created_at) VALUES (?, 'k', '', '', '', '', 0, '[]', 0)`, id); err != nil {
				t.Fatal(err)
			}
			return "/duplicates/resolutions/" + id, ""
		}},
	}
	for route := range (&Server{}).routes() {
		want, ok := table[route]
		if !ok {
			t.Errorf("%s is not in the table", route)
			continue
		}
		method, _, _ := strings.Cut(route, " ")
		t.Run(route, func(t *testing.T) {
			as := func(user, pw string) call {
				switch route {
				case "PATCH /account":
					current := map[string]string{admin: adminAccountPw, member: memberAccountPw}[user]
					return fixed("/account", `{"currentPassword": "`+current+`", "password": "`+current+`"}`)
				case "DELETE /account/passwords/{id}", "PATCH /account/passwords/{id}":
					return func(e *env) (string, string) {
						u, _ := e.store.UserByName(ctx, user)
						p, _, err := e.store.CreateAppPassword(ctx, u.ID, store.KindApp, "x")
						if err != nil {
							t.Fatal(err)
						}
						return "/account/passwords/" + p.ID, `{"streamFormat": "opus", "streamMaxBitRate": 96}`
					}
				case "GET /playlists/{id}", "PATCH /playlists/{id}":
					return func(e *env) (string, string) {
						u, _ := e.store.UserByName(ctx, user)
						id, err := e.store.CreateSmartPlaylist(ctx, u.ID, "x", "", false, []byte(`{"all": [{"all": []}]}`))
						if err != nil {
							t.Fatal(err)
						}
						return "/playlists/" + id, `{"name": "y"}`
					}
				case "DELETE /account/scrobbling/{id}":
					return func(e *env) (string, string) {
						u, _ := e.store.UserByName(ctx, user)
						target, err := e.store.SaveScrobbleTarget(ctx, u.ID, "custom", "https://x.example/"+user, "t", "")
						if err != nil {
							t.Fatal(err)
						}
						return "/account/scrobbling/" + target.ID, ""
					}
				}
				return want.call
			}
			try := func(user, pw string, creds url.Values) (int, map[string]any) {
				path, body := as(user, pw)(e)
				// A sign-out ends the sign-in it is sent with: one of its own.
				if route == "POST /sign-out" && pw != "" {
					u, _ := e.store.UserByName(ctx, user)
					_, own, err := e.store.CreateAppPassword(ctx, u.ID, store.KindSignIn, "x")
					if err != nil {
						t.Fatal(err)
					}
					creds = credentials(user, own)
				}
				return e.do(method, path, creds, body)
			}
			if want.access == anyone {
				// Answered on its own terms (a setup's wrong code), never
				// refused for want of a login.
				if code, out := try(admin, "", nil); code == http.StatusUnauthorized || code >= 500 {
					t.Errorf("no credentials: %d %v", code, out)
				}
				return
			}
			if code, out := try(admin, "", nil); code != http.StatusUnauthorized || out["error"] != KeyLogin {
				t.Errorf("no credentials: %d %v", code, out)
			}
			if code, _ := try(admin, "", credentials(admin, "wrong")); code != http.StatusUnauthorized {
				t.Errorf("wrong password: %d", code)
			}
			code, out := try(member, memberPw, credentials(member, memberPw))
			if want.access == adminOnly && (code != http.StatusForbidden || out["error"] != KeyNotAdmin) {
				t.Errorf("not an admin: %d %v", code, out)
			}
			if want.access == anyAccount && code != http.StatusOK {
				t.Errorf("not an admin: %d %v", code, out)
			}
			if code, out := try(admin, adminPw, credentials(admin, adminPw)); code != http.StatusOK {
				t.Errorf("admin: %d %v", code, out)
			}
		})
		// Measuring every song the routes before it made takes long.
		e.own.measure.Stop()
		e.waitIdle()
	}
	for _, path := range []string{"/nothing", "/users/x/y"} {
		if code, out := e.do("GET", path, credentials(admin, adminPw), ""); code != http.StatusNotFound || out["error"] != KeyNotFound {
			t.Errorf("unknown route %s: %d %v", path, code, out)
		}
	}
	if code, out := e.do("PUT", "/measure", credentials(admin, adminPw), ""); code != http.StatusNotFound || out["error"] != KeyNotFound {
		t.Errorf("another method: %d %v", code, out)
	}
}

func (e *env) anArtist() string {
	e.t.Helper()
	all, err := e.store.Artists(context.Background(), store.Libraries{1})
	if err != nil || len(all) == 0 {
		e.t.Fatal("no artist", err)
	}
	return all[0].ID
}

func (e *env) waitIdle() map[string]any {
	e.t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		_, st := e.do("GET", "/measure", credentials(admin, adminPw), "")
		if st["running"] == false && !e.dupes.Status().Running && !e.scanning() {
			return st
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("still busy: %v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestInfoSaysWhetherALibraryIsWritable(t *testing.T) {
	e := newEnv(t)
	code, out := e.do("GET", "", credentials(admin, adminPw), "")
	libs, _ := out["libraries"].([]any)
	if code != http.StatusOK || out["name"] != "beacon-library" || len(libs) != 1 {
		t.Fatalf("%d %v", code, out)
	}
	if lib := libs[0].(map[string]any); lib["name"] != "Music" || lib["writable"] != true {
		t.Errorf("library %v", lib)
	}
	if code, _ := e.do("GET", "/", credentials(admin, adminPw), ""); code != http.StatusOK {
		t.Errorf("with a slash: %d", code)
	}
}

func TestInfoCountsWhatIsMeasured(t *testing.T) {
	e := newEnv(t)
	// Raw AAC is not written: it counts only among the songs.
	e.song("A/2.aac")
	if err := e.scan(); err != nil {
		t.Fatal(err)
	}
	library := func() map[string]any {
		_, out := e.do("GET", "", credentials(admin, adminPw), "")
		return out["libraries"].([]any)[0].(map[string]any)
	}
	count := func(lib map[string]any, kind string) map[string]any { return lib[kind].(map[string]any) }
	lib := library()
	if lib["songs"] != float64(2) || lib["writableSongs"] != float64(1) {
		t.Fatalf("before: %v", lib)
	}
	if l := count(lib, "loudness"); l["done"] != float64(0) || l["open"] != float64(1) || l["unsure"] != float64(0) {
		t.Errorf("loudness before: %v", l)
	}
	e.do("POST", "/measure", credentials(admin, adminPw), `{"loudness": true, "tempo": true}`)
	e.waitIdle()
	lib = library()
	if l := count(lib, "loudness"); l["done"] != float64(1) || l["open"] != float64(0) {
		t.Errorf("loudness after: %v", l)
	}
	// A steady tone has no tempo to be sure of.
	if tp := count(lib, "tempo"); tp["done"] != float64(0) || tp["open"] != float64(0) || tp["unsure"] != float64(1) {
		t.Errorf("tempo after: %v", tp)
	}
}

func TestAMeasuringIsStartedAndReported(t *testing.T) {
	e := newEnv(t)
	code, st := e.do("POST", "/measure", credentials(admin, adminPw), `{"loudness": true, "tempo": true}`)
	if code != http.StatusOK || st["started"] == nil {
		t.Fatalf("%d %v", code, st)
	}
	st = e.waitIdle()
	if st["written"] != float64(1) || st["albumsDone"] != float64(1) || st["finished"] == nil {
		t.Errorf("status %v", st)
	}
	if problems, _ := st["problems"].([]any); problems == nil {
		t.Errorf("problems is not a list: %v", st["problems"])
	}
	var gain *float64
	e.store.DB().QueryRow(`SELECT rg_track_gain FROM song`).Scan(&gain)
	if gain == nil {
		t.Error("not in the library")
	}
}

func TestOnlyOneMeasuringRunsAtATime(t *testing.T) {
	e := newEnv(t)
	for i := range 20 {
		e.song("B/" + string(rune('a'+i)) + ".mp3")
	}
	creds := credentials(admin, adminPw)
	// Overwriting: every album, so the run lasts long enough to be asked
	// twice.
	if code, _ := e.do("POST", "/measure", creds, `{"loudness": true, "overwrite": true}`); code != http.StatusOK {
		t.Fatal(code)
	}
	e.do("POST", "/measure/pause", creds, "")
	if code, out := e.do("POST", "/measure", creds, `{"loudness": true}`); code != http.StatusConflict || out["error"] != KeyRunning {
		t.Errorf("second: %d %v", code, out)
	}
	if _, st := e.do("GET", "/measure", creds, ""); st["paused"] != true {
		t.Errorf("not paused: %v", st)
	}
	e.do("POST", "/measure/stop", creds, "")
	if st := e.waitIdle(); st["running"] != false {
		t.Errorf("not stopped: %v", st)
	}
}

func TestABadRequestIsRefused(t *testing.T) {
	e := newEnv(t)
	creds := credentials(admin, adminPw)
	for _, body := range []string{``, `{`, `{"loudness": "yes"}`, `{"loudness": true, "volume": 1}`, `{}`} {
		if code, out := e.do("POST", "/measure", creds, body); code != http.StatusBadRequest || out["error"] != KeyBadBody {
			t.Errorf("%q: %d %v", body, code, out)
		}
	}
	if _, st := e.do("GET", "/measure", creds, ""); st["running"] != false {
		t.Errorf("started anyway: %v", st)
	}
}

// folder makes a new folder below the music root and names it.
func (e *env) folder() string {
	e.t.Helper()
	name := "f-" + store.NewID()
	if err := os.Mkdir(filepath.Join(e.music, name), 0o755); err != nil {
		e.t.Fatal(err)
	}
	return name
}

// duplicatePair copies the env's song twice and stores the two copies as
// a group, as a search would; answers the group and the copy to keep.
// missingSong is a new song gone missing in the first library.
func (e *env) missingSong() string {
	e.t.Helper()
	id := store.NewID()
	if _, err := e.store.DB().Exec(`INSERT INTO song (id, library_id, path, missing, missing_since, mtime, size, title,
		order_title, created_at, updated_at) VALUES (?, 1, ?, 1, 1, 0, 1, 'gone', 'gone', 0, 0)`, id, id+".mp3"); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// songID scans and answers the id of the song written at p (env.song).
func (e *env) songID(p string) string {
	e.t.Helper()
	if err := e.scan(); err != nil {
		e.t.Fatal(err)
	}
	rel, _ := filepath.Rel(e.root, p)
	var id string
	if err := e.store.DB().QueryRow(`SELECT id FROM song WHERE path = ?`, rel).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// deletedSong is a new song, deleted.
func (e *env) deletedSong() string {
	e.t.Helper()
	dir := "D-" + store.NewID()
	e.song(dir + "/keep.mp3")
	id := e.songID(e.song(dir + "/gone.mp3"))
	songs, err := e.store.DeleteCandidates(context.Background(), []string{id}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := trash.New(e.store, slog.New(slog.NewTextHandler(io.Discard, nil))).Delete(context.Background(), songs); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// presentSong is a song that is there.
func (e *env) presentSong() string {
	e.t.Helper()
	var id string
	if err := e.store.DB().QueryRow(`SELECT id FROM song WHERE missing = 0 ORDER BY path LIMIT 1`).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *env) duplicatePair() (group, keep string) {
	e.t.Helper()
	ctx := context.Background()
	src, err := os.ReadFile(filepath.Join(e.root, "A/1.mp3"))
	if err != nil {
		e.t.Fatal(err)
	}
	dir := "D-" + store.NewID()
	for _, name := range []string{"a.mp3", "b.mp3"} {
		os.MkdirAll(filepath.Join(e.root, dir), 0o755)
		if err := os.WriteFile(filepath.Join(e.root, dir, name), src, 0o644); err != nil {
			e.t.Fatal(err)
		}
	}
	if err := e.scan(); err != nil {
		e.t.Fatal(err)
	}
	var ids []string
	rows, err := e.store.DB().Query(`SELECT id FROM song WHERE path LIKE ? ORDER BY path`, dir+"/%")
	if err != nil {
		e.t.Fatal(err)
	}
	for rows.Next() {
		var id string
		rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) != 2 {
		e.t.Fatalf("copies %v", ids)
	}
	group = "g-" + store.NewID()
	err = e.store.ReplaceDuplicates(ctx, []store.DuplicateGroup{{ID: group, Kind: "exact", Suggested: ids[0], SongIDs: ids}}, store.DuplicateScope{}, time.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	return group, ids[0]
}

func (e *env) throwawayLibrary() string {
	e.t.Helper()
	lib, err := e.store.CreateLibrary(context.Background(), "x", filepath.Join(e.music, e.folder()), nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return strconv.FormatInt(lib.ID, 10)
}

func TestAGroupKeptApartLeavesTheListAndCanComeBack(t *testing.T) {
	e := newEnv(t)
	group, _ := e.duplicatePair()
	as := credentials(admin, adminPw)
	if _, list := e.do("GET", "/duplicates", as, ""); list["apart"] != false {
		t.Fatalf("apart before = %v", list["apart"])
	}
	if code, _ := e.do("POST", "/duplicates/"+group+"/apart", as, ""); code != http.StatusOK {
		t.Fatalf("apart: %d", code)
	}
	if code, out := e.do("POST", "/duplicates/"+group+"/apart", as, ""); code != http.StatusNotFound || out["error"] != KeyGone {
		t.Fatalf("again: %d %v", code, out)
	}
	_, list := e.do("GET", "/duplicates", as, "")
	if list["apart"] != true || list["total"] != float64(0) {
		t.Fatalf("after: %v", list)
	}
	if code, _ := e.do("DELETE", "/duplicates/apart", as, ""); code != http.StatusOK {
		t.Fatalf("forget: %d", code)
	}
	if _, list := e.do("GET", "/duplicates", as, ""); list["apart"] != false {
		t.Fatalf("apart after forgetting = %v", list["apart"])
	}
}

func TestSmartPlaylistsAreMadeAndChangedByTheirOwner(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	as := credentials(member, memberPw)
	code, out := e.do("POST", "/playlists", as, `{"name": "Broken", "rules": {"all": [{"is": {"nonsense": 1}}]}}`)
	if code != http.StatusBadRequest || out["error"] != KeySmartRules || out["detail"] == "" {
		t.Errorf("rules that cannot run: %d %v", code, out)
	}
	code, out = e.do("POST", "/playlists", as, `{"name": " Loved ", "public": true, "rules": {"all": [{"is": {"loved": true}}], "sort": "title"}}`)
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	id := out["id"].(string)
	code, out = e.do("GET", "/playlists/"+id, credentials(admin, adminPw), "")
	if code != http.StatusOK || out["name"] != "Loved" || out["public"] != true || out["path"] != "" ||
		out["rules"].(map[string]any)["sort"] != "title" {
		t.Errorf("read by another account: %d %v", code, out)
	}
	if code, out = e.do("PATCH", "/playlists/"+id, credentials(admin, adminPw), `{"name": "Mine"}`); code != http.StatusForbidden || out["error"] != KeyNotOwner {
		t.Errorf("changed by another account: %d %v", code, out)
	}
	if code, out = e.do("PATCH", "/playlists/"+id, as, `{"rules": {"any": [{"all": []}]}}`); code != http.StatusOK {
		t.Errorf("new rules: %d %v", code, out)
	}
	u, _ := e.store.UserByName(ctx, member)
	plain, err := e.store.CreatePlaylist(ctx, u.ID, "plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	if code, out = e.do("PATCH", "/playlists/"+plain, as, `{"rules": {"any": [{"all": []}]}}`); code != http.StatusConflict || out["error"] != KeyNotSmart {
		t.Errorf("rules for a playlist of chosen songs: %d %v", code, out)
	}
	if code, out = e.do("GET", "/playlists/"+plain, as, ""); code != http.StatusOK || out["rules"] != nil {
		t.Errorf("a playlist of chosen songs has no rules: %d %v", code, out)
	}
}

func TestARefusedSmartPlaylistChangeChangesNothing(t *testing.T) {
	e := newEnv(t)
	as := credentials(member, memberPw)
	code, out := e.do("POST", "/playlists", as,
		`{"name": "Loved", "comment": "kept", "public": true, "rules": {"all": [{"is": {"loved": true}}]}}`)
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	id := out["id"].(string)
	code, out = e.do("PATCH", "/playlists/"+id, as, `{"name": "Other", "rules": {"all": [{"is": {"nonsense": 1}}]}}`)
	if code != http.StatusBadRequest || out["error"] != KeySmartRules || out["detail"] == "" {
		t.Errorf("rules that cannot run: %d %v", code, out)
	}
	if code, out = e.do("PATCH", "/playlists/"+id, as, `{"name": "Renamed"}`); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	_, out = e.do("GET", "/playlists/"+id, as, "")
	if out["name"] != "Renamed" || out["comment"] != "kept" || out["public"] != true ||
		out["rules"].(map[string]any)["all"] == nil {
		t.Errorf("a refused change changed something, or a rename more than the name: %v", out)
	}
}

func TestMissingSongsAreListedAndRemovedOnlyWhenAsked(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	code, out := e.do("GET", "/missing", as, "")
	if code != http.StatusOK || out["total"] != float64(0) || out["songs"] == nil {
		t.Errorf("an empty list: %d %v", code, out)
	}
	if _, err := e.store.DB().Exec(`INSERT INTO song (id, library_id, path, missing, missing_since, mtime, size, title,
		order_title, created_at, updated_at) VALUES ('m1', 1, 'm1.mp3', 1, 1, 0, 1, 'm1', 'm1', 0, 0),
		('m2', 1, 'm2.mp3', 1, 2, 0, 1, 'm2', 'm2', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	limited := credentials(admin, adminPw)
	limited.Set("limit", "1")
	code, out = e.do("GET", "/missing", limited, "")
	songs, _ := out["songs"].([]any)
	if code != http.StatusOK || out["total"] != float64(2) || len(songs) != 1 {
		t.Fatalf("two missing, one asked for: %d %v", code, out)
	}
	if _, err := e.store.DB().Exec(`INSERT INTO duplicate_move (song_id, from_path, to_path) VALUES ('m1', 'a', 'b')`); err != nil {
		t.Fatal(err)
	}
	if code, out = e.do("POST", "/missing/remove", as, `{"ids": ["m1"]}`); code != http.StatusConflict || out["error"] != KeyBusy {
		t.Errorf("a song being moved: %d %v", code, out)
	}
	if _, err := e.store.DB().Exec(`DELETE FROM duplicate_move`); err != nil {
		t.Fatal(err)
	}
	if _, out = e.do("POST", "/missing/remove", as, `{"ids": []}`); out["removed"] != float64(0) {
		t.Errorf("no ids removed some: %v", out)
	}
	if _, out = e.do("POST", "/missing/remove", as, `{"all": true}`); out["removed"] != float64(2) {
		t.Errorf("all: %v", out)
	}
}

func TestAnAppsStreamIsSetOnItsPassword(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	as := credentials(member, memberPw)
	u, _ := e.store.UserByName(ctx, member)
	app, _, err := e.store.CreateAppPassword(ctx, u.ID, store.KindApp, "phone")
	if err != nil {
		t.Fatal(err)
	}
	if code, out := e.do("PATCH", "/account/passwords/"+app.ID, as, `{"streamFormat": "opus", "streamMaxBitRate": 96}`); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	_, list := e.doList("GET", "/account/passwords", as)
	var found map[string]any
	for _, p := range list {
		if p["id"] == app.ID {
			found = p
		}
	}
	if found["streamFormat"] != "opus" || found["streamMaxBitRate"] != float64(96) {
		t.Errorf("listed as %v", found)
	}
	for _, body := range []string{`{"streamFormat": "wma"}`, `{"streamMaxBitRate": -1}`, `{"streamMaxBitRate": 5000}`} {
		if code, _ := e.do("PATCH", "/account/passwords/"+app.ID, as, body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, code)
		}
	}
	// A field left out keeps its value.
	if code, _ := e.do("PATCH", "/account/passwords/"+app.ID, as, `{"streamMaxBitRate": 64}`); code != http.StatusOK {
		t.Fatalf("only the bit rate: %d", code)
	}
	_, list = e.doList("GET", "/account/passwords", as)
	for _, p := range list {
		if p["id"] == app.ID && (p["streamFormat"] != "opus" || p["streamMaxBitRate"] != float64(64)) {
			t.Errorf("after setting only the bit rate: %v", p)
		}
	}
	// A paired Beacon's has none either, and says so.
	code, made := e.do("POST", "/account/passwords", as, `{"name": "Beacon key: desk", "forBeacon": true}`)
	if code != http.StatusOK || made["forBeacon"] != true {
		t.Fatalf("a Beacon key: %d %v", code, made)
	}
	if code, _ := e.do("PATCH", "/account/passwords/"+made["id"].(string), as, `{"streamFormat": "mp3"}`); code != http.StatusNotFound {
		t.Errorf("a Beacon key's stream: %d", code)
	}
	// A sign-in to Beacon has none: Beacon transcodes in connect.
	signIn, _, _ := e.store.CreateAppPassword(ctx, u.ID, store.KindSignIn, "browser")
	if code, _ := e.do("PATCH", "/account/passwords/"+signIn.ID, as, `{"streamFormat": "mp3"}`); code != http.StatusNotFound {
		t.Errorf("a sign-in: %d", code)
	}
	// Nor another account's app.
	other, _ := e.store.UserByName(ctx, admin)
	theirs, _, _ := e.store.CreateAppPassword(ctx, other.ID, store.KindApp, "x")
	if code, _ := e.do("PATCH", "/account/passwords/"+theirs.ID, as, `{"streamFormat": "mp3"}`); code != http.StatusNotFound {
		t.Errorf("another account's app: %d", code)
	}
}
