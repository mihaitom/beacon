package api

import (
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/task"
)

func (e *env) tasks() Tasks {
	e.t.Helper()
	out, err := e.own.tasks(nil, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return out.(Tasks)
}

func TestTasksAreAnsweredFromMemory(t *testing.T) {
	e := newEnv(t)
	e.store.Close()
	if got := e.tasks(); got.Tasks == nil || got.Failed == nil || got.Finished == nil || len(got.Tasks) != 0 || len(got.Failed) != 0 {
		t.Errorf("%+v", got)
	}
}

func TestAMeasuringAndWhoWaitsForItAreListed(t *testing.T) {
	e := newEnv(t)
	planning := &turn{}
	planning.begun.Store(true)
	e.whileMeasuring(func() {
		if got := e.tasks(); got.InTheWay != "" {
			t.Errorf("with nobody waiting: %+v", got)
		}
		e.own.turns.line = []*turn{{}, {}, planning}
		defer func() { e.own.turns.line = nil }()
		got := e.tasks()
		if len(got.Tasks) != 1 || got.Tasks[0].Kind != task.Measure || got.Waiting != 2 || got.InTheWay != got.Tasks[0].ID {
			t.Errorf("%+v", got)
		}
		if at := e.own.atTheFiles(task.Bulk); at != waitMeasure {
			t.Errorf("a run beside it waits for %q", at)
		}
	})
}

func TestWhatAJobWaitsForIsNamed(t *testing.T) {
	e := newEnv(t)
	if err := e.own.decide(func() error {
		if at := e.own.atTheFiles(task.Measure); at != waitChange {
			t.Errorf("beside a change: %q", at)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.busy.Store(true)
	if at := e.own.atTheFiles(task.Measure); at != waitScan {
		t.Errorf("beside a scan: %q", at)
	}
	e.busy.Store(false)
	if at := e.own.atTheFiles(""); at != "" {
		t.Errorf("beside nothing: %q", at)
	}
}

// An import and a run look songs up most of the time: only the one that holds
// the files is what a click waits for.
func TestTheOneAtTheFilesIsInTheWay(t *testing.T) {
	e := newEnv(t)
	tasks := []task.Task{{ID: "import", Kind: task.Import}, {ID: "sorting", Kind: task.Sorting, AtFiles: true}, {ID: "scan", Kind: task.Scan}}
	if err := e.own.decide(func() error {
		if id := e.own.inTheWay(tasks); id != "sorting" {
			t.Errorf("beside a change: %q", id)
		}
		if id := e.own.inTheWay(tasks[:1]); id != "" {
			t.Errorf("beside one that is not listed: %q", id)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.busy.Store(true)
	if id := e.own.inTheWay(tasks); id != "scan" {
		t.Errorf("beside a scan: %q", id)
	}
}

// Meant for -race.
func TestTasksAreAskedForWhileJobsRun(t *testing.T) {
	e := newEnv(t)
	stop := make(chan struct{})
	var asking sync.WaitGroup
	asking.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				e.tasks()
			}
		}
	})
	e.savedTags("Other")
	if code, out := e.do("POST", "/measure", credentials(admin, adminPw), `{"loudness": true, "overwrite": true}`); code != http.StatusOK {
		t.Errorf("%d %v", code, out)
	}
	if err := e.scan(); err != nil {
		t.Logf("scan: %v", err) // a measuring does not hold it up
	}
	for e.own.measure.Status().Running { // it would refuse the save
		time.Sleep(time.Millisecond)
	}
	e.savedTags("Another")
	close(stop)
	asking.Wait()
}
