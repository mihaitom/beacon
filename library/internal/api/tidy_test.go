package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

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
	e.expectStep("retagged", e.steps("GET", "", ""), "sound", [4]float64{1, 1, 0, 0})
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
	if numbers(out, "artists")[2] != 1 || first["name"] != "Björk" || first["albums"] != 10.0 || first["single"] != 10.0 {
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
	if err := e.store.ArtistSorted(t.Context(), id, true); err != nil {
		t.Fatal(err)
	}
	e.expectStep("sorted", e.steps("GET", "", ""), "artists", [4]float64{1, was[1], 0, 0})
	if err := e.store.ArtistSorted(t.Context(), id, false); err != nil {
		t.Fatal(err)
	}
	e.expectStep("undone", e.steps("GET", "", ""), "artists", was)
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
	if names["known"] != true || names["pattern"] != "{album}/{title}" {
		t.Fatalf("names: %v", names)
	}
	var moves bool
	for _, one := range names["examples"].([]any) {
		m := one.(map[string]any)
		moves = moves || m["from"] == "Wrong/1.flac" && m["to"] == "Right/One.flac"
	}
	if !moves {
		t.Errorf("examples: %v", names["examples"])
	}
	open := names["open"].(float64)
	if lib := names["libraries"].([]any)[0].(map[string]any); lib["files"] != open || names["fine"] != 1.0 {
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
	if names = e.names(); names["open"] != 0.0 || len(names["libraries"].([]any)) != 0 || len(names["examples"].([]any)) != 0 {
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
