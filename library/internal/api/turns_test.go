package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"os/exec"
	"path/filepath"
)

func TestTurnsAreTakenInTheOrderTheyWereAskedFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var line turns
		var free atomic.Bool
		order := []string{}
		ask := func(ctx context.Context, name string) chan error {
			done := make(chan error, 1)
			go func() {
				done <- line.take(ctx, &turn{}, isInTheWay, func() error {
					if !free.Load() {
						return scanner.ErrBusy
					}
					order = append(order, name)
					return nil
				})
			}()
			synctest.Wait()
			return done
		}
		a := ask(t.Context(), "a")
		ctx, stop := context.WithCancel(t.Context())
		b, c := ask(ctx, "b"), ask(t.Context(), "c")
		time.Sleep(time.Hour)
		stop()
		if err := <-b; !errors.Is(err, context.Canceled) {
			t.Errorf("called off: %v", err)
		}
		free.Store(true)
		if err := errors.Join(<-a, <-c); err != nil || !slices.Equal(order, []string{"a", "c"}) {
			t.Errorf("%v, %v", order, err)
		}
		if line.anyone() {
			t.Error("somebody is left in line")
		}
	})
}

func TestARefusalThatStaysIsNotTriedAgain(t *testing.T) {
	var line turns
	tries, no := 0, errors.New("no")
	if err := line.take(t.Context(), &turn{}, isInTheWay, func() error { tries++; return no }); err != no || tries != 1 || line.anyone() {
		t.Errorf("%v after %d tries", err, tries)
	}
}

func TestAPanicFreesTheLine(t *testing.T) {
	var line turns
	func() {
		defer func() { _ = recover() }()
		_ = line.take(t.Context(), &turn{}, isInTheWay, func() error { panic("x") })
	}()
	if line.anyone() {
		t.Error("the line is stuck")
	}
}

// asked repeats a named call until it is through, as the app does, and
// answers what it was told to wait for.
func (e *env) asked(path, body string, waits func(map[string]any)) (int, map[string]any) {
	e.t.Helper()
	for range 60 {
		code, out := e.do("POST", path, credentials(admin, adminPw), body)
		if _, pending := out["pending"]; code != http.StatusOK || !pending {
			return code, out
		}
		if w, ok := out["waiting"].(map[string]any); ok {
			waits(w)
		}
	}
	e.t.Fatal("never through")
	return 0, nil
}

func TestASaveWaitsForTheScan(t *testing.T) {
	e := newEnv(t)
	body := e.tagBody("Waited")
	e.busy.Store(true)
	told := []any{}
	code, out := e.asked("/tagging/save?call=a", body, func(w map[string]any) {
		told = append(told, w["for"])
		if title := e.text(`SELECT title FROM song WHERE path = 'A/1.mp3'`); title == "Waited" {
			t.Error("written while the scan ran")
		}
		e.busy.Store(false)
	})
	if code != http.StatusOK || out["id"] == "" || len(told) == 0 || told[0] != waitScan {
		t.Fatalf("%d %v, told %v", code, out, told)
	}
	e.tagsSettled()
	if title := e.text(`SELECT title FROM song WHERE path = 'A/1.mp3'`); title != "Waited" {
		t.Errorf("the title is %q", title)
	}
}

func TestAWaitingSaveIsCalledOff(t *testing.T) {
	e := newEnv(t)
	body := e.tagBody("Never")
	e.busy.Store(true)
	code, out := e.asked("/tagging/save?call=a", body, func(map[string]any) {
		e.do("DELETE", "/tagging/calls/a", credentials(admin, adminPw), "")
	})
	if code != http.StatusConflict || out["error"] != KeyCancelled {
		t.Errorf("%d %v", code, out)
	}
	e.busy.Store(false)
	if e.own.turns.anyone() || e.text(`SELECT COUNT(*) FROM tag_change`) != "0" {
		t.Error("it is not over")
	}
}

