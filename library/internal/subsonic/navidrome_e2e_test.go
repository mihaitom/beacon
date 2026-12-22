package subsonic

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"testing"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// Layer 3 of the compatibility checks (docs/plans/own-library.md,
// "Compatibility with Navidrome"): the cases of Navidrome's end-to-end
// suite (server/subsonic/e2e, v0.65.0), asked over HTTP of the library
// with Navidrome's test library. Each subtest is named after its case
// there. Left out: shares and jukebox (not in the library), artwork
// caching and the API key (Navidrome's own mechanics, covered by this
// suite's own tests), and stream cases that only spy on Navidrome's
// streamer (the decisions are transcode's TestTheDecisionIsNavidromes).

const regular = "regular"

var regularPw string

// newNavidromeEnv is the suite's server over Navidrome's library, with a
// second account, not an administrator, that sees it too.
func newNavidromeEnv(t *testing.T) *env {
	t.Helper()
	e := newEnvWith(t, func(t *testing.T, root string) { testmusic.NavidromeLibrary(t, root) })
	ctx := context.Background()
	u, err := e.store.EnsureUser(ctx, regular, "regular-pw", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, regularPw, err = e.store.CreateAppPassword(ctx, u.ID, store.KindApp, "test"); err != nil {
		t.Fatal(err)
	}
	return e
}

// asRegular is e.call as the account that is not an administrator.
func (e *env) asRegular(method string, extra ...string) map[string]any {
	e.t.Helper()
	return e.call(method, auth(regular, regularPw, extra...))
}

func (e *env) failsAs(r map[string]any, code int) {
	e.t.Helper()
	if r["status"] != "failed" {
		e.t.Errorf("not refused: %v", r)
	} else if code != 0 && errorCode(r) != code {
		e.t.Errorf("code %d, want %d: %v", errorCode(r), code, r["error"])
	}
}

func field(items []any, key string) []string {
	var out []string
	for _, it := range items {
		v := it.(map[string]any)[key]
		switch v := v.(type) {
		case string:
			out = append(out, v)
		case float64:
			out = append(out, strconv.FormatFloat(v, 'f', -1, 64))
		}
	}
	return out
}

func indexArtists(r map[string]any, key string) []any {
	var out []any
	for _, idx := range list(r, key, "index") {
		out = append(out, idx.(map[string]any)["artist"].([]any)...)
	}
	return out
}

func containsAll(t *testing.T, got []string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("%q missing from %q", w, got)
		}
	}
}

func TestNavidromeBrowsing(t *testing.T) {
	e := newNavidromeEnv(t)
	beatles, ledZep := e.artistID("The Beatles"), e.artistID("Led Zeppelin")
	abbeyRoad, kindOfBlue := e.albums["Abbey Road"], e.albums["Kind of Blue"]

	t.Run("returns the configured music library", func(t *testing.T) {
		if l := list(e.ok("getMusicFolders"), "musicFolders", "musicFolder"); len(l) != 1 {
			t.Errorf("folders %v", l)
		}
	})
	t.Run("includes all artists across indexes", func(t *testing.T) {
		var names []string
		for _, idx := range list(e.ok("getIndexes"), "indexes", "index") {
			names = append(names, field(idx.(map[string]any)["artist"].([]any), "name")...)
		}
		containsAll(t, names, "The Beatles", "Led Zeppelin", "Miles Davis", "Various")
	})
	t.Run("includes all artists across ID3 indexes", func(t *testing.T) {
		containsAll(t, field(indexArtists(e.ok("getArtists"), "artists"), "name"),
			"The Beatles", "Led Zeppelin", "Miles Davis", "Various")
	})
	t.Run("reports correct album counts for artists", func(t *testing.T) {
		for _, a := range indexArtists(e.ok("getArtists"), "artists") {
			if a := a.(map[string]any); a["name"] == "The Beatles" && a["albumCount"] != float64(2) {
				t.Errorf("The Beatles %v", a)
			}
		}
	})
	t.Run("returns an artist directory with its albums as children", func(t *testing.T) {
		d := e.ok("getMusicDirectory", "id", beatles)["directory"].(map[string]any)
		if d["name"] != "The Beatles" || len(d["child"].([]any)) != 2 {
			t.Errorf("directory %v", d)
		}
	})
	t.Run("returns an album directory with its tracks as children", func(t *testing.T) {
		d := e.ok("getMusicDirectory", "id", abbeyRoad)["directory"].(map[string]any)
		if d["name"] != "Abbey Road" || len(d["child"].([]any)) != 2 {
			t.Errorf("directory %v", d)
		}
	})
	t.Run("returns artist with albums in ID3 format", func(t *testing.T) {
		a := e.ok("getArtist", "id", beatles)["artist"].(map[string]any)
		if a["name"] != "The Beatles" {
			t.Errorf("artist %v", a)
		}
		containsAll(t, field(a["album"].([]any), "name"), "Abbey Road", "Help!")
	})
	t.Run("returns artist with a single album", func(t *testing.T) {
		a := e.ok("getArtist", "id", ledZep)["artist"].(map[string]any)
		if got := field(a["album"].([]any), "name"); len(got) != 1 || got[0] != "IV" {
			t.Errorf("albums %v", got)
		}
	})
	t.Run("returns album with its tracks", func(t *testing.T) {
		a := e.ok("getAlbum", "id", abbeyRoad)["album"].(map[string]any)
		if a["name"] != "Abbey Road" {
			t.Errorf("album %v", a)
		}
		if got := field(a["song"].([]any), "title"); len(got) != 2 {
			t.Errorf("songs %v", got)
		} else {
			containsAll(t, got, "Come Together", "Something")
		}
	})
	t.Run("returns album with correct artist and year", func(t *testing.T) {
		a := e.ok("getAlbum", "id", kindOfBlue)["album"].(map[string]any)
		if a["name"] != "Kind of Blue" || a["artist"] != "Miles Davis" || a["year"] != float64(1959) || len(a["song"].([]any)) != 1 {
			t.Errorf("album %v", a)
		}
	})
	t.Run("returns a song by its ID", func(t *testing.T) {
		s := e.ok("getSong", "id", e.ids["Come Together"])["song"].(map[string]any)
		if s["title"] != "Come Together" || s["album"] != "Abbey Road" || s["artist"] != "The Beatles" {
			t.Errorf("song %v", s)
		}
	})
	t.Run("returns correct metadata for a jazz track", func(t *testing.T) {
		s := e.ok("getSong", "id", e.ids["So What"])["song"].(map[string]any)
		if s["title"] != "So What" || s["album"] != "Kind of Blue" || s["artist"] != "Miles Davis" {
			t.Errorf("song %v", s)
		}
	})
	for _, method := range []string{"getMusicDirectory", "getArtist", "getAlbum", "getSong"} {
		t.Run(method+" returns an error for a non-existent ID", func(t *testing.T) {
			e.failsAs(e.call(method, auth(owner, ownerPw, "id", "non-existent-id")), ErrNotFound)
		})
	}
	t.Run("genres: names and song and album counts", func(t *testing.T) {
		genres := list(e.ok("getGenres"), "genres", "genre")
		if len(genres) != 4 {
			t.Errorf("genres %v", genres)
		}
		counts := map[string][2]float64{}
		for _, g := range genres {
			g := g.(map[string]any)
			counts[g["value"].(string)] = [2]float64{g["songCount"].(float64), g["albumCount"].(float64)}
		}
		for name, want := range map[string][2]float64{"Rock": {4, 3}, "Jazz": {2, 2}, "Pop": {1, 1}} {
			if counts[name] != want {
				t.Errorf("%s: %v, want %v", name, counts[name], want)
			}
		}
	})
	for _, method := range []string{"getAlbumInfo", "getAlbumInfo2"} {
		t.Run(method+" returns album info for a valid album", func(t *testing.T) {
			if e.ok(method, "id", abbeyRoad)["albumInfo"] == nil {
				t.Error("no albumInfo")
			}
		})
	}
	for method, key := range map[string]string{"getArtistInfo": "artistInfo", "getArtistInfo2": "artistInfo2"} {
		t.Run(method+" returns artist info for a valid artist", func(t *testing.T) {
			if e.ok(method, "id", beatles)[key] == nil {
				t.Errorf("no %s", key)
			}
		})
	}
	t.Run("getTopSongs", func(t *testing.T) {
		for _, params := range [][]string{{"artist", "The Beatles"}, {"artist", "Unknown Artist"}, {"id", beatles},
			{"id", beatles, "artist", "Unknown Artist"}} {
			if r := e.ok("getTopSongs", params...); r["topSongs"] == nil {
				t.Errorf("%v: no topSongs", params)
			}
		}
		e.failsAs(e.call("getTopSongs", auth(owner, ownerPw)), ErrMissingParam)
	})
	for _, method := range []string{"getSimilarSongs", "getSimilarSongs2"} {
		t.Run(method+" returns a response for a valid song ID", func(t *testing.T) {
			e.ok(method, "id", e.ids["Come Together"])
		})
	}
}

