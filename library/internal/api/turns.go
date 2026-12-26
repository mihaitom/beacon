package api

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/tagging"
)

// Changes somebody asked for wait here while a scan, a measuring, a
// duplicate search or another change is at the files, in the order they
// were asked for (docs/plans/waiting-for-a-turn.md). The locks stay what
// they are: this only tries them again.

// turnPause is how often the first in line tries.
const turnPause = 250 * time.Millisecond

// What a call can wait for.
const (
	waitScan       = "scan"
	waitMeasure    = "measure"
	waitDuplicates = "duplicates"
	waitChange     = "change"
)

// Waiting says what a call waits for, and how far that is where it is known.
type Waiting struct {
	For   string `json:"for"`
	Done  int    `json:"done"`
	Total int    `json:"total"`
	// Ahead is how many others are before it.
	Ahead int `json:"ahead"`
}

type turns struct {
	mu   sync.Mutex
	line []*turn
	// last is what was in the way last, for the moment between its end and
	// the next try.
	last string
}

// turn is a place in line.
type turn struct {
	// begun: let in, and planning. It keeps its place until that is done.
	begun atomic.Bool
}

// take tries until it is not refused as busy, or ctx ends.
func (t *turns) take(ctx context.Context, me *turn, busy func(error) bool, try func() error) error {
	t.mu.Lock()
	t.line = append(t.line, me)
	t.mu.Unlock()
	defer t.leave(me)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if t.ahead(me) == 0 {
			if err := try(); !busy(err) {
				return err
			}
			me.begun.Store(false)
		}
		select {
		case <-ctx.Done():
		case <-time.After(turnPause):
		}
	}
}

func (t *turns) leave(me *turn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.line = slices.DeleteFunc(t.line, func(one *turn) bool { return one == me })
}

// ahead is how many are before it, -1 when it is not in line any more.
func (t *turns) ahead(me *turn) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Index(t.line, me)
}

func (t *turns) anyone() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.line) > 0
}

// inTurn is patiently for a change to songs or their files: it waits for
// its turn, which is when lock lets it in. A caller that does not name the
// call cannot ask again, and is refused as busy.
//
// do may be tried many times and must change nothing before guard lets it
// in. What it is about it looks up in there: it can have changed since it was
// asked for. From then on it runs in the service's context, and is finished.
func (s *Server) inTurn(r *http.Request, lock tagging.Guard, refusal func(error) error,
	do func(asked context.Context, guard tagging.Guard) (any, error),
) (any, error) {
	refused := func(err error) (any, error) { return nil, refusal(err) }
	if r.URL.Query().Get("call") == "" {
		answer, err := do(s.ctx, lock)
		if err != nil {
			return refused(err)
		}
		return answer, nil
	}
	return s.patiently(r, func(asked context.Context) (any, error) {
		me := patientJobOf(asked).line()
		guard := func(f func() error) error {
			return lock(func() error {
				if err := asked.Err(); err != nil {
					return err
				}
				me.begun.Store(true)
				return f()
			})
		}
		var answer any
		err := s.turns.take(asked, me, isInTheWay, func() (err error) {
			answer, err = do(asked, guard)
			return err
		})
		if err != nil {
			return refused(err)
		}
		return answer, nil
	})
}

// isInTheWay is a refusal that is over by itself.
func isInTheWay(err error) bool { return isBusy(err) || errors.Is(err, tagging.ErrRunning) }

// runGuard is tagGuard for a run over many albums: whoever waits for a
// single change goes first.
func (s *Server) runGuard(f func() error) error { return s.behindClicks(s.tagGuard, f) }

// ImportGuard is the same for the import, which replaces songs as the
// duplicates job does, deciding itself.
func (s *Server) ImportGuard(f func() error) error { return s.behindClicks(s.fileGuard, f) }

func (s *Server) behindClicks(lock tagging.Guard, f func() error) error {
	if s.turns.anyone() {
		return scanner.ErrBusy
	}
	return lock(f)
}

// waiting is what a call in line waits for, nil once it is through.
func (s *Server) waiting(me *turn) *Waiting {
	ahead := s.turns.ahead(me)
	if ahead < 0 || me.begun.Load() {
		return nil
	}
	out := &Waiting{Ahead: ahead}
	if s.duplicates != nil {
		if st := s.duplicates.Status(); st.Running {
			out.For, out.Done, out.Total = waitDuplicates, st.Done, st.Total
		}
	}
	if out.For == "" {
		switch {
		case s.measure.Status().AtFiles:
			// Without how far it is: it lets go after the song it is at.
			out.For = waitMeasure
		case s.changing.Load() > 0:
			out.For = waitChange
		case s.setup.Scanning != nil && s.setup.Scanning():
			out.For = waitScan
		}
	}
	out.For = s.turns.reason(out.For)
	return out
}

// reason is now, or what it was last when nothing is in the way any more.
func (t *turns) reason(now string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if now != "" {
		t.last = now
	}
	return cmp.Or(now, t.last, waitChange)
}
