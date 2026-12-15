package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/takein"
)

// refusingServer is connect with a linked server that hands nothing out;
// the API's tests never run the queue.
type refusingServer struct{}

func (refusingServer) Song(context.Context, string, string, string) (takein.File, error) {
	return takein.File{}, &takein.Refusal{Why: takein.WhyRefused}
}

func (refusingServer) Cover(context.Context, string, string, string) (takein.File, error) {
	return takein.File{}, &takein.Refusal{Why: takein.WhyRefused}
}

// takeInBody asks for one song by this title into the env's library.
func (e *env) takeInBody(titles ...string) string {
	e.t.Helper()
	libs, err := e.store.Libraries(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	req := TakeInRequest{Library: libs[0].ID, Server: "friend", ServerName: "Friend's"}
	for i, title := range titles {
		req.Songs = append(req.Songs, store.TakeInSong{
			MoveInSong: store.MoveInSong{Ref: title, Title: title, Artist: "Someone"},
			Suffix:     "flac", Size: int64(1000 * (i + 1)),
		})
	}
	b, _ := json.Marshal(req)
	return string(b)
}

// What a take-in would do is answered before anything is queued; the
// song the library has is not counted, queued, or fetched.
func TestTakingInIsCheckedThenQueued(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	ctx := context.Background()
	libs, _ := e.store.Libraries(ctx)
	have, err := e.store.Song(ctx, e.presentSong(), store.Libraries{libs[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	var req TakeInRequest
	json.Unmarshal([]byte(e.takeInBody("new one", "other")), &req)
	req.Songs[1].Title, req.Songs[1].Artist, req.Songs[1].Album = have.Title, have.Artist, have.Album
	body, _ := json.Marshal(req)

	code, out := e.do("POST", "/take-in/check", as, string(body))
	if code != http.StatusOK || out["songs"] != 2.0 || out["there"] != 1.0 || out["bytes"] != 1000.0 ||
		out["writable"] != true || out["fits"] != true {
		t.Fatalf("%d %v", code, out)
	}
	if _, st := e.do("GET", "/take-in", as, ""); len(st["counts"].(map[string]any)) != 0 {
		t.Fatalf("the check queued: %v", st)
	}

	if code, out := e.do("POST", "/take-in", as, string(body)); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	_, st := e.do("GET", "/take-in", as, "")
	counts := st["counts"].(map[string]any)
	if st["available"] != true || counts[store.TakeInWaiting] != 1.0 || counts[store.TakeInThere] != 1.0 {
		t.Fatalf("%v", st)
	}
	if recent := st["recent"].([]any); len(recent) != 1 || recent[0].(map[string]any)["path"] != have.Path {
		t.Errorf("recent %v", recent)
	}

	// Asked for again while waiting: not queued twice, and a size beyond
	// any file's is not counted as such.
	req.Songs[0].Size = 1 << 62
	req.Songs = append(req.Songs, store.TakeInSong{MoveInSong: store.MoveInSong{Ref: "huge", Title: "Huge"},
		Suffix: "flac", Size: 1 << 62})
	body, _ = json.Marshal(req)
	if code, out := e.do("POST", "/take-in/check", as, string(body)); code != http.StatusOK ||
		out["queued"] != 1.0 || out["there"] != 1.0 || out["bytes"] != float64(takein.MaxFile) {
		t.Fatalf("%d %v", code, out)
	}
	if code, out := e.do("POST", "/take-in", as, string(body)); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	_, st = e.do("GET", "/take-in", as, "")
	if counts := st["counts"].(map[string]any); counts[store.TakeInWaiting] != 2.0 {
		t.Fatalf("queued twice: %v", counts)
	}

	// Stopped, then cleared away.
	if _, st := e.do("POST", "/take-in/stop", as, ""); st["counts"].(map[string]any)[store.TakeInStopped] != 2.0 {
		t.Errorf("stop: %v", st)
	}
	if _, st := e.do("DELETE", "/take-in/finished", as, ""); len(st["counts"].(map[string]any)) != 0 {
		t.Errorf("clear: %v", st)
	}
}

func TestTakingInRefusesWhatCannotWork(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	for _, c := range []struct {
		body string
		code int
		key  string
	}{
		{`{"library": 1, "server": "friend", "songs": []}`, http.StatusBadRequest, KeyBadBody},
		{`{"library": 1, "server": "", "songs": [{"ref": "x"}]}`, http.StatusBadRequest, KeyBadBody},
		{`{"library": 1, "server": "friend", "songs": [{"title": "no ref"}]}`, http.StatusBadRequest, KeyBadBody},
		{`{"library": 999, "server": "friend", "songs": [{"ref": "x"}]}`, http.StatusNotFound, KeyNotFound},
	} {
		if code, out := e.do("POST", "/take-in", as, c.body); code != c.code || out["error"] != c.key {
			t.Errorf("%s: %d %v", c.body, code, out)
		}
	}

	// Without connect to fetch through.
	e.own.WithTakeIn(takein.New(e.store, nil, func() bool { return true }, nil))
	if code, out := e.do("POST", "/take-in/check", as, e.takeInBody("x")); code != http.StatusServiceUnavailable || out["error"] != KeyUnavailable {
		t.Errorf("unavailable: %d %v", code, out)
	}
	if _, st := e.do("GET", "/take-in", as, ""); st["available"] != false {
		t.Errorf("%v", st)
	}
}
