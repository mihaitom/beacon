package api

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/artwork"
	"github.com/mihaitom/beacon/library/internal/measure"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/subsonic"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

const (
	admin    = "admin"
	adminPw  = "s3cret"
	member   = "member"
	memberPw = "other"
)

type secrets map[string]string

func (s secrets) Password(u string) (string, bool) { p, ok := s[u]; return p, ok }

type env struct {
	t     *testing.T
	srv   *httptest.Server
	store *store.Store
	root  string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	testmusic.Require(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	root := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.EnsureLibrary(ctx, "Music", root); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureUser(ctx, admin, adminPw, true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureUser(ctx, member, memberPw, false); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sc := scanner.New(st, 2, log)
	sub := subsonic.New(st, sc, artwork.New(st, t.TempDir()),
		secrets{admin: adminPw, member: memberPw}, "test", log)
	job := measure.New(st, func() bool { return sc.Status().Scanning },
		measure.Config{FFmpeg: "ffmpeg", Workers: 1}, log)
	own := New(ctx, sub, st, job, "test", log)
	mux := http.NewServeMux()
	mux.Handle(Prefix, own.Handler())
	mux.Handle(Prefix+"/", own.Handler())
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	e := &env{t: t, srv: srv, store: st, root: root}
	e.song("A/1.mp3")
	if err := sc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) song(rel string) string {
	e.t.Helper()
	p := filepath.Join(e.root, rel)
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
	u := e.srv.URL + Prefix + path
	if creds != nil {
		u += "?" + creds.Encode()
	}
	req, _ := http.NewRequest(method, u, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// Every route, wrong or no credentials and a non-admin included. A route
// added without a line here fails, so none is open by accident.
func TestEveryRouteIsTheAdminsOnly(t *testing.T) {
	e := newEnv(t)
	routes := (&Server{}).routes()
	bodies := map[string]string{"POST /measure": `{"loudness": true}`}
	for route := range routes {
		method, path, _ := strings.Cut(route, " ")
		t.Run(route, func(t *testing.T) {
			if code, out := e.do(method, path, nil, bodies[route]); code != http.StatusUnauthorized || out["error"] != KeyLogin {
				t.Errorf("no credentials: %d %v", code, out)
			}
			if code, _ := e.do(method, path, credentials(admin, "wrong"), bodies[route]); code != http.StatusUnauthorized {
				t.Errorf("wrong password: %d", code)
			}
			if code, out := e.do(method, path, credentials(member, memberPw), bodies[route]); code != http.StatusForbidden || out["error"] != KeyNotAdmin {
				t.Errorf("not an admin: %d %v", code, out)
			}
			if code, out := e.do(method, path, credentials(admin, adminPw), bodies[route]); code != http.StatusOK {
				t.Errorf("admin: %d %v", code, out)
			}
		})
		e.waitIdle()
	}
	if code, _ := e.do("GET", "/nothing", credentials(admin, adminPw), ""); code != http.StatusNotFound {
		t.Errorf("unknown route: %d", code)
	}
}

func (e *env) waitIdle() map[string]any {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		_, st := e.do("GET", "/measure", credentials(admin, adminPw), "")
		if st["running"] == false || time.Now().After(deadline) {
			return st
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
