package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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
	if c, out := e.do("POST", "/libraries", creds, `{"folder": "Jazz", "users": ["nobody"]}`); c != http.StatusBadRequest || out["error"] != KeyUnknownUser {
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

// The other way round from a library's accounts: an account's libraries,
// given when it is made and changed later, as Navidrome's account form has
// them.
func TestAnAccountIsGivenItsLibraries(t *testing.T) {
	e := newEnv(t)
	creds := credentials(admin, adminPw)
	first := e.sees(admin)[0]
	other, _ := strconv.ParseInt(e.throwawayLibrary(), 10, 64)
	ids := func(v any) []int64 {
		var out []int64
		for _, x := range v.([]any) {
			out = append(out, int64(x.(float64)))
		}
		return out
	}

	code, out := e.do("POST", "/users", creds, `{"username": "guest", "password": "pw", "libraries": [`+strconv.FormatInt(other, 10)+`]}`)
	if code != http.StatusOK || !slices.Equal(ids(out["libraries"]), []int64{other}) {
		t.Fatalf("%d %v", code, out)
	}
	guest := out["id"].(string)
	if got := e.sees("guest"); !slices.Equal(got, store.Libraries{other}) {
		t.Errorf("guest sees %v", got)
	}
	// Left out, none, as before.
	if _, out := e.do("POST", "/users", creds, `{"username": "plain", "password": "pw"}`); len(out["libraries"].([]any)) != 0 {
		t.Errorf("without libraries: %v", out)
	}
	// An unknown library makes no account, under a key of its own: the
	// form tells it from a user name it refuses.
	if code, out := e.do("POST", "/users", creds, `{"username": "ghost", "password": "pw", "libraries": [999]}`); code != http.StatusBadRequest || out["error"] != KeyUnknownLibrary {
		t.Errorf("unknown library: %d %v", code, out)
	}
	if _, list := e.doList("GET", "/users", creds); slices.ContainsFunc(list, func(u map[string]any) bool { return u["username"] == "ghost" }) {
		t.Error("the refused account was made")
	}

	both := []int64{first, other}
	slices.Sort(both)
	code, out = e.do("PATCH", "/users/"+guest, creds, `{"libraries": [`+strconv.FormatInt(other, 10)+`, `+strconv.FormatInt(first, 10)+`]}`)
	if code != http.StatusOK || !slices.Equal(ids(out["libraries"]), both) {
		t.Fatalf("%d %v", code, out)
	}
	_, list := e.doList("GET", "/users", creds)
	for _, u := range list {
		if u["username"] == "guest" && !slices.Equal(ids(u["libraries"]), both) {
			t.Errorf("listed %v", u)
		}
	}
	// A change that leaves the libraries out leaves them, as the menu's
	// password and administrator changes do.
	e.do("PATCH", "/users/"+guest, creds, `{"password": "pw", "admin": false}`)
	if got := e.sees("guest"); !slices.Equal([]int64(got), both) {
		t.Errorf("a change without libraries took them: %v", got)
	}
	// All at once or not at all: an unknown library keeps the password.
	if code, _ := e.do("PATCH", "/users/"+guest, creds, `{"password": "new", "libraries": [999]}`); code != http.StatusBadRequest {
		t.Errorf("unknown library: %d", code)
	}
	if u, _ := e.store.UserByName(context.Background(), "guest"); !u.CheckPassword("pw") {
		t.Error("the password changed with a refused library")
	}
	if got := e.sees("guest"); !slices.Equal([]int64(got), both) {
		t.Errorf("after the refused change guest sees %v", got)
	}
	// Downloads: allowed unless said, and changed on their own.
	if out["download"] != true {
		t.Errorf("a new account may not download: %v", out)
	}
	if _, out := e.do("POST", "/users", creds, `{"username": "listener", "password": "pw", "download": false}`); out["download"] != false {
		t.Errorf("made allowed to download: %v", out)
	}
	if _, out := e.do("PATCH", "/users/"+guest, creds, `{"download": false}`); out["download"] != false || len(ids(out["libraries"])) != 2 {
		t.Errorf("after forbidding downloads: %v", out)
	}
	if u, _ := e.store.UserByName(context.Background(), "guest"); u.CanDownload {
		t.Error("not stored")
	}
	e.do("PATCH", "/users/"+guest, creds, `{"libraries": []}`)
	if got := e.sees("guest"); len(got) != 0 {
		t.Errorf("after taking all away guest sees %v", got)
	}
}
