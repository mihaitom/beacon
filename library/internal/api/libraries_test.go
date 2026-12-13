package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/mihaitom/beacon/library/internal/store"
)

func (e *env) sees(name string) store.Libraries {
	e.t.Helper()
	libs, err := e.store.UserLibraries(context.Background(), e.userID(name))
	if err != nil {
		e.t.Fatal(err)
	}
	return libs
}

func TestALibraryIsMadeFromAFolderAndShownToWhoItNames(t *testing.T) {
	e := newEnv(t)
	creds := credentials(admin, adminPw)
	os.MkdirAll(filepath.Join(e.music, "Rock", "Live"), 0o755)
	os.MkdirAll(filepath.Join(e.music, "Jazz"), 0o755)
	before := len(e.sees(member))

	code, out := e.do("POST", "/libraries", creds, `{"name": " Rock ", "folder": "Rock", "users": ["`+e.userID(member)+`"]}`)
	if code != http.StatusOK || out["name"] != "Rock" || out["folder"] != "Rock" {
		t.Fatalf("%d %v", code, out)
	}
	if e.scans.Load() != 1 {
		t.Errorf("%d scans asked for, want the new library read", e.scans.Load())
	}
	if got := e.sees(member); len(got) != before+1 {
		t.Errorf("the member sees %v", got)
	}
	if got := e.sees(admin); len(got) != 1 {
		t.Errorf("the admin was not named and sees %v", got)
	}

	// Inside it, around it, or outside the music: refused.
	os.Symlink(filepath.Join(e.music, "Jazz"), filepath.Join(e.music, "Link"))
	os.MkdirAll(filepath.Join(e.music, ".hidden"), 0o755)
	for folder, want := range map[string]string{
		"": KeyOverlap,
		// Only what the list offers: no deeper folder, no link, nothing outside.
		"Rock/Live": KeyBadFolder, "../x": KeyBadFolder, "..": KeyBadFolder, "Missing": KeyBadFolder,
		"Link": KeyBadFolder, ".hidden": KeyBadFolder,
	} {
		if c, out := e.do("POST", "/libraries", creds, `{"folder": "`+folder+`"}`); out["error"] != want {
			t.Errorf("%q: %d %v", folder, c, out)
		}
	}
	if c, out := e.do("POST", "/libraries", creds, `{"folder": "Jazz", "users": ["nobody"]}`); c != http.StatusBadRequest {
		t.Errorf("an unknown account: %d %v", c, out)
	}

	code, list := e.doList("GET", "/libraries/folders", creds)
	if code != http.StatusOK {
		t.Fatal(code)
	}
	free := map[string]bool{}
	for _, f := range list {
		entry := f
		free[entry["folder"].(string)] = entry["free"].(bool)
	}
	if free[""] || free["Rock"] || !free["Jazz"] {
		t.Errorf("folders %v", free)
	}
	// The unknown account made nothing.
	if !free["Jazz"] {
		t.Error("the refused library was made")
	}
}

func TestALibraryIsRenamedAndReassigned(t *testing.T) {
	e := newEnv(t)
	creds := credentials(admin, adminPw)
	id := e.throwawayLibrary()
	memberID := e.userID(member)

	code, out := e.do("PATCH", "/libraries/"+id, creds, `{"name": "Kids", "users": ["`+memberID+`"]}`)
	if code != http.StatusOK || out["name"] != "Kids" || len(out["users"].([]any)) != 1 {
		t.Fatalf("%d %v", code, out)
	}
	// A refused account leaves the name as it was too.
	if c, _ := e.do("PATCH", "/libraries/"+id, creds, `{"name": "Other", "users": ["nobody"]}`); c != http.StatusBadRequest {
		t.Errorf("unknown account: %d", c)
	}
	if c, _ := e.do("PATCH", "/libraries/"+id, creds, `{"name": " "}`); c != http.StatusBadRequest {
		t.Errorf("empty name: %d", c)
	}
	_, out = e.do("PATCH", "/libraries/"+id, creds, `{"users": []}`)
	if out["name"] != "Kids" || len(out["users"].([]any)) != 0 {
		t.Errorf("after taking everyone away: %v", out)
	}
	for _, missing := range []string{"999", "x"} {
		if c, _ := e.do("PATCH", "/libraries/"+missing, creds, `{"name": "y"}`); c != http.StatusNotFound {
			t.Errorf("%s: %d", missing, c)
		}
	}
}