func TestNavidromeAlbumLists(t *testing.T) {
	e := newNavidromeEnv(t)
	albums := func(extra ...string) []any {
		t.Helper()
		return list(e.ok("getAlbumList", extra...), "albumList", "album")
	}
	byName := []string{"Abbey Road", "COWBOY BEBOP", "Help!", "IV", "Kind of Blue", "Lyrics", "Pop", "Transcode Formats"}

	for _, kind := range []string{"newest", "random"} {
		t.Run("type="+kind+" returns albums", func(t *testing.T) {
			if got := albums("type", kind); len(got) != 8 {
				t.Errorf("%d albums", len(got))
			}
		})
	}
	t.Run("type=alphabeticalByName sorts albums by name", func(t *testing.T) {
		if got := field(albums("type", "alphabeticalByName"), "title"); !slices.Equal(got, byName) {
			t.Errorf("order %q", got)
		}
	})
	t.Run("type=alphabeticalByArtist sorts albums by artist name", func(t *testing.T) {
		want := []string{"The Beatles", "The Beatles", "Led Zeppelin", "Lyric Tester", "Miles Davis", "Test Artist", "Various", "シートベルツ"}
		if got := field(albums("type", "alphabeticalByArtist"), "artist"); !slices.Equal(got, want) {
			t.Errorf("order %q", got)
		}
	})
	t.Run("type=byGenre filters by genre parameter", func(t *testing.T) {
		got := albums("type", "byGenre", "genre", "Jazz")
		if g := field(got, "genre"); len(g) != 2 || g[0] != "Jazz" || g[1] != "Jazz" {
			t.Errorf("genres %q", g)
		}
	})
	t.Run("type=byYear filters by fromYear/toYear range", func(t *testing.T) {
		got := field(albums("type", "byYear", "fromYear", "1965", "toYear", "1970"), "year")
		slices.Sort(got)
		if !slices.Equal(got, []string{"1965", "1969"}) {
			t.Errorf("years %q", got)
		}
	})
	t.Run("respects size parameter and supports offset", func(t *testing.T) {
		if got := albums("type", "newest", "size", "2"); len(got) != 2 {
			t.Errorf("%d albums", len(got))
		}
		if got := field(albums("type", "alphabeticalByName", "size", "2", "offset", "2"), "title"); !slices.Equal(got, byName[2:4]) {
			t.Errorf("page %q", got)
		}
	})
	t.Run("returns error when type is missing or unknown", func(t *testing.T) {
		e.failsAs(e.call("getAlbumList", auth(owner, ownerPw)), ErrMissingParam)
		e.failsAs(e.call("getAlbumList", auth(owner, ownerPw, "type", "invalid_type")), 0)
	})
	for _, kind := range []string{"frequent", "recent", "starred", "highest"} {
		t.Run("type="+kind+" returns empty before anything happened", func(t *testing.T) {
			if got := albums("type", kind); len(got) != 0 {
				t.Errorf("albums %v", got)
			}
		})
	}
	t.Run("type=starred returns only starred albums", func(t *testing.T) {
		e.ok("star", "albumId", e.albums["Abbey Road"])
		if got := field(albums("type", "starred"), "title"); !slices.Equal(got, []string{"Abbey Road"}) {
			t.Errorf("starred %q", got)
		}
	})
	t.Run("type=highest returns only rated albums", func(t *testing.T) {
		e.ok("setRating", "id", e.albums["Kind of Blue"], "rating", "5")
		if got := field(albums("type", "highest"), "title"); !slices.Equal(got, []string{"Kind of Blue"}) {
			t.Errorf("highest %q", got)
		}
	})
	t.Run("getAlbumList2 returns albums in AlbumID3 format", func(t *testing.T) {
		got := list(e.ok("getAlbumList2", "type", "alphabeticalByName"), "albumList2", "album")
		if len(got) != 8 {
			t.Fatalf("%d albums", len(got))
		}
		if a := got[0].(map[string]any); a["name"] != "Abbey Road" || a["id"] == "" || a["artist"] == "" {
			t.Errorf("first %v", a)
		}
	})
	t.Run("getRandomSongs: 10 by default, size, genre", func(t *testing.T) {
		if got := list(e.ok("getRandomSongs"), "randomSongs", "song"); len(got) != 10 {
			t.Errorf("%d songs", len(got))
		}
		if got := list(e.ok("getRandomSongs", "size", "2"), "randomSongs", "song"); len(got) != 2 {
			t.Errorf("%d songs", len(got))
		}
		if got := field(list(e.ok("getRandomSongs", "size", "500", "genre", "Jazz"), "randomSongs", "song"), "genre"); !slices.Equal(got, []string{"Jazz", "Jazz"}) {
			t.Errorf("genres %q", got)
		}
	})
	t.Run("getSongsByGenre: matches, count and offset, unknown genre", func(t *testing.T) {
		all := list(e.ok("getSongsByGenre", "genre", "Rock", "count", "500"), "songsByGenre", "song")
		if got := field(all, "genre"); len(got) != 4 || slices.ContainsFunc(got, func(g string) bool { return g != "Rock" }) {
			t.Errorf("genres %q", got)
		}
		page := list(e.ok("getSongsByGenre", "genre", "Rock", "count", "2", "offset", "1"), "songsByGenre", "song")
		if len(page) != 2 || len(all) < 2 || ids(page)[0] != ids(all)[1] {
			t.Errorf("page %v", ids(page))
		}
		if got := list(e.ok("getSongsByGenre", "genre", "NonExistentGenre"), "songsByGenre", "song"); len(got) != 0 {
			t.Errorf("songs %v", got)
		}
	})
}

