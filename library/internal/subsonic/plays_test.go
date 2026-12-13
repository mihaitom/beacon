package subsonic

import (
	"strconv"
	"testing"
	"time"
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
