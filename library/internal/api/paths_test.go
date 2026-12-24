package api

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mihaitom/beacon/library/internal/naming"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

func (e *env) musicLibrary() string {
	e.t.Helper()
	var id int64
	if err := e.store.DB().QueryRow(`SELECT id FROM library WHERE path = ?`, e.root).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return strconv.FormatInt(id, 10)
}

// pathsBody asks for a renaming that has something to do: a new song, whose
// album is asked for.
func (e *env) pathsBody() string {
	e.t.Helper()
	e.tagsSettled()
	album := "P" + store.NewID()
	testmusic.Write(e.t, e.root, "in/"+album+".mp3", testmusic.Song("a", "P", album, 1))
	if err := e.scan(); err != nil {
		e.t.Fatal(err)
	}
	var id string
	if err := e.store.DB().QueryRow(`SELECT album_id FROM song WHERE album = ?`, album).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	albums := `"albums": ["` + id + `"]`
	_, plan := e.do("POST", "/tagging/paths/preview", credentials(admin, adminPw), "{"+albums+"}")
	return `{"name": "x", ` + albums + `, "token": "` + plan["token"].(string) + `"}`
}

func TestALibrarysPatternIsCheckedAndKept(t *testing.T) {
	e := newEnv(t)
	path := "/libraries/" + e.musicLibrary()
	set := func(body string) (int, map[string]any) {
		return e.do("PATCH", path, credentials(admin, adminPw), body)
	}
	if _, out := set(`{}`); out["pattern"] != naming.Default {
		t.Errorf("at first %v", out)
	}
	if code, out := set(`{"pattern": "{artist}/{titel}"}`); code != http.StatusBadRequest || out["error"] != KeyPattern || out["detail"] != "unknown titel" {
		t.Errorf("%d %v", code, out)
	}
	if code, out := set(`{"pattern": " {artist}/{title} "}`); code != http.StatusOK || out["pattern"] != "{artist}/{title}" {
		t.Errorf("%d %v", code, out)
	}
	if _, out := set(`{"name": "New"}`); out["pattern"] != "{artist}/{title}" {
		t.Errorf("after a new name %v", out)
	}
	if _, out := set(`{"pattern": ""}`); out["pattern"] != naming.Default {
		t.Errorf("back %v", out)
	}
}

func TestTheExamplesTellTheValuesApart(t *testing.T) {
	e := newEnv(t)
	ask := func(pattern string) (int, map[string]any) {
		return e.do("POST", "/tagging/paths/example", credentials(admin, adminPw), `{"pattern": "`+pattern+`"}`)
	}
	made := map[string]string{}
	for _, name := range []string{"mainartist", "albumartist", "artist", "year", "originalyear"} {
		code, out := ask("{" + name + "}/{title}")
		if code != http.StatusOK {
			t.Fatalf("%s: %d %v", name, code, out)
		}
		paths := fmt.Sprint(out["examples"])
		if other, is := made[paths]; is {
			t.Errorf("%s looks like %s: %s", name, other, paths)
		}
		made[paths] = name
	}
	// An optional part is there for one and not for another.
	_, out := ask("[{disc}-]{track} {title}")
	if got := fmt.Sprint(out["examples"]); got != "[1-01 No Church in the Wild.flac 2-06 Comfortably Numb.flac 03 Jungle Boogie.mp3]" {
		t.Error(got)
	}
	for name, value := range out["values"].(map[string]any) {
		if value == "" {
			t.Errorf("nothing for %s", name)
		}
	}
	if code, out := ask("{title"); code != http.StatusBadRequest || out["error"] != KeyPattern {
		t.Errorf("%d %v", code, out)
	}
}

func TestRenamingShownThenDone(t *testing.T) {
	e := newEnv(t)
	body := e.pathsBody()
	code, out := e.do("POST", "/tagging/paths/rename", credentials(admin, adminPw), body)
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	e.tagsSettled()
	_, change := e.do("GET", "/tagging/changes/"+out["id"].(string), credentials(admin, adminPw), "")
	if change["what"] != "paths" || change["state"] != "done" || change["undoable"] != true {
		t.Errorf("%v", change)
	}
	_, listed := e.do("GET", "/tagging/changes/"+out["id"].(string)+"/files", credentials(admin, adminPw), "")
	file := listed["files"].([]any)[0].(map[string]any)
	to, _ := file["toPath"].(string)
	if !strings.HasPrefix(to, "P/") {
		t.Errorf("%v", file)
	}
	if _, err := os.Stat(filepath.Join(e.root, to)); err != nil {
		t.Error(err)
	}
	// The same once more: nothing is left to do, and it is not that plan.
	if code, out := e.do("POST", "/tagging/paths/rename", credentials(admin, adminPw), body); code != http.StatusConflict || out["error"] != "changed" {
		t.Errorf("%d %v", code, out)
	}
	for _, both := range []string{`{}`, `{"library": 1, "albums": ["x"]}`} {
		if code, _ := e.do("POST", "/tagging/paths/preview", credentials(admin, adminPw), both); code != http.StatusBadRequest {
			t.Errorf("%s: %d", both, code)
		}
	}
}