func TestNavidromeEmptyStates(t *testing.T) {
	e := newNavidromeEnv(t)
	for _, method := range []string{"getStarred", "getStarred2"} {
		key := map[string]string{"getStarred": "starred", "getStarred2": "starred2"}[method]
		for _, kind := range []string{"artist", "album", "song"} {
			if got := list(e.ok(method), key, kind); len(got) != 0 {
				t.Errorf("%s %s: %v", method, kind, got)
			}
		}
	}
	if got := list(e.ok("getNowPlaying"), "nowPlaying", "entry"); len(got) != 0 {
		t.Errorf("now playing %v", got)
	}
	if got := list(e.ok("getBookmarks"), "bookmarks", "bookmark"); len(got) != 0 {
		t.Errorf("bookmarks %v", got)
	}
	for _, method := range []string{"getPlayQueue", "getPlayQueueByIndex"} {
		key := map[string]string{"getPlayQueue": "playQueue", "getPlayQueueByIndex": "playQueueByIndex"}[method]
		q := e.ok(method)[key].(map[string]any)
		if q["entry"] != nil || q["current"] != nil || q["currentIndex"] != nil || q["position"] != nil ||
			q["username"] != owner || q["changedBy"] != "" {
			t.Errorf("%s: %v", method, q)
		}
	}
}

