package api

import (
	"context"
	"encoding/json"
	"errors"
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

// twoParts has two albums in the import folder and gives the body to join
// them with or, joined, to take them apart.
func (e *env) twoParts(joined bool) string {
	e.t.Helper()
	testmusic.Write(e.t, e.inbox, "Parts/a/one.flac", testmusic.Song("One", "B", "This", 1))
	testmusic.Write(e.t, e.inbox, "Parts/b/two.flac", testmusic.Song("Two", "B", "That", 2))
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.imports.SettleAfter(0).Run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	for range 500 {
		var ids []string
		for _, a := range e.imports.Status().Albums {
			if a.State != importing.Ready || a.Artist != "B" {
				continue
			}
			if len(a.Folders) == 1 {
				ids = append(ids, a.ID)
			} else if joined {
				return `{"album": "` + a.ID + `"}`
			} else if err := e.imports.Split(ctx, a.ID); err != nil {
				e.t.Fatal(err)
			}
		}
		if len(ids) == 2 && !joined {
			return `{"albums": ["` + ids[0] + `", "` + ids[1] + `"]}`
		}
		if len(ids) == 2 {
			if _, err := e.imports.Join(ctx, ids); err != nil {
				e.t.Fatal(err)
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("the albums are not read")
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

func TestAlbumsAreJoinedAndTakenApart(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	id := e.arriving()
	_, out := e.do("GET", "/import", as, "")
	a := out["albums"].([]any)[0].(map[string]any)
	if folders, _ := a["folders"].([]any); len(folders) != 1 || folders[0] != "Tide" {
		t.Errorf("%v", a["folders"])
	}
	if akin, is := a["akin"].([]any); !is || len(akin) != 0 {
		t.Errorf("%v", a["akin"])
	}
	for _, c := range []struct {
		route, body string
		status      int
		key         string
	}{
		{"join", `{"albums": []}`, http.StatusBadRequest, KeyBadBody},
		{"join", `{"albums": ["` + id + `", "gone"]}`, http.StatusConflict, "busy"}, // still arriving
		{"join", `{"albums": ["gone", "` + id + `"]}`, http.StatusNotFound, KeyNotFound},
		{"split", `{"album": "gone"}`, http.StatusNotFound, KeyNotFound},
		{"split", `{"album": "` + id + `"}`, http.StatusConflict, "busy"},
	} {
		if code, out := e.do("POST", "/import/"+c.route, as, c.body); code != c.status || out["error"] != c.key {
			t.Errorf("%s %s: %d %v", c.route, c.body, code, out)
		}
	}
	for err, key := range map[error]string{importing.ErrOverlap: "overlap", importing.ErrNothing: "nothing"} {
		var refused *Error
		if !errors.As(importRefusal(err), &refused) || refused.Status != http.StatusConflict || refused.Key != key {
			t.Errorf("%v: %+v", err, refused)
		}
	}
}

func TestAnIncompleteAlbumIsNamedAsOne(t *testing.T) {
	out := importAlbumOf(importing.Album{Match: &importing.Match{Release: json.RawMessage(`{"id": "r1"}`), Incomplete: true}}, nil, nil)
	if m := out.Match; m == nil || m.Clear || !m.Incomplete || m.Release != "r1" {
		t.Errorf("%+v", m)
	}
}

func TestWhatAnAlbumMayBelongWithNamesItsSongs(t *testing.T) {
	e := newEnv(t)
	var body struct{ Albums []string }
	if err := json.Unmarshal([]byte(e.twoParts(false)), &body); err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, id := range body.Albums {
		songs := e.own.akinSongs(id)
		if len(songs) != 1 {
			t.Fatalf("%+v", songs)
		}
		f := songs[0].Fields
		seen[songs[0].Path] = f["title"][0] + " " + f["track"][0]
		if songs[0].ID == "" || f["artist"] != nil {
			t.Errorf("%+v", songs[0])
		}
	}
	if seen["Parts/a/one.flac"] != "One 1" || seen["Parts/b/two.flac"] != "Two 2" {
		t.Errorf("%v", seen)
	}
	if songs := e.own.akinSongs("gone"); songs != nil {
		t.Errorf("one that left: %+v", songs)
	}
}
