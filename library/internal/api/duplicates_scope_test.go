package api

import (
	"net/http"
	"strconv"
	"testing"
	"time"
)

func TestASearchIsStartedForTheLibrariesPickedAndRemembered(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	other := e.throwawayLibrary()
	if code, out := e.do("POST", "/duplicates/search", as, `{"libraries": [999]}`); code != http.StatusBadRequest {
		t.Errorf("an unknown library: %d %v", code, out)
	}
	if code, out := e.do("POST", "/duplicates/search", as, `{"libraries": [`+other+`], "within": true}`); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	e.waitDuplicates()
	_, list := e.do("GET", "/duplicates", as, "")
	scope, _ := list["scope"].(map[string]any)
	libs, _ := scope["libraries"].([]any)
	if len(libs) != 1 || libs[0] != float64(mustInt(t, other)) || scope["within"] != true {
		t.Errorf("remembered %v", list["scope"])
	}

	// Every library picked is all of them, those added later included.
	if code, out := e.do("POST", "/duplicates/search", as, `{"libraries": [1, `+other+`]}`); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	e.waitDuplicates()
	_, list = e.do("GET", "/duplicates", as, "")
	if scope := list["scope"].(map[string]any); len(scope["libraries"].([]any)) != 0 || scope["within"] != false {
		t.Errorf("all: %v", scope)
	}
	if code, _ := e.do("GET", "/duplicates?library=x", as, ""); code != http.StatusBadRequest {
		t.Errorf("a bad library filter: %d", code)
	}
}

func TestACopyKeptOutOfSomeAccountsReachSaysWhose(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	group, keep := e.duplicatePair()
	other := e.throwawayLibrary()
	for _, q := range []string{
		`DELETE FROM user_library`,
		`INSERT INTO user_library (user_id, library_id) SELECT id, 1 FROM user`,
		`INSERT INTO user_library (user_id, library_id) SELECT id, ` + other + ` FROM user WHERE username = '` + admin + `'`,
		`UPDATE song SET library_id = ` + other + ` WHERE id = '` + keep + `'`,
	} {
		if _, err := e.store.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	_, list := e.do("GET", "/duplicates", as, "")
	groups, _ := list["groups"].([]any)
	if len(groups) != 1 || groups[0].(map[string]any)["id"] != group {
		t.Fatalf("%v", list)
	}
	for _, c := range groups[0].(map[string]any)["songs"].([]any) {
		copy := c.(map[string]any)
		losing := copy["losingIfKept"].([]any)
		if copy["id"] == keep && (len(losing) != 1 || losing[0] != member) {
			t.Errorf("kept in the other library: %v", losing)
		}
		if copy["id"] != keep && len(losing) != 0 {
			t.Errorf("kept where everyone sees it: %v", losing)
		}
	}
	_, filtered := e.do("GET", "/duplicates?library="+other, as, "")
	if filtered["total"] != float64(1) {
		t.Errorf("filtered by the other library: %v", filtered["total"])
	}
}

// waitDuplicates waits for the duplicate search to end.
func (e *env) waitDuplicates() {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for e.dupes.Status().Running {
		if time.Now().After(deadline) {
			e.t.Fatal("the search never ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func mustInt(t *testing.T, s string) int64 {
	t.Helper()
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	return n
}