func TestNavidromeSearching(t *testing.T) {
	e := newNavidromeEnv(t)
	search := func(method string, extra ...string) map[string]any {
		t.Helper()
		key := map[string]string{"search2": "searchResult2", "search3": "searchResult3"}[method]
		return e.ok(method, extra...)[key].(map[string]any)
	}
	of := func(r map[string]any, kind, key string) []string {
		items, _ := r[kind].([]any)
		return field(items, key)
	}

	t.Run("search2 finds artists, albums and songs", func(t *testing.T) {
		containsAll(t, of(search("search2", "query", "Beatles"), "artist", "name"), "The Beatles")
		containsAll(t, of(search("search2", "query", "Abbey Road"), "album", "title"), "Abbey Road")
		containsAll(t, of(search("search2", "query", "Come Together"), "song", "title"), "Come Together")
	})
	t.Run("respects artistCount/albumCount/songCount limits", func(t *testing.T) {
		r := search("search2", "query", "Beatles", "artistCount", "1", "albumCount", "1", "songCount", "1")
		for _, kind := range []string{"artist", "album", "song"} {
			if got := of(r, kind, "id"); len(got) > 1 {
				t.Errorf("%s: %d", kind, len(got))
			}
		}
	})
	t.Run("supports offset parameters", func(t *testing.T) {
		all := of(search("search2", "query", "Beatles", "songCount", "500"), "song", "id")
		rest := of(search("search2", "query", "Beatles", "songOffset", "1", "songCount", "500"), "song", "id")
		if len(all) == 0 || len(rest) != len(all)-1 {
			t.Errorf("%d then %d", len(all), len(rest))
		}
	})
	for _, method := range []string{"search2", "search3"} {
		t.Run(method+" returns empty results for non-matching query", func(t *testing.T) {
			r := search(method, "query", "ZZZZNONEXISTENT99999")
			if len(of(r, "artist", "id"))+len(of(r, "album", "id"))+len(of(r, "song", "id")) != 0 {
				t.Errorf("found %v", r)
			}
		})
	}
	t.Run("returns all results when query is empty (OpenSubsonic)", func(t *testing.T) {
		r := search("search3", "query", "", "artistCount", "500", "albumCount", "500", "songCount", "500")
		if a, b, s := len(of(r, "artist", "id")), len(of(r, "album", "id")), len(of(r, "song", "id")); a != 7 || b != 8 || s != 20 {
			t.Errorf("%d artists, %d albums, %d songs", a, b, s)
		}
	})
	t.Run("finds across all entity types simultaneously", func(t *testing.T) {
		r := search("search3", "query", "Beatles")
		containsAll(t, of(r, "artist", "name"), "The Beatles")
		if len(of(r, "album", "id")) == 0 || len(of(r, "song", "id")) == 0 {
			t.Errorf("result %v", r)
		}
	})
	t.Run("MBID search", func(t *testing.T) {
		for query, want := range map[string][3][]string{
			testmusic.MBIDComeTogetherRecording:    {nil, nil, {"Come Together"}},
			testmusic.MBIDSomething:                {nil, nil, {"Something"}},
			testmusic.MBIDAbbeyRoad:                {nil, {"Abbey Road"}, nil},
			testmusic.MBIDAbbeyRoadGroup:           {nil, {"Abbey Road"}, nil},
			testmusic.MBIDBeatles:                  {{"The Beatles"}, nil, nil},
			"00000000-0000-4000-8000-000000000000": {nil, nil, nil},
		} {
			r := search("search3", "query", query)
			got := [3][]string{of(r, "artist", "name"), of(r, "album", "name"), of(r, "song", "title")}
			for i := range got {
				if !slices.Equal(got[i], want[i]) {
					t.Errorf("%s: %q, want %q", query, got, want)
					break
				}
			}
		}
	})
	t.Run("CJK search", func(t *testing.T) {
		if got := of(search("search3", "query", "プラチナ"), "song", "title"); !slices.Equal(got, []string{"プラチナ・ジェット"}) {
			t.Errorf("songs %q", got)
		}
		r := search("search3", "query", "シートベルツ")
		if a, b := of(r, "artist", "name"), of(r, "album", "name"); !slices.Equal(a, []string{"シートベルツ"}) || !slices.Equal(b, []string{"COWBOY BEBOP"}) {
			t.Errorf("artists %q, albums %q", a, b)
		}
	})
}

func TestNavidromeSystemAndUsers(t *testing.T) {
	e := newNavidromeEnv(t)
	t.Run("ping and getLicense", func(t *testing.T) {
		e.ok("ping")
		if e.ok("getLicense")["license"].(map[string]any)["valid"] != true {
			t.Error("license not valid")
		}
	})
	t.Run("getOpenSubsonicExtensions includes Navidrome's", func(t *testing.T) {
		containsAll(t, field(list(e.ok("getOpenSubsonicExtensions"), "openSubsonicExtensions"), "name"),
			"transcodeOffset", "formPost", "songLyrics", "topSongsByArtistId", "indexBasedQueue", "playbackReport", "transcoding")
	})
	t.Run("getUser: own, case-insensitive, another's refused", func(t *testing.T) {
		u := e.ok("getUser", "username", "OWNER")["user"].(map[string]any)
		if u["username"] != owner || u["adminRole"] != true || u["streamRole"] != true || len(u["folder"].([]any)) == 0 {
			t.Errorf("user %v", u)
		}
		if r := e.asRegular("getUser", "username", regular); r["user"].(map[string]any)["adminRole"] != false {
			t.Errorf("regular %v", r)
		}
		e.failsAs(e.asRegular("getUser", "username", owner), ErrNotAuthorized)
	})
	// Navidrome 0.65 lists only the administrator asking; the library lists
	// every account to an administrator, as Subsonic describes getUsers.
	t.Run("getUsers is an administrator's", func(t *testing.T) {
		containsAll(t, field(list(e.ok("getUsers"), "users", "user"), "username"), owner, regular)
		e.failsAs(e.asRegular("getUsers"), ErrNotAuthorized)
	})
	t.Run("a regular account browses and searches, does not scan", func(t *testing.T) {
		if got := indexArtists(e.asRegular("getArtists"), "artists"); len(got) == 0 {
			t.Error("no artists")
		}
		if r := e.asRegular("search3", "query", "Beatles"); len(list(r, "searchResult3", "artist")) == 0 {
			t.Errorf("search %v", r)
		}
		e.failsAs(e.asRegular("startScan"), ErrNotAuthorized)
	})
	t.Run("getScanStatus and startScan", func(t *testing.T) {
		st := e.ok("getScanStatus")["scanStatus"].(map[string]any)
		if st["scanning"] != false || st["count"].(float64) == 0 {
			t.Errorf("status %v", st)
		}
		if e.ok("startScan")["scanStatus"] == nil {
			t.Error("startScan answers no status")
		}
	})
}

