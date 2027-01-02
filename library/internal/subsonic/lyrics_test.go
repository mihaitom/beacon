package subsonic

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/mihaitom/beacon/library/internal/onlinelyrics"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
)

// withConnect has connect answer with body, and returns what it was asked.
func (e *env) withConnect(status int, body string) *[]map[string]any {
	asked := &[]map[string]any{}
	e.services.handlers = map[string]http.HandlerFunc{onlinelyrics.Path: func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Library-Token") != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var q map[string]any
		json.NewDecoder(r.Body).Decode(&q)
		*asked = append(*asked, q)
		w.WriteHeader(status)
		io.WriteString(w, body)
	}}
	e.api.WithLyrics(onlinelyrics.New(e.services.url, "secret"))
	return asked
}

// app is the login of another app on the owner's account.
func (e *env) app(extra ...string) url.Values {
	e.t.Helper()
	ctx := context.Background()
	u, err := e.store.UserByName(ctx, owner)
	if err != nil {
		e.t.Fatal(err)
	}
	_, pw, err := e.store.CreateAppPassword(ctx, u.ID, store.KindApp, "phone")
	if err != nil {
		e.t.Fatal(err)
	}
	return auth(owner, pw, extra...)
}

func (e *env) lyricsFor(params url.Values) []any {
	e.t.Helper()
	r := e.call("getLyricsBySongId", params)
	if r["status"] != "ok" {
		e.t.Fatalf("%v", r)
	}
	found, _ := r["lyricsList"].(map[string]any)["structuredLyrics"].([]any)
	return found
}

func starts(t *testing.T, lyrics []any) []float64 {
	t.Helper()
	if len(lyrics) != 1 {
		t.Fatalf("lyrics %v", lyrics)
	}
	var at []float64
	for _, line := range lyrics[0].(map[string]any)["line"].([]any) {
		start, ok := line.(map[string]any)["start"].(float64)
		if !ok {
			t.Fatalf("a line without a time: %v", line)
		}
		at = append(at, start)
	}
	return at
}

const online = `{"synced":true,"offset":-1.5,"lines":[{"time":1.2,"text":"One"},{"time":4,"text":"Two"}]}`

func TestAnotherAppGetsTheLyricsBeaconFindsOnline(t *testing.T) {
	e := newEnv(t)
	asked := e.withConnect(http.StatusOK, online)

	found := e.lyricsFor(e.app("id", e.ids["Closing"]))
	// With the listener's correction in the lines, and none before the song.
	if at := starts(t, found); len(at) != 2 || at[0] != 0 || at[1] != 2500 {
		t.Errorf("starts %v", at)
	}
	if l := found[0].(map[string]any); l["synced"] != true || l["displayTitle"] != "Closing" {
		t.Errorf("lyrics %v", l)
	}
	q := (*asked)[0]
	if q["username"] != owner || q["song_id"] != e.ids["Closing"] || q["title"] != "Closing" ||
		q["artist"] != "Beta" || q["in_file"] != false || q["duration"] != math.Round(q["duration"].(float64)) {
		t.Errorf("asked %v", q)
	}

	old := e.call("getLyrics", e.app("title", "Closing", "artist", "Beta"))["lyrics"].(map[string]any)
	if old["value"] != "One\nTwo" {
		t.Errorf("getLyrics %v", old)
	}
}

func TestUntimedLyricsFromOnlineHaveNoTimes(t *testing.T) {
	e := newEnv(t)
	e.withConnect(http.StatusOK, `{"synced":false,"offset":2,"lines":[{"time":0,"text":"One"}]}`)
	l := e.lyricsFor(e.app("id", e.ids["Closing"]))[0].(map[string]any)
	line := l["line"].([]any)[0].(map[string]any)
	if _, timed := line["start"]; timed || l["synced"] != false || line["value"] != "One" {
		t.Errorf("lyrics %v", l)
	}
}

// Beacon would take them for the file's own and stop looking for better ones.
func TestBeaconItselfOnlyGetsTheLyricsOfTheFile(t *testing.T) {
	e := newEnv(t)
	asked := e.withConnect(http.StatusOK, online)

	signedIn := auth(owner, ownerPw, "id", e.ids["Closing"])
	named := e.app("id", e.ids["Closing"])
	named.Set("c", "beacon")
	for _, params := range []url.Values{signedIn, named} {
		if found := e.lyricsFor(params); len(found) != 0 {
			t.Errorf("lyrics %v", found)
		}
	}
	if len(*asked) != 0 {
		t.Errorf("connect was asked %v", *asked)
	}
}

