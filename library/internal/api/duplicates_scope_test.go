package api

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

func TestASearchIsStartedForTheLibrariesPickedAndRemembered(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	other := e.throwawayLibrary()
	if code, out := e.do("POST", "/duplicates/search", as, `{"libraries": [999]}`); code != http.StatusBadRequest {
		t.Errorf("an unknown library: %d %v", code, out)
	}
	third := e.throwawayLibrary()
	remembered := func(body string) map[string]any {
		t.Helper()
		if code, out := e.do("POST", "/duplicates/search", as, body); code != http.StatusOK {
			t.Fatalf("%s: %d %v", body, code, out)
		}
		e.waitDuplicates()
		_, list := e.do("GET", "/duplicates", as, "")
		return list["scope"].(map[string]any)
	}
	ids := func(scope map[string]any) []int64 {
		var out []int64
		for _, v := range scope["libraries"].([]any) {
			out = append(out, int64(v.(float64)))
		}
		return out
	}

	// Within a single library is no choice.
	scope := remembered(`{"libraries": [` + other + `]}`)
	if got := ids(scope); len(got) != 1 || got[0] != mustInt(t, other) || scope["within"] != false || scope["all"] != false {
		t.Errorf("one library: %v", scope)
	}
	scope = remembered(`{"libraries": [` + other + `, ` + third + `]}`)
	if len(ids(scope)) != 2 || scope["within"] != true || scope["all"] != false {
		t.Errorf("two libraries: %v", scope)
	}
	// Every library picked is all of them, those added later included.
	scope = remembered(`{"libraries": [1, ` + other + `, ` + third + `]}`)
	if len(ids(scope)) != 0 || scope["within"] != true || scope["all"] != true {
		t.Errorf("all: %v", scope)
	}
	if _, out := e.do("PATCH", "/settings", as, `{"librariesApart": false}`); out["librariesApart"] != false {
		t.Errorf("answered %v", out)
	}
	if scope = remembered(`{"libraries": []}`); scope["within"] != false || scope["all"] != true {
		t.Errorf("no longer apart: %v", scope)
	}
	if code, _ := e.do("GET", "/duplicates?library=x", as, ""); code != http.StatusBadRequest {
		t.Errorf("a bad library filter: %d", code)
	}
}

func TestACopyKeptOutOfSomeAccountsReachSaysWhose(t *testing.T) {
	e := newEnv(t)
	if err := e.store.SetSetting(t.Context(), store.SettingLibrariesApart, "off"); err != nil {
		t.Fatal(err)
	}
	as := credentials(admin, adminPw)
	group, keep := e.duplicatePair()
	other := e.throwawayLibrary()
	if _, list := e.do("GET", "/duplicates", as, ""); list["hidden"] != false {
		t.Errorf("hidden: %v", list["hidden"])
	}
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

// Three copies in three libraries, seen by different accounts: each copy
// names everyone who sees another copy but not it, once, in name order.
func TestEachCopySaysWhoseReachKeepingItLeaves(t *testing.T) {
	e := newEnv(t)
	if err := e.store.SetSetting(t.Context(), store.SettingLibrariesApart, "off"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	as := credentials(admin, adminPw)
	// The first copy is in library 1, the others moved below.
	_, other := e.duplicatePair()
	second := e.songID(e.song("E-" + store.NewID() + "/c.mp3"))
	third := e.songID(e.song("F-" + store.NewID() + "/c.mp3"))
	two, three := e.throwawayLibrary(), e.throwawayLibrary()
	for _, name := range []string{"alma", "Bea"} {
		if _, err := e.store.CreateUser(ctx, name, "pw", false); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []string{
		`DELETE FROM user_library`,
		`INSERT INTO user_library (user_id, library_id) SELECT user.id, l.id FROM user, library l WHERE username = '` + admin + `'`,
		`INSERT INTO user_library (user_id, library_id) SELECT id, 1 FROM user WHERE username IN ('` + member + `', 'Bea')`,
		`INSERT INTO user_library (user_id, library_id) SELECT id, ` + two + ` FROM user WHERE username IN ('alma', 'Bea')`,
		`UPDATE song SET library_id = ` + two + ` WHERE id = '` + second + `'`,
		`UPDATE song SET library_id = ` + three + ` WHERE id = '` + third + `'`,
	} {
		if _, err := e.store.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.store.ReplaceDuplicates(ctx, []store.DuplicateGroup{{ID: "three", Kind: "tags", Suggested: other,
		SongIDs: []string{other, second, third}}}, store.DuplicateScope{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	_, list := e.do("GET", "/duplicates", as, "")
	want := map[string][]any{
		other:  {"alma"},
		second: {member},
		// Bea twice over, from both libraries; in name order, case aside.
		third: {"alma", "Bea", member},
	}
	groups, _ := list["groups"].([]any)
	if len(groups) != 1 {
		t.Fatalf("%v", list)
	}
	for _, c := range groups[0].(map[string]any)["songs"].([]any) {
		copy := c.(map[string]any)
		if got := copy["losingIfKept"].([]any); !slices.Equal(got, want[copy["id"].(string)]) {
			t.Errorf("%s kept: %v, want %v", copy["path"], got, want[copy["id"].(string)])
		}
	}
}

func TestAStepWithHiddenDuplicatesTakesAnotherSearch(t *testing.T) {
	e := newEnv(t)
	as := credentials(admin, adminPw)
	_, first := e.duplicatePair()
	second := e.songID(e.song("E-" + store.NewID() + "/c.mp3"))
	third := e.songID(e.song("F-" + store.NewID() + "/c.mp3"))
	if _, err := e.store.DB().Exec(`UPDATE song SET library_id = ` + e.throwawayLibrary() + ` WHERE id = '` + third + `'`); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		songs  []string
		hidden bool
	}{{[]string{first, second, third}, true}, {[]string{first, third}, false}} {
		if err := e.store.ReplaceDuplicates(t.Context(), []store.DuplicateGroup{{ID: "g", Kind: "tags", Suggested: first, SongIDs: c.songs}},
			store.DuplicateScope{}, time.Now()); err != nil {
			t.Fatal(err)
		}
		_, list := e.do("GET", "/duplicates", as, "")
		step := e.steps("GET", "", "")["duplicates"].(map[string]any)
		if list["hidden"] != c.hidden || step["searched"] != !c.hidden {
			t.Errorf("%d songs: hidden %v, searched %v", len(c.songs), list["hidden"], step["searched"])
		}
	}
}
