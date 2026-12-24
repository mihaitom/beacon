package tagbulk

import (
	"fmt"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/tagging"
)

// shown is how many albums the library shows under names the run gave them.
func (e *env) shown() int {
	e.t.Helper()
	var n int
	if err := e.store.DB().QueryRow(`SELECT count(*) FROM album WHERE name LIKE 'New %' AND missing = 0`).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// many are n albums found under other names, waiting to be written.
func (e *env) many(n int) {
	e.t.Helper()
	for i := range n {
		name := fmt.Sprintf("A%02d", i)
		e.album(name, nil)
		e.mb.match[name] = says(fmt.Sprintf("00000000-0000-4000-8000-%012d", i), fields{"album": {"New " + name}})
	}
	e.scan()
	e.search()
}

func (e *env) queueAll(mode string) {
	e.t.Helper()
	var ids []string
	for _, a := range e.run().Albums {
		ids = append(ids, a.ID)
	}
	if err := e.job.Write(e.ctx, ids, mode); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) turn() {
	e.t.Helper()
	if !e.step() {
		e.t.Fatal("nothing to do")
	}
}

func TestTheLibraryIsRegroupedNowAndThenAndAtTheEnd(t *testing.T) {
	e := newEnv(t)
	e.many(4)
	before := map[string]bool{}
	for _, a := range e.run().Albums {
		before[a.ID] = true
	}
	e.queueAll(All)
	e.turn()
	if n := e.shown(); n != 0 {
		t.Errorf("%d albums regrouped at once", n)
	}
	e.clock = e.clock.Add(2 * regroupWithin)
	e.turn()
	if n := e.shown(); n != 2 {
		t.Errorf("%d albums after a while, want 2", n)
	}
	e.turn()
	if n := e.shown(); n != 2 {
		t.Errorf("%d albums, want 2 still", n)
	}
	// A page that sees the run end reads the albums again.
	e.turn()
	if n := e.shown(); n != 4 || e.run().State != RunReady {
		t.Errorf("%d albums at the end, %s", n, e.run().State)
	}
	for _, a := range e.run().Albums {
		if !before[a.ID] || a.State != Written {
			t.Errorf("%+v", a)
		}
	}
	e.undo()
	e.work()
	if n := e.shown(); n != 0 || e.run().State != RunReady {
		t.Errorf("%d albums after taking it back, %s", n, e.run().State)
	}
	if len(e.job.ungrouped) != 0 {
		t.Errorf("%v left", e.job.ungrouped)
	}
}

// The second is refused although the first one is not regrouped yet.
func TestTwoAlbumsThatWouldMeetAreSeenBeforeRegrouping(t *testing.T) {
	e := newEnv(t)
	e.many(3)
	e.queueAll(All)
	e.turn()
	files, err := e.tags.Read(e.ctx, nil, []string{e.of("A01").ID})
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.tags.Preview(e.ctx, tagging.Request{Changes: []tagging.Change{{ID: files[0].ID, Revision: files[0].Revision,
		Fields: fields{"album": {"New A00"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Warnings) == 0 {
		t.Error("no warning")
	}
}

func TestStopLeavesNothingUngrouped(t *testing.T) {
	e := newEnv(t)
	e.many(3)
	e.queueAll(All)
	e.turn()
	if err := e.job.Stop(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.work()
	if n := e.shown(); n != 1 {
		t.Errorf("%d albums, want the one written", n)
	}
}

func TestAMeasuringInTheWayIsWaitedOut(t *testing.T) {
	e := newEnv(t)
	e.many(3)
	e.queueAll(All)
	e.turn()
	if err := e.job.Stop(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.busy.Store(true)
	if wait := e.job.catchUp(e.ctx, time.Hour); wait != regroupAgain || e.shown() != 0 {
		t.Errorf("waits %v, %d albums", wait, e.shown())
	}
	e.busy.Store(false)
	e.clock = e.clock.Add(regroupAgain)
	if wait := e.job.catchUp(e.ctx, time.Hour); wait != time.Hour || e.shown() != 1 {
		t.Errorf("waits %v, %d albums", wait, e.shown())
	}
}

// A change by hand in between regroups what the run has left.
func TestAnotherChangeRegroupsWhatIsLeft(t *testing.T) {
	e := newEnv(t)
	e.many(3)
	e.queueAll(All)
	e.turn()
	files, err := e.tags.Read(e.ctx, nil, []string{e.of("A02").ID})
	if err != nil {
		t.Fatal(err)
	}
	over := make(chan struct{})
	if _, err := e.tags.Save(e.ctx, func(f func() error) error { defer close(over); return e.guard(f) }, tagging.Request{
		Changes: []tagging.Change{{ID: files[0].ID, Revision: files[0].Revision, Fields: fields{"title": {"By hand"}}}}}); err != nil {
		t.Fatal(err)
	}
	<-over
	if n := e.shown(); n != 1 {
		t.Errorf("%d albums, want 1", n)
	}
}