func TestTheFilesLyricsStayWithTheCorrection(t *testing.T) {
	e := newEnv(t)
	asked := e.withConnect(http.StatusOK, `{"synced":false,"offset":0.5,"lines":[]}`)
	if at := starts(t, e.lyricsFor(e.app("id", e.ids["Opening"]))); len(at) != 2 || at[0] != 1500 || at[1] != 3000 {
		t.Errorf("starts %v", at)
	}
	if (*asked)[0]["in_file"] != true {
		t.Errorf("asked %v", *asked)
	}
}

func TestTheFilesLyricsStayWhenConnectIsAway(t *testing.T) {
	e := newEnv(t)
	e.withConnect(http.StatusInternalServerError, "")
	if at := starts(t, e.lyricsFor(e.app("id", e.ids["Opening"]))); len(at) != 2 || at[0] != 1000 {
		t.Errorf("starts %v", at)
	}
}

// An empty answer would be kept as "no lyrics".
func TestLyricsThatCannotBeAskedForAreAnError(t *testing.T) {
	e := newEnv(t)
	e.withConnect(http.StatusServiceUnavailable, "")
	e.failsAs(e.call("getLyricsBySongId", e.app("id", e.ids["Closing"])), ErrGeneric)
	e.failsAs(e.call("getLyrics", e.app("title", "Closing", "artist", "Beta")), ErrGeneric)
}

// Beacon does not read the tag, so a correction made there includes it.
func TestTheFilesOffsetAndACorrectionDoNotAddUp(t *testing.T) {
	e := newEnv(t)
	lrc := "[offset:+500]\n[00:01.00]Hello\n[00:02.50]World\n"
	if err := os.WriteFile(filepath.Join(e.root, "Alpha/First/01.lrc"), []byte(lrc), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		answer string
		first  float64
		offset any
	}{
		{`{"offset":0,"lines":[]}`, 1000, 500.0},
		{`{"offset":-0.5,"lines":[]}`, 500, nil},
	} {
		e.withConnect(http.StatusOK, c.answer)
		found := e.lyricsFor(e.app("id", e.ids["Opening"]))
		if at := starts(t, found); at[0] != c.first || found[0].(map[string]any)["offset"] != c.offset {
			t.Errorf("%s: %v", c.answer, found)
		}
	}
}

func TestNobodyIsAskedForASongTheAccountMayNotSee(t *testing.T) {
	e := newEnv(t)
	asked := e.withConnect(http.StatusOK, online)
	e.failsAs(e.call("getLyricsBySongId", auth(stranger, strangPw, "id", e.ids["Closing"])), ErrNotFound)
	e.call("getLyrics", auth(stranger, strangPw, "title", "Closing"))
	if len(*asked) != 0 {
		t.Errorf("connect was asked %v", *asked)
	}
}

func TestALyricsFileThatIsNotUTF8(t *testing.T) {
	e := newEnv(t)
	if err := os.WriteFile(filepath.Join(e.root, "Alpha/First/01.lrc"), []byte("[00:01.00]Fr\xfch"), 0o644); err != nil {
		t.Fatal(err)
	}
	line := e.lyricsFor(e.app("id", e.ids["Opening"]))[0].(map[string]any)["line"].([]any)[0].(map[string]any)
	if line["value"] != "Fr\u00fch" {
		t.Errorf("line %v", line)
	}
}

func TestLyricsTurnedOffInBeaconHideTheFilesOwn(t *testing.T) {
	e := newEnv(t)
	song := &store.Song{ID: e.ids["Closing"]}
	file := []tags.Lyrics{{Lines: []tags.LyricLine{{Value: "From the file"}}}}
	u, err := e.store.UserByName(context.Background(), owner)
	if err != nil {
		t.Fatal(err)
	}
	r := &request{Request: &http.Request{Form: url.Values{}}, user: u}
	for body, want := range map[string]int{`{"lines":[],"hidden":true}`: 0, `{"lines":[]}`: 1} {
		e.withConnect(http.StatusOK, body)
		if got, err := e.api.asInBeacon(context.Background(), r, song, file); err != nil || len(got) != want {
			t.Errorf("%s: %v, %v", body, got, err)
		}
	}
}
