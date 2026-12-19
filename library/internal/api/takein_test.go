package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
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

// A download leaves out the song the library has and is followed by its
// id; asked for again, a song on its way is not counted twice.
func TestADownloadIsQueuedAndFollowed(t *testing.T) {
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

	code, out := e.do("POST", "/take-in", as, string(body))
	if code != http.StatusOK || out["songs"] != 2.0 || out["there"] != 1.0 || out["fetched"] != 1.0 ||
		out["bytes"] != 1000.0 || out["download"] == "" {
		t.Fatalf("%d %v", code, out)
	}
	code, d := e.do("GET", "/take-in/"+out["download"].(string), as, "")
	if code != http.StatusOK || d["state"] != takein.Waiting || d["songs"] != 1.0 || d["serverName"] != "Friend's" {
		t.Fatalf("%d %v", code, d)
	}

	// Again, with a size beyond any file's: not counted as such.
	req.Songs[0].Size = 1 << 62
	req.Songs = append(req.Songs, store.TakeInSong{MoveInSong: store.MoveInSong{Ref: "huge", Title: "Huge"},
		Suffix: "flac", Size: 1 << 62})
	body, _ = json.Marshal(req)
	if code, out := e.do("POST", "/take-in", as, string(body)); code != http.StatusOK ||
		out["coming"] != 1.0 || out["there"] != 1.0 || out["bytes"] != float64(takein.MaxFile) {
		t.Fatalf("%d %v", code, out)
	}
	if code, out := e.do("GET", "/take-in/nothing", as, ""); code != http.StatusNotFound || out["error"] != KeyNotFound {
		t.Errorf("%d %v", code, out)
	}
}

func TestADownloadRefusesWhatCannotWork(t *testing.T) {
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

	// The library's share not mounted: its folder empty, its songs known.
	away := t.TempDir()
	entries, _ := os.ReadDir(e.root)
	for _, x := range entries {
		os.Rename(filepath.Join(e.root, x.Name()), filepath.Join(away, x.Name()))
	}
	if code, out := e.do("POST", "/take-in", as, e.takeInBody("x")); code != http.StatusConflict || out["error"] != KeyUnreachable {
		t.Errorf("out of reach: %d %v", code, out)
	}

	// Without connect to fetch through.
	e.own.WithTakeIn(takein.New(e.store, nil, func() {}, nil))
	if code, out := e.do("POST", "/take-in", as, e.takeInBody("x")); code != http.StatusServiceUnavailable || out["error"] != KeyUnavailable {
		t.Errorf("unavailable: %d %v", code, out)
	}
}
