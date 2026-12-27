package sorting

import (
	"errors"
	"os"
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
	e.ok(e.job.Write(e.ctx, false))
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
	e.ok(e.job.Write(e.ctx, false))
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

// listed is task where a Fatal would leave the job locked: from inside it.
func (e *env) listed() task.Task {
	if all, _ := e.job.Tasks(); len(all) == 1 {
		return all[0]
	}
	return task.Task{}
}

func TestAFolderThatIsAwayIsWaitedFor(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{Alone: "Single songs"})
	kept := e.root + ".away"
	e.ok(errors.Join(os.Rename(e.root, kept), os.Mkdir(e.root, 0o755)))
	back := func() { e.ok(errors.Join(os.Remove(e.root), os.Rename(kept, e.root))) }
	e.ok(e.job.Write(e.ctx, false))
	for range oddTries + 1 {
		run := e.work()
		if run.State != Writing || run.Waiting || !run.Unreachable {
			t.Fatalf("%+v", run)
		}
	}
	if w := e.task(); w.WaitingFor != task.ForFolder {
		t.Errorf("%+v", w)
	}
	back()
	if run := e.work(); run.song("Crazy").State != Written || run.Unreachable {
		t.Fatalf("%+v", run.song("Crazy"))
	}
	e.ok(errors.Join(os.Rename(e.root, kept), os.Mkdir(e.root, 0o755)))
	e.ok(e.job.Undo(e.ctx))
	if run := e.work(); run.State != Undoing || !run.Unreachable {
		t.Fatalf("%+v", run)
	}
	back()
	if run := e.work(); run.song("Crazy").State != Undone {
		t.Fatalf("%+v", run.song("Crazy"))
	}
	if failed := e.idle(); len(failed) != 0 {
		t.Errorf("%+v", failed)
	}
}

func TestWhatIsNotOverByItselfEndsTheRun(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{})
	e.ok(e.job.Write(e.ctx, false))
	if _, err := e.store.DB().Exec(`ALTER TABLE tag_change RENAME TO gone`); err != nil {
		t.Fatal(err)
	}
	e.job.step(e.ctx)
	if w := e.task(); w.State != task.Running {
		t.Errorf("it waits for nothing anybody could name: %+v", w)
	}
	for range oddTries {
		e.job.step(e.ctx)
	}
	failed := e.idle()
	if len(failed) != 1 || failed[0].Phase != task.Writing || failed[0].Error == "" {
		t.Fatalf("%+v", failed)
	}
	if _, err := e.store.DB().Exec(`ALTER TABLE gone RENAME TO tag_change`); err != nil {
		t.Fatal(err)
	}
	e.ok(e.job.Write(e.ctx, false))
	if run := e.work(); run.song("Crazy").State != Written {
		t.Error("it cannot be tried again")
	}
}

func TestAnAnswerThatCameIsNotWaitedForWhileItIsWritten(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{})
	e.mb.err = errors.New("away")
	e.ok(e.job.Write(e.ctx, false))
	e.work()
	if w := e.task(); w.WaitingFor != task.ForAnswer {
		t.Fatalf("%+v", w)
	}
	e.mb.err = nil
	var during task.Task
	e.job.turn.Entered = func() {
		during = e.listed() // before the run itself takes note
		e.job.turn.Entered = e.job.entered
		e.job.entered()
	}
	e.work()
	if during.State != task.Running || !during.AtFiles {
		t.Errorf("%+v", during)
	}
}

func TestAStoppedRunIsListedUntilTheAlbumAtHandIsDone(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{Alone: "Single songs"})
	delete(e.mb.fields, "t1")
	e.ok(e.job.Write(e.ctx, false))
	var during task.Task
	e.job.turn.Entered = func() {
		e.job.entered()
		e.job.turn.Entered = e.job.entered
		if err := e.job.Stop(e.ctx); err != nil {
			t.Error(err)
		}
		during = e.listed()
	}
	run := e.work()
	if during.Phase != task.Writing || len(during.Can) != 0 {
		t.Errorf("%+v", during)
	}
	failed := e.idle()
	if len(failed) != 1 || failed[0].Failed != 1 || failed[0].Total != run.Done || during.Total != run.Done {
		t.Errorf("%+v, %+v, %d done", failed, during, run.Done)
	}
}

func TestAnOldRunsErrorIsNotTheNewOnes(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{})
	e.ok(e.job.SetOptions(e.ctx, Options{Whole: true}))
	e.mb.placing = func() {
		e.mb.err = ErrFailed
		// As Start does: the lock is held for a while before the old run is
		// called off.
		e.job.mu.Lock()
		go func() {
			defer e.job.mu.Unlock()
			time.Sleep(50 * time.Millisecond)
			run := *e.job.run
			run.ID, run.State = "new", Looking
			e.job.begin(&run)
		}()
	}
	e.job.step(e.ctx)
	if run := e.status(); run.ID != "new" || run.State != Looking || run.Waiting {
		t.Errorf("%+v", run)
	}
	if _, failed := e.job.Tasks(); len(failed) != 0 {
		t.Errorf("%+v", failed)
	}
}

func TestAnAlbumIsCountedOnceWhenStoppedWhileRegrouping(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{Alone: "Single songs"})
	e.ok(e.job.Write(e.ctx, false))
	e.job.ungrouped = time.Now().Add(-2 * regroupWithin)
	var during task.Task
	entered := 0
	e.job.turn.Entered = func() {
		e.job.entered()
		if entered++; entered == 2 { // the first is the writing
			if err := e.job.Stop(e.ctx); err != nil {
				t.Error(err)
			}
			during = e.listed()
		}
	}
	e.job.step(e.ctx)
	if during.Done != 1 || during.Total != 1 {
		t.Errorf("%+v", during)
	}
}

// longAgo has what is under way count as begun a while ago.
func (e *env) longAgo() {
	e.job.mu.Lock()
	defer e.job.mu.Unlock()
	e.job.since = time.Now().Add(-time.Minute)
}

func TestARunThatGotThroughIsTold(t *testing.T) {
	e := hits(t)
	e.mb.placing = e.longAgo
	e.start("Various Artists", Options{Alone: "Single songs"})
	if all := e.job.Finished(); len(all) != 1 || all[0].Phase != task.Looking || all[0].Name != "Various Artists" || all[0].Total != 2 {
		t.Fatalf("%+v", all)
	}
	e.ok(e.job.Write(e.ctx, false))
	e.longAgo()
	e.work()
	if all := e.job.Finished(); len(all) != 2 || all[0].Phase != task.Writing || all[0].Total != 2 {
		t.Fatalf("%+v", all)
	}
}

func TestARunStoppedOrWithFailuresIsNotFinished(t *testing.T) {
	e := hits(t)
	e.start("Various Artists", Options{Alone: "Single songs"})
	e.ok(e.job.Write(e.ctx, false))
	e.longAgo()
	e.job.step(e.ctx)
	e.ok(e.job.Stop(e.ctx))
	e.work()
	if all := e.job.Finished(); len(all) != 0 {
		t.Errorf("stopped: %+v", all)
	}
	e = hits(t)
	e.start("Various Artists", Options{Alone: "Single songs"})
	delete(e.mb.fields, "t1")
	e.ok(e.job.Write(e.ctx, false))
	e.longAgo()
	e.work()
	if all := e.job.Finished(); len(all) != 0 {
		t.Errorf("with failures: %+v", all)
	}
}
