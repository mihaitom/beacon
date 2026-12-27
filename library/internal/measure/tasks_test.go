package measure

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mihaitom/beacon/library/internal/task"
)

func (f *fixture) until(state, what string) task.Task {
	f.t.Helper()
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); time.Sleep(time.Millisecond) {
		if all, _ := f.job.Tasks(); len(all) == 1 && all[0].State == state && all[0].WaitingFor == what {
			return all[0]
		}
	}
	all, _ := f.job.Tasks()
	f.t.Fatalf("never %s for %q: %+v", state, what, all)
	return task.Task{}
}

func TestAMeasuringIsATaskWhileItRuns(t *testing.T) {
	cfg, begun, next := held(t)
	f := newFixture(t, cfg)
	f.tone("A/1.mp3", "A", 1, 6)
	f.scanNow()
	var scanning atomic.Bool
	scanning.Store(true)
	f.job.scanning = scanning.Load
	if err := f.job.Start(context.Background(), loud); err != nil {
		t.Fatal(err)
	}
	f.until(task.Waiting, task.ForFiles)
	f.job.Pause()
	if p := f.until(task.Paused, ""); p.Can[0] != task.Resume {
		t.Errorf("%+v", p)
	}
	f.job.Resume()
	scanning.Store(false)
	begun(f)
	if r := f.until(task.Running, ""); r.Done != 0 || r.Total != 1 || r.Can[0] != task.Pause {
		t.Errorf("%+v", r)
	}
	next()
	f.over()
	if all, failed := f.job.Tasks(); len(all) != 0 || len(failed) != 0 {
		t.Errorf("%+v %+v", all, failed)
	}
}

func TestWhatWasNotMeasuredIsTold(t *testing.T) {
	f := newFixture(t, Config{})
	a := f.tone("A/1.mp3", "A", 1, 6)
	f.scanNow()
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(a, later, later); err != nil {
		t.Fatal(err)
	}
	f.measure(everything)
	if _, failed := f.job.Tasks(); len(failed) != 1 || failed[0].Failed != 1 {
		t.Errorf("%+v", failed)
	}
	if _, err := f.store.DB().Exec(`INSERT INTO write_journal (path, runs, temp_path) VALUES (?, ?, '')`, a, []byte("short")); err != nil {
		t.Fatal(err)
	}
	_ = f.job.Run(context.Background(), everything)
	if _, failed := f.job.Tasks(); len(failed) != 2 || failed[0].Error == "" {
		t.Errorf("%+v", failed)
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	_ = f.job.Run(ctx, everything)
	if _, failed := f.job.Tasks(); len(failed) != 2 {
		t.Errorf("a stop is no failure: %+v", failed)
	}
}

func TestWhatWentWrongBeforeAStopIsTold(t *testing.T) {
	f := newFixture(t, Config{})
	f.job.tell(Status{ProblemCount: 3}, context.Canceled)
	if _, failed := f.job.Tasks(); len(failed) != 1 || failed[0].Failed != 3 || failed[0].Error != "" {
		t.Errorf("%+v", failed)
	}
}

func TestLettingOthersGoFirstIsNoWaiting(t *testing.T) {
	cfg, begun, next := held(t)
	f := newFixture(t, cfg)
	f.tone("A/1.mp3", "A", 1, 6)
	f.tone("A/2.mp3", "A", 2, 6)
	f.scanNow()
	yieldFor = time.Hour
	if err := f.job.Start(context.Background(), loud); err != nil {
		t.Fatal(err)
	}
	begun(f)
	_ = f.job.Aside(func() error { return nil }) // refused, so it is let in next
	next()
	for until := time.Now().Add(10 * time.Second); f.job.Status().AtFiles && time.Now().Before(until); time.Sleep(time.Millisecond) {
	}
	time.Sleep(20 * time.Millisecond)
	if r := f.until(task.Running, ""); r.Done != 0 {
		t.Errorf("%+v", r)
	}
	f.job.Stop()
	f.over()
}

func TestAMeasuringThatGotThroughIsTold(t *testing.T) {
	f := newFixture(t, Config{})
	long := Status{Started: time.Now().Add(-time.Hour), AlbumsDone: 7}
	f.job.tell(long, context.Canceled)
	if all := f.job.Finished(); len(all) != 0 {
		t.Errorf("stopped: %+v", all)
	}
	f.job.tell(long, nil)
	if all := f.job.Finished(); len(all) != 1 || all[0].Total != 7 || all[0].Unit != task.Albums {
		t.Errorf("%+v", all)
	}
}
