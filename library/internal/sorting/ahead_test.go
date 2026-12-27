package sorting

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

// slow is connect with covers that take until they are let go.
type slow struct {
	*connect
	mu     sync.Mutex
	asked  map[string]int // covers, by release
	off    int            // called off
	arrive chan string
	let    chan struct{}
}

func (s *slow) Cover(ctx context.Context, id, group, artist, album string) ([]byte, error) {
	s.mu.Lock()
	s.asked[id]++
	s.mu.Unlock()
	s.arrive <- id
	select {
	case <-s.let:
		return s.connect.Cover(ctx, id, group, artist, album)
	case <-ctx.Done():
		s.mu.Lock()
		s.off++
		s.mu.Unlock()
		return nil, ctx.Err()
	}
}

// many is a sampler whose songs all go to albums of their own, about to be
// written.
func many(t *testing.T, n int) (*env, *slow) {
	e := newEnv(t)
	var songs [][2]string
	for i := range n {
		songs = append(songs, [2]string{fmt.Sprint("Song ", i), "Patsy"})
	}
	e.sampler("Hits", "hits", songs...)
	e.scan()
	for i, s := range songs {
		release, track := fmt.Sprint("r", i), fmt.Sprint("t", i)
		e.mb.places[s[0]] = to(release, track, "Album "+release)
		e.mb.fields[track] = map[string][]string{"title": {s[0]}, "album": {"Album " + release}, "mb_release": {release}}
	}
	s := &slow{connect: e.mb, asked: map[string]int{}, arrive: make(chan string, 100), let: make(chan struct{})}
	e.job.sorter = s
	e.start("Various Artists", Options{})
	e.ok(e.job.Write(e.ctx, false))
	return e, s
}

func (s *slow) wait(t *testing.T, n int) {
	t.Helper()
	for range n {
		select {
		case <-s.arrive:
		case <-time.After(10 * time.Second):
			t.Fatal("a cover was not asked for")
		}
	}
}

func TestTheNextAlbumsAreAskedForMeanwhile(t *testing.T) {
	const n = aheadAtOnce + 3
	e, s := many(t, n)
	done := make(chan *Run)
	go func() { done <- e.work() }()
	s.wait(t, 1+aheadAtOnce)
	select {
	case id := <-s.arrive:
		t.Errorf("%s is asked for as well", id)
	case <-time.After(50 * time.Millisecond):
	}
	close(s.let)
	run := <-done
	for _, song := range run.Songs {
		if song.State != Written {
			t.Errorf("%+v", song)
		}
	}
	if len(s.asked) != n {
		t.Errorf("asked for %v", s.asked)
	}
	for id, times := range s.asked {
		if times != 1 {
			t.Errorf("%s asked for %d times", id, times)
		}
	}
	if len(e.job.ahead) != 0 {
		t.Errorf("%d covers are kept", len(e.job.ahead))
	}
}

func TestStopCallsOffWhatIsAskedForAhead(t *testing.T) {
	e, s := many(t, 4)
	ctx, cancel := context.WithCancel(e.ctx)
	over := make(chan struct{})
	go func() { defer close(over); e.job.Run(ctx) }()
	s.wait(t, 4)
	e.ok(e.job.Stop(e.ctx))
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		s.mu.Lock()
		off := s.off
		s.mu.Unlock()
		if off == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of 4 called off", off)
		}
	}
	cancel()
	<-over
	for _, song := range e.status().Songs {
		if song.State != "" {
			t.Errorf("%+v", song)
		}
	}
}
