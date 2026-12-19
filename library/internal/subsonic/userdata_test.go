package subsonic

import (
	"context"
	"slices"
	"testing"

	"github.com/mihaitom/beacon/library/internal/store"
)

const other = "other"

// asOther is a second account that sees the library too.
func (e *env) asOther(method string, extra ...string) map[string]any {
	e.t.Helper()
	if e.otherPw == "" {
		ctx := context.Background()
		u, err := e.store.EnsureUser(ctx, other, "pw-other", false)
		if err != nil {
			e.t.Fatal(err)
		}
		if _, e.otherPw, err = e.store.CreateAppPassword(ctx, u.ID, store.KindApp, "test"); err != nil {
			e.t.Fatal(err)
		}
	}
	return e.call(method, auth(other, e.otherPw, extra...))
}

func list(r map[string]any, path ...string) []any {
	var cur any = r
	for _, p := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	out, _ := cur.([]any)
	return out
}

func ids(items []any) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.(map[string]any)["id"].(string))
	}
	return out
}

func TestFavouritesAreKeptPerAccount(t *testing.T) {
	e := newEnv(t)
	song, album := e.ids["Opening"], e.albums["First"]
	var artist string
	e.store.DB().QueryRow(`SELECT id FROM artist WHERE name = 'Alpha'`).Scan(&artist)

	// id names anything; albumId and artistId name what they say.
	e.ok("star", "id", song, "id", album, "artistId", artist)
	starred := e.ok("getStarred2")
	if got := ids(list(starred, "starred2", "song")); len(got) != 1 || got[0] != song {
		t.Errorf("songs %v", got)
	}
	if got := ids(list(starred, "starred2", "album")); len(got) != 1 || got[0] != album {
		t.Errorf("albums %v", got)
	}
	if got := ids(list(starred, "starred2", "artist")); len(got) != 1 || got[0] != artist {
		t.Errorf("artists %v", got)
	}
	when := e.ok("getSong", "id", song)["song"].(map[string]any)["starred"]
	if when == nil {
		t.Fatal("the song does not say it is a favourite")
	}
	if a := e.ok("getAlbum", "id", album)["album"].(map[string]any); a["starred"] == nil {
		t.Error("the album does not say it is a favourite")
	}
	if got := ids(list(e.ok("getAlbumList2", "type", "starred"), "albumList2", "album")); len(got) != 1 {
		t.Errorf("starred album list %v", got)
	}

	// Starred again: still the first time.
	e.ok("star", "id", song)
	if again := e.ok("getSong", "id", song)["song"].(map[string]any)["starred"]; again != when {
		t.Errorf("starred at %v, then %v", when, again)
	}

	if r := e.asOther("getStarred2"); len(list(r, "starred2", "song")) != 0 {
		t.Error("another account sees the favourites")
	}
	if s := e.asOther("getSong", "id", song)["song"].(map[string]any); s["starred"] != nil {
		t.Error("another account's song says it is a favourite")
	}

	e.ok("unstar", "id", song, "albumId", album, "artistId", artist)
	starred = e.ok("getStarred2")
	if len(list(starred, "starred2", "song"))+len(list(starred, "starred2", "album"))+len(list(starred, "starred2", "artist")) != 0 {
		t.Errorf("still favourites: %v", starred)
	}

	if r := e.call("star", auth(owner, ownerPw)); errorCode(r) != ErrMissingParam {
		t.Errorf("star without an id: %v", r)
	}
	// An id that is gone is passed over, as Navidrome; which parameter
	// carries an id does not matter.
	e.ok("star", "id", "nothing", "albumId", song)
	starred = e.ok("getStarred2")
	if got := field(list(starred, "starred2", "song"), "id"); !slices.Equal(got, []string{song}) {
		t.Errorf("starred %v", starred)
	}
}

