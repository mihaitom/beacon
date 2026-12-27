package sorting

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/task"
)

// entered: no step is held up any more. Regrouping comes in between while an
// album still waits.
func (j *Job) entered() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.active && j.run != nil {
		j.stuck = ""
		j.run.Waiting, j.run.Unreachable = false, false
	}
}

// Run works until ctx ends.
func (j *Job) Run(ctx context.Context) {
	for ctx.Err() == nil {
		more, wait := j.step(ctx)
		if more {
			continue
		}
		j.forgetAhead()
		j.regroup(ctx, true)
		if !j.ungrouped.IsZero() && wait == 0 {
			wait = j.pause
		}
		var later <-chan time.Time
		if wait > 0 {
			later = time.After(wait)
		}
		select {
		case <-ctx.Done():
		case <-j.wake:
		case <-later:
		}
	}
}

// step does the next piece of work. more: there may be another; or it is to
// be tried again after wait, if that is not 0.
func (j *Job) step(ctx context.Context) (more bool, wait time.Duration) {
	j.mu.Lock()
	if j.run == nil || j.sorter == nil || ctx.Err() != nil {
		j.mu.Unlock()
		return false, 0
	}
	asking, cancel := context.WithCancel(ctx)
	defer cancel()
	j.cancel = cancel
	state, epoch := j.run.State, j.epoch
	j.mu.Unlock()

	var err error
	switch state {
	case Looking:
		err = j.look(asking, epoch)
	case Writing:
		err = j.write(ctx, asking)
	case Undoing:
		err = j.undo(ctx)
	default:
		return false, 0
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	// Not before mu is held: a new run may just be taking this one's place.
	stopped := asking.Err() != nil
	if stopped {
		err = nil
	}
	j.wait(err)
	if state == Looking && !stopped && errors.Is(err, ErrFailed) && j.run != nil {
		// All together fail: left to be tried again by hand.
		j.log.Error("an artist's songs cannot be sorted", "err", err)
		j.run.State, j.run.Waiting = Stopped, false
		j.failed.Add(task.Failure{Kind: task.Sorting, Phase: task.Looking, Name: j.run.Artist, Error: KeyNoAnswer, Unit: task.Songs})
		if err := j.save(ctx); err != nil {
			j.log.Error("the sorting is not recorded as stopped", "err", err)
		}
		return true, 0
	}
	if err == nil {
		return true, 0
	}
	j.log.Warn("sorting an artist's songs is held up", "err", err)
	if j.odd >= oddTries && j.run != nil {
		// Nothing that is over by itself.
		j.failed.Add(task.Failure{Kind: task.Sorting, Phase: phases[state], Name: j.run.Artist, Error: err.Error()})
		if err := j.save(ctx, j.halt()...); err != nil {
			j.log.Error("the sorting is not recorded as stopped", "err", err)
		}
		return true, 0
	}
	return false, j.pause
}

// errNoAnswer: connect or MusicBrainz did not answer.
var errNoAnswer = errors.New("no answer")

// oddTries is how often a step is tried that fails for another reason than
// one to wait for.
const oddTries = 3

// wait notes what a step that ended with err waits for. mu is held.
func (j *Job) wait(err error) {
	j.stuck = ""
	switch {
	case err == nil:
		j.odd = 0
	case errors.Is(err, errNoAnswer):
		j.stuck, j.odd = task.ForAnswer, 0
	case errors.Is(err, ondisk.ErrOutOfReach):
		j.stuck, j.odd = task.ForFolder, 0
	default:
		j.odd++
	}
	if j.run != nil {
		j.run.Waiting, j.run.Unreachable = j.stuck == task.ForAnswer, j.stuck == task.ForFolder
	}
}

// unanswered marks the error of a call to connect as one to wait for.
func unanswered(err error) error {
	if err == nil || errors.Is(err, ErrFailed) || errors.Is(err, ErrGone) {
		return err
	}
	return fmt.Errorf("%w: %w", errNoAnswer, err)
}
