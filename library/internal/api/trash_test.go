package api

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestASongIsDeletedListedRestoredAndEmptied(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	e.song("B/keep.mp3")
	id := e.songID(e.song("B/gone.mp3"))
	if _, err := e.store.DB().Exec(`INSERT INTO annotation (user_id, item_type, item_id, starred_at, play_count)
		SELECT id, 'song', ?, 1, 2 FROM user`, id); err != nil {
		t.Fatal(err)
	}
	body := `{"songs": ["` + id + `"]}`

	code, out := e.do("POST", "/songs/delete/preview", as, body)
	held, _ := out["held"].(map[string]any)
	if code != http.StatusOK || out["songs"] != float64(1) || held["favourites"] != float64(2) ||
		held["plays"] != float64(4) || out["keptDays"] != float64(30) || len(out["readOnly"].([]any)) != 0 {
		t.Fatalf("preview: %d %v", code, out)
	}

	scans := e.scans.Load()
	code, out = e.do("POST", "/songs/delete", as, body)
	if code != http.StatusOK || out["songs"] != float64(1) || out["files"] != float64(1) {
		t.Fatalf("delete: %d %v", code, out)
	}
	if e.scans.Load() == scans {
		t.Error("no scan asked for to regroup the album")
	}
	if _, err := os.Stat(filepath.Join(e.root, ".beacon-deleted/B/gone.mp3")); err != nil {
		t.Errorf("not in the trash: %v", err)
	}
	if code, out = e.do("POST", "/songs/delete", as, body); code != http.StatusNotFound || out["error"] != KeyNothing {
		t.Errorf("deleted twice: %d %v", code, out)
	}

	_, out = e.do("GET", "/deleted", as, "")
	songs, _ := out["songs"].([]any)
	if out["total"] != float64(1) || len(songs) != 1 {
		t.Fatalf("list: %v", out)
	}
	song := songs[0].(map[string]any)
	if song["id"] != id || song["goesAt"].(float64)-song["deletedAt"].(float64) != 30*24*3600 || song["favourites"] != float64(2) {
		t.Errorf("listed %v", song)
	}

	e.busy.Store(true)
	if code, out = e.do("POST", "/deleted/"+id+"/restore", as, ""); code != http.StatusConflict || out["error"] != KeyBusy {
		t.Errorf("restored during a scan: %d %v", code, out)
	}
	e.busy.Store(false)
	if code, out = e.do("POST", "/deleted/"+id+"/restore", as, ""); code != http.StatusOK {
		t.Fatalf("restore: %d %v", code, out)
	}
	if err := e.scan(); err != nil {
		t.Fatal(err)
	}
	var missing int
	e.store.DB().QueryRow(`SELECT missing FROM song WHERE id = ?`, id).Scan(&missing)
	if missing != 0 {
		t.Error("the scan did not find the song restored")
	}
	if code, out = e.do("POST", "/deleted/"+id+"/restore", as, ""); code != http.StatusNotFound {
		t.Errorf("restored twice: %d %v", code, out)
	}

	// Gone for good now, not 30 days later.
	if code, _ = e.do("POST", "/songs/delete", as, body); code != http.StatusOK {
		t.Fatal(code)
	}
	code, out = e.do("POST", "/deleted/empty", as, "")
	if code != http.StatusOK || out["files"] != float64(1) || out["songs"] != float64(1) ||
		out["outOfReach"] != float64(0) {
		t.Errorf("empty: %d %v", code, out)
	}
	if _, out = e.do("GET", "/deleted", as, ""); out["total"] != float64(0) {
		t.Errorf("after emptying: %v", out)
	}
}

func TestDeletingWaitsForOtherDecisions(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	e.song("B/keep.mp3")
	id := e.songID(e.song("B/gone.mp3"))
	_ = e.dupes.Decide(func() error {
		if code, out := e.do("POST", "/songs/delete", as, `{"songs": ["`+id+`"]}`); code != http.StatusConflict || out["error"] != KeyBusy {
			t.Errorf("during a decision: %d %v", code, out)
		}
		return nil
	})
	if code, _ := e.do("POST", "/songs/delete", as, `{}`); code != http.StatusBadRequest {
		t.Errorf("nothing asked for: %d", code)
	}
}

func TestTheDuplicatesListSaysWhatWaitsInItsFolder(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	group, keep := e.duplicatePair()
	if code, out := e.do("POST", "/duplicates/"+group+"/resolve", as, `{"keep": "`+keep+`"}`); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	_, out := e.do("GET", "/duplicates", as, "")
	waiting, _ := out["trash"].(map[string]any)
	if waiting["files"] != float64(1) || waiting["nextAt"].(float64) == 0 {
		t.Errorf("trash %v", out["trash"])
	}
}
