package api

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagbulk"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

func (e *env) steps(method, path, body string) map[string]any {
	e.t.Helper()
	code, out := e.do(method, "/tagging/steps"+path, credentials(admin, adminPw), body)
	if code != http.StatusOK {
		e.t.Fatalf("%s %s: %d %v", method, path, code, out)
	}
	return out
}

func (e *env) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.store.DB().Exec(query, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) text(query string) (out string) {
	e.t.Helper()
	if err := e.store.DB().QueryRow(query).Scan(&out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// numbers of a step: put right, fine already, open, left.
func numbers(out map[string]any, step string) [4]float64 {
	s := out[step].(map[string]any)
	return [4]float64{s["right"].(float64), s["fine"].(float64), s["open"].(float64), s["left"].(float64)}
}

func (e *env) expectStep(when string, out map[string]any, step string, want [4]float64) {
	e.t.Helper()
	if got := numbers(out, step); got != want {
		e.t.Errorf("%s: %s is %v, want %v (right, fine, open, left)", when, step, got, want)
	}
}

func tidySong(album, title, artist, track string) map[string][]string {
	return map[string][]string{"TITLE": {title}, "ARTIST": {artist}, "ALBUMARTIST": {artist},
		"ALBUM": {album}, "DATE": {"1997"}, "GENRE": {"Pop"}, "TRACKNUMBER": {track}}
}

func (e *env) tidyAlbum(dir string, tags map[string][]string) {
	e.t.Helper()
	testmusic.Write(e.t, e.root, dir+"/1.flac", tags)
	if err := os.WriteFile(filepath.Join(e.root, dir, "cover.png"), []byte(onePixel), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) rescan() {
	e.t.Helper()
	if err := e.scan(); err != nil {
		e.t.Fatal(err)
	}
}

func TestAnAlbumIsLeftAsItIsUntilItLacksSomethingElse(t *testing.T) {
	e := newEnv(t)
	noYear := tidySong("Demo", "One", "Björk", "1")
	delete(noYear, "DATE")
	e.tidyAlbum("Demo", noYear)
	e.tidyAlbum("Tidy", tidySong("Tidy", "Two", "Björk", "1"))
	e.rescan()
	e.expectStep("at first", e.steps("GET", "", ""), "tags", [4]float64{0, 1, 2, 0})

	id := e.text(`SELECT id FROM album WHERE name = 'Demo'`)
	body := `{"step": "tags", "id": "` + id + `", "leave": %v}`
	e.expectStep("left", e.steps("POST", "/leave", fmt.Sprintf(body, true)), "tags", [4]float64{0, 1, 1, 1})
	left := e.steps("GET", "/tags/left", "")["left"].([]any)
	if len(left) != 1 || left[0].(map[string]any)["name"] != "Demo" {
		t.Errorf("left: %v", left)
	}
	// Not listed, nor searched for with the others, but found by its name.
	ask := func(q string) map[string]any {
		as := credentials(admin, adminPw)
		as.Set("q", q)
		_, out := e.do("GET", "/tagging/albums", as, "")
		return out
	}
	if out := ask(""); gapsOf(out)["Demo"] != nil || out["open"] != 1.0 || out["left"] != 1.0 || out["lacks"].(map[string]any)["year"] != 1.0 {
		t.Errorf("listed all the same: %v", out)
	}
	if gapsOf(ask("demo"))["Demo"] == nil {
		t.Error("not found by its name")
	}

	delete(noYear, "GENRE")
	e.tidyAlbum("Demo", noYear)
	e.exec(`UPDATE song SET mtime = 0 WHERE album = 'Demo'`)
	e.rescan()
	e.expectStep("without a genre too", e.steps("GET", "", ""), "tags", [4]float64{0, 1, 2, 0})
	e.steps("POST", "/leave", fmt.Sprintf(body, true))
	e.expectStep("brought back", e.steps("POST", "/leave", fmt.Sprintf(body, false)), "tags", [4]float64{0, 1, 2, 0})

	e.exec(`UPDATE song SET year = 1999, genres = '["Pop"]' WHERE album = 'Demo'`)
	e.expectStep("put right", e.steps("GET", "", ""), "tags", [4]float64{1, 1, 1, 0})
}

func TestAnAlbumFoundIncompleteCountsAsPutRightOnceItIsNot(t *testing.T) {
	e := newEnv(t)
	noYear := tidySong("Demo", "One", "Björk", "1")
	delete(noYear, "DATE")
	e.tidyAlbum("Demo", noYear)
	e.rescan()
	e.steps("GET", "", "")
	e.exec(`UPDATE song SET year = 1999 WHERE album = 'Demo'`)
	e.expectStep("put right", e.steps("GET", "", ""), "tags", [4]float64{1, 0, 1, 0})
}

func TestSongsThatSoundDifferentAreCountedAsAStep(t *testing.T) {
	e := newEnv(t)
	e.tidyAlbum("Tidy", tidySong("Tidy", "Two", "Björk", "1"))
	e.rescan()
	out := e.steps("GET", "", "")
	e.expectStep("nothing heard", out, "sound", [4]float64{})
	if n := out["sound"].(map[string]any)["unheard"]; n != 2.0 {
		t.Errorf("%v unheard", n)
	}
	e.exec(`INSERT INTO sound_check (song_id, title, artist, artists, recording, duration, mtime, size,
		verdict, heard_title, heard_artist, checked_at)
		SELECT id, title, artist, artists, mbz_recording_id, duration, mtime, size,
			CASE title WHEN 'Two' THEN 'other' ELSE 'same' END, 'X', 'Y', 0 FROM song`)
	out = e.steps("GET", "", "")
	e.expectStep("heard", out, "sound", [4]float64{0, 1, 1, 0})
	if finds := out["sound"].(map[string]any)["finds"].([]any); len(finds) != 1 {
		t.Errorf("finds %v", finds)
	}
	id := e.text(`SELECT id FROM song WHERE title = 'Two'`)
	e.expectStep("left", e.steps("POST", "/leave", `{"step": "sound", "id": "`+id+`", "leave": true}`), "sound", [4]float64{0, 1, 0, 1})
	if left := e.steps("GET", "/sound/left", "")["left"].([]any); len(left) != 1 || left[0].(map[string]any)["id"] != id {
		t.Errorf("left: %v", left)
	}
	e.steps("POST", "/leave", `{"step": "sound", "id": "`+id+`", "leave": false}`)
	e.exec(`UPDATE song SET title = 'X' WHERE title = 'Two'`)
	out = e.steps("GET", "", "")
	e.expectStep("retagged", out, "sound", [4]float64{0, 1, 0, 0})
	if n := out["sound"].(map[string]any)["unheard"]; n != 1.0 {
		t.Errorf("retagged and not heard since: %v unheard", n)
	}
	e.exec(`UPDATE sound_check SET title = 'X', verdict = 'same' WHERE verdict = 'other'`)
	e.expectStep("heard again", e.steps("GET", "", ""), "sound", [4]float64{1, 1, 0, 0})
}

func (e *env) sortedOrNot(id string, sorted bool) error {
	if sorted {
		return e.store.ArtistsSorted(e.t.Context(), []string{id}, store.Settling{})
	}
	return e.store.ArtistsUnsorted(e.t.Context(), []string{id})
}

func TestAnArtistOnManyAlbumsIsScatteredUntilSorted(t *testing.T) {
	e := newEnv(t)
	for i := range 10 {
		name := fmt.Sprintf("Single %d", i)
		e.tidyAlbum(name, tidySong(name, name, "Björk", "1"))
	}
	e.rescan()
	out := e.steps("GET", "", "")
	first := out["artists"].(map[string]any)["finds"].([]any)[0].(map[string]any)
	if numbers(out, "artists")[2] != 1 || first["name"] != "Björk" || first["albums"] != 10.0 || first["single"] != 10.0 || first["scattered"] != true {
		t.Fatalf("artists: %v", out["artists"])
	}
	id := first["id"].(string)
	as := credentials(admin, adminPw)
	as.Set("q", "bjork")
	if _, out := e.do("GET", "/tagging/steps/artists", as, ""); len(out["artists"].([]any)) != 1 {
		t.Errorf("by name: %v", out)
	}
	was := numbers(out, "artists")
	out = e.steps("POST", "/leave", `{"step": "artists", "id": "`+id+`", "leave": true}`)
	e.expectStep("left", out, "artists", [4]float64{0, was[1], 0, 1})
	if left := e.steps("GET", "/artists/left", "")["left"].([]any); len(left) != 1 {
		t.Errorf("left: %v", left)
	}
	e.steps("POST", "/leave", `{"step": "artists", "id": "`+id+`", "leave": false}`)
	if err := e.store.ArtistsSorted(t.Context(), []string{id}, store.Settling{}); err != nil {
		t.Fatal(err)
	}
	e.expectStep("sorted", e.steps("GET", "", ""), "artists", [4]float64{1, was[1], 0, 0})
	if err := e.store.ArtistsUnsorted(t.Context(), []string{id}); err != nil {
		t.Fatal(err)
	}
	e.expectStep("undone", e.steps("GET", "", ""), "artists", was)

	// Sorted, until as many are scattered again.
	sorted := func(yes bool) {
		if err := e.sortedOrNot(id, yes); err != nil {
			t.Fatal(err)
		}
	}
	more := func(from, to int) {
		for i := from; i < to; i++ {
			name := fmt.Sprintf("More %d", i)
			e.tidyAlbum(name, tidySong(name, name, "Björk", "1"))
		}
		e.rescan()
	}
	sorted(true)
	more(0, 9)
	if n := numbers(e.steps("GET", "", ""), "artists"); n[2] != 0 {
		t.Errorf("with nine more: %v", n)
	}
	more(9, 10)
	if n := numbers(e.steps("GET", "", ""), "artists"); n[2] != 1 {
		t.Errorf("with ten more: %v", n)
	}
	e.steps("POST", "/leave", `{"step": "artists", "id": "`+id+`", "leave": true}`)
	sorted(true)
	sorted(false)
	if n := numbers(e.steps("GET", "", ""), "artists"); n[3] != 1 {
		t.Errorf("no longer left: %v", n)
	}
}

func (e *env) editionOf(album, dir, release, title string) {
	tags := tidySong(album, title, "Björk", "1")
	tags["MUSICBRAINZ_ALBUMID"] = []string{release}
	e.tidyAlbum(dir, tags)
}

// counted is the steps once the look in the background is over.
func (e *env) counted() map[string]any {
	e.t.Helper()
	for range 200 {
		if out := e.steps("GET", "", ""); out["names"].(map[string]any)["counting"] != true {
			return e.steps("GET", "", "")
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("still counting")
	return nil
}

func TestAnAlbumThereTwiceOpensTheArtist(t *testing.T) {
	e := newEnv(t)
	e.editionOf("Demo", "a", "rel-1", "One")
	e.editionOf("Demo", "b", "rel-2", "Two")
	e.rescan()
	out := e.counted()
	if numbers(out, "artists")[2] != 1 {
		t.Fatalf("artists: %v", out["artists"])
	}
	as := credentials(admin, adminPw)
	as.Set("open", "true")
	_, list := e.do("GET", "/tagging/steps/artists", as, "")
	artists := list["artists"].([]any)
	if len(artists) != 1 {
		t.Fatalf("open: %v", list)
	}
	first := artists[0].(map[string]any)
	if first["name"] != "Björk" || first["doubles"] != 1.0 || first["scattered"] != false || first["songs"] != 2.0 {
		t.Errorf("open: %v", first)
	}
	leave := func(yes bool) map[string]any {
		return e.steps("POST", "/leave", fmt.Sprintf(`{"step": "artists", "id": %q, "leave": %v}`, first["id"], yes))
	}
	if n := numbers(leave(true), "artists"); n[2] != 0 || n[3] != 1 {
		t.Errorf("left: %v", n)
	}
	// Another one there twice is something new.
	e.editionOf("Next", "c", "rel-3", "Three")
	e.editionOf("Next", "d", "rel-4", "Four")
	e.rescan()
	if n := numbers(e.counted(), "artists"); n[2] != 1 || n[3] != 0 {
		t.Errorf("with one more: %v", n)
	}
	if left := e.steps("GET", "/artists/left", "")["left"].([]any); len(left) != 0 {
		t.Errorf("still left: %v", left)
	}
}

// The list is the first page somebody sees after a start, or after a sorting.
func TestTheListOfArtistsCountsForItself(t *testing.T) {
	e := newEnv(t)
	e.editionOf("Demo", "a", "rel-1", "One")
	e.editionOf("Demo", "b", "rel-2", "Two")
	e.rescan()
	as := credentials(admin, adminPw)
	as.Set("open", "true")
	open := func() int {
		_, list := e.do("GET", "/tagging/steps/artists", as, "")
		return len(list["artists"].([]any))
	}
	if n := open(); n != 1 {
		t.Errorf("%d before anything was counted", n)
	}
	e.exec(`UPDATE song SET missing = 1 WHERE title = 'Two'`)
	if n := open(); n != 0 {
		t.Errorf("%d though it is there once now", n)
	}
}

// By which album it is, not by how many.
func TestAnotherAlbumThereTwiceIsNewThoughOneIsPutRight(t *testing.T) {
	e := newEnv(t)
	e.editionOf("Demo", "a", "rel-1", "One")
	e.editionOf("Demo", "b", "rel-2", "Two")
	e.editionOf("Next", "c", "rel-3", "Three")
	e.editionOf("Next", "d", "rel-4", "Four")
	e.rescan()
	id := e.text(`SELECT id FROM artist WHERE name = 'Björk'`)
	album := func(title string) string { return e.text(`SELECT album_id FROM song WHERE title = '` + title + `'`) }
	open := func(d store.Double) int {
		n, _, err := e.store.TidyArtistsCount(t.Context(), 0, store.Doubles{id: {d}})
		if err != nil {
			t.Fatal(err)
		}
		return n.Open
	}
	demo, next := store.Double{Album: album("Two"), Beside: album("One")}, store.Double{Album: album("Four"), Beside: album("Three")}
	turned := store.Double{Album: demo.Beside, Beside: demo.Album}
	third := store.Double{Album: next.Album, Beside: demo.Beside}
	settle := map[string]func() error{
		"left": func() error { return e.store.LeaveArtist(t.Context(), id, store.Doubles{id: {demo}}) },
		"sorted": func() error {
			e.exec(`DELETE FROM tidy_item WHERE step = 'artists'`)
			return e.store.ArtistsSorted(t.Context(), []string{id}, store.Settling{Doubles: store.Doubles{id: {demo}}})
		},
	}
	for name, f := range settle {
		if err := f(); err != nil {
			t.Fatal(err)
		}
		if open(turned) != 0 || open(third) != 1 {
			t.Errorf("%s: %d open with the other one larger, %d with a third edition", name, open(turned), open(third))
		}
		if open(demo) != 0 || open(next) != 1 {
			t.Errorf("%s: %d open with the same one, %d with another", name, open(demo), open(next))
		}
	}
}

func TestSeveralArtistsAreSortedInOneRun(t *testing.T) {
	e := newEnv(t)
	e.tidyAlbum("a", tidySong("Demo", "One", "Björk", "1"))
	e.tidyAlbum("b", tidySong("Other", "Two", "Arvo", "1"))
	e.rescan()
	id := func(name string) string { return e.text(`SELECT id FROM artist WHERE name = '` + name + `'`) }
	as := credentials(admin, adminPw)
	body := fmt.Sprintf(`{"artists": [%q, %q, %q], "options": {"join": true}}`, id("Arvo"), id("Björk"), id("Arvo"))
	code, out := e.do("POST", "/sorting/start", as, body)
	if code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	run := out["run"].(map[string]any)
	if len(run["artists"].([]any)) != 2 || run["artist"] != "Arvo +1" || run["options"].(map[string]any)["join"] != true {
		t.Errorf("%v", run)
	}
	if code, _ := e.do("POST", "/sorting/start", as, fmt.Sprintf(`{"artists": [%q, "nobody"], "options": {}}`, id("Arvo"))); code != 404 {
		t.Errorf("with one nobody knows: %d", code)
	}
}

func TestAnArtistWhoWasNeverScatteredIsNotPutRight(t *testing.T) {
	e := newEnv(t)
	e.rescan()
	was := numbers(e.steps("GET", "", ""), "artists")
	id := e.text(`SELECT id FROM artist LIMIT 1`)
	for _, sorted := range []bool{true, false} {
		if err := e.sortedOrNot(id, sorted); err != nil {
			t.Fatal(err)
		}
		e.expectStep(fmt.Sprint("sorted: ", sorted), e.steps("GET", "", ""), "artists", was)
	}
}

func TestFilesThatCannotBeRenamedAreNotPutRight(t *testing.T) {
	e := newEnv(t)
	e.exec(`UPDATE library SET path_pattern = '{album}/{title}'`)
	e.tidyAlbum("Wrong", tidySong("Right", "One", "Björk", "1"))
	e.tidyAlbum("Right", tidySong("Right", "Two", "Björk", "2"))
	e.rescan()
	was := e.names()
	// The pattern has no name for it.
	e.exec(`UPDATE song SET untitled = 1, updated_at = updated_at + 1 WHERE title = 'Two'`)
	names := e.names()
	if names["right"] != 0.0 || names["stays"] != 1.0 || names["open"] != was["open"].(float64)-1 {
		t.Errorf("without a title: %v", names)
	}
	if lib := names["libraries"].([]any)[0].(map[string]any); lib["stays"] != 1.0 {
		t.Errorf("the library: %v", lib)
	}
	if names["lacking"] != 1.0 {
		t.Errorf("a value to be added: %v", names)
	}
	// Nothing in the tags helps a file that is gone.
	if err := os.Remove(filepath.Join(e.root, e.text(`SELECT path FROM song WHERE title = 'One'`))); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE song SET updated_at = updated_at + 1`)
	if names = e.names(); names["stays"] != 2.0 || names["lacking"] != 1.0 {
		t.Errorf("with one gone: %v", names)
	}
}

func TestALibraryOutOfReachIsNotPutRightAndLookedAtAgain(t *testing.T) {
	was := namesRetry
	namesRetry = 300 * time.Millisecond
	defer func() { namesRetry = was }()
	e := newEnv(t)
	e.exec(`UPDATE library SET path_pattern = '{album}/{title}'`)
	e.tidyAlbum("Wrong", tidySong("Right", "One", "Björk", "1"))
	e.rescan()
	open := e.names()["open"]
	e.exec(`INSERT INTO library (name, path, created_at, path_pattern) VALUES ('Other', ?, 0, '{title}')`, t.TempDir())
	gone := e.root + "-away"
	e.exec(`UPDATE song SET updated_at = updated_at + 1`)
	if err := os.Rename(e.root, gone); err != nil {
		t.Fatal(err)
	}
	names := e.names()
	missed := names["missed"].([]any)
	if names["right"] != 0.0 || names["known"] != true || len(missed) != 1 || missed[0].(map[string]any)["failure"] == "" {
		t.Errorf("out of reach: %v", names)
	}
	if err := os.Rename(gone, e.root); err != nil {
		t.Fatal(err)
	}
	time.Sleep(namesRetry)
	if names = e.names(); names["open"] != open || len(names["missed"].([]any)) != 0 {
		t.Errorf("back again: %v", names)
	}
}

func TestOnlyWhatNewAlbumsStillNeedIsNew(t *testing.T) {
	e := newEnv(t)
	for i := range 9 {
		name := fmt.Sprintf("Single %d", i)
		e.tidyAlbum(name, tidySong(name, name, "Björk", "1"))
	}
	e.rescan()
	e.exec(`INSERT INTO sound_check (song_id, title, artist, artists, recording, duration, mtime, size,
		verdict, heard_title, heard_artist, checked_at)
		SELECT id, title, artist, artists, mbz_recording_id, duration, mtime, size, 'same', '', '', 0 FROM song`)
	e.names()
	e.steps("POST", "", `{"through": true}`)
	e.tidyAlbum("New", tidySong("New", "New", "Björk", "1"))
	e.rescan()
	e.exec(`UPDATE song SET created_at = created_at + 100 WHERE album = 'New'`)
	e.exec(`INSERT INTO duplicate_group (id, position, kind, suggested) SELECT 'g', 0, 'exact', id FROM song WHERE title = 'New'`)
	e.exec(`INSERT INTO duplicate_song (group_id, song_id, position) SELECT 'g', id, 0 FROM song WHERE title IN ('New', 'Single 1')`)
	e.names()
	out := e.steps("GET", "", "")
	if out["fresh"] != 1.0 || out["freshTagged"] != 1.0 {
		t.Errorf("albums: %v, %v", out["fresh"], out["freshTagged"])
	}
	for _, step := range []string{"sound", "artists", "duplicates"} {
		if fresh := out[step].(map[string]any)["fresh"]; fresh != 1.0 {
			t.Errorf("%s has %v new", step, fresh)
		}
	}

	// All of it done by hand, but for listening.
	for _, step := range []string{"artists", "names"} {
		e.steps("POST", "", `{"step": "`+step+`", "skip": true}`)
	}
	if out = e.steps("GET", "", ""); out["freshTagged"] != 1.0 {
		t.Errorf("there twice: %v", out["freshTagged"])
	}
	e.exec(`DELETE FROM duplicate_group`)
	out = e.steps("GET", "", "")
	if out["fresh"] != 1.0 || out["freshTagged"] != 0.0 {
		t.Errorf("only to be heard: %v, %v", out["fresh"], out["freshTagged"])
	}
	e.exec(`INSERT INTO sound_check (song_id, title, artist, artists, recording, duration, mtime, size,
		verdict, heard_title, heard_artist, checked_at)
		SELECT id, title, artist, artists, mbz_recording_id, duration, mtime, size, 'same', '', '', 0 FROM song WHERE title = 'New'`)
	if out = e.steps("GET", "", ""); out["fresh"] != 0.0 || out["through"] == 0.0 {
		t.Errorf("nothing left to do: %v", out["fresh"])
	}
}

func TestDuplicatesKeptApartComeBackOneByOne(t *testing.T) {
	e := newEnv(t)
	for _, title := range []string{"One", "Two", "Three", "Four"} {
		e.tidyAlbum(title, tidySong(title, title, "Björk", "1"))
	}
	e.rescan()
	if e.steps("GET", "", "")["duplicates"].(map[string]any)["searched"] != false {
		t.Error("searched before any search")
	}
	group := func(id, a, b string) {
		e.exec(`INSERT INTO duplicate_group (id, position, kind, suggested) SELECT ?, 0, 'exact', id FROM song WHERE title = ?`, id, a)
		e.exec(`INSERT INTO duplicate_song (group_id, song_id, position) SELECT ?, id, 0 FROM song WHERE title IN (?, ?)`, id, a, b)
	}
	group("g1", "One", "Two")
	group("g2", "Three", "Four")
	e.expectStep("found", e.steps("GET", "", ""), "duplicates", [4]float64{0, 1, 2, 0})
	e.steps("POST", "/leave", `{"step": "duplicates", "id": "g1", "leave": true}`)
	e.expectStep("both apart", e.steps("POST", "/leave", `{"step": "duplicates", "id": "g2", "leave": true}`),
		"duplicates", [4]float64{0, 1, 0, 2})
	if code, _ := e.do("POST", "/tagging/steps/leave", credentials(admin, adminPw), `{"step": "duplicates", "id": "g1", "leave": true}`); code != http.StatusNotFound {
		t.Errorf("a group that is gone: %d", code)
	}
	left := e.steps("GET", "/duplicates/left", "")["left"].([]any)
	if len(left) != 2 {
		t.Fatalf("left: %v", left)
	}
	id := left[0].(map[string]any)["id"].(string)
	out := e.steps("POST", "/leave", `{"step": "duplicates", "id": "`+id+`", "leave": false}`)
	if numbers(out, "duplicates")[3] != 1 {
		t.Errorf("one brought back: %v", out["duplicates"])
	}
	e.exec(`UPDATE song SET missing = 1 WHERE title = 'Two'`)
	e.exec(`DELETE FROM duplicate_apart`)
	e.expectStep("one copy gone", e.steps("GET", "", ""), "duplicates", [4]float64{3, 1, 0, 0})
}

func (e *env) names() map[string]any {
	e.t.Helper()
	for range 200 {
		names := e.steps("GET", "", "")["names"].(map[string]any)
		if names["counting"] == false {
			return names
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatal("still counting")
	return nil
}

func TestFilesToRenameAreCountedInTheBackground(t *testing.T) {
	e := newEnv(t)
	e.exec(`UPDATE library SET path_pattern = '{album}/{title}'`)
	e.tidyAlbum("Wrong", tidySong("Right", "One", "Björk", "1"))
	e.tidyAlbum("Tidy", tidySong("Tidy", "1", "Björk", "1"))
	e.rescan()
	names := e.names()
	if names["known"] != true {
		t.Fatalf("names: %v", names)
	}
	open := names["open"].(float64)
	if lib := names["libraries"].([]any)[0].(map[string]any); lib["files"] != open || lib["pattern"] != "{album}/{title}" || names["fine"] != 1.0 {
		t.Errorf("names: %v", names)
	}
	if err := os.MkdirAll(filepath.Join(e.root, "Right"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(e.root, "Wrong", "1.flac"), filepath.Join(e.root, "Right", "One.flac")); err != nil {
		t.Fatal(err)
	}
	e.rescan()
	if names = e.names(); names["open"] != open-1 || names["right"] != 1.0 || names["fine"] != 1.0 {
		t.Errorf("after one was renamed: %v", names)
	}
	// What fits is no library with something to rename.
	e.exec(`UPDATE song SET missing = 1 WHERE album NOT IN ('Tidy', 'Right')`)
	if names = e.names(); names["open"] != 0.0 || len(names["libraries"].([]any)) != 0 {
		t.Errorf("with nothing to rename: %v", names)
	}
	// A folder that is away is no library without anything to do.
	e.exec(`UPDATE library SET path = '/nowhere'`)
	if names = e.names(); names["failure"] == "" || names["known"] != false {
		t.Errorf("without its folder: %v", names)
	}
}

func TestOnlyMusicThatCameLaterIsNewOnceThroughAndStepsAreSkipped(t *testing.T) {
	e := newEnv(t)
	if out := e.steps("GET", "", ""); out["fresh"] != 0.0 || out["through"] != 0.0 {
		t.Errorf("before it was through: %v", out)
	}
	out := e.steps("POST", "", `{"through": true}`)
	if out["fresh"] != 0.0 || out["through"] == 0.0 {
		t.Errorf("through: %v", out)
	}
	noYear := tidySong("New", "One", "Björk", "1")
	delete(noYear, "DATE")
	e.tidyAlbum("New", noYear)
	e.rescan()
	e.exec(`UPDATE song SET created_at = created_at + 100 WHERE album = 'New'`)
	out = e.steps("GET", "", "")
	if tags := out["tags"].(map[string]any); out["fresh"] != 1.0 || tags["fresh"] != 1.0 || tags["open"] != 2.0 {
		t.Errorf("new music: %v", out)
	}
	e.names()
	if names := e.steps("GET", "", "")["names"].(map[string]any); names["fresh"] != 1.0 {
		t.Errorf("names: %v", names)
	}

	e.steps("POST", "", `{"step": "artists", "skip": true}`)
	out = e.steps("POST", "", `{"step": "tags", "skip": true}`)
	if skipped := out["skipped"].([]any); len(skipped) != 2 {
		t.Errorf("skipped %v", skipped)
	}
	if skipped := e.steps("POST", "", `{"step": "artists", "skip": false}`)["skipped"].([]any); len(skipped) != 1 || skipped[0] != "tags" {
		t.Errorf("skipped %v", skipped)
	}
	if code, _ := e.do("POST", "/tagging/steps", credentials(admin, adminPw), `{"step": "none", "skip": true}`); code != http.StatusBadRequest {
		t.Errorf("no such step: %d", code)
	}
}

// TestNamesAreCountedAfterARunNotDuringIt: each album written would have the
// whole library looked at once more.
func TestNamesAreCountedAfterARunNotDuringIt(t *testing.T) {
	e := newEnv(t)
	e.exec(`UPDATE library SET path_pattern = '{album}/{title}'`)
	as := credentials(admin, adminPw)
	ctx, stop := context.WithCancel(context.Background())
	over := make(chan struct{})
	go func() { e.own.bulk.Run(ctx); close(over) }()
	defer func() { stop(); <-over }()
	if code, out := e.do("POST", "/tagging/bulk/search", as, `{"lacks": "year"}`); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	id := e.bulk(tagbulk.RunReady)["albums"].([]any)[0].(map[string]any)["id"].(string)
	e.names()
	counted := func() time.Time {
		e.own.names.mu.Lock()
		defer e.own.names.mu.Unlock()
		return e.own.names.at
	}
	before := counted()

	e.busy.Store(true) // the run waits for its turn
	if code, out := e.do("POST", "/tagging/bulk/write", as, `{"albums": ["`+id+`"], "mode": "missing"}`); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	e.exec(`UPDATE song SET updated_at = updated_at + 1`)
	for range 5 {
		if names := e.steps("GET", "", "")["names"].(map[string]any); names["counting"] != true {
			t.Fatalf("%v", names)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if at := counted(); at != before {
		t.Error("counted while the run was writing")
	}
	e.busy.Store(false)
	e.bulk(tagbulk.RunReady)
	e.names()
	if counted() == before {
		t.Error("not counted after")
	}
}

func TestAllArtistsAreLeftAtOnce(t *testing.T) {
	e := newEnv(t)
	e.editionOf("Demo", "a", "rel-1", "One")
	e.editionOf("Demo", "b", "rel-2", "Two")
	e.rescan()
	if n := numbers(e.counted(), "artists"); n[2] != 1 {
		t.Fatalf("before: %v", n)
	}
	if n := numbers(e.steps("POST", "/leave", `{"step": "artists", "all": true, "leave": true}`), "artists"); n[2] != 0 || n[3] != 1 {
		t.Errorf("left: %v", n)
	}
	e.editionOf("Next", "c", "rel-3", "Three")
	e.editionOf("Next", "d", "rel-4", "Four")
	e.rescan()
	if n := numbers(e.counted(), "artists"); n[2] != 1 || n[3] != 0 {
		t.Errorf("with one more there twice: %v", n)
	}
}

func TestOnlyNumbersSomebodyCanPutRightAreMissed(t *testing.T) {
	e := newEnv(t)
	twins := func(album, one, two string, titles ...string) {
		for i, track := range []string{one, two} {
			title := album
			if len(titles) > 0 {
				title = titles[i]
			}
			tags := tidySong(album, title, "Björk", "1")
			if track != "" {
				tags["MUSICBRAINZ_RELEASETRACKID"] = []string{track}
			}
			testmusic.Write(t, e.root, album+"/"+strconv.Itoa(i)+".flac", tags)
		}
	}
	const a, b = "f467181e-d5e0-4285-b47e-e853dcc89ee7", "a467181e-d5e0-4285-b47e-e853dcc89ee7"
	twins("One track", a, a)
	twins("Spelled otherwise", a, a, "The song", "The Song")
	twins("Copied id", a, a, "One song", "Another")
	twins("Two tracks", a, b)
	twins("Unknown", "", "")
	single := tidySong("[standalone recordings]", "Single", "Björk", "1")
	delete(single, "TRACKNUMBER")
	testmusic.Write(t, e.root, "Single/1.flac", single)
	single["ALBUM"] = []string{"Unnumbered"}
	testmusic.Write(t, e.root, "Unnumbered/1.flac", single)
	e.rescan()
	as := credentials(admin, adminPw)
	as.Set("lacks", "number")
	_, out := e.do("GET", "/tagging/albums", as, "")
	got := gapsOf(out)
	delete(got, "A") // the env's own
	if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, []string{"Copied id", "Two tracks", "Unknown", "Unnumbered"}) {
		t.Errorf("without a number of their own: %v", names)
	}
}

func TestAllAStepFoundIsLeftAtOnce(t *testing.T) {
	e := newEnv(t)
	noYear := tidySong("Demo", "One", "Björk", "1")
	delete(noYear, "DATE")
	e.tidyAlbum("Demo", noYear)
	for _, title := range []string{"Two", "Three", "Four", "Five"} {
		e.tidyAlbum(title, tidySong(title, title, "Björk", "1"))
	}
	e.rescan()
	e.exec(`DELETE FROM sound_check`)
	e.exec(`INSERT INTO sound_check (song_id, title, artist, artists, recording, duration, mtime, size,
		verdict, heard_title, heard_artist, checked_at)
		SELECT id, title, artist, artists, mbz_recording_id, duration, mtime, size,
			iif(title IN ('Two', 'Three'), 'other', 'same'), '', '', 0 FROM song`)
	for _, pair := range [][2]string{{"Two", "Three"}, {"Four", "Five"}} {
		e.exec(`INSERT INTO duplicate_group (id, position, kind, suggested) SELECT ?1, 0, 'exact', id FROM song WHERE title = ?1`, pair[0])
		e.exec(`INSERT INTO duplicate_song (group_id, song_id, position) SELECT ?1, id, 0 FROM song WHERE title IN (?1, ?2)`, pair[0], pair[1])
	}
	out := e.steps("GET", "", "")
	for step, want := range map[string][2]float64{"sound": {2, 0}, "tags": {2, 0}, "duplicates": {2, 0}} {
		if n := numbers(out, step); n[2] != want[0] || n[3] != want[1] {
			t.Fatalf("%s before: %v", step, n)
		}
		after := numbers(e.steps("POST", "/leave", `{"step": "`+step+`", "all": true, "leave": true}`), step)
		if after[2] != 0 || after[3] != 2 {
			t.Errorf("%s: %v (right, fine, open, left)", step, after)
		}
	}
	// One of them comes back alone, and one that lacks something else by itself.
	id := e.text(`SELECT id FROM album WHERE name = 'Demo'`)
	e.expectStep("brought back", e.steps("POST", "/leave", `{"step": "tags", "id": "`+id+`", "leave": false}`), "tags", [4]float64{0, 4, 1, 1})
	e.steps("POST", "/leave", `{"step": "tags", "all": true, "leave": true}`)
	e.exec(`UPDATE song SET genres = '[]' WHERE album = 'Demo'`)
	e.expectStep("without a genre too", e.steps("GET", "", ""), "tags", [4]float64{0, 4, 1, 1})
	for _, body := range []string{`{"step": "names", "all": true, "leave": true}`, `{"step": "tags", "all": true}`} {
		if code, _ := e.do("POST", "/tagging/steps/leave", credentials(admin, adminPw), body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, code)
		}
	}
}

// Sorting that finds no better place for another double leaves the artist as
// they were left, until it is taken back.
func TestAnArtistLeftAsTheyAreIsSettledAgainBySorting(t *testing.T) {
	e := newEnv(t)
	e.editionOf("Demo", "a", "rel-1", "One")
	e.editionOf("Demo", "b", "rel-2", "Two")
	e.editionOf("Next", "c", "rel-3", "Three")
	e.editionOf("Next", "d", "rel-4", "Four")
	e.rescan()
	id := e.text(`SELECT id FROM artist WHERE name = 'Björk'`)
	album := func(title string) string { return e.text(`SELECT album_id FROM song WHERE title = '` + title + `'`) }
	demo, next := store.Double{Album: album("Two"), Beside: album("One")}, store.Double{Album: album("Four"), Beside: album("Three")}
	want := func(when string, open, left int, doubles ...store.Double) {
		t.Helper()
		n, _, err := e.store.TidyArtistsCount(t.Context(), 0, store.Doubles{id: doubles})
		if err != nil || n.Open != open || n.Left != left {
			t.Errorf("%s: %+v, %v", when, n, err)
		}
	}
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	artists := []string{id}
	for name, settle := range map[string]func(context.Context, []string, store.Settling) error{
		"searched": e.store.ArtistsSearched, "sorted": e.store.ArtistsSorted,
	} {
		ok(e.store.LeaveArtist(t.Context(), id, store.Doubles{id: {demo}}))
		want(name+": left", 0, 1, demo)
		want(name+": another", 1, 0, demo, next)
		ok(settle(t.Context(), artists, store.Settling{Joined: true, Doubles: store.Doubles{id: {demo, next}}}))
		want(name, 0, 1, demo, next)
		ok(e.store.ArtistsUnsorted(t.Context(), artists))
		want(name+": taken back", 1, 0, demo, next)
		want(name+": what was left", 0, 1, demo)
	}
}
