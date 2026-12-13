package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/artwork"
	"github.com/mihaitom/beacon/library/internal/measure"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/subsonic"
)

func init() { wrongCodeDelay = time.Millisecond }

type setupEnv struct {
	*env
	music string
	scans *atomic.Int32
}

// newSetupEnv is a fresh library: no account, no library, the music
// mounted with two folders.
func newSetupEnv(t *testing.T) *setupEnv {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	st.UseKey(make([]byte, 32))
	music := t.TempDir()
	for _, dir := range []string{"Rock", "Jazz", ".hidden"} {
		os.Mkdir(filepath.Join(music, dir), 0o755)
	}
	os.WriteFile(filepath.Join(music, "notes.txt"), nil, 0o644)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sc := scanner.New(st, 1, log)
	sub := subsonic.New(st, sc, artwork.New(st, t.TempDir()), "test", log)
	job := measure.New(st, func() bool { return false }, measure.Config{FFmpeg: "ffmpeg", Workers: 1}, log)
	scans := &atomic.Int32{}
	own := New(ctx, sub, st, job, "test", log).WithSetup(Setup{
		MusicRoot: music,
		StartScan: func() { scans.Add(1) },
	})
	mux := http.NewServeMux()
	mux.Handle(Prefix+"/", own.Handler())
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &setupEnv{env: &env{t: t, srv: srv, store: st}, music: music, scans: scans}
}

func (e *setupEnv) code(kind store.SetupKind) string {
	e.t.Helper()
	code, err := e.store.NewSetupCode(context.Background(), kind)
	if err != nil {
		e.t.Fatal(err)
	}
	return code
}

func TestTheFirstStartSetsUpTheAdministratorAndTheLibrary(t *testing.T) {
	e := newSetupEnv(t)
	if _, out := e.do("GET", "/setup", nil, ""); out["state"] != "" {
		t.Fatalf("a state before any code: %v", out)
	}
	code := e.code(store.SetupFirst)
	if _, out := e.do("GET", "/setup", nil, ""); out["state"] != "first" {
		t.Fatalf("%v", out)
	}

	_, folders := e.do("POST", "/setup/folders", nil, `{"code": "`+code+`"}`)
	if got := folders["folders"]; len(got.([]any)) != 3 || got.([]any)[0] != "" || got.([]any)[1] != "Jazz" {
		t.Errorf("folders %v", got)
	}

	// Typed off a log: other case, no dashes.
	typed := strings.ToUpper(strings.ReplaceAll(code, "-", ""))
	code2, out := e.do("POST", "/setup", nil, `{"code": "`+typed+`", "username": " Owner ", "password": "pw",
		"libraryName": "Rock collection", "folder": "Rock", "name": "Beacon, Firefox"}`)
	if code2 != http.StatusOK || out["username"] != "Owner" || out["admin"] != true {
		t.Fatalf("%d %v", code2, out)
	}
	if c, _ := e.do("GET", "/account", credentials("Owner", out["password"].(string)), ""); c != http.StatusOK {
		t.Errorf("the sign-in it answered with does not work: %d", c)
	}
	libs, _ := e.store.Libraries(context.Background())
	if len(libs) != 1 || libs[0].Path != filepath.Join(e.music, "Rock") || libs[0].Name != "Rock collection" {
		t.Errorf("libraries %+v", libs)
	}
	u, _ := e.store.UserByName(context.Background(), "owner")
	if seen, _ := e.store.UserLibraries(context.Background(), u.ID); len(seen) != 1 {
		t.Errorf("the administrator sees %v", seen)
	}
	if e.scans.Load() != 1 {
		t.Errorf("%d scans started", e.scans.Load())
	}

	// The code is spent, and the page says so.
	if _, out := e.do("GET", "/setup", nil, ""); out["state"] != "" {
		t.Errorf("state after the setup %v", out)
	}
	if c, out := e.do("POST", "/setup", nil, `{"code": "`+code+`", "username": "b", "password": "pw"}`); c != http.StatusForbidden || out["error"] != KeyWrongCode {
		t.Errorf("a second setup: %d %v", c, out)
	}
}

func TestASetupNeedsTheCodeAndAFolderBelowTheMusic(t *testing.T) {
	e := newSetupEnv(t)
	code := e.code(store.SetupFirst)
	if c, out := e.do("POST", "/setup/folders", nil, `{"code": "wrong"}`); c != http.StatusForbidden || out["error"] != KeyWrongCode {
		t.Errorf("folders with a wrong code: %d %v", c, out)
	}
	for _, folder := range []string{"..", "../..", "Rock/../..", "Missing", "notes.txt"} {
		c, out := e.do("POST", "/setup", nil, `{"code": "`+code+`", "username": "a", "password": "pw", "folder": "`+folder+`"}`)
		if c != http.StatusBadRequest || out["error"] != KeyBadFolder {
			t.Errorf("%q: %d %v", folder, c, out)
		}
	}
	if has, _ := e.store.HasUsers(context.Background()); has {
		t.Fatal("a refused setup made an account")
	}
	// A reset code does not set up, and the whole root is a library too.
	if c, _ := e.do("POST", "/setup", nil, `{"code": "`+code+`", "username": "a", "password": "pw"}`); c != http.StatusOK {
		t.Fatalf("all of the music: %d", c)
	}
}

func TestAnAdministratorGetsBackInWithAResetCode(t *testing.T) {
	e := newSetupEnv(t)
	ctx := context.Background()
	e.store.CreateUser(ctx, "boss", "forgotten", true)
	e.store.CreateUser(ctx, "member", "pw", false)
	if c, _ := e.do("POST", "/setup/reset", nil, `{"code": "x", "username": "boss", "password": "new"}`); c != http.StatusForbidden {
		t.Fatalf("without a code: %d", c)
	}
	code := e.code(store.SetupReset)
	if _, out := e.do("GET", "/setup", nil, ""); out["state"] != "reset" {
		t.Fatalf("%v", out)
	}
	if c, out := e.do("POST", "/setup/reset", nil, `{"code": "`+code+`", "username": "member", "password": "new"}`); c != http.StatusBadRequest || out["error"] != KeyNoSuchAdmin {
		t.Errorf("a member: %d %v", c, out)
	}
	// A reset code sets nobody up.
	if c, _ := e.do("POST", "/setup", nil, `{"code": "`+code+`", "username": "x", "password": "pw"}`); c != http.StatusForbidden {
		t.Errorf("set up with a reset code: %d", c)
	}

	c, out := e.do("POST", "/setup/reset", nil, `{"code": "`+code+`", "username": "BOSS", "password": "new"}`)
	if c != http.StatusOK || out["username"] != "boss" {
		t.Fatalf("%d %v", c, out)
	}
	if c, _ := e.signIn("boss", "forgotten"); c != http.StatusUnauthorized {
		t.Error("the old password still works")
	}
	if c, _ := e.signIn("boss", "new"); c != http.StatusOK {
		t.Error("the new one does not")
	}
	if c, _ := e.do("POST", "/setup/reset", nil, `{"code": "`+code+`", "username": "boss", "password": "again"}`); c != http.StatusForbidden {
		t.Errorf("the code worked twice: %d", c)
	}
}