func TestALargePlanIsSummedUpAndListedInPages(t *testing.T) {
	e := newEnv(t)
	plan := tagging.PathPlan{Token: "large", Right: 4}
	for i := range 60 {
		d := fmt.Sprintf("in/%02d", i/2)
		to := fmt.Sprintf("X/%02d", i/2)
		if i < 10 {
			to = d
		}
		plan.Moves = append(plan.Moves, tagging.FileMove{SongID: "s", From: fmt.Sprintf("%s/%d", d, i), To: fmt.Sprintf("%s/n%d", to, i)})
	}
	plan.Moves = append(plan.Moves, tagging.FileMove{From: "in/00/cover.jpg", To: "X/00/cover.jpg"})
	for i := range 55 {
		plan.Stays = append(plan.Stays, tagging.Stays{Path: fmt.Sprint(i), Reason: []string{"missing", "taken"}[min(i/50, 1)]})
	}
	got := pathsShownOf(plan)
	if got["songs"] != 60 || got["renamed"] != 10 || got["folders"] != 25 || got["moveCount"] != 61 {
		t.Errorf("%v", got)
	}
	if !slices.Equal(got["reasons"].([]PathsReason), []PathsReason{{"missing", 50}, {"taken", 5}}) || len(got["stays"].([]PathStays)) != 0 {
		t.Errorf("%v %v", got["reasons"], got["stays"])
	}
	// Three folders from all over it, each in full.
	from := []string{}
	for _, m := range got["moves"].([]PathMove) {
		from = append(from, m.From)
	}
	if want := []string{"in/00/0", "in/00/1", "in/00/cover.jpg", "in/10/20", "in/10/21", "in/20/40", "in/20/41"}; !slices.Equal(from, want) {
		t.Errorf("examples %v, want %v", from, want)
	}

	name := e.own.plans.keep(plan)
	ask := func(query string) (int, map[string]any) {
		return e.do("GET", "/tagging/paths/plans/"+query, credentials(admin, adminPw), "")
	}
	if _, out := ask(name + "?offset=59&limit=10"); len(out["moves"].([]any)) != 2 {
		t.Errorf("%v", out)
	}
	if _, out := ask(name + "?reason=taken&offset=1&limit=2"); len(out["stays"].([]any)) != 2 || out["stays"].([]any)[0].(map[string]any)["path"] != "51" {
		t.Errorf("%v", out)
	}
	if code, out := ask("other"); code != http.StatusConflict || out["error"] != "changed" {
		t.Errorf("%d %v", code, out)
	}
}

func TestFilesLeftBehindAreShownWhenOnlyTheyMove(t *testing.T) {
	plan := tagging.PathPlan{}
	for i := range 60 {
		plan.Moves = append(plan.Moves, tagging.FileMove{From: fmt.Sprintf("a/%d.jpg", i), To: fmt.Sprintf("b/%d.jpg", i)})
	}
	if got := pathsShownOf(plan); len(got["moves"].([]PathMove)) != pathsOfFolder || got["moveCount"] != 60 {
		t.Errorf("%v", got)
	}
}

func TestFilesNotShownAreCountedWhereTheyAreAndGo(t *testing.T) {
	plan := tagging.PathPlan{}
	for i := range 60 {
		to := "X"
		if i >= 40 {
			to = "Y" // none of these is among the first
		}
		plan.Moves = append(plan.Moves, tagging.FileMove{SongID: "s", From: fmt.Sprintf("box/%d", i), To: fmt.Sprintf("%s/%d", to, i)})
	}
	got := pathsShownOf(plan)
	if from := got["moreFrom"].(map[string]int); len(from) != 1 || from["box"] != 60-pathsOfFolder {
		t.Errorf("from %v", from)
	}
	if to := got["moreTo"].(map[string]int); len(to) != 1 || to["X"] != 40-pathsOfFolder {
		t.Errorf("to %v", to)
	}
	plan.Moves = plan.Moves[:10]
	if got := pathsShownOf(plan); len(got["moreFrom"].(map[string]int)) != 0 {
		t.Errorf("all are shown: %v", got["moreFrom"])
	}
}

func TestAPreviewSaysWhichFoldersAreThere(t *testing.T) {
	e := newEnv(t)
	if _, err := e.store.DB().Exec(`UPDATE library SET path_pattern = 'Old/New/{title}'`); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(e.root, "Old"), 0o755)
	code, out := e.do("POST", "/tagging/paths/preview", credentials(admin, adminPw), `{"library": 1}`)
	if existing, _ := out["existing"].([]any); code != http.StatusOK || len(existing) != 1 || existing[0] != "Old" {
		t.Errorf("%d %v", code, out)
	}
}

func TestFoldersThatFitAreTheExamples(t *testing.T) {
	plan := tagging.PathPlan{}
	for i := range 60 {
		d := "large"
		if i >= 55 {
			d = "small"
		}
		plan.Moves = append(plan.Moves, tagging.FileMove{SongID: "s", From: fmt.Sprintf("%s/%d", d, i), To: fmt.Sprintf("X/%d", i)})
	}
	moves := pathsShownOf(plan)["moves"].([]PathMove)
	if len(moves) != 5 || moves[0].From != "small/55" {
		t.Errorf("%v", moves)
	}
}

func TestTheLastPlansAreKept(t *testing.T) {
	var p plans
	// None moves anything, so all have the same token.
	names := []string{}
	for i := range plansKept + 1 {
		names = append(names, p.keep(tagging.PathPlan{Stays: []tagging.Stays{{Path: fmt.Sprint(i)}}}))
	}
	if _, kept := p.get(names[0]); kept {
		t.Error("the oldest is still there")
	}
	for i, name := range names[1:] {
		if plan, kept := p.get(name); !kept || plan.Stays[0].Path != fmt.Sprint(i+1) {
			t.Errorf("%d: %v, %v", i+1, plan, kept)
		}
	}
	if got := page([]int{1, 2}, 5, 10); len(got) != 0 {
		t.Errorf("%v", got)
	}
}