// What it was asked about may have changed by the time it begins.
func TestAWaitingSaveLooksAgainWhenItBegins(t *testing.T) {
	e := newEnv(t)
	first, second := e.tagBody("First"), e.tagBody("Second")
	e.busy.Store(true)
	code, out := e.asked("/tagging/save?call=b", second, func(map[string]any) {
		if !e.busy.Load() {
			return
		}
		e.busy.Store(false)
		// Unnamed, it does not line up.
		for range 100 {
			if code, _ := e.do("POST", "/tagging/save", credentials(admin, adminPw), first); code == http.StatusOK {
				return
			}
			time.Sleep(time.Millisecond)
		}
	})
	if code != http.StatusConflict || out["error"] != "changed" {
		t.Errorf("%d %v", code, out)
	}
}

func TestRenamingAndUndoingWaitToo(t *testing.T) {
	e := newEnv(t)
	id := e.savedTags("Waited")
	for path, body := range map[string]string{
		"/tagging/changes/" + id + "/undo?call=u": `{"confirm": ["split", "merge"]}`,
		"/tagging/paths/rename?call=r":            strings.Replace(e.pathsBody(), "{", `{"token": "old", "name": "x", `, 1),
	} {
		e.busy.Store(true)
		waited := false
		code, out := e.asked(path, body, func(map[string]any) { waited = true; e.busy.Store(false) })
		if !waited || out["error"] == KeyBusy {
			t.Errorf("%s: %d %v, waited %v", path, code, out, waited)
		}
		e.busy.Store(false)
		e.tagsSettled()
	}
}

