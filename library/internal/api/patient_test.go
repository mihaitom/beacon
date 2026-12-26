package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type longCalls struct {
	s    *Server
	runs int
	do   func(context.Context) (any, error)
}

func newLongCalls(ctx context.Context) *longCalls {
	return &longCalls{s: &Server{ctx: ctx, log: slog.New(slog.DiscardHandler)}}
}

func (c *longCalls) ask(ctx context.Context, id string) (any, error) {
	r := httptest.NewRequestWithContext(ctx, "POST", "/x?call="+id, nil)
	return c.s.patiently(r, func(ctx context.Context) (any, error) {
		c.runs++
		return c.do(ctx)
	})
}

func (c *longCalls) cancel(id string) {
	r := httptest.NewRequest("DELETE", "/x", nil)
	r.SetPathValue("id", id)
	_, _ = c.s.callCancel(r, nil)
}

func isCancelled(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Key == KeyCancelled && e.Status == http.StatusConflict
}

func (c *longCalls) kept() int {
	c.s.patient.mu.Lock()
	defer c.s.patient.mu.Unlock()
	return len(c.s.patient.jobs)
}

// untilEnded works until its context ends.
func untilEnded(ctx context.Context) (any, error) {
	<-ctx.Done()
	return nil, errors.New("interrupted")
}

func TestACallThatTakesLongIsAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newLongCalls(t.Context())
		c.do = func(context.Context) (any, error) { time.Sleep(5 * time.Minute); return "done", nil }
		// Asked again and again it is not given up, however long it takes.
		asks := 0
		for {
			asks++
			got, err := c.ask(t.Context(), "a")
			if err != nil {
				t.Fatal(err)
			}
			if got == "done" {
				break
			}
			if got != (Pending{Pending: "a"}) {
				t.Fatalf("%v", got)
			}
		}
		// The answer can be lost on the way, and is there once more.
		if got, err := c.ask(t.Context(), "a"); got != "done" || err != nil || c.runs != 1 || asks < 10 {
			t.Errorf("%v, %v after %d runs, %d asks", got, err, c.runs, asks)
		}
		time.Sleep(patience + abandoned + time.Second)
		if c.kept() != 0 {
			t.Error("kept for good")
		}
	})
}

func TestACallWhoseConnectionBreaksGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newLongCalls(t.Context())
		c.do = func(context.Context) (any, error) { time.Sleep(10 * time.Second); return "done", nil }
		ctx, cut := context.WithTimeout(t.Context(), time.Second)
		defer cut()
		begun := time.Now()
		if _, err := c.ask(ctx, "a"); !errors.Is(err, context.DeadlineExceeded) || time.Since(begun) != time.Second {
			t.Errorf("%v after %v", err, time.Since(begun))
		}
		if got, err := c.ask(t.Context(), "a"); got != "done" || err != nil || c.runs != 1 {
			t.Errorf("%v, %v after %d runs", got, err, c.runs)
		}
	})
}

func TestACallNobodyAsksForIsGivenUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newLongCalls(t.Context())
		var ended atomic.Bool
		c.do = func(ctx context.Context) (any, error) { defer func() { ended.Store(true) }(); return untilEnded(ctx) }
		_, _ = c.ask(t.Context(), "a")
		time.Sleep(abandoned - time.Second)
		synctest.Wait()
		if ended.Load() {
			t.Error("given up too early")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if !ended.Load() || c.kept() != 0 {
			t.Errorf("ended %v, %d kept", ended.Load(), c.kept())
		}
	})
}

func TestACallIsCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newLongCalls(t.Context())
		c.do = untilEnded
		_, _ = c.ask(t.Context(), "a")
		c.cancel("a")
		if _, err := c.ask(t.Context(), "a"); !isCancelled(err) {
			t.Errorf("%v", err)
		}
		// Too late: what it did is what it answers.
		c.do = func(context.Context) (any, error) { return "done", nil }
		_, _ = c.ask(t.Context(), "b")
		c.cancel("b")
		if got, err := c.ask(t.Context(), "b"); got != "done" || err != nil {
			t.Errorf("%v, %v", got, err)
		}
		// Overtaken by its own cancelling.
		c.runs = 0
		c.cancel("c")
		if _, err := c.ask(t.Context(), "c"); !isCancelled(err) || c.runs != 0 {
			t.Errorf("%v after %d runs", err, c.runs)
		}
	})
}

func TestACallThatPanicsEndsOnlyItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newLongCalls(t.Context())
		c.do = func(context.Context) (any, error) { panic("x") }
		if got, err := c.ask(t.Context(), "a"); got != nil || err == nil {
			t.Errorf("%v, %v", got, err)
		}
	})
}