func TestNavidromeBookmarksAndQueue(t *testing.T) {
	e := newNavidromeEnv(t)
	a, b, c := e.ids["Come Together"], e.ids["Something"], e.ids["So What"]

	t.Run("bookmarks are made, shown and removed", func(t *testing.T) {
		e.ok("createBookmark", "id", a, "position", "12345", "comment", "test bookmark")
		bms := list(e.ok("getBookmarks"), "bookmarks", "bookmark")
		if len(bms) != 1 {
			t.Fatalf("bookmarks %v", bms)
		}
		bm := bms[0].(map[string]any)
		if bm["entry"].(map[string]any)["id"] != a || bm["position"] != float64(12345) || bm["comment"] != "test bookmark" || bm["username"] != owner {
			t.Errorf("bookmark %v", bm)
		}
		e.ok("deleteBookmark", "id", a)
		if got := list(e.ok("getBookmarks"), "bookmarks", "bookmark"); len(got) != 0 {
			t.Errorf("left %v", got)
		}
	})
	t.Run("the queue is saved and read both ways", func(t *testing.T) {
		v := auth(owner, ownerPw, "id", a, "id", b, "current", b, "position", "5000")
		v.Set("c", "test-client")
		if r := e.call("savePlayQueue", v); r["status"] != "ok" {
			t.Fatalf("save %v", r)
		}
		q := e.ok("getPlayQueue")["playQueue"].(map[string]any)
		if len(q["entry"].([]any)) != 2 || q["current"] != b || q["position"] != float64(5000) ||
			q["username"] != owner || q["changedBy"] != "test-client" {
			t.Errorf("queue %v", q)
		}
		qi := e.ok("getPlayQueueByIndex")["playQueueByIndex"].(map[string]any)
		if len(qi["entry"].([]any)) != 2 || qi["currentIndex"] != float64(1) || qi["position"] != float64(5000) {
			t.Errorf("by index %v", qi)
		}
		e.ok("savePlayQueueByIndex", "id", a, "id", b, "id", c, "currentIndex", "0", "position", "9999")
		qi = e.ok("getPlayQueueByIndex")["playQueueByIndex"].(map[string]any)
		if len(qi["entry"].([]any)) != 3 || qi["currentIndex"] != float64(0) || qi["position"] != float64(9999) {
			t.Errorf("by index %v", qi)
		}
	})
}

func TestNavidromeMediaAnnotation(t *testing.T) {
	e := newNavidromeEnv(t)
	song, album, artist := e.ids["Come Together"], e.albums["Abbey Road"], e.artistID("The Beatles")

	t.Run("star and unstar a song, an album, an artist", func(t *testing.T) {
		e.ok("star", "id", song)
		if got := ids(list(e.ok("getStarred"), "starred", "song")); !slices.Equal(got, []string{song}) {
			t.Errorf("starred %v", got)
		}
		e.ok("unstar", "id", song)
		if got := list(e.ok("getStarred"), "starred", "song"); len(got) != 0 {
			t.Errorf("still starred %v", got)
		}
		e.ok("star", "albumId", album)
		e.ok("star", "artistId", artist)
		r := e.ok("getStarred")
		if a, b := ids(list(r, "starred", "album")), ids(list(r, "starred", "artist")); !slices.Equal(a, []string{album}) || !slices.Equal(b, []string{artist}) {
			t.Errorf("albums %v, artists %v", a, b)
		}
		e.failsAs(e.call("star", auth(owner, ownerPw)), ErrMissingParam)
	})
	t.Run("setRating", func(t *testing.T) {
		e.ok("setRating", "id", song, "rating", "4")
		if r := e.ok("getSong", "id", song)["song"].(map[string]any)["userRating"]; r != float64(4) {
			t.Errorf("rating %v", r)
		}
		e.ok("setRating", "id", album, "rating", "3")
		e.failsAs(e.call("setRating", auth(owner, ownerPw)), ErrMissingParam)
		e.failsAs(e.call("setRating", auth(owner, ownerPw, "id", song)), ErrMissingParam)
		for _, bad := range []string{"-1", "6"} {
			e.failsAs(e.call("setRating", auth(owner, ownerPw, "id", song, "rating", bad)), 0)
		}
	})
	t.Run("scrobble", func(t *testing.T) {
		e.ok("scrobble", "id", song, "submission", "true")
		e.failsAs(e.call("scrobble", auth(owner, ownerPw)), ErrMissingParam)
	})
	t.Run("reportPlayback drives getNowPlaying", func(t *testing.T) {
		report := func(state, pos string, extra ...string) map[string]any {
			t.Helper()
			return e.call("reportPlayback", auth(owner, ownerPw,
				append([]string{"mediaId", song, "mediaType", "song", "positionMs", pos, "state", state}, extra...)...))
		}
		entry := func() map[string]any {
			t.Helper()
			l := list(e.ok("getNowPlaying"), "nowPlaying", "entry")
			if len(l) != 1 {
				t.Fatalf("now playing %v", l)
			}
			return l[0].(map[string]any)
		}
		e.failsAs(e.call("reportPlayback", auth(owner, ownerPw)), 0)
		e.failsAs(report("invalid", "0"), 0)
		if r := report("starting", "0"); r["status"] != "ok" {
			t.Fatalf("starting %v", r)
		}
		if n := entry(); n["id"] != song || n["state"] != "starting" {
			t.Errorf("starting %v", n)
		}
		// The fixture's songs last a second, and a position stops at the end.
		report("playing", "300")
		if n := entry(); n["state"] != "playing" || n["positionMs"].(float64) < 300 {
			t.Errorf("playing %v", n)
		}
		report("starting", "0")
		if n := entry(); n["state"] != "playing" {
			t.Errorf("a late starting %v", n)
		}
		report("paused", "300")
		if n := entry(); n["state"] != "paused" || n["positionMs"] != float64(300) {
			t.Errorf("paused %v", n)
		}
		report("stopped", "90000")
		if l := list(e.ok("getNowPlaying"), "nowPlaying", "entry"); len(l) != 0 {
			t.Errorf("after stop %v", l)
		}
		if r := e.call("reportPlayback", auth(owner, ownerPw, "mediaId", song, "mediaType", "podcast",
			"positionMs", "0", "state", "starting")); r["status"] != "ok" {
			t.Errorf("podcast %v", r)
		}
		report("playing", "5000", "playbackRate", "1.5", "ignoreScrobble", "true")
		if n := entry(); n["playbackRate"] != 1.5 {
			t.Errorf("rate %v", n)
		}
	})
}

