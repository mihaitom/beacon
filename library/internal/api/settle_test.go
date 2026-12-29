package api

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// A file is repaired by its name, so before a change gives it another one.
func TestCutOffWritesAreFinishedBeforeAChangeToFiles(t *testing.T) {
	e := newEnv(t)
	id := e.presentSong()
	settled := 0
	e.own.setup.Settle = func() {
		settled++
		if _, err := os.Stat(filepath.Join(e.root, "A/1.mp3")); err != nil {
			t.Error("the file went first")
		}
	}
	if code, out := e.do("POST", "/songs/delete", credentials(admin, adminPw), `{"songs": ["`+id+`"]}`); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	if settled != 1 {
		t.Errorf("settled %d times", settled)
	}
}
