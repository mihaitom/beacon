// Package compat compares the library's answers with a real Navidrome's:
// layer 4 of the compatibility checks (docs/plans/own-library.md,
// "Compatibility with Navidrome"). Both scan the same generated music and
// get the same requests; what is left after normalising is a difference.
//
// It needs Docker and runs only when asked:
//
//	BEACON_COMPARE_NAVIDROME=1 go test ./internal/compat/
//
// The comparing itself (diff, normalise, the deliberate rules) is tested
// without Docker in compare_test.go, on every run.
package compat

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/artwork"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/subsonic"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

// navidromeImage is the version compared against. Raising it is a change
// of its own: what then differs is what Navidrome changed.
const navidromeImage = "deluan/navidrome:0.66.0"

// ignored are fields that differ between any two servers, with why.
var ignored = map[string]string{
	"serverVersion":  "the server's own",
	"type":           "the server's own (\"navidrome\", \"beacon\")",
	"coverArt":       "picture ids are each server's own",
	"artistImageUrl": "an address on the server itself",
	"created":        "Navidrome takes the file's time, the library the scan's",
	"lastModified":   "when the server last scanned",
	"path":           "Navidrome makes one up unless the player reports real paths",
	"smallImageUrl":  "an address on the server itself",
	"mediumImageUrl": "an address on the server itself",
	"largeImageUrl":  "an address on the server itself",
	"message":        "an error's wording; its code is compared",
}

// deliberate are differences kept on purpose: method ("" for any) and
// path ("*" for one step, a leading "**/" for any number), with why. An
// item in a path is its name ("song:Title"), in a list or on its own.
type rule struct{ method, at, why string }

var deliberate = []rule{
	{"getOpenSubsonicExtensions", "openSubsonicExtensions/(order)", "a set, in no order"},
	{"getOpenSubsonicExtensions", "openSubsonicExtensions/songLyrics/versions", "word-level lyrics (version 2) not yet"},
	{"search2", "*/*/(order)", "Navidrome lists by internal id, the library by name"},
	{"search3", "*/*/(order)", "Navidrome lists by internal id, the library by name"},
	{"getSongsByGenre", "*/*/(order)", "Navidrome lists by internal id, the library by name"},
	{"getSong", "error/code", "no id is a missing parameter (10); Navidrome answers 70"},
	{"getUser", "error/code", "an administrator may ask about any account, an unknown one is not found (70)"},
	{"getUser", "user/shareRole", "share links are not built"},
	{"createPlaylist", "error/code", "no name is a missing parameter (10); Navidrome answers 0"},
	{"getNowPlaying", "nowPlaying/entry/*/positionMs", "goes on with the clock between the two requests"},
	{"getBookmarks", "bookmarks/bookmark/(order)", "Navidrome lists by internal id, the library by when they were made"},
	{"", "**/song:TC AAC Track/bitDepth", "Navidrome's TagLib fork says 16 for AAC, which says nothing of a lossy file; 0 as for MP3 and Opus"},
}

// deliberateValues are kept only between these two answers, as short()
// writes them: any other difference at the same place still counts.
var deliberateValues = []struct {
	rule
	navidrome, library string
}{
	{rule{"getBookmarks", "bookmarks/bookmark/*/position", "OpenSubsonic requires it; Navidrome leaves out a 0"}, absent, "0"},
}

// What NavidromeLibrary and SplitCredits write, and the songs of SortNames.
const (
	fixtureArtists, fixtureAlbums, fixtureSongs = 7 + 3, 8 + 1, 20 + 2
	sortNamesSongs                              = 5
)

// request is one call of the corpus; a value "song:Title", "album:Name"
// or "artist:Name" stands for that item's id on each server. as is the
// account asking: the administrator, or second, a regular one.
type request struct {
	method string
	params []string
	as     string
}

// second is the regular account both servers get, for what one account's
// changes do to another's answers.
const second = "second"