func TestNavidromePlaylists(t *testing.T) {
	e := newNavidromeEnv(t)
	s := []string{e.ids["Come Together"], e.ids["Something"], e.ids["Help!"], e.ids["Stairway To Heaven"], e.ids["So What"]}
	songs := func(r map[string]any) []string { return ids(list(r, "playlist", "entry")) }
	var id string
	check := func(want ...string) {
		t.Helper()
		r := e.ok("getPlaylist", "id", id)
		if got := songs(r); !slices.Equal(got, want) || r["playlist"].(map[string]any)["songCount"] != float64(len(want)) {
			t.Errorf("songs %v, want %v", got, want)
		}
	}

	t.Run("create, replace, update and delete", func(t *testing.T) {
		if got := list(e.ok("getPlaylists"), "playlists", "playlist"); len(got) != 0 {
			t.Fatalf("playlists %v", got)
		}
		r := e.ok("createPlaylist", "name", "Test Playlist", "songId", s[0], "songId", s[1], "songId", s[2])
		id = r["playlist"].(map[string]any)["id"].(string)
		check(s[0], s[1], s[2])
		e.failsAs(e.call("createPlaylist", auth(owner, ownerPw, "songId", s[0])), ErrMissingParam)
		e.ok("createPlaylist", "playlistId", id, "songId", s[3], "songId", s[4])
		check(s[3], s[4])
		e.ok("updatePlaylist", "playlistId", id, "name", "Renamed Playlist")
		e.ok("updatePlaylist", "playlistId", id, "comment", "My favorite songs")
		e.ok("updatePlaylist", "playlistId", id, "public", "true")
		p := e.ok("getPlaylist", "id", id)["playlist"].(map[string]any)
		if p["name"] != "Renamed Playlist" || p["comment"] != "My favorite songs" || p["public"] != true {
			t.Errorf("details %v", p)
		}
		e.ok("updatePlaylist", "playlistId", id, "songIdToAdd", s[0])
		check(s[3], s[4], s[0])
		e.ok("updatePlaylist", "playlistId", id, "songIdToAdd", s[1], "songIdToAdd", s[2])
		check(s[3], s[4], s[0], s[1], s[2])
		e.ok("updatePlaylist", "playlistId", id, "songIndexToRemove", "0", "songIndexToRemove", "2")
		check(s[4], s[1], s[2])
		e.ok("updatePlaylist", "playlistId", id, "songIndexToRemove", "1", "songIdToAdd", s[3])
		check(s[4], s[2], s[3])
		e.ok("updatePlaylist", "playlistId", id, "name", "Final Playlist", "songIndexToRemove", "0")
		check(s[2], s[3])
		e.ok("updatePlaylist", "playlistId", id, "songIndexToRemove", "0", "songIndexToRemove", "1")
		check()
		e.ok("updatePlaylist", "playlistId", id, "songIdToAdd", s[0])
		check(s[0])
		e.failsAs(e.call("updatePlaylist", auth(owner, ownerPw, "name", "No ID")), ErrMissingParam)
		if got := ids(list(e.ok("getPlaylists"), "playlists", "playlist")); !slices.Equal(got, []string{id}) {
			t.Errorf("playlists %v", got)
		}
		e.ok("deletePlaylist", "id", id)
		e.failsAs(e.call("getPlaylist", auth(owner, ownerPw, "id", id)), ErrNotFound)
		if got := list(e.ok("getPlaylists"), "playlists", "playlist"); len(got) != 0 {
			t.Errorf("playlists %v", got)
		}
	})

	t.Run("another account's playlists", func(t *testing.T) {
		private := e.ok("createPlaylist", "name", "Admin Private", "songId", s[0], "songId", s[1])["playlist"].(map[string]any)["id"].(string)
		public := e.ok("createPlaylist", "name", "Admin Public", "songId", s[0], "songId", s[1])["playlist"].(map[string]any)["id"].(string)
		e.ok("updatePlaylist", "playlistId", public, "public", "true")
		own := e.asRegular("createPlaylist", "name", "Regular Playlist", "songId", s[0])["playlist"].(map[string]any)["id"].(string)

		e.failsAs(e.asRegular("getPlaylist", "id", private), ErrNotFound)
		e.failsAs(e.asRegular("updatePlaylist", "playlistId", private, "name", "Hacked"), 0)
		e.failsAs(e.asRegular("deletePlaylist", "id", private), 0)
		if r := e.asRegular("getPlaylist", "id", public); r["playlist"].(map[string]any)["name"] != "Admin Public" {
			t.Errorf("public %v", r)
		}
		for _, params := range [][]string{{"name", "Hacked"}, {"songIdToAdd", s[2]}, {"songIndexToRemove", "0"}} {
			e.failsAs(e.asRegular("updatePlaylist", append([]string{"playlistId", public}, params...)...), ErrNotAuthorized)
		}
		e.failsAs(e.asRegular("deletePlaylist", "id", public), ErrNotAuthorized)
		e.failsAs(e.asRegular("createPlaylist", "playlistId", public, "songId", s[2]), 0)

		e.asRegular("updatePlaylist", "playlistId", own, "name", "My Updated Playlist")
		e.asRegular("updatePlaylist", "playlistId", own, "songIdToAdd", s[1])
		if p := e.asRegular("getPlaylist", "id", own)["playlist"].(map[string]any); p["name"] != "My Updated Playlist" || p["songCount"] != float64(2) {
			t.Errorf("own %v", p)
		}
		if r := e.asRegular("deletePlaylist", "id", own); r["status"] != "ok" {
			t.Errorf("delete own %v", r)
		}
		for _, p := range []string{private, public} {
			got := e.ok("getPlaylist", "id", p)["playlist"].(map[string]any)
			if got["name"] == "Hacked" || got["songCount"] != float64(2) {
				t.Errorf("changed by another account: %v", got)
			}
		}
	})
}

