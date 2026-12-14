package subsonic

import (
	"context"
	"encoding/xml"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/mihaitom/beacon/library/internal/audiomuse"
)

// withAudioMuse sets AudioMuse up in Beacon, faked under /am: one Navidrome
// server, which is this library.
func (e *env) withAudioMuse() {
	e.services.answer("/am/api/servers",
		`{"servers": [{"server_id": "lib", "name": "Beacon", "server_type": "navidrome", "is_default": true}]}`)
	e.services.answer("/am/api/search_tracks", `[{"item_id": "`+e.ids["Opening"]+`", "title": "Opening"}]`)
	e.api.WithSonic(&audiomuse.Service{
		Config: func(context.Context) (audiomuse.Config, error) {
			return audiomuse.Config{URL: e.services.url + "/am", Key: "am-key"}, nil
		},
		TitleOf: e.store.SongTitle,
		Client:  http.DefaultClient,
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func (e *env) similarOnAudioMuse(rows ...string) {
	e.services.answer("/am/api/similar_tracks", "["+strings.Join(rows, ",")+"]")
}

func (e *env) row(title, distance string) string {
	id := e.ids[title]
	if id == "" {
		id = title
	}
	return `{"item_id": "` + id + `", "title": "` + title + `", "distance": ` + distance + `}`
}

func sonicMatches(t *testing.T, r map[string]any) (titles []string, similarities []float64) {
	t.Helper()
	list, ok := r["sonicMatch"].([]any)
	if !ok {
		t.Fatalf("no sonicMatch list: %v", r)
	}
	for _, m := range list {
		entry := m.(map[string]any)["entry"].(map[string]any)
		titles = append(titles, entry["title"].(string))
		similarities = append(similarities, m.(map[string]any)["similarity"].(float64))
	}
	return titles, similarities
}

func extensionNames(r map[string]any) []string {
	var names []string
	for _, x := range r["openSubsonicExtensions"].([]any) {
		names = append(names, x.(map[string]any)["name"].(string))
	}
	return names
}

func TestWithoutAudioMuseTheSonicEndpointsAreNotThere(t *testing.T) {
	e := newEnv(t)
	for _, method := range []string{"getSonicSimilarTracks", "findSonicPath"} {
		resp := e.raw(method, auth(owner, ownerPw, "id", e.ids["Opening"],
			"startSongId", e.ids["Opening"], "endSongId", e.ids["Gain"]))
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound || len(body) != 0 {
			t.Errorf("%s: %d %q", method, resp.StatusCode, body)
		}
	}
	if names := extensionNames(e.ok("getOpenSubsonicExtensions")); strings.Contains(strings.Join(names, ","), "sonic") {
		t.Errorf("announced without AudioMuse: %v", names)
	}
}

func TestSimilarTracksComeInAudioMusesOrderWithTheirSimilarity(t *testing.T) {
	e := newEnv(t)
	e.withAudioMuse()
	e.similarOnAudioMuse(e.row("Closing", "0.1"), e.row("Gone Since", "0.2"), e.row("Gain", "0.4"),
		e.row("Closing", "0.5"), e.row("Björk Cover", "0.6"))

	if names := extensionNames(e.ok("getOpenSubsonicExtensions")); !strings.Contains(strings.Join(names, ","), "sonicSimilarity") {
		t.Errorf("not announced: %v", names)
	}
	// A song analysed once and gone since is left out, each song comes
	// once, and count is what the app gets.
	titles, sims := sonicMatches(t, e.ok("getSonicSimilarTracks", "id", e.ids["Opening"], "count", "2"))
	if strings.Join(titles, ",") != "Closing,Gain" || sims[0] != 0.9 || sims[1] != 0.6 {
		t.Errorf("%v %v", titles, sims)
	}
	titles, _ = sonicMatches(t, e.ok("getSonicSimilarTracks", "id", e.ids["Opening"]))
	if strings.Join(titles, ",") != "Closing,Gain,Björk Cover" {
		t.Errorf("default count: %v", titles)
	}
}

func TestSonicMatchesCarryTheAccountsMarks(t *testing.T) {
	e := newEnv(t)
	e.withAudioMuse()
	e.similarOnAudioMuse(e.row("Gain", "0.3"))
	e.ok("star", "id", e.ids["Gain"])

	list := e.ok("getSonicSimilarTracks", "id", e.ids["Opening"])["sonicMatch"].([]any)
	entry := list[0].(map[string]any)["entry"].(map[string]any)
	if entry["starred"] == nil || entry["coverArt"] == nil {
		t.Errorf("entry %v", entry)
	}
}

func TestSonicMatchesInXMLAsNavidromeSendsThem(t *testing.T) {
	e := newEnv(t)
	e.withAudioMuse()
	e.similarOnAudioMuse(e.row("Gain", "0.25"))
	params := auth(owner, ownerPw, "id", e.ids["Opening"])
	params.Del("f")
	resp := e.raw("getSonicSimilarTracks", params)
	defer resp.Body.Close()
	var body struct {
		Matches []struct {
			Entry struct {
				ID    string `xml:"id,attr"`
				Title string `xml:"title,attr"`
			} `xml:"entry"`
			Similarity float64 `xml:"similarity"`
		} `xml:"sonicMatch"`
	}
	if err := xml.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body.Matches) != 1 || body.Matches[0].Entry.Title != "Gain" || body.Matches[0].Similarity != 0.75 {
		t.Errorf("%+v", body)
	}
}

func TestNothingSimilarIsAnEmptyList(t *testing.T) {
	e := newEnv(t)
	e.withAudioMuse()
	e.similarOnAudioMuse()
	r := e.ok("getSonicSimilarTracks", "id", e.ids["Opening"])
	if list, ok := r["sonicMatch"].([]any); !ok || len(list) != 0 {
		t.Errorf("%v", r["sonicMatch"])
	}
}

func TestSonicRefusalsSayWhy(t *testing.T) {
	e := newEnv(t)
	e.withAudioMuse()
	code := func(method string, extra ...string) float64 {
		r := e.call(method, auth(owner, ownerPw, extra...))
		if r["status"] != "failed" {
			t.Errorf("%s %v answered %v", method, extra, r)
			return -1
		}
		return r["error"].(map[string]any)["code"].(float64)
	}
	if c := code("getSonicSimilarTracks"); c != ErrMissingParam {
		t.Errorf("no id: %v", c)
	}
	if c := code("getSonicSimilarTracks", "id", "nothing"); c != ErrNotFound {
		t.Errorf("unknown id: %v", c)
	}
	if c := code("findSonicPath", "startSongId", e.ids["Opening"]); c != ErrMissingParam {
		t.Errorf("no end: %v", c)
	}
	if c := code("findSonicPath", "startSongId", e.ids["Opening"], "endSongId", "nothing"); c != ErrNotFound {
		t.Errorf("unknown end: %v", c)
	}
	// Not analysed: AudioMuse's 404, said as its answer.
	r := e.call("getSonicSimilarTracks", auth(owner, ownerPw, "id", e.ids["Gain"]))
	if r["status"] != "failed" || !strings.Contains(refusalMessage(r), "AudioMuse-AI") {
		t.Errorf("not analysed: %v", r)
	}
}

func TestAPathRunsFromTheStartToTheEnd(t *testing.T) {
	e := newEnv(t)
	e.withAudioMuse()
	// AudioMuse left the start out and the end in the middle; a song gone
	// since is dropped.
	e.services.answer("/am/api/find_path", `{"path": [`+e.row("Björk Cover", "0.2")+`,`+e.row("Gain", "0")+`,`+
		e.row("Gone Since", "0.1")+`,`+e.row("Closing", "0.3")+`]}`)

	titles, sims := sonicMatches(t, e.ok("findSonicPath", "startSongId", e.ids["Opening"], "endSongId", e.ids["Gain"]))
	if strings.Join(titles, ",") != "Opening,Björk Cover,Closing,Gain" {
		t.Errorf("path %v", titles)
	}
	for _, s := range sims {
		if s != -1 {
			t.Errorf("similarity %v: AudioMuse tells none for a path", sims)
			break
		}
	}
	// count is the whole path, both ends counted.
	titles, _ = sonicMatches(t, e.ok("findSonicPath", "startSongId", e.ids["Opening"], "endSongId", e.ids["Gain"],
		"count", "3"))
	if strings.Join(titles, ",") != "Opening,Björk Cover,Gain" {
		t.Errorf("count 3: %v", titles)
	}
}

func TestAudioMuseThatHoldsAnotherLibraryIsNotAsked(t *testing.T) {
	e := newEnv(t)
	e.withAudioMuse()
	e.services.answer("/am/api/search_tracks", `[{"item_id": "elsewhere", "title": "Opening"}]`)
	e.similarOnAudioMuse(e.row("Gain", "0.3"))

	r := e.call("getSonicSimilarTracks", auth(owner, ownerPw, "id", e.ids["Opening"]))
	if r["status"] != "failed" || !strings.Contains(refusalMessage(r), "Navidrome server") {
		t.Errorf("%v", r)
	}
}

func TestSongsOfALibraryTheAccountMayNotSeeAreLeftOut(t *testing.T) {
	e := newEnv(t)
	e.withAudioMuse()
	other, err := e.store.EnsureLibrary(t.Context(), "Other", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	db := e.store.DB()
	if _, err := db.Exec(`UPDATE song SET library_id = ? WHERE id = ?`, other.ID, e.ids["Closing"]); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO user_library (user_id, library_id) SELECT u.id, l.id FROM user u, library l
		WHERE u.username = ? AND l.name = 'Music'`, stranger); err != nil {
		t.Fatal(err)
	}
	e.similarOnAudioMuse(e.row("Closing", "0.1"), e.row("Gain", "0.2"))
	e.services.answer("/am/api/find_path", `{"path": [`+e.row("Opening", "0")+`,`+e.row("Closing", "0.1")+`,`+
		e.row("Gain", "0.2")+`]}`)

	// A seed, start or end the account may not see is not there for it.
	for method, params := range map[string][]string{
		"getSonicSimilarTracks": {"id", e.ids["Closing"]},
		"findSonicPath (start)": {"startSongId", e.ids["Closing"], "endSongId", e.ids["Gain"]},
		"findSonicPath (end)":   {"startSongId", e.ids["Opening"], "endSongId", e.ids["Closing"]},
	} {
		r := e.call(strings.Fields(method)[0], auth(stranger, strangPw, params...))
		if r["status"] != "failed" || r["error"].(map[string]any)["code"] != float64(ErrNotFound) {
			t.Errorf("%s: %v", method, r)
		}
	}

	r := e.call("getSonicSimilarTracks", auth(stranger, strangPw, "id", e.ids["Opening"]))
	if titles, _ := sonicMatches(t, r); strings.Join(titles, ",") != "Gain" {
		t.Errorf("similar: %v", titles)
	}
	r = e.call("findSonicPath", auth(stranger, strangPw, "startSongId", e.ids["Opening"], "endSongId", e.ids["Gain"]))
	if titles, _ := sonicMatches(t, r); strings.Join(titles, ",") != "Opening,Gain" {
		t.Errorf("path: %v", titles)
	}
}

// Apps ask before they sign in, as they may with Navidrome.
func TestTheExtensionsAreToldWithoutALogin(t *testing.T) {
	e := newEnv(t)
	e.withAudioMuse()
	r := e.call("getOpenSubsonicExtensions", url.Values{"f": {"json"}, "v": {APIVersion}, "c": {"test"}})
	if r["status"] != "ok" || !strings.Contains(strings.Join(extensionNames(r), ","), "sonicSimilarity") {
		t.Errorf("%v", r)
	}
}

// More songs the account may not see than the few asked for to spare:
// AudioMuse is asked again for more, until it has no more to give.
func TestManyHiddenSongsAreMadeUpForByAskingAgain(t *testing.T) {
	e := newEnv(t)
	e.withAudioMuse()
	rows := []string{}
	for i := range 30 {
		rows = append(rows, e.row("Gone "+itoa(i), "0.1"))
	}
	rows = append(rows, e.row("Gain", "0.5"), e.row("Closing", "0.6"))
	var asked []string
	e.services.mu.Lock()
	e.services.handlers = map[string]http.HandlerFunc{"/am/api/similar_tracks": func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		asked = append(asked, r.URL.Query().Get("n"))
		io.WriteString(w, "["+strings.Join(rows[:min(n, len(rows))], ",")+"]")
	}}
	e.services.mu.Unlock()

	titles, _ := sonicMatches(t, e.ok("getSonicSimilarTracks", "id", e.ids["Opening"], "count", "2"))
	if strings.Join(titles, ",") != "Gain,Closing" {
		t.Errorf("%v", titles)
	}
	if strings.Join(asked, ",") != "12,24,48" {
		t.Errorf("asked for %v", asked)
	}

	// Once AudioMuse has given all it has, it is not asked again.
	asked = nil
	titles, _ = sonicMatches(t, e.ok("getSonicSimilarTracks", "id", e.ids["Opening"], "count", "5"))
	if len(titles) != 2 || strings.Join(asked, ",") != "15,30,60" {
		t.Errorf("%v, asked for %v", titles, asked)
	}
}

func TestAJSONPCallbackMustBeAName(t *testing.T) {
	e := newEnv(t)
	params := url.Values{"f": {"jsonp"}, "v": {APIVersion}, "c": {"test"}}
	params.Set("callback", "alert(1);x")
	resp := e.raw("getOpenSubsonicExtensions", params)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(body), "alert") || !strings.Contains(string(body), `"failed"`) {
		t.Errorf("%s", body)
	}
	params.Set("callback", "app.cb_1")
	resp = e.raw("getOpenSubsonicExtensions", params)
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.HasPrefix(string(body), "app.cb_1(") || !strings.Contains(string(body), `"ok"`) {
		t.Errorf("%s", body)
	}
}
