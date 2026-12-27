package tagbulk

import (
	"errors"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/task"
)

func (e *env) task() task.Task {
	e.t.Helper()
	all, _ := e.job.Tasks()
	if len(all) != 1 {
		e.t.Fatalf("%+v", all)
	}
	return all[0]
}

func (e *env) idle() []task.Failure {
	e.t.Helper()
	all, failed := e.job.Tasks()
	if len(all) != 0 {
		e.t.Fatalf("still listed: %+v", all)
	}
	return failed
}

func TestTheRunIsATaskWhileItIsWorkedOn(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.scan()
	e.idle()
	e.mb.match["One"], e.mb.match["Two"] = says("r1", year), says("r2", year)
	back := e.away()
	e.search()
	if s := e.task(); s.Phase != task.Searching || s.WaitingFor != task.ForFolder || s.Done != 0 || s.Total != 2 {
		t.Fatalf("%+v", s)
	}
	back()
	e.step()
	if s := e.task(); s.State != task.Running || s.Done != 1 || s.Total != 2 {
		t.Fatalf("%+v", s)
	}
	e.work()
	e.idle()

	e.busy.Store(true)
	e.write(Missing, "One", "Two")
	done := make(chan struct{})
	go func() { defer close(done); e.step() }()
	for range 2000 {
		if e.task().State == task.Waiting {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if w := e.task(); w.Phase != task.Writing || w.WaitingFor != task.ForFiles || w.Total != 2 {
		t.Fatalf("%+v", w)
	}
	e.busy.Store(false)
	<-done
	if w := e.task(); w.State != task.Running || w.Done != 1 {
		t.Fatalf("%+v", w)
	}
	e.work()
	if failed := e.idle(); len(failed) != 0 {
		t.Errorf("%+v", failed)
	}
	e.undo()
	if u := e.task(); u.Phase != task.Undoing {
		t.Errorf("%+v", u)
	}
}

func TestASearchWithoutAnAnswerWaits(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.scan()
	e.mb.match["One"] = func(importing.MatchRequest) (*importing.Match, error) { return nil, errors.New("away") }
	e.search()
	if s := e.task(); s.WaitingFor != task.ForAnswer {
		t.Errorf("%+v", s)
	}
	// Past the outage, and before the album is asked for again.
	e.clock = e.clock.Add(outage + time.Second)
	if s := e.task(); s.WaitingFor != task.ForAnswer {
		t.Errorf("%+v", s)
	}
	if err := e.job.Stop(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.idle()
}

func TestAlbumsThatFailedAreTold(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.scan()
	e.mb.match["One"], e.mb.match["Two"] = says("r1", year), says("r2", year)
	e.search()
	real := e.job.turn.Rules.Guard
	e.job.turn.Rules.Guard = func(func() error) error { e.job.turn.Rules.Guard = real; return errors.New("no") }
	e.write(Missing, "One", "Two")
	e.step()
	if _, failed := e.job.Tasks(); len(failed) != 0 {
		t.Errorf("told before the end: %+v", failed)
	}
	e.work()
	if failed := e.idle(); len(failed) != 1 || failed[0].Failed != 1 || failed[0].Total != 2 || failed[0].Phase != task.Writing {
		t.Fatalf("%+v", failed)
	}
}

func TestASearchThatNeedsAKeyIsTold(t *testing.T) {
	e, l := newEnv(t), &listening{err: importing.ErrSoundKey}
	e.listen(l, ListenAll)
	if failed := e.idle(); len(failed) != 1 || failed[0].Phase != task.Searching || failed[0].Error != task.KeyNeeded {
		t.Fatalf("%+v", failed)
	}
}

// waiting has a write wait for the files, and answers how to go on.
func (e *env) waiting() (done chan struct{}) {
	e.t.Helper()
	done = make(chan struct{})
	go func() { defer close(done); e.step() }()
	for range 2000 {
		if e.task().State == task.Waiting {
			return done
		}
		time.Sleep(time.Millisecond)
	}
	e.t.Fatal("it does not wait")
	return nil
}

func (e *env) failsOnce() {
	real := e.job.turn.Rules.Guard
	e.job.turn.Rules.Guard = func(func() error) error { e.job.turn.Rules.Guard = real; return errors.New("no") }
}

func TestAnotherTryCalledOffIsNoFailure(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.scan()
	e.mb.match["One"] = says("r1", year)
	e.search()
	e.failsOnce()
	e.write(Missing, "One")
	e.work()
	e.is("One", Failed, "failed")
	e.busy.Store(true)
	e.write(Missing, "One")
	done := e.waiting()
	if err := e.job.Stop(e.ctx); err != nil {
		t.Fatal(err)
	}
	<-done
	e.busy.Store(false)
	e.is("One", Failed, "failed")
	if failed := e.idle(); len(failed) != 1 {
		t.Errorf("%+v", failed)
	}
}

func TestWritingAndUndoingTogetherAreToldApart(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.scan()
	e.mb.match["One"], e.mb.match["Two"] = says("r1", year), says("r2", year)
	e.search()
	e.write(Missing, "Two")
	e.work()
	e.failsOnce()
	e.undo()
	e.work()
	e.failsOnce()
	e.write(Missing, "One")
	e.work()
	_, before := e.job.Tasks()
	e.job.turn.Rules.Guard = func(func() error) error { return errors.New("no") }
	e.write(Missing, "One", "Two")
	e.work()
	failed := e.idle()
	if len(failed) != len(before)+2 || failed[0].Phase != task.Undoing || failed[1].Phase != task.Writing || failed[0].Total != 1 || failed[1].Total != 1 {
		t.Fatalf("%+v", failed)
	}
}

func TestARunIsAtTheFilesOnlyWhileItWrites(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.scan()
	e.mb.match["One"] = says("r1", year)
	e.search()
	e.write(Missing, "One")
	if e.task().AtFiles {
		t.Error("before it was let in")
	}
	if err := e.job.turn.Guard(func() error {
		if !e.task().AtFiles {
			t.Error("not while it is let in")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if e.task().AtFiles {
		t.Error("still after it was done")
	}
	e.work()
	e.idle()
}

func TestAlbumsCalledOffAreNotCounted(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.scan()
	e.mb.match["One"], e.mb.match["Two"] = says("r1", year), says("r2", year)
	e.search()
	e.failsOnce()
	e.write(Missing, "One", "Two")
	e.step()
	e.busy.Store(true)
	done := e.waiting()
	if err := e.job.Stop(e.ctx); err != nil {
		t.Fatal(err)
	}
	<-done
	e.busy.Store(false)
	if failed := e.idle(); len(failed) != 1 || failed[0].Failed != 1 || failed[0].Total != 1 {
		t.Errorf("%+v", failed)
	}
}

// longAgo has what is under way count as begun a while ago.
func (e *env) longAgo() {
	e.job.mu.Lock()
	defer e.job.mu.Unlock()
	e.job.since = time.Now().Add(-time.Minute)
}

func TestWhatGotThroughIsTold(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.scan()
	e.mb.match["Two"] = says("r2", year)
	e.mb.match["One"] = func(r importing.MatchRequest) (*importing.Match, error) {
		e.longAgo()
		return says("r1", year)(r)
	}
	e.search()
	if all := e.job.Finished(); len(all) != 1 || all[0].Phase != task.Searching || all[0].Total != 2 {
		t.Fatalf("%+v", all)
	}
	e.write(Missing, "One")
	e.longAgo()
	e.work()
	if all := e.job.Finished(); len(all) != 2 || all[0].Phase != task.Writing || all[0].Total != 1 {
		t.Fatalf("%+v", all)
	}
}

func TestAWritingThatWasStoppedIsNotFinished(t *testing.T) {
	e := newEnv(t)
	e.album("One", nil)
	e.album("Two", nil)
	e.scan()
	e.mb.match["One"], e.mb.match["Two"] = says("r1", year), says("r2", year)
	e.search()
	e.write(Missing, "One", "Two")
	e.longAgo()
	real := e.job.turn.Rules.Guard
	e.job.turn.Rules.Guard = func(f func() error) error {
		e.job.turn.Rules.Guard = real
		if err := e.job.Stop(e.ctx); err != nil {
			t.Error(err)
		}
		return real(f)
	}
	e.work()
	if all := e.job.Finished(); len(all) != 0 {
		t.Errorf("%+v", all)
	}
}
