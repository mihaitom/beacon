package api

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
)

func TestACallThatTakesLongIsAskedAgain(t *testing.T) {
	s := &Server{ctx: t.Context(), patient: patient{wait: 20 * time.Millisecond}}
	ready := make(chan struct{})
	runs := 0
	ask := func(query string) (any, error) {
		return s.patiently(httptest.NewRequest("POST", "/x"+query, nil), func(context.Context) (any, error) {
			runs++
			<-ready
			return "done", nil
		})
	}
	first, err := ask("")
	still, ok := first.(Pending)
	if err != nil || !ok {
		t.Fatalf("%v, %v", first, err)
	}
	if again, _ := ask("?pending=" + still.Pending); again != first {
		t.Errorf("%v", again)
	}
	close(ready)
	if got, err := ask("?pending=" + still.Pending); got != "done" || err != nil || runs != 1 {
		t.Errorf("%v, %v after %d runs", got, err, runs)
	}
	// Answered once, or lost with a restart.
	if _, err := ask("?pending=" + still.Pending); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("%v", err)
	}
}