func TestARatingIsShownAndListed(t *testing.T) {
	e := newEnv(t)
	song, album := e.ids["Opening"], e.albums["First"]
	e.ok("setRating", "id", song, "rating", "4")
	e.ok("setRating", "id", album, "rating", "5")
	if r := e.ok("getSong", "id", song)["song"].(map[string]any); r["userRating"] != float64(4) {
		t.Errorf("rating %v", r["userRating"])
	}
	if got := ids(list(e.ok("getAlbumList2", "type", "highest"), "albumList2", "album")); len(got) != 1 || got[0] != album {
		t.Errorf("highest %v", got)
	}
	e.ok("setRating", "id", song, "rating", "0")
	if r := e.ok("getSong", "id", song)["song"].(map[string]any); r["userRating"] != nil {
		t.Errorf("rating %v after taking it away", r["userRating"])
	}
	for _, rating := range []string{"6", "-1", "x"} {
		if r := e.call("setRating", auth(owner, ownerPw, "id", song, "rating", rating)); r["status"] != "failed" {
			t.Errorf("rating %s accepted", rating)
		}
	}
	if r := e.asOther("getAlbumList2", "type", "highest"); len(list(r, "albumList2", "album")) != 0 {
		t.Error("another account sees the rating")
	}
}

func playlistSongs(r map[string]any) []string {
	return ids(list(r, "playlist", "entry"))
}

func TestAPlaylistIsMadeChangedAndDeleted(t *testing.T) {
	e := newEnv(t)
	a, b, c := e.ids["Opening"], e.ids["Gain"], e.ids["Closing"]

	r := e.ok("createPlaylist", "name", "Mix", "songId", a, "songId", b, "songId", a)
	id := r["playlist"].(map[string]any)["id"].(string)
	if got := playlistSongs(r); len(got) != 3 || got[0] != a || got[1] != b || got[2] != a {
		t.Fatalf("songs %v", got)
	}
	pl := e.ok("getPlaylists")
	if l := list(pl, "playlists", "playlist"); len(l) != 1 || l[0].(map[string]any)["songCount"] != float64(3) ||
		l[0].(map[string]any)["owner"] != owner || l[0].(map[string]any)["coverArt"] == "" {
		t.Errorf("list %v", l)
	}

	// The second copy of a goes, c comes, and the details change.
	e.ok("updatePlaylist", "playlistId", id, "songIndexToRemove", "2", "songIdToAdd", c,
		"name", "Mix 2", "comment", "For the car", "public", "true")
	r = e.ok("getPlaylist", "id", id)
	if got := playlistSongs(r); len(got) != 3 || got[0] != a || got[1] != b || got[2] != c {
		t.Errorf("songs %v", got)
	}
	p := r["playlist"].(map[string]any)
	if p["name"] != "Mix 2" || p["comment"] != "For the car" || p["public"] != true || p["readonly"] != false {
		t.Errorf("details %v", p)
	}

	// createPlaylist with an id replaces the songs.
	r = e.ok("createPlaylist", "playlistId", id, "songId", c)
	if got := playlistSongs(r); len(got) != 1 || got[0] != c {
		t.Errorf("replaced: %v", got)
	}

	// Public: another account reads it and cannot change it.
	if r := e.asOther("getPlaylist", "id", id); r["status"] != "ok" || r["playlist"].(map[string]any)["readonly"] != true {
		t.Errorf("another account: %v", r)
	}
	for method, extra := range map[string][]string{
		"updatePlaylist": {"playlistId", id, "name", "Mine"},
		"deletePlaylist": {"id", id},
		"createPlaylist": {"playlistId", id, "songId", a},
	} {
		if r := e.asOther(method, extra...); errorCode(r) != ErrNotAuthorized {
			t.Errorf("%s by another account: %v", method, r)
		}
	}

	// Private again: not there for anyone else.
	e.ok("updatePlaylist", "playlistId", id, "public", "false")
	if r := e.asOther("getPlaylist", "id", id); errorCode(r) != ErrNotFound {
		t.Errorf("a private playlist: %v", r)
	}
	if r := e.asOther("getPlaylists"); len(list(r, "playlists", "playlist")) != 0 {
		t.Error("a private playlist is listed for another account")
	}
	if r := e.asOther("deletePlaylist", "id", id); errorCode(r) != ErrNotFound {
		t.Errorf("deleting a private playlist of someone else: %v", r)
	}

	if r := e.call("createPlaylist", auth(owner, ownerPw, "name", "Bad", "songId", "nothing")); errorCode(r) != ErrNotFound {
		t.Errorf("an unknown song: %v", r)
	}
	e.ok("deletePlaylist", "id", id)
	if r := e.call("getPlaylist", auth(owner, ownerPw, "id", id)); errorCode(r) != ErrNotFound {
		t.Errorf("deleted, still there: %v", r)
	}
}

