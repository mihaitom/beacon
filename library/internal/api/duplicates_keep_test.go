package api

import (
	"net/http"
	"testing"
)

func TestOneOfTwoSongsIsKeptRightAfterItsTagsWereWritten(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	drop := e.songID(e.song("B/other.mp3"))
	e.savedTags("The right title")
	keep := e.presentSong()
	keepIt := `{"keep": "` + keep + `", "drop": "` + drop + `"}`

	e.refused("POST", "/duplicates/keep", `{"keep": "`+keep+`", "drop": "`+keep+`"}`, http.StatusBadRequest, KeyBadBody)
	e.refused("POST", "/duplicates/keep", `{"keep": "none", "drop": "`+drop+`"}`, http.StatusNotFound, KeyGone)

	code, out := e.do("POST", "/duplicates/keep", as, keepIt)
	if code != http.StatusOK || out["moved"].([]any)[0] != drop || out["kept"].(map[string]any)["title"] != "The right title" {
		t.Fatalf("%d %v", code, out)
	}
	// A second try finds it done.
	if code, out = e.do("POST", "/duplicates/keep", as, keepIt); code != http.StatusOK || len(out["moved"].([]any)) != 0 {
		t.Errorf("again: %d %v", code, out)
	}
	e.refused("POST", "/duplicates/keep", `{"keep": "`+drop+`", "drop": "`+keep+`"}`, http.StatusNotFound, KeyGone)

	// And it comes back as the song it was.
	if code, out = e.do("POST", "/deleted/"+drop+"/restore", as, ""); code != http.StatusOK {
		t.Fatalf("restore: %d %v", code, out)
	}
	if err := e.scan(); err != nil {
		t.Fatal(err)
	}
	var missing bool
	if err := e.store.DB().QueryRow(`SELECT missing FROM song WHERE id = ? AND path = 'B/other.mp3'`, drop).Scan(&missing); err != nil || missing {
		t.Errorf("after the scan: missing %v, %v", missing, err)
	}
}
