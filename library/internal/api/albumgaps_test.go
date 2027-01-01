package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/mihaitom/beacon/library/internal/testmusic"

	"github.com/mihaitom/beacon/library/internal/store"
)

func gapsOf(out map[string]any) map[string][]string {
	found := map[string][]string{}
	for _, one := range out["found"].([]any) {
		album := one.(map[string]any)
		lacks := []string{}
		for _, kind := range album["lacks"].([]any) {
			lacks = append(lacks, kind.(string))
		}
		found[album["name"].(string)] = lacks
	}
	return found
}

func TestAlbumsAreListedByWhatTheirTagsLack(t *testing.T) {
	e := newEnv(t) // the album "A", one song with an album and a title only
	full := func(title string, track string) map[string][]string {
		return map[string][]string{"TITLE": {title}, "ARTIST": {"Björk"}, "ALBUMARTIST": {"Björk"},
			"ALBUM": {"Tidy"}, "DATE": {"1997"}, "GENRE": {"Pop"}, "TRACKNUMBER": {track}}
	}
	write := func(rel string, tags map[string][]string) { testmusic.Write(t, e.root, rel, tags) }
	write("Tidy/1.flac", full("One", "1"))
	write("Tidy/3.flac", full("Three", "3")) // a hole is a song that is not there
	twice := func(title string) map[string][]string {
		tags := full(title, "1")
		tags["ALBUM"] = []string{"Twice"}
		return tags
	}
	write("Twice/1.flac", twice("One"))
	write("Twice/2.flac", twice("Two"))
	one := full("One", "1") // only one of its songs lacks something
	one["ALBUM"] = []string{"Partly"}
	other := full("", "2")
	other["ALBUM"], other["DATE"], other["GENRE"] = []string{"Partly"}, nil, nil
	delete(other, "TITLE")
	write("Partly/1.flac", one)
	write("Partly/2.flac", other)
	for i, number := range []string{"A1", "A2", "B1"} { // as a record has them
		song := full(number, number)
		song["ALBUM"] = []string{"Vinyl"}
		write("Vinyl/"+strconv.Itoa(i)+".flac", song)
	}
	for i, number := range []string{"A1", "A1"} {
		song := full(strconv.Itoa(i), number)
		song["ALBUM"] = []string{"Vinyl twice"}
		write("Vinyl twice/"+strconv.Itoa(i)+".flac", song)
	}
	for _, dir := range []string{"Tidy", "Twice", "Partly", "Vinyl", "Vinyl twice"} {
		if err := os.WriteFile(filepath.Join(e.root, dir, "cover.png"), []byte(onePixel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.scan(); err != nil {
		t.Fatal(err)
	}
	// A song whose file is gone has no tags to put right.
	if _, err := e.store.DB().Exec(`INSERT INTO song (id, library_id, album_id, path, missing, mtime, size, title,
		order_title, artist, duration, created_at, updated_at)
		SELECT 'gone', 1, id, 'Tidy/2.flac', 1, 0, 1, '', '', '', 2, 0, 0 FROM album WHERE name = 'Tidy'`); err != nil {
		t.Fatal(err)
	}
	as := credentials(admin, adminPw)

	code, out := e.do("GET", "/tagging/albums", as, "")
	if code != http.StatusOK || out["albums"] != 6.0 || out["tidy"] != 2.0 || out["total"] != 4.0 {
		t.Fatalf("%d %v", code, out)
	}
	want := map[string][]string{
		"A":           {"artist", "year", "number", "genre", "cover"},
		"Partly":      {"title", "year", "genre"},
		"Twice":       {"number"},
		"Vinyl twice": {"number"},
	}
	got := gapsOf(out)
	for name, lacks := range want {
		if !slices.Equal(got[name], lacks) {
			t.Errorf("%s lacks %v, want %v", name, got[name], lacks)
		}
	}
	if first := out["found"].([]any)[0].(map[string]any); first["name"] != "A" {
		t.Errorf("first is %v, want the one lacking most", first)
	}
	if counts := out["lacks"].(map[string]any); counts["year"] != 2.0 || counts["title"] != 1.0 || counts["album"] != nil {
		t.Errorf("counts %v", counts)
	}

	ask := func(key, value string) map[string]any {
		q := credentials(admin, adminPw)
		q.Set(key, value)
		_, out := e.do("GET", "/tagging/albums", q, "")
		return out
	}
	if out := ask("lacks", "title"); len(gapsOf(out)) != 1 || gapsOf(out)["Partly"] == nil || out["tidy"] != 2.0 {
		t.Errorf("lacking a title: %v", out)
	}
	// One by its id, tidy or not, and whether it waits for somebody.
	for name, open := range map[string]bool{"Tidy": false, "Twice": true} {
		var id string
		if err := e.store.DB().QueryRow(`SELECT id FROM album WHERE name = ?`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		found := ask("id", id)["found"].([]any)
		if len(found) != 1 || found[0].(map[string]any)["name"] != name || found[0].(map[string]any)["open"] != open {
			t.Errorf("%s by its id: %v", name, found)
		}
	}
	// Words find any album, a tidy one too.
	if got := gapsOf(ask("q", "bjork tid")); len(got) != 1 || got["Tidy"] == nil || len(got["Tidy"]) != 0 {
		t.Errorf("by words: %v", got)
	}
	if got := gapsOf(ask("lacks", "all")); len(got) != 6 || got["Tidy"] == nil {
		t.Errorf("all of them: %v", got)
	}
	if out := ask("offset", "3"); len(out["found"].([]any)) != 1 || out["total"] != 4.0 {
		t.Errorf("the second page: %v", out)
	}
}

func TestAlbumsWithASongThatSoundsLikeAnotherAreCounted(t *testing.T) {
	e := newEnv(t) // the album "A", which lacks something
	testmusic.Write(t, e.root, "Tidy/1.flac", map[string][]string{"TITLE": {"One"}, "ARTIST": {"Björk"},
		"ALBUM": {"Tidy"}, "DATE": {"1997"}, "GENRE": {"Pop"}, "TRACKNUMBER": {"1"}})
	if err := os.WriteFile(filepath.Join(e.root, "Tidy", "cover.png"), []byte(onePixel), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := e.scan(); err != nil {
		t.Fatal(err)
	}
	exec := func(query string) {
		t.Helper()
		if _, err := e.store.DB().Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(when string, other, open float64) {
		t.Helper()
		_, out := e.do("GET", "/tagging/albums", credentials(admin, adminPw), "")
		if out["other"] != other || out["open"] != open || out["tidy"] != 1.0 {
			t.Errorf("%s: other %v, open %v, tidy %v", when, out["other"], out["open"], out["tidy"])
		}
	}
	expect("nothing heard", 0, 1)
	exec(`INSERT INTO sound_check (song_id, title, artist, artists, recording, duration, mtime, size,
		verdict, heard_title, heard_artist, checked_at)
		SELECT id, title, artist, artists, mbz_recording_id, duration, mtime, size, 'other', 'X', 'Y', 0 FROM song`)
	// "A" lacks something too, and is one album all the same.
	expect("both sound like another", 2, 2)
	exec(`UPDATE sound_check SET accepted = 1 WHERE title = 'One'`)
	expect("the tidy one is right", 1, 1)
	exec(`UPDATE sound_check SET accepted = 0`)
	exec(`UPDATE song SET title = 'New' WHERE title = 'One'`)
	expect("retagged since", 1, 1)
}

func TestAChangeHasTheCoverOfItsAlbum(t *testing.T) {
	e := newEnv(t)
	e.savedTags("New title")
	_, out := e.do("GET", "/tagging/changes", credentials(admin, adminPw), "")
	var album string
	if err := e.store.DB().QueryRow(`SELECT album_id FROM song LIMIT 1`).Scan(&album); err != nil {
		t.Fatal(err)
	}
	if got := out["changes"].([]any)[0].(map[string]any)["coverArt"]; got != "al-"+album {
		t.Errorf("cover %v, want the one of %s", got, album)
	}
}

func TestANewLibraryNamesItsFilesAsAllTheOthersDo(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	add := func(folder string) any {
		os.MkdirAll(filepath.Join(e.music, folder), 0o755)
		code, out := e.do("POST", "/libraries", as, `{"folder": "`+folder+`"}`)
		if code != http.StatusOK {
			t.Fatalf("%s: %d %v", folder, code, out)
		}
		return out["pattern"]
	}
	if _, err := e.store.DB().Exec(`UPDATE library SET path_pattern = '{album}/{title}'`); err != nil {
		t.Fatal(err)
	}
	if got := add("Rock"); got != "{album}/{title}" {
		t.Errorf("beside one: %v", got)
	}
	if _, err := e.store.DB().Exec(`UPDATE library SET path_pattern = '{title}' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if got := add("Jazz"); got == "{title}" || got == "{album}/{title}" {
		t.Errorf("beside two that differ: %v", got)
	}
}

func TestAlbumsNobodyHasMoreForAreAGroupOfTheirOwn(t *testing.T) {
	e := newEnv(t) // the album "A" lacks an artist and a number too
	e.tidyAlbum("Tidy", tidySong("Tidy", "Two", "Björk", "1"))
	for _, name := range []string{"Bare", "Barren"} {
		song := tidySong(name, "One", "Björk", "1")
		delete(song, "GENRE")
		e.tidyAlbum(name, song)
	}
	e.rescan()
	nobodyHas := map[string][]string{}
	for _, name := range []string{"A", "Barren", "Tidy"} {
		nobodyHas[e.text(`SELECT id FROM album WHERE name = '`+name+`'`)] = []string{"year", "genre", "cover"}
	}
	if err := e.store.TagsSearched(context.Background(), nobodyHas, false); err != nil {
		t.Fatal(err)
	}
	ask := func(key, value string) map[string]any {
		q := credentials(admin, adminPw)
		q.Set(key, value)
		_, out := e.do("GET", "/tagging/albums", q, "")
		return out
	}
	out := ask("lacks", "")
	if got := gapsOf(out); len(got) != 2 || got["A"] == nil || got["Bare"] == nil {
		t.Errorf("incomplete: %v", got)
	}
	if out["searched"] != 1.0 || out["open"] != 2.0 || out["tidy"] != 1.0 || out["lacks"].(map[string]any)["genre"] != 2.0 {
		t.Errorf("counted: %v", out)
	}
	if got := gapsOf(ask("lacks", "searched")); len(got) != 1 || got["Barren"] == nil {
		t.Errorf("nothing more: %v", got)
	}
	if gapsOf(ask("q", "barren"))["Barren"] == nil {
		t.Error("not found by its name")
	}
	steps := e.steps("GET", "", "")
	e.expectStep("nothing more", steps, "tags", [4]float64{0, 1, 2, 0})
	if n := steps["tags"].(map[string]any)["nothingMore"]; n != 1.0 {
		t.Errorf("%v searched", n)
	}
}

// What came to lack later is kept apart from what was left.
func TestAnAlbumLeftAsItIsIsSettledAgainByASearch(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	e.tidyAlbum("Tidy", tidySong("Tidy", "Two", "Björk", "1"))
	e.rescan()
	id := e.text(`SELECT id FROM album WHERE name = 'Tidy'`)
	hasGenres := func(genres string) {
		t.Helper()
		e.exec(`UPDATE song SET genres = ? WHERE album_id = ?`, genres, id)
	}
	e.exec(`UPDATE song SET year = 0, original_year = 0, release_year = 0 WHERE album_id = ?`, id)
	want := func(when string, left bool) {
		t.Helper()
		all, err := e.store.AlbumGaps(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range all {
			if a.ID == id && (a.Left != left || a.Incomplete() == left) {
				t.Errorf("%s: %+v", when, a)
			}
		}
	}
	searched := func(onlyNew bool, kinds ...string) {
		t.Helper()
		if err := e.store.TagsSearched(ctx, map[string][]string{id: kinds}, onlyNew); err != nil {
			t.Fatal(err)
		}
	}
	hasGenres(`["Pop"]`)
	if err := e.store.LeaveTidy(ctx, store.TidyTags, id, true); err != nil {
		t.Fatal(err)
	}
	want("without a year", true)
	hasGenres(`[]`)
	want("without a genre too", false)
	searched(false, "year")
	want("somebody has a genre", false)
	searched(false, "genre")
	want("nobody has a genre", true)
	searched(true)
	want("a run from before", true)
	searched(false, "year")
	want("somebody has a genre by now", false)
	hasGenres(`["Pop"]`)
	want("with that genre", true)
}
