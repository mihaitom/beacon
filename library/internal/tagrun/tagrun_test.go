package tagrun

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/tagging"
)

var errBusy = errors.New("busy")

// line is a turn that is let in once free, and a change that works then.
func line(free func() bool) (*Turn, func(tagging.Guard) (string, error)) {
	t := &Turn{Patience: time.Millisecond, Rules: Rules{
		Guard: func(f func() error) error {
			if !free() {
				return errBusy
			}
			return f()
		},
		Busy: func(err error) bool { return errors.Is(err, errBusy) },
	}}
	return t, func(guard tagging.Guard) (string, error) {
		if !free() {
			return "", errBusy
		}
		return "id", guard(func() error { return nil })
	}
}

func never() bool { return false }

func TestATurnIsWaitedForAndSaysSo(t *testing.T) {
	var turn *Turn
	tries, waited := 0, false
	turn, change := line(func() bool {
		held, _ := turn.State()
		waited = waited || held
		tries++
		return tries > 3
	})
	entered := false
	turn.Entered = func() {
		held, atFiles := turn.State()
		entered = atFiles && !held
	}
	if id, err := turn.Take(t.Context(), never, change); id != "id" || err != nil {
		t.Fatalf("%q, %v", id, err)
	}
	if !waited || !entered {
		t.Errorf("waited %v, entered %v", waited, entered)
	}
	if held, atFiles := turn.State(); held || atFiles {
		t.Errorf("afterwards: held %v, at the files %v", held, atFiles)
	}
}

func TestAWaitingTurnCanBeGivenUp(t *testing.T) {
	turn, change := line(never)
	turn.Patience = time.Hour
	over, stop := context.WithCancel(t.Context())
	stop()
	if _, err := turn.Take(over, never, change); !errors.Is(err, ErrHalted) {
		t.Errorf("its context over: %v", err)
	}
	if _, err := turn.Take(t.Context(), func() bool { return true }, change); !errors.Is(err, ErrHalted) {
		t.Errorf("halted: %v", err)
	}
	if held, _ := turn.State(); held {
		t.Error("still waiting")
	}
}

func TestARefusalIsNotWaitedOut(t *testing.T) {
	turn, _ := line(never)
	no := errors.New("no")
	if _, err := turn.Take(t.Context(), never, func(tagging.Guard) (string, error) { return "", no }); !errors.Is(err, no) {
		t.Errorf("%v", err)
	}
}

func TestAPageGetsWhatChangedOnlyIfItsStateIsKnown(t *testing.T) {
	r := Revision{Nonce: "a", N: 5}
	for page, want := range map[string]struct {
		after uint64
		all   bool
	}{
		r.String(): {5, false}, "a.3": {3, false},
		"": {0, true}, "a": {0, true}, "b.3": {0, true}, "a.6": {0, true}, "a.-1": {0, true}, "a.x": {0, true},
	} {
		if after, all := r.Since(page); after != want.after || all != want.all {
			t.Errorf("%q: %v, %v", page, after, all)
		}
	}
}