func corpus() []request {
	q := func(method string, params ...string) request { return request{method: method, params: params} }
	out := []request{
		q("ping"), q("getLicense"), q("getOpenSubsonicExtensions"), q("getMusicFolders"),
		q("getIndexes"), q("getArtists"), q("getGenres"),
		q("getArtist", "id", "artist:The Beatles"), q("getArtist", "id", "artist:Various"),
		q("getArtist", "id", "artist:The Compilers"), q("getArtist", "id", "artist:Solo Singer"),
		q("getArtist", "id", "artist:Guest Star"), q("getAlbum", "id", "album:Split Credits"),
		q("search3", "query", "guest"),
		q("getMusicDirectory", "id", "artist:The Beatles"),
		q("getArtistInfo", "id", "artist:Miles Davis"), q("getArtistInfo2", "id", "artist:Miles Davis"),
		q("getTopSongs", "artist", "The Beatles"),
		q("getStarred"), q("getStarred2"), q("getNowPlaying"), q("getPlaylists"),
		q("getPlayQueue"), q("getPlayQueueByIndex"), q("getBookmarks"), q("getInternetRadioStations"),
		q("getUser", "username", "admin"),
		q("getSongsByGenre", "genre", "Rock"), q("getSongsByGenre", "genre", "Test", "count", "3", "offset", "2"),
		q("getLyrics", "artist", "Nobody", "title", "Nothing"),
		q("search2", "query", "Beatles"), q("search3", "query", "Beatles"), q("search3", "query", "so"),
		q("search3", "query", "", "songCount", "500"), q("search3", "query", testmusic.MBIDAbbeyRoad),
	}
	for _, kind := range []string{"alphabeticalByName", "alphabeticalByArtist", "starred", "highest", "frequent", "recent"} {
		out = append(out, q("getAlbumList", "type", kind), q("getAlbumList2", "type", kind))
	}
	out = append(out, q("getAlbumList2", "type", "byGenre", "genre", "Jazz"),
		q("getAlbumList2", "type", "byYear", "fromYear", "1960", "toYear", "1999"),
		q("getAlbumList2", "type", "alphabeticalByName", "size", "3", "offset", "2"))
	for _, album := range []string{"Abbey Road", "Help!", "Pop", "COWBOY BEBOP", "Transcode Formats", "Lyrics"} {
		out = append(out, q("getAlbum", "id", "album:"+album), q("getMusicDirectory", "id", "album:"+album),
			q("getAlbumInfo", "id", "album:"+album))
	}
	for _, song := range []string{"Come Together", "So What", "プラチナ・ジェット", "TC FLAC Standard", "TC AAC Track", "TC Opus Track", "Embedded Plain"} {
		out = append(out, q("getSong", "id", "song:"+song), q("getLyricsBySongId", "id", "song:"+song))
	}
	// Errors: what is missing, unknown or not allowed.
	out = append(out, q("getAlbum", "id", "nothing"), q("getSong"), q("getAlbumList"),
		q("getAlbumList", "type", "nonsense"), q("getUser", "username", "nobody"))
	return out
}

