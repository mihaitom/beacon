package trash

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// inDays runs f with the job emptying daily, on a clock that jumps ahead
// whenever everything waits. guard gets each round's emptying.
func inDays(t *testing.T, guard func(e *env, empty func() error) error, f func(e *env)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t)
		e.job.now = time.Now
		ctx, stop := context.WithCancel(e.ctx)
		done := make(chan struct{})
		defer func() {
			stop()
			<-done
		}()
		go func() {
			defer close(done)
			e.job.EmptyDaily(ctx, func(empty func() error) error { return guard(e, empty) })
		}()
		f(e)
	})
}

func TestTheTrashIsEmptiedAtTheStartAndDailyAndSoonAfterARefusal(t *testing.T) {
	var start time.Time
	var tried []time.Duration
	inDays(t, func(_ *env, empty func() error) error {
		if start.IsZero() {
			start = time.Now()
		}
		tried = append(tried, time.Since(start))
		if len(tried) <= 2 {
			return errors.New("a scan is running")
		}
		return empty()
	}, func(*env) {
		time.Sleep(50 * time.Hour)
		synctest.Wait()
	})
	first := 20 * time.Minute
	want := []time.Duration{0, 10 * time.Minute, first, first + 24*time.Hour, first + 48*time.Hour}
	if !slices.Equal(tried, want) {
		t.Errorf("tried after %v, want %v", tried, want)
	}
}

func TestADeletedSongsFileGoesAfter30DaysByItself(t *testing.T) {
	inDays(t, func(_ *env, empty func() error) error { return empty() }, func(e *env) {
		id := e.song("A/Gone.mp3")
		e.song("A/Stays.mp3")
		time.Sleep(time.Hour)
		if _, err := e.delete(id); err != nil {
			t.Fatal(err)
		}
		inTrash := e.at(".beacon-deleted/A/Gone.mp3")
		time.Sleep(Kept - time.Hour)
		synctest.Wait()
		if !exists(inTrash) {
			t.Fatal("gone before its 30 days")
		}
		time.Sleep(25 * time.Hour)
		synctest.Wait()
		if exists(inTrash) {
			t.Error("still there a day after its 30 days")
		}
		if !exists(e.at("A/Stays.mp3")) {
			t.Error("a song not deleted went too")
		}
	})
}

// A share away when its files are due is looked for again soon, not only
// the next day.
func TestATrashOutOfReachIsTriedAgainSoon(t *testing.T) {
	inDays(t, func(_ *env, empty func() error) error { return empty() }, func(e *env) {
		id := e.song("A/Gone.mp3")
		e.song("A/Stays.mp3")
		if _, err := e.delete(id); err != nil {
			t.Fatal(err)
		}
		away := e.root + "-away"
		if err := errors.Join(os.Rename(e.root, away), os.Mkdir(e.root, 0o755)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(Kept + 25*time.Hour)
		synctest.Wait()
		if err := errors.Join(os.Remove(e.root), os.Rename(away, e.root)); err != nil {
			t.Fatal(err)
		}
		if !exists(e.at(".beacon-deleted/A/Gone.mp3")) {
			t.Fatal("deleted while out of reach")
		}
		time.Sleep(11 * time.Minute)
		synctest.Wait()
		if exists(e.at(".beacon-deleted/A/Gone.mp3")) {
			t.Error("not tried again soon after it was back")
		}
	})
}