// A song gone missing drops out of what the playlist shows, and the
// indexes to remove count what is shown; the missing song stays for when
// it comes back.
func TestRemovingCountsTheSongsShown(t *testing.T) {
	e := newEnv(t)
	a, b, c := e.ids["Opening"], e.ids["Gain"], e.ids["Closing"]
	r := e.ok("createPlaylist", "name", "Mix", "songId", a, "songId", b, "songId", c)
	id := r["playlist"].(map[string]any)["id"].(string)
	e.store.DB().Exec(`UPDATE song SET missing = 1 WHERE id = ?`, a)

	if got := playlistSongs(e.ok("getPlaylist", "id", id)); len(got) != 2 || got[0] != b {
		t.Fatalf("shown %v", got)
	}
	e.ok("updatePlaylist", "playlistId", id, "songIndexToRemove", "0")
	if got := playlistSongs(e.ok("getPlaylist", "id", id)); len(got) != 1 || got[0] != c {
		t.Errorf("after removing b: %v", got)
	}
	e.store.DB().Exec(`UPDATE song SET missing = 0 WHERE id = ?`, a)
	if got := playlistSongs(e.ok("getPlaylist", "id", id)); len(got) != 2 || got[0] != a || got[1] != c {
		t.Errorf("a back: %v", got)
	}
}

func TestThePlayQueueIsKeptPerAccount(t *testing.T) {
	e := newEnv(t)
	a, b := e.ids["Opening"], e.ids["Gain"]

	if q := e.ok("getPlayQueueByIndex")["playQueueByIndex"].(map[string]any); q["username"] != owner || q["entry"] != nil {
		t.Errorf("no queue yet: %v", q)
	}

	// The same song twice: by index, the second copy is current.
	e.ok("savePlayQueueByIndex", "id", a, "id", b, "id", a, "currentIndex", "2", "position", "61500")
	q := e.ok("getPlayQueueByIndex")["playQueueByIndex"].(map[string]any)
	if q["currentIndex"] != float64(2) || q["position"] != float64(61500) || q["changedBy"] != "test" ||
		q["changed"] == nil || len(list(q, "entry")) != 3 {
		t.Errorf("queue %v", q)
	}
	if p := e.ok("getPlayQueue")["playQueue"].(map[string]any); p["current"] != a {
		t.Errorf("by id: %v", p["current"])
	}

	// The plain form names the current song by id.
	e.ok("savePlayQueue", "id", a, "id", b, "current", b, "position", "1000")
	if q := e.ok("getPlayQueueByIndex")["playQueueByIndex"].(map[string]any); q["currentIndex"] != float64(1) {
		t.Errorf("current %v", q["currentIndex"])
	}

	// A song gone missing drops out; the current one stays current.
	e.store.DB().Exec(`UPDATE song SET missing = 1 WHERE id = ?`, a)
	q = e.ok("getPlayQueueByIndex")["playQueueByIndex"].(map[string]any)
	if got := ids(list(q, "entry")); len(got) != 1 || got[0] != b || q["currentIndex"] != float64(0) {
		t.Errorf("without a: %v", q)
	}
	e.store.DB().Exec(`UPDATE song SET missing = 0 WHERE id = ?`, a)

	if q := e.asOther("getPlayQueueByIndex")["playQueueByIndex"].(map[string]any); q["entry"] != nil {
		t.Error("another account sees the queue")
	}
	for _, bad := range [][]string{{"id", a, "currentIndex", "1"}, {"id", a}, {"id", "nothing", "currentIndex", "0"}} {
		if r := e.call("savePlayQueueByIndex", auth(owner, ownerPw, bad...)); r["status"] != "failed" {
			t.Errorf("%v accepted", bad)
		}
	}
	e.ok("savePlayQueueByIndex")
	if q := e.ok("getPlayQueueByIndex")["playQueueByIndex"].(map[string]any); q["entry"] != nil || q["changed"] != "0001-01-01T00:00:00Z" {
		t.Errorf("not cleared: %v", q)
	}
}