// musicFolder skips the test unless comparing was asked for.
func musicFolder(t *testing.T) string {
	t.Helper()
	if on, _ := strconv.ParseBool(os.Getenv("BEACON_COMPARE_NAVIDROME")); !on {
		t.Skip("compares with a real Navidrome in Docker: set BEACON_COMPARE_NAVIDROME=1")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatal("BEACON_COMPARE_NAVIDROME needs Docker")
	}
	root := t.TempDir()
	// Navidrome runs as this user, so the music must be readable by others.
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestTheLibraryAnswersAsNavidrome(t *testing.T) {
	root := musicFolder(t)
	testmusic.NavidromeLibrary(t, root)
	testmusic.SplitCredits(t, root)
	nd, lib := startNavidrome(t, root, fixtureSongs), startLibrary(t, root)
	nd.learnIDs(t)
	lib.learnIDs(t)

	// The reads first, on an untouched library; then the changes, in
	// order, each answer compared and read back.
	for i, r := range append(corpus(), changes()...) {
		name := fmt.Sprintf("%03d %s %s", i, r.method, strings.Join(r.params, " "))
		t.Run(name, func(t *testing.T) {
			want, got := nd.ask(t, r), lib.ask(t, r)
			for _, d := range diff("", want, got) {
				if !isDeliberate(r.method, d) {
					t.Errorf("%s: Navidrome %s, the library %s", d.at, short(d.want), short(d.got))
				}
			}
		})
	}
}

// The songs and their order, on a library of its own: SortNames' tags show
// differences elsewhere that say nothing about smart playlists.
func TestSmartPlaylistsAreNavidromes(t *testing.T) {
	root := musicFolder(t)
	testmusic.NavidromeLibrary(t, root)
	testmusic.SplitCredits(t, root)
	testmusic.SortNames(t, root)
	nd, lib := startNavidrome(t, root, fixtureSongs+sortNamesSongs), startLibrary(t, root)
	for _, rules := range smartRules() {
		t.Run(rules, func(t *testing.T) {
			if want, got := nd.smartSongs(t, rules), lib.smartSongs(t, rules); !slices.Equal(want, got) {
				t.Errorf("Navidrome chooses %q, the library %q", want, got)
			}
		})
	}
}

// smartRules are smart playlists by the fields and orders the library took
// over from Navidrome. Left out: mbz_artist_id and mbz_album_artist_id,
// which Navidrome no longer fills, and the dates albums were added, which
// each server takes from its own clock. The M4A song too: Navidrome reads
// its only date as the release date, the library as the date.
func smartRules() []string {
	const notM4A = `{"isNot": {"filetype": "m4a"}}`
	rule := func(r string) string { return `{"all": [` + notM4A + `, ` + r + `], "sort": "title"}` }
	sorted := func(sort string) string { return `{"all": [` + notM4A + `], ` + sort + `}` }
	out := []string{
		rule(`{"is": {"albumsongcount": 3}}`), rule(`{"gt": {"albumsongcount": 5}}`),
		rule(`{"gt": {"albumduration": 4}}`), rule(`{"gt": {"albumsize": 1}}`),
		rule(`{"is": {"missing": false}}`), rule(`{"is": {"missing": true}}`),
		rule(`{"is": {"sortartist": "Archers, The"}}`), rule(`{"contains": {"sortalbumartist": "arch"}}`),
		rule(`{"isMissing": {"sortartist": true}}`), rule(`{"isPresent": {"sortalbumartist": true}}`),
		rule(`{"after": {"albumdateadded": "2020-01-01"}}`), rule(`{"inTheLast": {"albumdatemodified": 2}}`),
	}
	for _, field := range []string{"date", "originaldate", "releasedate"} {
		for _, r := range []string{
			`{"is": {"%s": "1999"}}`, `{"isNot": {"%s": "1999-05-17"}}`, `{"is": {"%s": ""}}`,
			`{"gt": {"%s": "1999"}}`, `{"after": {"%s": "1999-05"}}`, `{"before": {"%s": "2010-03"}}`, `{"lt": {"%s": "1970"}}`,
			`{"inTheRange": {"%s": ["1999", "1999-12-31"]}}`, `{"contains": {"%s": "-05"}}`, `{"startsWith": {"%s": "2010"}}`,
			`{"notContains": {"%s": "9"}}`, `{"inTheLast": {"%s": 30}}`, `{"notInTheLast": {"%s": 30}}`,
		} {
			out = append(out, rule(fmt.Sprintf(r, field)))
		}
	}
	for _, sort := range []string{"title", "artist", "albumartist", "album", "artist,-title", "album,title", "year,album"} {
		out = append(out, sorted(`"sort": "`+sort+`"`))
	}
	return append(out, sorted(`"sort": "-album"`), sorted(`"sort": "-artist"`), sorted(`"sort": "album", "order": "desc"`),
		sorted(`"sort": "album", "limit": 4, "offset": 2`), sorted(`"sort": "-albumartist", "limitPercent": 20`))
}

// changes is what an app changes: stars, ratings, plays, playlists, the
// queue, bookmarks, radio stations. A playlist or station made here is
// "playlist:Name" or "station:Name" once made.
func changes() []request {
	q := func(method string, params ...string) request { return request{method: method, params: params} }
	as := func(method string, params ...string) request {
		return request{method: method, params: params, as: second}
	}
	return []request{
		// Stars.
		q("star", "id", "song:Come Together", "albumId", "album:Abbey Road", "artistId", "artist:The Beatles"),
		q("star", "id", "song:So What"), q("star", "id", "album:Help!"),
		q("getStarred"), q("getStarred2"), q("getAlbumList2", "type", "starred"),
		q("getSong", "id", "song:Come Together"), q("getAlbum", "id", "album:Abbey Road"),
		q("getArtist", "id", "artist:The Beatles"), q("getArtists"), q("getIndexes"),
		q("unstar", "id", "song:So What", "albumId", "album:Abbey Road"), q("getStarred2"),
		q("star"), q("star", "id", "nothing"),

		// Ratings.
		q("setRating", "id", "song:Something", "rating", "4"), q("setRating", "id", "album:Help!", "rating", "5"),
		q("setRating", "id", "artist:Miles Davis", "rating", "3"),
		q("getSong", "id", "song:Something"), q("getAlbum", "id", "album:Help!"),
		q("getArtist", "id", "artist:Miles Davis"), q("getAlbumList2", "type", "highest"),
		q("search3", "query", "Something"),
		q("setRating", "id", "song:Something", "rating", "0"), q("getSong", "id", "song:Something"),
		q("setRating", "id", "song:Something", "rating", "6"), q("setRating", "id", "song:Something"),
		q("setRating", "id", "nothing", "rating", "1"),

		// Another account's marks: its ratings count into the average, its
		// stars and plays stay its own.
		q("setRating", "id", "song:Come Together", "rating", "5"),
		as("setRating", "id", "song:Come Together", "rating", "4"),
		as("setRating", "id", "song:Stairway To Heaven", "rating", "2"),
		as("setRating", "id", "album:IV", "rating", "3"), as("setRating", "id", "artist:Led Zeppelin", "rating", "1"),
		as("star", "id", "song:Stairway To Heaven"), as("scrobble", "id", "song:Stairway To Heaven"),
		q("getSong", "id", "song:Come Together"), as("getSong", "id", "song:Come Together"),
		q("getSong", "id", "song:Stairway To Heaven"), as("getSong", "id", "song:Stairway To Heaven"),
		q("getAlbum", "id", "album:IV"), q("getArtist", "id", "artist:Led Zeppelin"),
		q("getAlbumList2", "type", "highest"), as("getAlbumList2", "type", "highest"),
		q("getStarred2"), as("getStarred2"), as("getAlbumList2", "type", "frequent"),

		// Plays.
		q("scrobble", "id", "song:So What", "submission", "false"), q("getNowPlaying"),
		q("scrobble", "id", "song:So What"), q("scrobble", "id", "song:Come Together", "id", "song:Something"),
		q("getSong", "id", "song:So What"), q("getAlbum", "id", "album:Abbey Road"),
		q("getAlbumList2", "type", "frequent"), q("getAlbumList2", "type", "recent"),
		q("getAlbumList", "type", "frequent"), q("scrobble"), q("scrobble", "id", "nothing"),

		// Playlists.
		q("createPlaylist", "name", "Mix", "songId", "song:Come Together", "songId", "song:So What"),
		q("getPlaylists"), q("getPlaylist", "id", "playlist:Mix"),
		q("updatePlaylist", "playlistId", "playlist:Mix", "name", "Mix Two", "comment", "for the road",
			"public", "true", "songIdToAdd", "song:Something", "songIdToAdd", "song:Help!", "songIndexToRemove", "0"),
		q("getPlaylist", "id", "playlist:Mix Two"),
		q("createPlaylist", "playlistId", "playlist:Mix Two", "songId", "song:Stairway To Heaven"),
		q("getPlaylist", "id", "playlist:Mix Two"),
		q("createPlaylist", "name", "Empty"), q("getPlaylists"),
		q("deletePlaylist", "id", "playlist:Mix Two"), q("getPlaylists"),
		q("getPlaylist", "id", "nothing"), q("deletePlaylist", "id", "nothing"), q("createPlaylist"),

		// The queue.
		q("savePlayQueue", "id", "song:Come Together", "id", "song:So What", "current", "song:So What", "position", "300"),
		q("getPlayQueue"), q("getPlayQueueByIndex"),
		q("savePlayQueueByIndex", "id", "song:Something", "id", "song:Help!", "currentIndex", "1", "position", "200"),
		q("getPlayQueueByIndex"), q("getPlayQueue"),
		q("savePlayQueue"), q("getPlayQueue"),

		// Bookmarks.
		q("createBookmark", "id", "song:So What", "position", "500", "comment", "here"),
		q("createBookmark", "id", "song:Help!", "position", "100"), q("getBookmarks"),
		q("createBookmark", "id", "song:So What", "position", "700"), q("getBookmarks"),
		q("deleteBookmark", "id", "song:So What"), q("getBookmarks"),
		q("createBookmark", "id", "song:So What"), q("getBookmarks"),
		q("createBookmark", "id", "song:Help!", "position", "abc"), q("getBookmarks"),
		q("createBookmark", "id", "nothing", "position", "1"), q("getBookmarks"),

		// Radio stations.
		q("createInternetRadioStation", "streamUrl", "http://radio.example/stream", "name", "Example FM",
			"homepageUrl", "http://radio.example"),
		q("getInternetRadioStations"),
		q("updateInternetRadioStation", "id", "station:Example FM", "streamUrl", "http://radio.example/two",
			"name", "Example Two"),
		q("getInternetRadioStations"),
		q("deleteInternetRadioStation", "id", "station:Example Two"), q("getInternetRadioStations"),
		q("createInternetRadioStation", "name", "No Stream"), q("deleteInternetRadioStation", "id", "nothing"),
	}
}

// client gives up on a server that hangs instead of holding the run.
var client = &http.Client{Timeout: 30 * time.Second}

type server struct {
	name, base string
	passwords  map[string]string // by account: the administrator ("") and second
	ids        map[string]string // "song:Title" and so on: the id here
	symbols    map[string]string // the other way round
	// makeSmart makes a smart playlist of the administrator's and answers
	// its id, which is not in the Subsonic API.
	makeSmart func(t *testing.T, rules string) string
}

// smartSongs are the titles a smart playlist of these rules holds.
func (s *server) smartSongs(t *testing.T, rules string) []string {
	t.Helper()
	id := s.makeSmart(t, rules)
	defer s.call(t, "deletePlaylist", url.Values{"id": {id}})
	playlist, ok := s.call(t, "getPlaylist", url.Values{"id": {id}})["playlist"].(map[string]any)
	if !ok {
		t.Fatalf("%s: no playlist of %s", s.name, rules)
	}
	titles := []string{}
	entries, _ := playlist["entry"].([]any)
	for _, e := range entries {
		titles = append(titles, e.(map[string]any)["title"].(string))
	}
	return titles
}

func (s *server) call(t *testing.T, method string, params url.Values) map[string]any {
	t.Helper()
	return s.callAs(t, "", method, params)
}

func (s *server) callAs(t *testing.T, as, method string, params url.Values) map[string]any {
	t.Helper()
	params.Set("u", cmp.Or(as, "admin"))
	params.Set("p", s.passwords[as])
	params.Set("v", "1.16.1")
	params.Set("c", "compat")
	params.Set("f", "json")
	resp, err := client.Get(s.base + "/rest/" + method + "?" + params.Encode())
	if err != nil {
		t.Fatalf("%s %s: %v", s.name, method, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s %s: %v", s.name, method, err)
	}
	var v struct {
		Response map[string]any `json:"subsonic-response"`
	}
	if err := json.Unmarshal(body, &v); err != nil || v.Response == nil {
		// A bare status without JSON, as for sonic similarity: compared too.
		return map[string]any{"httpStatus": resp.StatusCode}
	}
	return v.Response
}

// learnIDs maps every artist, album and song to its name; the fixture's
// names are unique.
func (s *server) learnIDs(t *testing.T) {
	r := s.call(t, "search3", url.Values{"query": {""}, "artistCount": {"500"}, "albumCount": {"500"}, "songCount": {"500"}})
	res, _ := r["searchResult3"].(map[string]any)
	s.ids, s.symbols = map[string]string{}, map[string]string{}
	for kind, key := range map[string]string{"artist": "name", "album": "name", "song": "title"} {
		items, _ := res[kind].([]any)
		for _, it := range items {
			m := it.(map[string]any)
			sym := kind + ":" + m[key].(string)
			if _, twice := s.ids[sym]; twice {
				t.Fatalf("%s: two of %s", s.name, sym)
			}
			s.ids[sym] = m["id"].(string)
			s.symbols[m["id"].(string)] = sym
		}
	}
	if len(s.ids) != fixtureArtists+fixtureAlbums+fixtureSongs {
		t.Fatalf("%s holds %d artists, albums and songs, the fixture %d", s.name, len(s.ids), fixtureArtists+fixtureAlbums+fixtureSongs)
	}
}

func (s *server) ask(t *testing.T, r request) any {
	t.Helper()
	params := url.Values{}
	for i := 0; i+1 < len(r.params); i += 2 {
		v := r.params[i+1]
		if id, ok := s.ids[v]; ok {
			v = id
		}
		params.Add(r.params[i], v)
	}
	answer := s.callAs(t, r.as, r.method, params)
	if strings.HasPrefix(r.method, "create") || strings.HasPrefix(r.method, "update") {
		s.learnMade(t)
	}
	return s.normalise(answer)
}

// learnMade names the playlists and stations made so far. A renamed one
// keeps its old name too, so a later request may use either.
func (s *server) learnMade(t *testing.T) {
	t.Helper()
	for _, list := range []struct{ method, outer, inner, kind string }{
		{"getPlaylists", "playlists", "playlist", "playlist:"},
		{"getInternetRadioStations", "internetRadioStations", "internetRadioStation", "station:"},
	} {
		outer, _ := s.call(t, list.method, url.Values{})[list.outer].(map[string]any)
		items, _ := outer[list.inner].([]any)
		for _, it := range items {
			m := it.(map[string]any)
			id, _ := m["id"].(string)
			sym := list.kind + m["name"].(string)
			s.ids[sym], s.symbols[id] = id, sym
		}
	}
}

// moments are times each server takes from its own clock: compared only
// for being there.
var moments = map[string]bool{"starred": true, "played": true, "changed": true}

const aMoment = "(a time)"

// normalise drops the ignored fields and puts names in place of ids.
func (s *server) normalise(v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, x := range v {
			if _, skip := ignored[k]; skip {
				continue
			}
			if moment, ok := x.(string); ok && moments[k] && moment != "" {
				out[k] = aMoment
				continue
			}
			out[k] = s.normalise(x)
		}
		// Navidrome's roles come out of a map, in any order.
		if roles, ok := out["roles"].([]any); ok {
			slices.SortFunc(roles, func(a, b any) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = s.normalise(x)
		}
		return out
	case string:
		if sym, ok := s.symbols[v]; ok {
			return sym
		}
	}
	return v
}

type difference struct {
	at        string
	want, got any
}

const absent = "(absent)"

func diff(at string, want, got any) []difference {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return []difference{{at, want, got}}
		}
		keys := map[string]bool{}
		for k := range w {
			keys[k] = true
		}
		for k := range g {
			keys[k] = true
		}
		var sorted []string
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		var out []difference
		for _, k := range sorted {
			sub := strings.TrimPrefix(at+"/"+k, "/")
			if item := itemOf(w[k]); item != "" {
				sub += "/" + item
			}
			wv, inW := w[k]
			gv, inG := g[k]
			switch {
			case !inG:
				out = append(out, difference{sub, wv, absent})
			case !inW:
				out = append(out, difference{sub, absent, gv})
			default:
				out = append(out, diff(sub, wv, gv)...)
			}
		}
		return out
	case []any:
		g, ok := got.([]any)
		if !ok {
			return []difference{{at, want, got}}
		}
		if wk, gk := keysOf(w), keysOf(g); wk != nil && gk != nil {
			return diffKeyed(at, w, g, wk, gk)
		}
		if len(g) != len(w) {
			return []difference{{at, want, got}}
		}
		var out []difference
		for i := range w {
			out = append(out, diff(fmt.Sprintf("%s/%d", at, i), w[i], g[i])...)
		}
		return out
	}
	if !reflect.DeepEqual(want, got) {
		return []difference{{at, want, got}}
	}
	return nil
}

