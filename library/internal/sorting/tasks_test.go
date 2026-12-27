package sorting

import (
	"errors"
	"testing"
	"time"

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
	e := hits(t)
	e.idle()
	e.mb.err = errors.New("away")
	e.start("Various Artists", Options{})
	looking := e.task()
	if looking.Phase != task.Looking || looking.Name != "Various Artists" || looking.Total == 0 || looking.WaitingFor != task.ForAnswer {
		t.Fatalf("%+v", looking)
	}
	e.mb.err = nil
	e.work()
	e.idle()

	e.busy.Store(true)
	e.ok(e.job.Write(e.ctx))
	done := make(chan struct{})
	go func() { defer close(done); e.job.step(e.ctx) }()
	for range 2000 {
		if e.task().State == task.Waiting {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if w := e.task(); w.Phase != task.Writing || w.WaitingFor != task.ForFiles || w.ID == looking.ID || w.Total != 2 || w.Since.Before(looking.Since) {
		t.Fatalf("%+v", w)
	}
	e.busy.Store(false)
	<-done
	e.work()
	if failed := e.idle(); len(failed) != 0 {
		t.Errorf("%+v", failed)
	}
	e.ok(e.job.Undo(e.ctx))
	if u := e.task(); u.Phase != task.Undoing || u.State != task.Running {
		t.Errorf("%+v", u)
	}
}

func TestSongsThatFailedAreTold(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{Alone: "Single songs"})
	delete(e.mb.fields, "t1")
	e.ok(e.job.Write(e.ctx))
	total := e.task().Total
	e.work()
	failed := e.idle()
	if len(failed) != 1 || failed[0].Failed != 1 || failed[0].Total != total || total < 2 || failed[0].Phase != task.Writing || failed[0].Name != "Various Artists" {
		t.Fatalf("%+v", failed)
	}
}

func TestALookUpThatCannotGoOnIsTold(t *testing.T) {
	e := hits(t)
	e.mb.placing = func() { e.mb.err = ErrFailed }
	e.start("Various Artists", Options{})
	if failed := e.idle(); len(failed) != 1 || failed[0].Phase != task.Looking || failed[0].Error != KeyNoAnswer {
		t.Fatalf("%+v", failed)
	}
}

func TestAStoppedLookUpIsNoTask(t *testing.T) {
	e := hits(t)
	e.mb.err = errors.New("away")
	e.start("Various Artists", Options{})
	e.ok(e.job.Stop(e.ctx))
	if failed := e.idle(); len(failed) != 0 {
		t.Errorf("%+v", failed)
	}
}
