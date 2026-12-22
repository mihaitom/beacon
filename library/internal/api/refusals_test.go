package api

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/mihaitom/beacon/library/internal/duplicates"
)

// refused checks an answer's status and key: the app words its message by
// the key, and an unknown one becomes a plain "internal error".
func (e *env) refused(method, path, body string, status int, key string) {
	e.t.Helper()
	if code, out := e.do(method, path, credentials(admin, adminPw), body); code != status || out["error"] != key {
		e.t.Errorf("%s %s: %d %v, want %d %s", method, path, code, out, status, key)
	}
}

func TestADuplicateDecisionThatCannotBeMadeSaysWhy(t *testing.T) {
	e := newEnv(t)
	group, keep := e.duplicatePair()
	resolve := "/duplicates/" + group + "/resolve"
	body := `{"keep": "` + keep + `"}`

	e.refused("POST", resolve, `{}`, http.StatusBadRequest, KeyBadBody)
	e.refused("POST", "/duplicates/none/resolve", body, http.StatusNotFound, KeyGone)
	e.refused("POST", resolve, `{"keep": "other"}`, http.StatusBadRequest, KeyNotInGroup)

	e.busy.Store(true)
	e.refused("POST", resolve, body, http.StatusConflict, KeyBusy)
	e.busy.Store(false)
	e.dupes.Decide(func() error {
		e.refused("POST", resolve, body, http.StatusConflict, KeyRunning)
		return nil
	})

	// A file where the duplicates' folder would be: nothing can move there.
	inTheWay := filepath.Join(e.root, duplicates.Folder)
	if err := os.WriteFile(inTheWay, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	e.refused("POST", resolve, body, http.StatusConflict, KeyMoveFailed)
	if err := os.Remove(inTheWay); err != nil {
		t.Fatal(err)
	}

	var path string
	if err := e.store.DB().QueryRow(`SELECT path FROM song WHERE id = ?`, keep).Scan(&path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.root, path), []byte("rewritten since"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.refused("POST", resolve, body, http.StatusConflict, KeyChanged)
}

func TestADeletionOrRestoreThatCannotBeMadeSaysWhy(t *testing.T) {
	e := newEnv(t)
	e.song("B/keep.mp3")
	file := e.song("B/gone.mp3")
	id := e.songID(file)
	body := `{"songs": ["` + id + `"]}`
	restore := "/deleted/" + id + "/restore"

	inTheWay := filepath.Join(e.root, ".beacon-deleted")
	if err := os.WriteFile(inTheWay, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	e.refused("POST", "/songs/delete", body, http.StatusConflict, KeyMoveFailed)
	if err := os.Remove(inTheWay); err != nil {
		t.Fatal(err)
	}

	if code, out := e.do("POST", "/songs/delete", credentials(admin, adminPw), body); code != http.StatusOK {
		t.Fatalf("delete: %d %v", code, out)
	}
	if err := os.WriteFile(file, []byte("another"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.refused("POST", restore, "", http.StatusConflict, KeyOccupied)
	if b, _ := os.ReadFile(file); string(b) != "another" {
		t.Error("the file at the old place was written over")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(inTheWay, "B/gone.mp3")); err != nil {
		t.Fatal(err)
	}
	e.refused("POST", restore, "", http.StatusConflict, KeyTrashGone)
}