// itemOf is the name of a single artist, album or song ("song:Title"), so
// a rule about one item holds wherever it is answered.
func itemOf(v any) string {
	m, _ := v.(map[string]any)
	id, _ := m["id"].(string)
	for _, kind := range []string{"artist:", "album:", "song:"} {
		if strings.HasPrefix(id, kind) {
			return id
		}
	}
	return ""
}

// keysOf names a list's items by id, name, value or song, nil where they are not
// all objects named once: such a list is compared item by item, and its
// order once.
func keysOf(items []any) []string {
	var keys []string
	seen := map[string]bool{}
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			return nil
		}
		var k string
		for _, field := range []string{"id", "name", "value"} {
			if v, ok := m[field].(string); ok {
				k = v
				break
			}
		}
		// A bookmark is its song's.
		if entry, ok := m["entry"].(map[string]any); ok && k == "" {
			k, _ = entry["id"].(string)
		}
		if k == "" || seen[k] {
			return nil
		}
		seen[k] = true
		keys = append(keys, k)
	}
	return keys
}

func diffKeyed(at string, w, g []any, wk, gk []string) []difference {
	var out []difference
	if !slices.Equal(wk, gk) {
		out = append(out, difference{at + "/(order)", wk, gk})
	}
	for i, k := range wk {
		j := slices.Index(gk, k)
		if j < 0 {
			continue // in the order difference above
		}
		out = append(out, diff(at+"/"+k, w[i], g[j])...)
	}
	return out
}