func TestADeletedLibraryTakesItsSongsAndTheirMarks(t *testing.T) {
	e := newEnv(t)
	creds := credentials(admin, adminPw)
	ctx := context.Background()
	os.MkdirAll(filepath.Join(e.music, "Pop"), 0o755)
	e.songAt(filepath.Join(e.music, "Pop", "1.mp3"), "1")
	_, out := e.do("POST", "/libraries", creds, `{"folder": "Pop", "users": ["`+e.userID(member)+`"]}`)
	id := strconv.FormatInt(int64(out["id"].(float64)), 10)
	if out["read"] != false {
		t.Errorf("a new library counts as read: %v", out)
	}
	_, unread := e.doList("GET", "/libraries", creds)
	for _, l := range unread {
		if l["folder"] == "Pop" && l["read"] != false {
			t.Errorf("listed as read before any scan: %v", l)
		}
	}
	if err := e.scan(); err != nil {
		t.Fatal(err)
	}
	_, list := e.doList("GET", "/libraries", creds)
	for _, l := range list {
		if l["read"] != true {
			t.Errorf("not read after the scan: %v", l)
		}
	}
	songs := map[string]float64{}
	for _, l := range list {
		entry := l
		songs[entry["folder"].(string)] = entry["songs"].(float64)
	}
	if songs["Pop"] != 1 {
		t.Fatalf("songs %v", songs)
	}
	var song string
	e.store.DB().QueryRow(`SELECT id FROM song WHERE path LIKE '%1.mp3' AND library_id = ?`, id).Scan(&song)
	e.store.DB().Exec(`INSERT INTO annotation (user_id, item_type, item_id, rating) VALUES (?, 'song', ?, 5)`, e.userID(member), song)

	e.busy.Store(true)
	if c, out := e.do("DELETE", "/libraries/"+id, creds, ""); c != http.StatusConflict || out["error"] != KeyBusy {
		t.Fatalf("under a scan: %d %v", c, out)
	}
	e.busy.Store(false)
	if c, out := e.do("DELETE", "/libraries/"+id, creds, ""); c != http.StatusOK {
		t.Fatalf("%d %v", c, out)
	}
	var left int
	e.store.DB().QueryRowContext(ctx, `SELECT (SELECT count(*) FROM song WHERE id = ?) + (SELECT count(*) FROM annotation WHERE item_id = ?)`, song, song).Scan(&left)
	if left != 0 {
		t.Errorf("%d rows of it left", left)
	}
	if c, _ := e.do("DELETE", "/libraries/"+id, creds, ""); c != http.StatusNotFound {
		t.Errorf("twice: %d", c)
	}
	// The folder is free again, and the files are where they were.
	if _, err := os.Stat(filepath.Join(e.music, "Pop", "1.mp3")); err != nil {
		t.Error(err)
	}
	if c, _ := e.do("POST", "/libraries", creds, `{"folder": "Pop"}`); c != http.StatusOK {
		t.Errorf("added again: %d", c)
	}
}

// A library whose folder is gone says so, instead of "being read" forever.
func TestALibraryWithoutItsFolderIsUnavailable(t *testing.T) {
	e := newEnv(t)
	creds := credentials(admin, adminPw)
	os.MkdirAll(filepath.Join(e.music, "Gone"), 0o755)
	e.do("POST", "/libraries", creds, `{"folder": "Gone"}`)
	os.RemoveAll(filepath.Join(e.music, "Gone"))
	_ = e.scan()
	_, list := e.doList("GET", "/libraries", creds)
	seen := false
	for _, l := range list {
		if l["folder"] == "Gone" {
			seen = true
			if l["unavailable"] != true || l["read"] != false {
				t.Errorf("%v", l)
			}
		} else if l["unavailable"] != false {
			t.Errorf("a readable library is unavailable: %v", l)
		}
	}
	if !seen {
		t.Fatal("not listed")
	}
}
