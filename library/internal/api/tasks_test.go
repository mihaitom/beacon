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
	if got := e.tasks(); got.Tasks == nil || got.Failed == nil || len(got.Tasks) != 0 || len(got.Failed) != 0 {
		t.Errorf("%+v", got)
	}
}

func TestAMeasuringAndWhoWaitsForItAreListed(t *testing.T) {
	e := newEnv(t)
	planning := &turn{}
	planning.begun.Store(true)
	e.whileMeasuring(func() {
		e.own.turns.line = []*turn{{}, {}, planning}
		defer func() { e.own.turns.line = nil }()
		got := e.tasks()
		if len(got.Tasks) != 1 || got.Tasks[0].Kind != task.Measure || got.Waiting != 2 {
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