func isDeliberate(method string, diff difference) bool {
	for _, d := range deliberateValues {
		if short(diff.want) == d.navidrome && short(diff.got) == d.library && d.matches(method, diff.at) {
			return true
		}
	}
	return slices.ContainsFunc(deliberate, func(d rule) bool { return d.matches(method, diff.at) })
}

func (d rule) matches(method, at string) bool {
	if d.method != "" && d.method != method {
		return false
	}
	pattern, anyDepth := strings.CutPrefix(d.at, "**/")
	for {
		if ok, _ := path.Match(pattern, at); ok {
			return true
		}
		_, rest, more := strings.Cut(at, "/")
		if !anyDepth || !more {
			return false
		}
		at = rest
	}
}

func short(v any) string {
	b, _ := json.Marshal(v)
	if s, ok := v.(string); ok && s == absent {
		return absent
	}
	if len(b) > 300 {
		return string(b[:300]) + "..."
	}
	return string(b)
}

// containerLabel marks the containers started here, so one a killed run
// left behind is removed by the next.
const containerLabel = "beacon-compat"

func startNavidrome(t *testing.T, music string, songs int) *server {
	t.Helper()
	if old, err := exec.Command("docker", "ps", "-aq", "--filter", "label="+containerLabel).Output(); err == nil {
		if ids := strings.Fields(string(old)); len(ids) > 0 {
			exec.Command("docker", append([]string{"rm", "-f"}, ids...)...).Run()
		}
	}
	data := t.TempDir()
	out, err := exec.Command("docker", "run", "-d", "--rm", "--label", containerLabel,
		"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
		"-p", "127.0.0.1::4533", "-v", music+":/music:ro", "-v", data+":/data",
		"-e", "ND_DEVAUTOCREATEADMINPASSWORD=admin",
		"-e", "ND_ENABLEEXTERNALSERVICES=false", "-e", "ND_ENABLEINSIGHTSCOLLECTOR=false",
		"-e", "ND_PLUGINS_ENABLED=false", "-e", "ND_LOGLEVEL=error",
		navidromeImage).CombinedOutput()
	if err != nil {
		t.Fatalf("docker run: %v\n%s", err, out)
	}
	// The last line: before it, docker reports pulling the image.
	lines := strings.Fields(string(out))
	id := lines[len(lines)-1]
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := exec.Command("docker", "logs", "--tail", "30", id).CombinedOutput()
			t.Logf("Navidrome's log:\n%s", logs)
		}
		exec.Command("docker", "rm", "-f", id).Run()
	})
	port, err := exec.Command("docker", "port", id, "4533/tcp").Output()
	if err != nil {
		t.Fatalf("docker port: %v", err)
	}
	addr := strings.TrimSpace(strings.SplitN(string(port), "\n", 2)[0])
	s := &server{name: "Navidrome", base: "http://" + addr, passwords: map[string]string{"": "admin", second: "second-pw"}}

	// Up, signed in, and done with the scan it starts with.
	deadline := time.Now().Add(90 * time.Second)
	for {
		if time.Now().After(deadline) {
			t.Fatal("Navidrome did not finish its first scan in 90 s")
		}
		time.Sleep(500 * time.Millisecond)
		resp, err := client.Get(s.base + "/ping")
		if err != nil {
			continue
		}
		resp.Body.Close()
		st, _ := s.call(t, "getScanStatus", url.Values{})["scanStatus"].(map[string]any)
		if st != nil && st["scanning"] == false && st["count"] == float64(songs) {
			s.addSecond(t)
			return s
		}
	}
}

