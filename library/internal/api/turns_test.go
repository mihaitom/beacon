package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/tagging"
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
	if code, out := e.do("POST", "/measure", credentials(admin, adminPw), `{"loudness": true, "overwrite": true}`); code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	e.own.measure.Pause()
	if e.own.measure.Status().Running {
		if w := e.own.waiting(first); w.For != waitMeasure || w.Total == 0 && e.own.measure.Status().Albums > 0 {
			t.Errorf("beside a measuring: %+v", w)
		}
	}
	e.own.measure.Resume()
	e.waitIdle()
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
		got, err := e.own.inTurn(httptest.NewRequest("POST", "/x?call=a", nil), func(_ context.Context, guard tagging.Guard) (any, error) {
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