func TestNavidromeRadio(t *testing.T) {
	e := newNavidromeEnv(t)
	stations := func(r map[string]any) []any { return list(r, "internetRadioStations", "internetRadioStation") }
	if got := stations(e.ok("getInternetRadioStations")); len(got) != 0 {
		t.Fatalf("stations %v", got)
	}
	e.ok("createInternetRadioStation", "streamUrl", "https://stream.example.com/radio", "name", "Test Radio",
		"homepageUrl", "https://example.com")
	got := stations(e.ok("getInternetRadioStations"))
	if len(got) != 1 {
		t.Fatalf("stations %v", got)
	}
	st := got[0].(map[string]any)
	id := st["id"].(string)
	if st["name"] != "Test Radio" || st["streamUrl"] != "https://stream.example.com/radio" || st["homePageUrl"] != "https://example.com" {
		t.Errorf("station %v", st)
	}
	if got := stations(e.asRegular("getInternetRadioStations")); len(got) != 1 {
		t.Errorf("a regular account sees %v", got)
	}
	e.failsAs(e.asRegular("createInternetRadioStation", "streamUrl", "https://x.example.com", "name", "X"), ErrNotAuthorized)
	e.ok("updateInternetRadioStation", "id", id, "streamUrl", "https://stream.example.com/radio-v2", "name", "Updated Radio",
		"homepageUrl", "https://updated.example.com")
	e.failsAs(e.asRegular("updateInternetRadioStation", "id", id, "streamUrl", "https://x.example.com", "name", "X"), ErrNotAuthorized)
	e.failsAs(e.asRegular("deleteInternetRadioStation", "id", id), ErrNotAuthorized)
	got = stations(e.ok("getInternetRadioStations"))
	if len(got) != 1 || got[0].(map[string]any)["name"] != "Updated Radio" ||
		got[0].(map[string]any)["streamUrl"] != "https://stream.example.com/radio-v2" ||
		got[0].(map[string]any)["homePageUrl"] != "https://updated.example.com" {
		t.Errorf("stations %v", got)
	}
	e.ok("deleteInternetRadioStation", "id", id)
	if got := stations(e.ok("getInternetRadioStations")); len(got) != 0 {
		t.Errorf("stations %v", got)
	}
	e.failsAs(e.call("deleteInternetRadioStation", auth(owner, ownerPw, "id", id)), ErrNotFound)
}

func TestNavidromeMediaRetrieval(t *testing.T) {
	e := newNavidromeEnv(t)
	song := e.ids["Come Together"]
	for _, method := range []string{"stream", "download"} {
		t.Run(method+" returns error when id parameter is missing", func(t *testing.T) {
			e.failsAs(e.call(method, auth(owner, ownerPw)), ErrMissingParam)
		})
	}
	t.Run("streams raw when no format or bitrate specified", func(t *testing.T) {
		resp := e.raw("stream", auth(owner, ownerPw, "id", song))
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "audio/mpeg" || len(body) == 0 {
			t.Errorf("%d %s, %d bytes", resp.StatusCode, resp.Header.Get("Content-Type"), len(body))
		}
	})
	t.Run("getLyrics returns empty lyrics when no match found", func(t *testing.T) {
		l := e.ok("getLyrics", "artist", "NonExistentArtist", "title", "NonExistentTitle")["lyrics"].(map[string]any)
		if l["value"] != "" {
			t.Errorf("lyrics %v", l)
		}
	})
	t.Run("getLyrics finds a song's lyrics by title, and by its artist only", func(t *testing.T) {
		for _, q := range [][]string{{"title", "embedded plain"}, {"title", "Embedded Plain", "artist", "lyric tester"}} {
			l := e.ok("getLyrics", q...)["lyrics"].(map[string]any)
			if l["value"] != "A plain line" || l["artist"] != "Lyric Tester" || l["title"] != "Embedded Plain" {
				t.Errorf("%v: lyrics %v", q, l)
			}
		}
		if l := e.ok("getLyrics", "title", "Embedded Plain", "artist", "Someone else")["lyrics"].(map[string]any); l["value"] != "" {
			t.Errorf("another artist's lyrics %v", l)
		}
	})
	t.Run("getLyricsBySongId: missing id, unknown song", func(t *testing.T) {
		e.failsAs(e.call("getLyricsBySongId", auth(owner, ownerPw)), ErrMissingParam)
		e.failsAs(e.call("getLyricsBySongId", auth(owner, ownerPw, "id", "non-existent-id")), ErrNotFound)
	})
}

func TestNavidromeSonicSimilarityWithoutAProvider(t *testing.T) {
	e := newNavidromeEnv(t)
	for method, params := range map[string][]string{
		"getSonicSimilarTracks": {"id", e.ids["Come Together"]},
		"findSonicPath":         {"startSongId", e.ids["Come Together"], "endSongId", e.ids["So What"]},
	} {
		resp := e.raw(method, auth(owner, ownerPw, params...))
		resp.Body.Close()
		if resp.StatusCode != 404 {
			t.Errorf("%s: %d", method, resp.StatusCode)
		}
	}
}