func TestRadioStationsAreTheAdministratorsToChange(t *testing.T) {
	e := newEnv(t)
	e.ok("createInternetRadioStation", "name", "Zeta FM", "streamUrl", "http://zeta.example/stream")
	e.ok("createInternetRadioStation", "name", "alpha radio", "streamUrl", "http://alpha.example/live",
		"homepageUrl", "http://alpha.example")
	stations := list(e.ok("getInternetRadioStations"), "internetRadioStations", "internetRadioStation")
	if len(stations) != 2 || stations[0].(map[string]any)["name"] != "alpha radio" ||
		stations[0].(map[string]any)["homePageUrl"] != "http://alpha.example" {
		t.Fatalf("stations %v", stations)
	}
	id := stations[1].(map[string]any)["id"].(string)

	if got := list(e.asOther("getInternetRadioStations"), "internetRadioStations", "internetRadioStation"); len(got) != 2 {
		t.Errorf("another account sees %d", len(got))
	}
	for method, extra := range map[string][]string{
		"createInternetRadioStation": {"name", "x", "streamUrl", "http://x"},
		"updateInternetRadioStation": {"id", id, "name", "x", "streamUrl", "http://x"},
		"deleteInternetRadioStation": {"id", id},
	} {
		if r := e.asOther(method, extra...); errorCode(r) != ErrNotAuthorized {
			t.Errorf("%s by a listener: %v", method, r)
		}
	}

	e.ok("updateInternetRadioStation", "id", id, "name", "Zeta", "streamUrl", "https://zeta.example/stream")
	st := list(e.ok("getInternetRadioStations"), "internetRadioStations", "internetRadioStation")[1].(map[string]any)
	if st["name"] != "Zeta" || st["streamUrl"] != "https://zeta.example/stream" {
		t.Errorf("updated %v", st)
	}
	e.ok("deleteInternetRadioStation", "id", id)
	if got := list(e.ok("getInternetRadioStations"), "internetRadioStations", "internetRadioStation"); len(got) != 1 {
		t.Errorf("%d after deleting", len(got))
	}
	if r := e.call("deleteInternetRadioStation", auth(owner, ownerPw, "id", id)); errorCode(r) != ErrNotFound {
		t.Errorf("deleting again: %v", r)
	}
	if r := e.call("createInternetRadioStation", auth(owner, ownerPw, "name", "No stream")); errorCode(r) != ErrMissingParam {
		t.Errorf("without a stream: %v", r)
	}
}

