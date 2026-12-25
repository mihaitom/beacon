package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/tagbulk"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// musicbrainz knows the year of every album.
type musicbrainz struct{}

func (musicbrainz) Match(_ context.Context, r importing.MatchRequest) (*importing.Match, error) {
	m := &importing.Match{Release: json.RawMessage(`{"id": "r1"}`), Incomplete: true, Fields: map[string]map[string][]string{}}
	for _, f := range r.Files {
		m.Fields[f.ID] = map[string][]string{"date": {"1999"}}
	}
	return m, nil
}

func (musicbrainz) Cover(context.Context, string, string, string, string) ([]byte, error) {
	return nil, nil
}

func (e *env) bulk(state string) map[string]any {
	e.t.Helper()
	var run map[string]any
	for range 1000 {
		_, out := e.do("GET", "/tagging/bulk", credentials(admin, adminPw), "")
		if run, _ = out["run"].(map[string]any); run != nil && run["state"] == state {
			return run
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.t.Fatalf("not %s: %v", state, run)
	return nil
}

// partsChosen starts a run over two parts of an album, and answers its id.
func (e *env) partsChosen() string {
	e.t.Helper()
	for i, credit := range []string{"X", "X feat. Y"} {
		song := testmusic.Song("t"+strconv.Itoa(i), "X", "Tide", i+1)
		song["ALBUMARTIST"], song["ARTISTS"] = []string{credit}, []string{"X", "Y"}
		testmusic.Write(e.t, e.root, "Tide "+strconv.Itoa(i)+"/1.mp3", song)
	}
	if err := e.scan(); err != nil {
		e.t.Fatal(err)
	}
	_, out := e.do("POST", "/tagging/bulk/search", credentials(admin, adminPw), `{"q": "Tide"}`)
	run, _ := out["run"].(map[string]any)
	albums, _ := run["albums"].([]any)
	if len(albums) != 1 || len(albums[0].(map[string]any)["parts"].([]any)) != 2 {
		e.t.Fatalf("%v", out)
	}
	return albums[0].(map[string]any)["id"].(string)
}

func TestAJoinedAlbumIsSplit(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	body := `{"album": "` + e.partsChosen() + `"}`
	code, out := e.do("POST", "/tagging/bulk/split", as, body)
	run, _ := out["run"].(map[string]any)
	if code != http.StatusOK || len(run["albums"].([]any)) != 2 || run["full"] != true {
		t.Fatalf("%d %v", code, out)
	}
	a := run["albums"].([]any)[0].(map[string]any)
	for _, list := range []string{"parts", "akin", "beside"} {
		if got, ok := a[list].([]any); !ok || len(got) != 0 {
			t.Errorf("%s: %v", list, a[list])
		}
	}
	if code, out := e.do("POST", "/tagging/bulk/split", as, body); code != http.StatusConflict || out["error"] != KeyNothing {
		t.Errorf("%d %v", code, out)
	}
}

func TestManyAlbums(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	e.song("B/1.mp3") // album "A" as well: one album of two songs
	if err := e.scan(); err != nil {
		t.Fatal(err)
	}
	if code, out := e.do("GET", "/tagging/bulk", as, ""); code != http.StatusOK || out["run"] != nil {
		t.Fatalf("%d %v", code, out)
	}
	for body, key := range map[string]string{
		`{"albums": []}`: KeyNothing, `{"albums": ["gone"]}`: KeyNothing, `{"q": "nowhere"}`: KeyNothing, `{"lacks": "title"}`: KeyNothing,
	} {
		if code, out := e.do("POST", "/tagging/bulk/search", as, body); code != http.StatusConflict || out["error"] != key {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	over := make(chan struct{})
	go func() { e.own.bulk.Run(ctx); close(over) }()
	defer func() { stop(); <-over }()
	if code, out := e.do("POST", "/tagging/bulk/search", as, `{"lacks": "year"}`); code != http.StatusOK || out["run"] == nil {
		t.Fatalf("%d %v", code, out)
	}
	run := e.bulk(tagbulk.RunReady)
	albums := run["albums"].([]any)
	if len(albums) != 1 || run["full"] != true || run["searched"] != 1.0 {
		t.Fatalf("%v", run)
	}
	a := albums[0].(map[string]any)
	missing := a["missing"].(map[string]any)
	if a["state"] != tagbulk.Found || a["songs"] != 2.0 || missing["songs"] != 2.0 || len(missing["fields"].([]any)) != 1 || a["doubts"] == nil ||
		a["clear"] != false || a["incomplete"] != true {
		t.Errorf("%v", a)
	}
	id := a["id"].(string)
	if _, out := e.do("GET", "/tagging/bulk/albums/"+id, as, ""); out["release"].(map[string]any)["id"] != "r1" {
		t.Errorf("%v", out)
	}
	if _, out := e.do("GET", "/tagging/bulk?since="+run["rev"].(string), as, ""); out["run"].(map[string]any)["full"] != false {
		t.Errorf("%v", out)
	}
	if code, out := e.do("POST", "/tagging/bulk/write", as, `{"albums": ["`+id+`"], "mode": "x"}`); code != http.StatusBadRequest {
		t.Errorf("%d %v", code, out)
	}
	// It waits for a scan, and nothing else starts a run meanwhile.
	e.busy.Store(true)
	if code, out := e.do("POST", "/tagging/bulk/write", as, `{"albums": ["`+id+`"], "mode": "missing"}`); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	for method, path := range map[string]string{"DELETE": "/tagging/bulk", "POST": "/tagging/bulk/search"} {
		if code, out := e.do(method, path, as, `{"q": "A"}`); code != http.StatusConflict || out["error"] != KeyBusy {
			t.Errorf("%s: %d %v", path, code, out)
		}
	}
	e.busy.Store(false)
	if run = e.bulk(tagbulk.RunReady); run["undoable"] != 1.0 {
		t.Fatalf("%v", run)
	}
	if code, _ := e.do("POST", "/tagging/bulk/undo", as, ""); code != http.StatusOK {
		t.Errorf("%d", code)
	}
	if run = e.bulk(tagbulk.RunReady); run["albums"].([]any)[0].(map[string]any)["state"] != tagbulk.Undone {
		t.Errorf("%v", run)
	}
	if code, out := e.do("DELETE", "/tagging/bulk", as, ""); code != http.StatusOK || out["run"] != nil {
		t.Errorf("%d %v", code, out)
	}
}

func TestAnAlbumThatIsGoneIsNamedSo(t *testing.T) {
	e := newEnv(t)
	all, err := e.store.AlbumGaps(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	all[0].ID = "gone"
	if err := e.own.bulk.Search(context.Background(), all, ""); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	over := make(chan struct{})
	go func() { e.own.bulk.Run(ctx); close(over) }()
	defer func() { stop(); <-over }()
	run := e.bulk(tagbulk.RunReady)
	if a := run["albums"].([]any)[0].(map[string]any); a["state"] != tagbulk.Failed || a["error"] != KeyNotFound {
		t.Errorf("%v", a)
	}
}
