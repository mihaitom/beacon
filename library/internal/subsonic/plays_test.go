package subsonic

import (
	"image/png"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/loginlimit"
)

func song(r map[string]any) map[string]any { return r["song"].(map[string]any) }

func TestAPlayCountsForTheSongAndItsAlbum(t *testing.T) {
	e := newEnv(t)
	opening, gain, album := e.ids["Opening"], e.ids["Gain"], e.albums["First"]
	if s := song(e.ok("getSong", "id", opening)); s["playCount"] != nil || s["played"] != nil {
		t.Fatalf("played before any play: %v", s)
	}
	if got := list(e.ok("getAlbumList2", "type", "frequent"), "albumList2", "album"); len(got) != 0 {
		t.Fatalf("frequent before any play: %v", got)
	}

	e.ok("scrobble", "id", opening)
	e.ok("scrobble", "id", opening, "submission", "true")
	e.ok("scrobble", "id", gain)

	s := song(e.ok("getSong", "id", opening))
	if s["playCount"] != float64(2) || s["played"] == nil {
		t.Errorf("song after two plays: count %v, played %v", s["playCount"], s["played"])
	}
	a := e.ok("getAlbum", "id", album)["album"].(map[string]any)
	if a["playCount"] != float64(3) || a["played"] == nil {
		t.Errorf("album after three plays of its songs: count %v, played %v", a["playCount"], a["played"])
	}
	for _, kind := range []string{"recent", "frequent"} {
		if got := ids(list(e.ok("getAlbumList2", "type", kind), "albumList2", "album")); len(got) != 1 || got[0] != album {
			t.Errorf("%s: %v", kind, got)
		}
	}
	// Another account's plays are its own.
	if s := song(e.asOther("getSong", "id", opening)); s["playCount"] != nil {
		t.Errorf("another account sees %v plays", s["playCount"])
	}
	if got := list(e.asOther("getAlbumList2", "type", "recent"), "albumList2", "album"); len(got) != 0 {
		t.Errorf("another account's recent: %v", got)
	}
}

func TestRecentAndFrequentAreOrderedByPlays(t *testing.T) {
	e := newEnv(t)
	first, second := e.albums["First"], e.albums["Second"]
	hour := time.Now().Add(-time.Hour).UnixMilli()
	// First: played twice, an hour ago; Second: once, just now.
	e.ok("scrobble", "id", e.ids["Opening"], "time", strconv.FormatInt(hour, 10))
	e.ok("scrobble", "id", e.ids["Gain"], "time", strconv.FormatInt(hour, 10))
	e.ok("scrobble", "id", e.ids["Björk Cover"])
	if got := ids(list(e.ok("getAlbumList2", "type", "recent"), "albumList2", "album")); len(got) != 2 || got[0] != second {
		t.Errorf("recent: %v, want %s first", got, second)
	}
	if got := ids(list(e.ok("getAlbumList2", "type", "frequent"), "albumList2", "album")); len(got) != 2 || got[0] != first {
		t.Errorf("frequent: %v, want %s first", got, first)
	}
}

func TestAPlayReportedLateKeepsTheLatestPlay(t *testing.T) {
	e := newEnv(t)
	id := e.ids["Opening"]
	e.ok("scrobble", "id", id)
	latest := song(e.ok("getSong", "id", id))["played"]
	// An app sending a play it kept while offline, from yesterday.
	yesterday := time.Now().Add(-24 * time.Hour).UnixMilli()
	e.ok("scrobble", "id", id, "time", strconv.FormatInt(yesterday, 10))
	s := song(e.ok("getSong", "id", id))
	if s["playCount"] != float64(2) || s["played"] != latest {
		t.Errorf("count %v, played %v, want 2 and %v", s["playCount"], s["played"], latest)
	}
}

