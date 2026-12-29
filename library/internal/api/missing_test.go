package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

// takeOverEnv is a missing song "gone" whose file came back as the song
// at B/new.mp3, with the same artist and title and a play to carry.
func takeOverEnv(t *testing.T) (e *env, newID string) {
	t.Helper()
	e = newEnv(t)
	e.song("B/new.mp3")
	if err := e.scan(); err != nil {
		t.Fatal(err)
	}
	db := e.store.DB()
	if err := db.QueryRow(`SELECT id FROM song WHERE path = 'B/new.mp3'`).Scan(&newID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE song SET artist = 'Artist', title = 'Song' WHERE id = ?`, newID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO song (id, library_id, path, missing, missing_since, mtime, size, title,
		order_title, artist, duration, created_at, updated_at)
		VALUES ('gone', 1, 'A/old.mp3', 1, ?, 0, 1, 'Song', 'song', 'Artist', 2, 0, 0)`, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO annotation (user_id, item_type, item_id, starred_at, play_count)
		SELECT id, 'song', 'gone', 1, 3 FROM user WHERE username = ?`, admin); err != nil {
		t.Fatal(err)
	}
	return e, newID
}

func TestAMissingSongsNewFileIsSuggestedAndTakesItsHistory(t *testing.T) {
	e, newID := takeOverEnv(t)
	as := credentials(admin, adminPw)

	code, out := e.do("GET", "/missing/gone/successors", as, "")
	songs, _ := out["songs"].([]any)
	if code != http.StatusOK || len(songs) != 1 {
		t.Fatalf("suggested: %d %v", code, out)
	}
	first := songs[0].(map[string]any)
	if first["id"] != newID || first["reason"] != "tags" || len(first["losingReach"].([]any)) != 0 {
		t.Errorf("suggestion %v", first)
	}

	words := credentials(admin, adminPw)
	words.Set("q", "A/1")
	_, out = e.do("GET", "/missing/gone/successors", words, "")
	songs, _ = out["songs"].([]any)
	if len(songs) != 1 || songs[0].(map[string]any)["path"] != "A/1.mp3" || songs[0].(map[string]any)["reason"] != "" {
		t.Errorf("found by words: %v", out)
	}

	code, out = e.do("POST", "/missing/gone/successor", as, `{"song": "`+newID+`"}`)
	moved, _ := out["moved"].([]any)
	if code != http.StatusOK || out["kept"].(map[string]any)["id"] != newID || len(moved) != 1 || moved[0] != "gone" {
		t.Fatalf("taken over: %d %v", code, out)
	}
	var plays int
	e.store.DB().QueryRow(`SELECT play_count FROM annotation WHERE item_id = ?`, newID).Scan(&plays)
	if plays != 3 {
		t.Errorf("plays carried: %d", plays)
	}
	_, list := e.doList("GET", "/duplicates/resolutions", as)
	if len(list) != 1 || list[0]["keptId"] != newID {
		t.Errorf("kept for connect: %v", list)
	}

	if code, out = e.do("GET", "/missing/gone/successors", as, ""); code != http.StatusNotFound || out["error"] != KeyNotFound {
		t.Errorf("suggestions for a song gone: %d %v", code, out)
	}
	if code, out = e.do("POST", "/missing/gone/successor", as, `{"song": "`+newID+`"}`); code != http.StatusNotFound || out["error"] != KeyNotFound {
		t.Errorf("taken over twice: %d %v", code, out)
	}
}

func TestASuccessorOutOfSomeAccountsReachSaysWhose(t *testing.T) {
	e, newID := takeOverEnv(t)
	if err := e.store.SetSetting(t.Context(), store.SettingLibrariesApart, "off"); err != nil {
		t.Fatal(err)
	}
	other := e.throwawayLibrary()
	db := e.store.DB()
	for _, q := range []string{
		`DELETE FROM user_library`,
		`INSERT INTO user_library (user_id, library_id) SELECT id, 1 FROM user`,
		`INSERT INTO user_library (user_id, library_id) SELECT id, ` + other + ` FROM user WHERE username = '` + admin + `'`,
		`UPDATE song SET library_id = ` + other + ` WHERE id = '` + newID + `'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	_, out := e.do("GET", "/missing/gone/successors", credentials(admin, adminPw), "")
	songs, _ := out["songs"].([]any)
	if len(songs) != 1 {
		t.Fatalf("%v", out)
	}
	if losing := songs[0].(map[string]any)["losingReach"].([]any); len(losing) != 1 || losing[0] != member {
		t.Errorf("losing reach %v", losing)
	}
	// Kept apart, the one of another library is not suggested.
	if err := e.store.SetSetting(t.Context(), store.SettingLibrariesApart, "on"); err != nil {
		t.Fatal(err)
	}
	if _, out = e.do("GET", "/missing/gone/successors", credentials(admin, adminPw), ""); len(out["songs"].([]any)) != 0 {
		t.Errorf("of another library: %v", out)
	}
}

func TestATakeOverIsRefusedWhileSomethingElseRuns(t *testing.T) {
	e, newID := takeOverEnv(t)
	as := credentials(admin, adminPw)
	take := func() (int, map[string]any) {
		return e.do("POST", "/missing/gone/successor", as, `{"song": "`+newID+`"}`)
	}

	e.busy.Store(true)
	if code, out := take(); code != http.StatusConflict || out["error"] != KeyBusy {
		t.Errorf("during a scan: %d %v", code, out)
	}
	e.busy.Store(false)

	_ = e.dupes.Decide(func() error {
		if code, out := take(); code != http.StatusConflict || out["error"] != KeyBusy {
			t.Errorf("during another decision: %d %v", code, out)
		}
		return nil
	})

	if _, err := e.store.DB().Exec(`INSERT INTO duplicate_move (song_id, from_path, to_path) VALUES (?, 'a', 'b')`, newID); err != nil {
		t.Fatal(err)
	}
	if code, out := take(); code != http.StatusConflict || out["error"] != KeyBusy {
		t.Errorf("the new file being moved: %d %v", code, out)
	}
	if _, err := e.store.DB().Exec(`DELETE FROM duplicate_move`); err != nil {
		t.Fatal(err)
	}

	if code, out := e.do("POST", "/missing/gone/successor", as, `{"song": "nothing"}`); code != http.StatusConflict || out["error"] != KeySuccessorGone {
		t.Errorf("an unknown new file: %d %v", code, out)
	}
	if code, _ := e.do("POST", "/missing/gone/successor", as, `{}`); code != http.StatusBadRequest {
		t.Errorf("no song: %d", code)
	}
	var left int
	e.store.DB().QueryRow(`SELECT count(*) FROM song WHERE id = 'gone'`).Scan(&left)
	if left != 1 {
		t.Error("a refused takeover removed the missing song")
	}
}