// What layer 4 (internal/compat) found Navidrome answering differently,
// kept here so the everyday suite holds it.
func TestWhatARealNavidromeAnswersToo(t *testing.T) {
	e := newNavidromeEnv(t)
	t.Run("sort names are order names", func(t *testing.T) {
		a := e.ok("getArtist", "id", e.artistID("The Beatles"))["artist"].(map[string]any)
		s := e.ok("getSong", "id", e.ids["プラチナ・ジェット"])["song"].(map[string]any)
		if a["sortName"] != "beatles" || a["album"].([]any)[0].(map[string]any)["sortName"] == "" || s["sortName"] != "プラチナ・ジェット" {
			t.Errorf("artist %v, song %v", a["sortName"], s["sortName"])
		}
	})
	t.Run("an artist's roles", func(t *testing.T) {
		for _, a := range indexArtists(e.ok("getArtists"), "artists") {
			a := a.(map[string]any)
			if got := fmt.Sprint(a["roles"]); got != "[albumartist artist maincredit]" {
				t.Errorf("%s: %s", a["name"], got)
			}
		}
	})
	t.Run("index headings: # first, X-Z together", func(t *testing.T) {
		idx := list(e.ok("getArtists"), "artists", "index")
		if got := field(idx, "name"); !slices.Equal(got, []string{"#", "B", "L", "M", "T", "V"}) {
			t.Errorf("headings %q", got)
		}
		if got := field(list(e.ok("getIndexes"), "indexes", "index"), "name"); got[0] != "#" {
			t.Errorf("headings %q", got)
		}
	})
	t.Run("genres, the most used first", func(t *testing.T) {
		if got := field(list(e.ok("getGenres"), "genres", "genre"), "value"); !slices.Equal(got, []string{"Test", "Rock", "Jazz", "Pop"}) {
			t.Errorf("genres %q", got)
		}
	})
	t.Run("alphabeticalByArtist: an artist's albums by name", func(t *testing.T) {
		got := field(list(e.ok("getAlbumList2", "type", "alphabeticalByArtist"), "albumList2", "album"), "name")
		if len(got) < 2 || got[0] != "Abbey Road" || got[1] != "Help!" {
			t.Errorf("order %q", got)
		}
	})
	t.Run("an album as a directory has a name", func(t *testing.T) {
		d := e.ok("getMusicDirectory", "id", e.artistID("Led Zeppelin"))["directory"].(map[string]any)
		if c := d["child"].([]any)[0].(map[string]any); c["name"] != "IV" {
			t.Errorf("child %v", c)
		}
	})
	t.Run("lyrics name the song where they name nothing", func(t *testing.T) {
		l := list(e.ok("getLyricsBySongId", "id", e.ids["Embedded Plain"]), "lyricsList", "structuredLyrics")
		if len(l) != 1 || l[0].(map[string]any)["displayArtist"] != "Lyric Tester" || l[0].(map[string]any)["displayTitle"] != "Embedded Plain" {
			t.Errorf("lyrics %v", l)
		}
	})
	t.Run("scrobbling is on", func(t *testing.T) {
		if u := e.ok("getUser", "username", owner)["user"].(map[string]any); u["scrobblingEnabled"] != true {
			t.Errorf("user %v", u)
		}
	})
}

// An artist's roles and where it is found, for credits that are not the
// same artist throughout (testmusic.SplitCredits), and in a second library
// where the singer is the album artist and the compilers sing.
func TestSplitCreditsAsNavidrome(t *testing.T) {
	e := newEnvWith(t, func(t *testing.T, root string) { testmusic.SplitCredits(t, root) })
	ctx := t.Context()
	elsewhere := t.TempDir()
	tags := testmusic.Song("Own Song", "Solo Singer", "Elsewhere", 1)
	tags["ALBUMARTIST"] = []string{"Solo Singer"}
	testmusic.Write(t, elsewhere, "01 - Own Song.mp3", tags)
	tags = testmusic.Song("Compiled Song", "The Compilers", "Elsewhere", 2)
	tags["ALBUMARTIST"] = []string{"Solo Singer"}
	testmusic.Write(t, elsewhere, "02 - Compiled Song.mp3", tags)
	if _, err := e.store.EnsureLibrary(ctx, "Elsewhere", elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := e.api.scanner.Run(ctx); err != nil {
		t.Fatal(err)
	}
	e.asOther("ping")
	db := e.store.DB()
	if _, err := db.Exec(`INSERT OR IGNORE INTO user_library (user_id, library_id) SELECT u.id, l.id FROM user u, library l`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM user_library WHERE user_id = (SELECT id FROM user WHERE username = ?)
		AND library_id = (SELECT id FROM library WHERE name = 'Elsewhere')`, other); err != nil {
		t.Fatal(err)
	}

	roles := func(r map[string]any) map[string]string {
		out := map[string]string{}
		for _, a := range list(r, "searchResult3", "artist") {
			a := a.(map[string]any)
			out[a["name"].(string)] = fmt.Sprint(a["roles"])
		}
		return out
	}
	everything := []string{"query", "", "artistCount", "50"}
	want := map[string]string{
		"The Compilers": "[albumartist artist maincredit]",
		"Guest Star":    "[artist maincredit]",
		"Solo Singer":   "[albumartist artist maincredit]",
	}
	if got := roles(e.ok("search3", everything...)); !maps.Equal(got, want) {
		t.Errorf("roles %v, want %v", got, want)
	}
	// What the other library credits is not this account's to see.
	want["The Compilers"], want["Solo Singer"] = "[albumartist maincredit]", "[artist maincredit]"
	if got := roles(e.asOther("search3", everything...)); !maps.Equal(got, want) {
		t.Errorf("roles of what the account may see %v, want %v", got, want)
	}

	t.Run("the index holds album artists only, with the account's marks", func(t *testing.T) {
		compilers := list(e.asOther("search3", "query", "compilers"), "searchResult3", "artist")[0].(map[string]any)["id"].(string)
		e.asOther("star", "artistId", compilers)
		var names []string
		for _, a := range indexArtists(e.asOther("getArtists"), "artists") {
			a := a.(map[string]any)
			names = append(names, a["name"].(string))
			if a["starred"] == nil || a["roles"] == nil {
				t.Errorf("%v", a)
			}
		}
		if !slices.Equal(names, []string{"The Compilers"}) {
			t.Errorf("index %q", names)
		}
	})
	t.Run("a guest finds the album", func(t *testing.T) {
		r := e.asOther("search3", "query", "guest")
		if got := field(list(r, "searchResult3", "album"), "name"); !slices.Equal(got, []string{"Split Credits"}) {
			t.Errorf("albums %q", got)
		}
		if got := field(list(r, "searchResult3", "artist"), "name"); !slices.Equal(got, []string{"Guest Star"}) {
			t.Errorf("artists %q", got)
		}
	})
}
