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
	real := e.job.rules.Guard
	e.job.rules.Guard = func(func() error) error { e.job.rules.Guard = real; return errors.New("no") }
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