func TestAPlayFromTheFutureIsDatedNow(t *testing.T) {
	e := newEnv(t)
	id := e.ids["Opening"]
	future := time.Now().Add(48 * time.Hour)
	e.ok("scrobble", "id", id, "time", strconv.FormatInt(future.UnixMilli(), 10))
	played, err := time.Parse(time.RFC3339, song(e.ok("getSong", "id", id))["played"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if played.After(time.Now().Add(time.Minute)) {
		t.Errorf("played %v", played)
	}
}

func TestScrobbleRefusesWhatItCannotRead(t *testing.T) {
	e := newEnv(t)
	id := e.ids["Opening"]
	for name, extra := range map[string][]string{
		"no id":                 {},
		"times not per id":      {"id", id, "id", id, "time", "1"},
		"a time not a number":   {"id", id, "time", "yesterday"},
		"submission not a bool": {"id", id, "submission", "maybe"},
	} {
		if r := e.call("scrobble", auth(owner, ownerPw, extra...)); r["status"] != "failed" {
			t.Errorf("%s: %v", name, r["status"])
		}
	}
	if s := song(e.ok("getSong", "id", id)); s["playCount"] != nil {
		t.Errorf("a refused scrobble counted: %v", s["playCount"])
	}
}

func TestASongTheAccountCannotSeeIsNotCounted(t *testing.T) {
	e := newEnv(t)
	if r := e.call("scrobble", auth(stranger, strangPw, "id", e.ids["Opening"])); r["status"] != "ok" {
		t.Fatalf("scrobble: %v", r["error"])
	}
	var n int
	e.store.DB().QueryRow(`SELECT count(*) FROM play`).Scan(&n)
	if n != 0 {
		t.Errorf("%d plays logged", n)
	}
}

func TestOnlyOtherAppsPlaysAreForBeaconsHistory(t *testing.T) {
	e := newEnv(t)
	woken := 0
	e.api.OnPlays(func(fromBeacon bool) {
		if !fromBeacon {
			woken++
		}
	})
	// owner signs in with a Beacon sign-in password, other with an app's.
	e.ok("scrobble", "id", e.ids["Opening"])
	if r := e.asOther("scrobble", "id", e.ids["Gain"]); r["status"] != "ok" {
		t.Fatal(r["error"])
	}
	e.ok("scrobble", "id", e.ids["Closing"], "submission", "false")

	rows, err := e.store.DB().Query(`SELECT song_id, for_connect, client FROM play ORDER BY played_at, song_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var songID, client string
		var forConnect bool
		rows.Scan(&songID, &forConnect, &client)
		got[songID] = forConnect
		if client != "test" {
			t.Errorf("client %q", client)
		}
	}
	if len(got) != 2 || got[e.ids["Opening"]] || !got[e.ids["Gain"]] {
		t.Errorf("for connect: %v", got)
	}
	if woken != 1 {
		t.Errorf("woken %d times, want once", woken)
	}
}

// A Beacon signed in from outside - a desktop app, another Beacon - keeps
// its own history: its plays reach this one's from here, like an app's.
func TestABeaconSignedInFromOutsideIsAnotherAppsPlays(t *testing.T) {
	e := newEnv(t)
	woken := 0
	e.api.OnPlays(func(fromBeacon bool) {
		if !fromBeacon {
			woken++
		}
	})
	req, err := http.NewRequest("GET", e.srv.URL+"/rest/scrobble?"+
		auth(owner, ownerPw, "id", e.ids["Opening"]).Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(loginlimit.OutsideHeader, "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	var forConnect bool
	if err := e.store.DB().QueryRow(`SELECT for_connect FROM play`).Scan(&forConnect); err != nil {
		t.Fatal(err)
	}
	if !forConnect || woken != 1 {
		t.Errorf("for connect %v, woken %d", forConnect, woken)
	}
}

func nowPlayingEntries(r map[string]any) []map[string]any {
	var out []map[string]any
	for _, e := range list(r, "nowPlaying", "entry") {
		out = append(out, e.(map[string]any))
	}
	return out
}

func TestNowPlayingLastsTheSong(t *testing.T) {
	e := newEnv(t)
	clock := time.Now()
	e.api.plays.timeNow = func() time.Time { return clock }
	id := e.ids["Opening"]
	length := song(e.ok("getSong", "id", id))["duration"].(float64)

	e.ok("scrobble", "id", id, "submission", "false")
	clock = clock.Add(400 * time.Millisecond)
	if r := e.asOther("scrobble", "id", e.ids["Gain"], "submission", "false"); r["status"] != "ok" {
		t.Fatal(r["error"])
	}
	// A play is not "now playing" and does not end it either.
	e.ok("scrobble", "id", e.ids["Closing"])
	clock = clock.Add(400 * time.Millisecond)
	entries := nowPlayingEntries(e.ok("getNowPlaying"))
	if len(entries) != 2 {
		t.Fatalf("entries %v", entries)
	}
	// The latest first, each with whose it is and how far in.
	if entries[0]["username"] != other || entries[1]["username"] != owner || entries[1]["id"] != id {
		t.Errorf("entries %v", entries)
	}
	if entries[1]["positionMs"] != float64(800) || entries[1]["playerName"] != "test" {
		t.Errorf("owner's entry %v", entries[1])
	}

	// The same player's next song replaces the last one.
	clock = clock.Add(100 * time.Millisecond)
	e.ok("scrobble", "id", e.ids["Gain"], "submission", "false")
	entries = nowPlayingEntries(e.ok("getNowPlaying"))
	if len(entries) != 2 || entries[0]["username"] != owner || entries[0]["id"] != e.ids["Gain"] {
		t.Errorf("after the next song: %v", entries)
	}

	// Gone once the song is over.
	clock = clock.Add(time.Duration(length+10) * time.Second)
	if entries := nowPlayingEntries(e.ok("getNowPlaying")); len(entries) != 0 {
		t.Errorf("after the song ended: %v", entries)
	}
}

func TestNowPlayingShowsOnlyWhatTheAccountMaySee(t *testing.T) {
	e := newEnv(t)
	e.ok("scrobble", "id", e.ids["Opening"], "submission", "false")
	if r := e.call("getNowPlaying", auth(stranger, strangPw)); len(nowPlayingEntries(r)) != 0 {
		t.Errorf("an account without libraries sees %v", nowPlayingEntries(r))
	}
	// And the songs listed carry the asking account's own marks.
	e.ok("scrobble", "id", e.ids["Opening"])
	if entries := nowPlayingEntries(e.asOther("getNowPlaying")); len(entries) != 1 || entries[0]["playCount"] != nil {
		t.Errorf("another account's view: %v", entries)
	}
	if entries := nowPlayingEntries(e.ok("getNowPlaying")); len(entries) != 1 || entries[0]["playCount"] != float64(1) {
		t.Errorf("own view: %v", entries)
	}
}

func TestStartingASongIsPassedOnForTheScrobbleServices(t *testing.T) {
	e := newEnv(t)
	var started []string
	e.api.OnNowPlaying(func(userID, songID string) { started = append(started, songID) })
	e.ok("scrobble", "id", e.ids["Opening"], "submission", "false")
	e.ok("scrobble", "id", e.ids["Gain"])
	if len(started) != 1 || started[0] != e.ids["Opening"] {
		t.Errorf("started %v", started)
	}
}

func TestReportPlaybackFollowsAPlayerThroughASong(t *testing.T) {
	e := newEnv(t)
	clock := time.Now()
	e.api.plays.timeNow = func() time.Time { return clock }
	var started []string
	e.api.OnNowPlaying(func(userID, songID string) { started = append(started, songID) })
	id := e.ids["Opening"]
	length := song(e.ok("getSong", "id", id))["duration"].(float64) * 1000
	report := func(state string, positionMs int64, extra ...string) map[string]any {
		t.Helper()
		return e.ok("reportPlayback", append([]string{"mediaId", id, "mediaType", "song",
			"state", state, "positionMs", strconv.FormatInt(positionMs, 10)}, extra...)...)
	}

	report("starting", 0)
	report("playing", 100, "playbackRate", "2")
	clock = clock.Add(100 * time.Millisecond)
	entries := nowPlayingEntries(e.ok("getNowPlaying"))
	if len(entries) != 1 || entries[0]["state"] != "playing" || entries[0]["playbackRate"] != float64(2) ||
		entries[0]["positionMs"] != float64(300) {
		t.Fatalf("playing twice as fast: %v", entries)
	}
	// Told once for the song, not at every report.
	if len(started) != 1 {
		t.Errorf("passed on %d times", len(started))
	}

	// A pause without a rate keeps the one the player had.
	report("paused", 200)
	clock = clock.Add(time.Duration(length)*time.Millisecond + time.Minute)
	entries = nowPlayingEntries(e.ok("getNowPlaying"))
	if len(entries) != 1 || entries[0]["state"] != "paused" || entries[0]["positionMs"] != float64(200) ||
		entries[0]["playbackRate"] != float64(2) {
		t.Fatalf("paused well past the song's length: %v", entries)
	}

	// Stopped early: off the list, no play.
	report("stopped", 10)
	if len(nowPlayingEntries(e.ok("getNowPlaying"))) != 0 {
		t.Error("still listed after stopping")
	}
	if song(e.ok("getSong", "id", id))["playCount"] != nil {
		t.Error("an early stop counted")
	}
	// To its end (the length rounded to seconds, past half of it either
	// way): a play, unless the player says not to count it.
	report("stopped", int64(length), "ignoreScrobble", "true")
	if song(e.ok("getSong", "id", id))["playCount"] != nil {
		t.Error("ignoreScrobble counted")
	}
	report("stopped", int64(length))
	if got := song(e.ok("getSong", "id", id))["playCount"]; got != float64(1) {
		t.Errorf("play count %v", got)
	}
}

func TestNowPlayingIsPassedOnOnceASongWhicheverWayItComes(t *testing.T) {
	e := newEnv(t)
	var started []string
	e.api.OnNowPlaying(func(userID, songID string) { started = append(started, songID) })
	opening, gain := e.ids["Opening"], e.ids["Gain"]
	report := func(id, state string) {
		e.ok("reportPlayback", "mediaId", id, "mediaType", "song", "state", state, "positionMs", "0")
	}
	e.ok("scrobble", "id", opening, "submission", "false")
	e.ok("scrobble", "id", opening, "submission", "false")
	report(opening, "starting")
	report(gain, "starting")
	e.ok("scrobble", "id", gain, "submission", "false")
	if strings.Join(started, ",") != opening+","+gain {
		t.Errorf("passed on %v", started)
	}
	// Anything but a song is not the library's.
	e.ok("reportPlayback", "mediaId", opening, "mediaType", "podcast", "state", "playing", "positionMs", "0")
	if len(started) != 2 {
		t.Errorf("a podcast report passed on %v", started)
	}
}

func TestReportPlaybackRefusesWhatItCannotRead(t *testing.T) {
	e := newEnv(t)
	id := e.ids["Opening"]
	for _, c := range [][]string{
		{"mediaType", "song", "state", "playing", "positionMs", "0"},
		{"mediaId", id, "state", "playing", "positionMs", "0"},
		{"mediaId", id, "mediaType", "song", "positionMs", "0"},
		{"mediaId", id, "mediaType", "song", "state", "playing"},
	} {
		if r := e.call("reportPlayback", auth(owner, ownerPw, c...)); errorCode(r) != ErrMissingParam {
			t.Errorf("%v: %v", c, r)
		}
	}
	for _, c := range [][]string{
		{"state", "rewinding", "positionMs", "0"},
		{"state", "playing", "positionMs", "-1"},
		{"state", "playing", "positionMs", "0", "playbackRate", "0"},
		{"state", "playing", "positionMs", "0", "playbackRate", "NaN"},
		{"state", "playing", "positionMs", "0", "playbackRate", "1e300"},
	} {
		if r := e.call("reportPlayback", auth(owner, ownerPw, append([]string{"mediaId", id, "mediaType", "song"}, c...)...)); errorCode(r) != ErrGeneric {
			t.Errorf("%v: %v", c, r)
		}
	}
	// A song the account may not see is ignored, as by scrobble.
	if r := e.call("reportPlayback", auth(stranger, strangPw, "mediaId", id, "mediaType", "song", "state", "playing", "positionMs", "0")); r["status"] != "ok" {
		t.Errorf("a song out of reach: %v", r)
	}
	if len(nowPlayingEntries(e.ok("getNowPlaying"))) != 0 {
		t.Error("listed a song out of reach")
	}
}

func TestTheAvatarIsAPicture(t *testing.T) {
	e := newEnv(t)
	resp := e.raw("getAvatar", auth(owner, ownerPw, "username", owner))
	defer resp.Body.Close()
	img, err := png.Decode(resp.Body)
	if err != nil || resp.Header.Get("Content-Type") != "image/png" || img.Bounds().Dx() != 256 {
		t.Errorf("%v %v", resp.Header, err)
	}
	if r := e.call("getAvatar", auth(owner, ownerPw)); errorCode(r) != ErrMissingParam {
		t.Errorf("without a name: %v", r)
	}
}

func TestAStopCountsFromHalfTheSongOrFourMinutes(t *testing.T) {
	for duration, want := range map[float64]int64{100: 50_000, 480: 240_000, 1200: 240_000} {
		if got := playCountsAt(duration); got != want {
			t.Errorf("%v s: %d", duration, got)
		}
	}
}
