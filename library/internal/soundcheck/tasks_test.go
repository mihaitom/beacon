package soundcheck

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/task"
)

func TestTheCheckIsATaskWhileItRuns(t *testing.T) {
	e := newEnv(t)
	for i := range atOnce + 1 {
		e.song(fmt.Sprintf("S%02d", i), "same", "x")
	}
	e.ears.answer = func(n int) error {
		if n > 1 {
			return errors.New("away")
		}
		return nil
	}
	e.ears.probed = errors.New("away")
	if all, _ := e.job.Tasks(); len(all) != 0 {
		t.Fatalf("%+v", all)
	}
	if err := e.job.Start(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); e.job.Run(ctx) }()
	defer func() { cancel(); <-done }()
	e.until(e.job, func(s Status) bool { return s.Checked == atOnce && s.Waiting })
	var all []task.Task
	// It asks again every millisecond here, and does not wait meanwhile.
	for range 5000 {
		if all, _ = e.job.Tasks(); len(all) == 1 && all[0].State == task.Waiting {
			break
		}
		time.Sleep(100 * time.Microsecond)
	}
	if len(all) != 1 || all[0].Done != atOnce || all[0].Total != atOnce+1 || all[0].WaitingFor != task.ForAnswer {
		t.Fatalf("%+v", all)
	}
	if err := e.job.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if all, failed := e.job.Tasks(); len(all) != 0 || len(failed) != 0 {
		t.Errorf("%+v %+v", all, failed)
	}
}

func TestACheckThatEndedEarlyIsTold(t *testing.T) {
	e := newEnv(t)
	e.song("One", "same", "a")
	e.ears.answer = func(int) error { return importing.ErrSoundKey }
	e.check(false)
	e.job.able = func() bool { return false }
	e.check(false)
	_, failed := e.job.Tasks()
	if len(failed) != 2 || failed[0].Error != NoFingerprints || failed[1].Error != task.KeyNeeded {
		t.Fatalf("%+v", failed)
	}
}

func TestACheckThatGotThroughIsTold(t *testing.T) {
	e := newEnv(t)
	e.song("One", "same", "a")
	e.ears.answer = func(int) error {
		e.job.mu.Lock()
		defer e.job.mu.Unlock()
		e.job.since = time.Now().Add(-time.Hour)
		return nil
	}
	e.check(false)
	if all := e.job.Finished(); len(all) != 1 || all[0].Total != 1 {
		t.Errorf("%+v", all)
	}
}