func TestWhatACallWaitsForIsNamed(t *testing.T) {
	e := newEnv(t)
	first, me := &turn{}, &turn{}
	e.own.turns.line = []*turn{first, me}
	if err := e.own.decide(func() error {
		if w := e.own.waiting(me); w == nil || w.For != waitChange || w.Ahead != 1 {
			t.Errorf("beside a change: %+v", w)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.busy.Store(true)
	if w := e.own.waiting(first); w == nil || w.For != waitScan || w.Ahead != 0 {
		t.Errorf("beside a scan: %+v", w)
	}
	e.busy.Store(false)
	if w := e.own.waiting(first); w.For != waitScan {
		t.Errorf("just after it, before the next try: %+v", w)
	}
	e.whileMeasuring(func() {
		if w := e.own.waiting(first); w.For != waitMeasure {
			t.Errorf("beside an album being measured: %+v", w)
		}
	})
}

func TestARunLetsAClickGoFirst(t *testing.T) {
	e := newEnv(t)
	ran := false
	run := func() error { return e.own.runGuard(func() error { ran = true; return nil }) }
	me := &turn{}
	e.own.turns.line = []*turn{me}
	if err := run(); !isBusy(err) || ran {
		t.Errorf("beside somebody waiting: %v, ran %v", err, ran)
	}
	e.own.turns.leave(me)
	if err := run(); err != nil || !ran {
		t.Errorf("with nobody waiting: %v, ran %v", err, ran)
	}
}

// Called off while the files are looked at: too early to be too late.
func TestASaveCalledOffWhileItIsPlannedWritesNothing(t *testing.T) {
	e := newEnv(t)
	body, whileIdle := e.tagBody("Never"), e.own.setup.WhileIdle
	e.own.setup.WhileIdle = func(f func() error) error {
		return whileIdle(func() error {
			e.do("DELETE", "/tagging/calls/a", credentials(admin, adminPw), "")
			return f()
		})
	}
	code, out := e.asked("/tagging/save?call=a", body, func(map[string]any) {})
	if code != http.StatusConflict || out["error"] != KeyCancelled || e.text(`SELECT COUNT(*) FROM tag_change`) != "0" {
		t.Errorf("%d %v", code, out)
	}
}

// Or it would be shown as waiting while it is planned, which can take long.
func TestACallSaysSoonThatItDoesNotWaitAnyMore(t *testing.T) {
	e := newEnv(t)
	planned := make(chan struct{})
	ask := func() Pending {
		t.Helper()
		got, err := e.own.inTurn(httptest.NewRequest("POST", "/x?call=a", nil), e.own.tagGuard, tagRefusal, func(_ context.Context, guard tagging.Guard) (any, error) {
			return "done", guard(func() error { <-planned; return nil })
		})
		if err != nil {
			t.Fatal(err)
		}
		return got.(Pending)
	}
	e.busy.Store(true)
	if got := ask(); got.Waiting == nil {
		t.Fatalf("it does not say that it waits: %+v", got)
	}
	e.busy.Store(false)
	begun := time.Now()
	if got := ask(); got.Waiting != nil || time.Since(begun) > 5*time.Second {
		t.Errorf("%+v after %v", got, time.Since(begun))
	}
	close(planned)
}

// whileMeasuring runs f while a song is being measured.
func (e *env) whileMeasuring(f func()) {
	e.t.Helper()
	dir := e.t.TempDir()
	hold, begun := filepath.Join(dir, "hold"), filepath.Join(dir, "begun")
	real, err := exec.LookPath("ffmpeg")
	if err != nil {
		e.t.Fatal(err)
	}
	script := "#!/bin/sh\n: > '" + begun + "'\nwhile [ -e '" + hold + "' ]; do sleep 0.02; done\nexec '" + real + "' \"$@\"\n"
	if err := errors.Join(os.WriteFile(hold, nil, 0o644), os.WriteFile(filepath.Join(dir, "ffmpeg"), []byte(script), 0o755)); err != nil {
		e.t.Fatal(err)
	}
	e.t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if code, out := e.do("POST", "/measure", credentials(admin, adminPw), `{"loudness": true, "overwrite": true}`); code != http.StatusOK {
		e.t.Fatalf("%d %v", code, out)
	}
	// Not AtFiles: that is also set for a moment before the first song, while
	// the run clears up what a crash left.
	for {
		if _, err := os.Stat(begun); err == nil {
			break
		}
		if !e.own.measure.Status().Running {
			e.t.Fatal("the measuring ended before its first song")
		}
		time.Sleep(time.Millisecond)
	}
	f()
	if err := os.Remove(hold); err != nil {
		e.t.Fatal(err)
	}
	for e.own.measure.Status().Running {
		time.Sleep(5 * time.Millisecond)
	}
}

// Everything that waits: refused as it always was when the call has no name,
// through once nothing is in the way when it has one.
func TestEveryChangeToTheFilesWaits(t *testing.T) {
	for name, set := range map[string]func(e *env) (method, path, body string){
		"delete": func(e *env) (string, string, string) {
			return "POST", "/songs/delete", `{"songs": ["` + e.songID(filepath.Join(e.root, "A/1.mp3")) + `"]}`
		},
		"restore": func(e *env) (string, string, string) {
			id := e.songID(filepath.Join(e.root, "A/1.mp3"))
			e.do("POST", "/songs/delete", credentials(admin, adminPw), `{"songs": ["`+id+`"]}`)
			return "POST", "/deleted/" + id + "/restore", ""
		},
		"empty": func(*env) (string, string, string) { return "POST", "/deleted/empty", "" },
		"missing": func(*env) (string, string, string) {
			return "POST", "/missing/remove", `{"all": true}`
		},
		"resolve": func(e *env) (string, string, string) {
			group, keep := e.duplicatePair()
			return "POST", "/duplicates/" + group + "/resolve", `{"keep": "` + keep + `"}`
		},
		"library": func(e *env) (string, string, string) {
			return "DELETE", "/libraries/" + e.musicLibrary(), ""
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			as := credentials(admin, adminPw)
			method, path, body := set(e)
			e.busy.Store(true)
			if code, out := e.do(method, path, as, body); code != http.StatusConflict || out["error"] != KeyBusy {
				t.Errorf("unnamed: %d %v", code, out)
			}
			code, out := e.do(method, path+"?call=a", as, body)
			if w, _ := out["waiting"].(map[string]any); code != http.StatusOK || w["for"] != waitScan {
				t.Fatalf("named: %d %v", code, out)
			}
			e.busy.Store(false)
			code, out = e.do(method, path+"?call=a", as, body)
			if _, pending := out["pending"]; code != http.StatusOK || pending {
				t.Fatalf("free again: %d %v", code, out)
			}
			// The same call again changes nothing more, and has the same answer.
			if again, same := e.do(method, path+"?call=a", as, body); again != code || !reflect.DeepEqual(same, out) {
				t.Errorf("asked again: %d %v, not %v", again, same, out)
			}
		})
	}
}

// waited runs meanwhile while a call waits, and answers how it ended.
func (e *env) waited(path, body string, meanwhile func()) (int, map[string]any) {
	e.t.Helper()
	e.busy.Store(true)
	return e.asked(path, body, func(map[string]any) {
		if e.busy.Load() {
			meanwhile()
			e.busy.Store(false)
		}
	})
}

func TestADeletedAlbumIsTheOneThatWasAskedAbout(t *testing.T) {
	e := newEnv(t)
	album := e.text(`SELECT album_id FROM song WHERE path = 'A/1.mp3'`)
	other := e.songID(e.song("A/2.mp3"))
	if err := e.scan(); err != nil {
		t.Fatal(err)
	}
	db := e.store.DB()
	db.Exec(`UPDATE song SET album_id = 'elsewhere' WHERE id = ?`, other)
	code, out := e.waited("/songs/delete?call=a", `{"albums": ["`+album+`"]}`, func() {
		// One song comes into the album, and the other gets a new name.
		if _, err := db.Exec(`UPDATE song SET album_id = ? WHERE id = ?`, album, other); err != nil {
			t.Error(err)
		}
		if err := os.Rename(filepath.Join(e.root, "A", "1.mp3"), filepath.Join(e.root, "A", "new.mp3")); err != nil {
			t.Error(err)
		}
		if _, err := db.Exec(`UPDATE song SET path = 'A/new.mp3' WHERE path = 'A/1.mp3'`); err != nil {
			t.Error(err)
		}
	})
	if code != http.StatusOK || out["songs"] != float64(1) || out["files"] != float64(1) {
		t.Fatalf("%d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(e.root, "A", "new.mp3")); err == nil {
		t.Error("the renamed song is still there")
	}
	if _, err := os.Stat(filepath.Join(e.root, "A", "2.mp3")); err != nil {
		t.Errorf("the song that came later: %v", err)
	}
}

// A share that dropped off during the scan takes every song with it.
func TestSongsMissedWhileItWaitsAreNotRemoved(t *testing.T) {
	e := newEnv(t)
	id := e.songID(filepath.Join(e.root, "A/1.mp3"))
	db := e.store.DB()
	code, out := e.waited("/missing/remove?call=a", `{"all": true}`, func() {
		if _, err := db.Exec(`UPDATE song SET missing = 1, missing_since = 1 WHERE id = ?`, id); err != nil {
			t.Error(err)
		}
	})
	if code != http.StatusOK || out["removed"] != float64(0) || e.text(`SELECT count(*) FROM song WHERE id = '`+id+`'`) != "1" {
		t.Fatalf("%d %v", code, out)
	}
	if code, out := e.do("POST", "/missing/remove", credentials(admin, adminPw), `{"all": true}`); code != http.StatusOK || out["removed"] != float64(1) {
		t.Errorf("asked for now: %d %v", code, out)
	}
}

func TestWhatIsDeletedWhileEmptyingWaitsStaysInTheTrash(t *testing.T) {
	e := newEnv(t)
	id := e.songID(filepath.Join(e.root, "A/1.mp3"))
	if code, out := e.do("POST", "/songs/delete", credentials(admin, adminPw), `{"songs": ["`+id+`"]}`); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	code, out := e.waited("/deleted/empty?call=a", "", func() {
		later := time.Now().Add(time.Minute).Unix()
		if _, err := e.store.DB().Exec(`UPDATE trash_file SET moved_at = ?`, later); err != nil {
			t.Error(err)
		}
	})
	if code != http.StatusOK || out["files"] != float64(0) {
		t.Errorf("%d %v", code, out)
	}
}

func TestADeletionGetsInBetweenTwoSongsBeingMeasured(t *testing.T) {
	e := newEnv(t)
	id := e.songID(e.song("B/2.mp3"))
	if err := e.scan(); err != nil {
		t.Fatal(err)
	}
	var code int
	var out map[string]any
	done := make(chan struct{})
	e.whileMeasuring(func() {
		path := "/songs/delete"
		body := `{"songs": ["` + id + `"]}`
		if code, out := e.do("POST", path, credentials(admin, adminPw), body); code != http.StatusConflict || out["error"] != KeyBusy {
			t.Errorf("unnamed, during a song: %d %v", code, out)
		}
		go func() {
			defer close(done)
			code, out = e.asked(path+"?call=a", body, func(map[string]any) {})
		}()
	})
	<-done
	if code != http.StatusOK || out["songs"] != float64(1) {
		t.Errorf("%d %v", code, out)
	}
}

func TestTheImportLetsAClickGoFirst(t *testing.T) {
	e := newEnv(t)
	me := &turn{}
	e.own.turns.line = []*turn{me}
	run := func() error { return e.own.ImportGuard(func() error { return nil }) }
	if err := run(); !isBusy(err) {
		t.Errorf("beside somebody waiting: %v", err)
	}
	e.own.turns.leave(me)
	if err := run(); err != nil {
		t.Errorf("with nobody waiting: %v", err)
	}
}

// A computer that slept asks on for a call given up long ago, or for one a
// restart forgot: begun anew, it would be about other songs.
func TestAForgottenChangeIsNotBegunAnew(t *testing.T) {
	e := newEnv(t)
	id := e.songID(filepath.Join(e.root, "A/1.mp3"))
	if _, err := e.store.DB().Exec(`UPDATE song SET missing = 1, missing_since = 1 WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	ask := func(query string) (int, map[string]any) {
		return e.do("POST", "/missing/remove?"+query, credentials(admin, adminPw), `{"all": true}`)
	}
	e.own.begun = time.Now().Add(-time.Hour)
	if code, out := ask("call=a&age=80000"); code != http.StatusConflict || out["error"] != KeyCallLost {
		t.Errorf("given up: %d %v", code, out)
	}
	e.own.begun = time.Now().Add(-10 * time.Second)
	if code, out := ask("call=b&age=20000"); code != http.StatusConflict || out["error"] != KeyCallLost {
		t.Errorf("after a restart: %d %v", code, out)
	}
	if e.text(`SELECT count(*) FROM song WHERE id = '`+id+`'`) != "1" {
		t.Fatal("removed all the same")
	}
	// Only the way here was broken: it is known never to have begun.
	e.own.begun = time.Now().Add(-time.Hour)
	if code, out := ask("call=c&age=3000"); code != http.StatusOK || out["removed"] != float64(1) {
		t.Errorf("never got here: %d %v", code, out)
	}
}

func TestOnlyWhatWasAgreedToGoes(t *testing.T) {
	e := newEnv(t)
	first, second := e.songID(filepath.Join(e.root, "A/1.mp3")), e.songID(e.song("B/2.mp3"))
	if err := e.scan(); err != nil {
		t.Fatal(err)
	}
	miss := func(id string) {
		t.Helper()
		if _, err := e.store.DB().Exec(`UPDATE song SET missing = 1, missing_since = 1 WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
	}
	post := func(path, body string) (int, map[string]any) {
		return e.do("POST", path, credentials(admin, adminPw), body)
	}

	if _, err := e.store.DB().Exec(`UPDATE song SET album_id = 'elsewhere' WHERE id = ?`, second); err != nil {
		t.Fatal(err)
	}
	albums := `"albums": ["` + e.text(`SELECT album_id FROM song WHERE id = '`+first+`'`) + `"]`
	_, preview := post("/songs/delete/preview", "{"+albums+"}")
	if _, err := e.store.DB().Exec(`UPDATE song SET album_id = (SELECT album_id FROM song WHERE id = ?) WHERE id = ?`, first, second); err != nil {
		t.Fatal(err)
	}
	for _, call := range []string{"", "?call=a"} {
		code, out := post("/songs/delete"+call, `{`+albums+`, "state": "`+preview["state"].(string)+`"}`)
		if code != http.StatusConflict || out["error"] != KeyListChanged {
			t.Errorf("an album with another song: %d %v", code, out)
		}
	}

	miss(first)
	list := func() string {
		_, out := e.do("GET", "/missing", credentials(admin, adminPw), "")
		return out["state"].(string)
	}
	seen := list()
	miss(second)
	if code, out := post("/missing/remove?call=b", `{"all": true, "state": "`+seen+`"}`); code != http.StatusConflict || out["error"] != KeyListChanged {
		t.Errorf("more are missing: %d %v", code, out)
	}
	// What is missed while it waits changes nothing about what was agreed to.
	if code, out := e.waited("/missing/remove?call=c", `{"all": true, "state": "`+list()+`"}`, func() {
		if _, err := e.store.DB().Exec(`UPDATE song SET missing = 0 WHERE id = ?`, first); err != nil {
			t.Error(err)
		}
	}); code != http.StatusOK || out["removed"] != float64(1) {
		t.Errorf("%d %v", code, out)
	}
}