// A smart playlist reads as Navidrome's does to other apps: songs from its
// rules, read-only, with when they are due again.
func TestASmartPlaylistIsReadOnlyToOtherApps(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	u, err := e.store.UserByName(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	id, err := e.store.CreateSmartPlaylist(ctx, u.ID, "Gain", "", false,
		[]byte(`{"all": [{"is": {"title": "Gain"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	r := e.ok("getPlaylist", "id", id)
	p := r["playlist"].(map[string]any)
	if got := playlistSongs(r); len(got) != 1 || got[0] != e.ids["Gain"] {
		t.Errorf("songs %v", got)
	}
	if p["readonly"] != true || p["validUntil"] == nil {
		t.Errorf("details %v", p)
	}
	for _, extra := range [][]string{
		{"updatePlaylist", "playlistId", id, "songIdToAdd", e.ids["Opening"]},
		{"updatePlaylist", "playlistId", id, "songIndexToRemove", "0"},
		{"createPlaylist", "playlistId", id, "songId", e.ids["Opening"]},
	} {
		if r := e.call(extra[0], auth(owner, ownerPw, extra[1:]...)); errorCode(r) != ErrGeneric {
			t.Errorf("%v: %v", extra, r)
		}
	}
	e.ok("updatePlaylist", "playlistId", id, "name", "Renamed")
}

// Every account's rating averaged, as Navidrome sends it beside the
// account's own; a rating out of range is not a missing one.
func TestTheAverageRatingIsEveryAccounts(t *testing.T) {
	e := newEnv(t)
	song, album := e.ids["Opening"], e.albums["First"]
	average := func(r map[string]any, kind string) any { return r[kind].(map[string]any)["averageRating"] }

	e.ok("setRating", "id", song, "rating", "4")
	e.asOther("setRating", "id", song, "rating", "5")
	e.asOther("setRating", "id", album, "rating", "2")
	own := e.ok("getSong", "id", song)["song"].(map[string]any)
	if own["averageRating"] != 4.5 || own["userRating"] != float64(4) {
		t.Errorf("song average %v, own rating %v", own["averageRating"], own["userRating"])
	}
	if got := average(e.asOther("getSong", "id", song), "song"); got != 4.5 {
		t.Errorf("song average for the other account %v", got)
	}
	if got := average(e.ok("getAlbum", "id", album), "album"); got != float64(2) {
		t.Errorf("album average %v", got)
	}
	// Taking a rating back leaves it out of the average.
	e.ok("setRating", "id", song, "rating", "0")
	if got := average(e.ok("getSong", "id", song), "song"); got != float64(5) {
		t.Errorf("after taking one back %v", got)
	}
	e.asOther("setRating", "id", song, "rating", "0")
	if got := average(e.ok("getSong", "id", song), "song"); got != nil {
		t.Errorf("rated by nobody %v", got)
	}

	// Another account's marks: its rating counts into the average, its
	// star and plays stay its own.
	other := e.ids["Gain"]
	e.asOther("setRating", "id", other, "rating", "3")
	e.asOther("star", "id", other)
	e.asOther("scrobble", "id", other)
	mine := e.ok("getSong", "id", other)["song"].(map[string]any)
	if mine["averageRating"] != float64(3) || mine["userRating"] != nil || mine["starred"] != nil ||
		mine["playCount"] != nil || mine["played"] != nil {
		t.Errorf("another account's marks: %v", mine)
	}

	// Two places: 5, 4 and 4 are 4.33.
	ctx := t.Context()
	third, err := e.store.EnsureUser(ctx, "third", "pw-third", false)
	if err != nil {
		t.Fatal(err)
	}
	_, thirdPw, err := e.store.CreateAppPassword(ctx, third.ID, store.KindApp, "test")
	if err != nil {
		t.Fatal(err)
	}
	e.ok("setRating", "id", other, "rating", "5")
	e.asOther("setRating", "id", other, "rating", "4")
	e.call("setRating", auth("third", thirdPw, "id", other, "rating", "4"))
	if got := average(e.ok("getSong", "id", other), "song"); got != 4.33 {
		t.Errorf("three ratings %v", got)
	}

	if r := e.call("setRating", auth(owner, ownerPw, "id", song, "rating", "6")); errorCode(r) != ErrGeneric {
		t.Errorf("rating 6: %v", r)
	}
	if r := e.call("setRating", auth(owner, ownerPw, "id", song)); errorCode(r) != ErrMissingParam {
		t.Errorf("no rating: %v", r)
	}
}
