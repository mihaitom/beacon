package api

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// arriving has an album come into the import folder and gives its id.
func (e *env) arriving() string {
	e.t.Helper()
	testmusic.Write(e.t, e.inbox, "Tide/one.flac", testmusic.Song("One", "A", "Tide", 1))
	if st := e.imports.Status(); len(st.Albums) > 0 {
		return st.Albums[0].ID
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.imports.Run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	for range 500 {
		if st := e.imports.Status(); len(st.Albums) > 0 {
			return st.Albums[0].ID
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("the album is not seen")
	return ""
}

func TestTheImportFolderIsAnsweredFor(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	id := e.arriving()
	code, out := e.do("GET", "/import", as, "")
	albums, _ := out["albums"].([]any)
	if code != http.StatusOK || out["state"] != importing.OK || out["removes"] != true || len(albums) != 1 {
		t.Fatalf("%d %v", code, out)
	}
	if a := albums[0].(map[string]any); a["id"] != id || a["state"] != importing.Arriving || a["folder"] != "Tide" ||
		a["songs"] != 1.0 || a["match"] != nil || a["there"] == nil {
		t.Errorf("%v", a)
	}
	code, out = e.do("GET", "/import/albums/"+id, as, "")
	files, _ := out["files"].([]any)
	if code != http.StatusOK || len(files) != 1 || files[0].(map[string]any)["path"] != "Tide/one.flac" {
		t.Fatalf("%d %v", code, out)
	}
	song := files[0].(map[string]any)["id"].(string)
	// The short files here have no fingerprint: only that it is found.
	sounds, err := e.own.toFingerprint(context.Background(), []string{song, e.presentSong()})
	if err != nil || len(sounds) != 2 || sounds[0].path != filepath.Join(e.inbox, "Tide/one.flac") {
		t.Errorf("not both found for a fingerprint: %v %v", sounds, err)
	}
	if code, out := e.do("GET", "/import/albums/nothing", as, ""); code != http.StatusNotFound || out["error"] != KeyNotFound {
		t.Errorf("%d %v", code, out)
	}
}

// One album that cannot go does not hold up the others: it is named.
func TestWhatIsNotTakenInIsNamed(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	id := e.arriving()
	code, out := e.do("POST", "/import/take", as,
		`{"albums": [{"id": "gone", "library": 1}, {"id": "`+id+`", "library": 1, "revision": "x"}]}`)
	refused, _ := out["refused"].([]any)
	if code != http.StatusOK || out["queued"] != 0.0 || len(refused) != 2 {
		t.Fatalf("%d %v", code, out)
	}
	for i, want := range []string{"not_found", "changed"} {
		if got := refused[i].(map[string]any)["error"]; got != want {
			t.Errorf("%v, want %s", got, want)
		}
	}
	if code, out := e.do("POST", "/import/take", as, `{"albums": []}`); code != http.StatusBadRequest || out["error"] != KeyBadBody {
		t.Errorf("%d %v", code, out)
	}
	code, out = e.do("POST", "/import/take", as, `{"albums": [{"id": "x", "library": 999}]}`)
	if refused, _ := out["refused"].([]any); code != http.StatusOK || len(refused) != 1 ||
		refused[0].(map[string]any)["error"] != keyNoLibrary {
		t.Errorf("no such library: %d %v", code, out)
	}
}