// addSecond signs in to Navidrome's own API and makes the regular account, which
// gives it the libraries as it gives any new account.
func (s *server) addSecond(t *testing.T) {
	t.Helper()
	post := func(path, token string, body any) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, s.base+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("X-ND-Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode >= 300 {
			t.Fatalf("Navidrome %s: %d %v %v", path, resp.StatusCode, err, out)
		}
		return out
	}
	token, _ := post("/auth/login", "", map[string]string{"username": "admin", "password": s.passwords[""]})["token"].(string)
	s.makeSmart = func(t *testing.T, rules string) string {
		t.Helper()
		id, _ := post("/api/playlist", token, map[string]any{"name": "smart", "rules": json.RawMessage(rules)})["id"].(string)
		return id
	}
	post("/api/user", token, map[string]any{"userName": second, "name": second, "password": s.passwords[second], "isAdmin": false})
}

func startLibrary(t *testing.T, music string) *server {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.UseKey(make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureLibrary(ctx, "Music Library", music); err != nil {
		t.Fatal(err)
	}
	u, err := st.EnsureUser(ctx, "admin", "admin-account", true)
	if err != nil {
		t.Fatal(err)
	}
	_, password, err := st.CreateAppPassword(ctx, u.ID, store.KindSignIn, "compat")
	if err != nil {
		t.Fatal(err)
	}
	u2, err := st.EnsureUser(ctx, second, "second-account", false)
	if err != nil {
		t.Fatal(err)
	}
	_, password2, err := st.CreateAppPassword(ctx, u2.ID, store.KindApp, "compat")
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sc := scanner.New(st, 2, log)
	if err := sc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	api := subsonic.New(st, sc, artwork.New(st, t.TempDir()), "compat", log)
	mux := http.NewServeMux()
	mux.Handle("/rest/", api.Handler())
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &server{name: "the library", base: srv.URL, passwords: map[string]string{"": password, second: password2},
		makeSmart: func(t *testing.T, rules string) string {
			t.Helper()
			id, err := st.CreateSmartPlaylist(ctx, u.ID, "smart", "", false, []byte(rules))
			if err != nil {
				t.Fatal(err)
			}
			return id
		}}
}
