package sorting

import (
	"context"
	"fmt"
	"reflect"
	"slices"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/task"
)

// Status is the run, or only its songs changed after the state since names;
// nil without a run.
func (j *Job) Status(ctx context.Context, since string) (*Run, error) {
	if err := j.followHistory(ctx); err != nil {
		return nil, err
	}
	if err := j.followLibrary(ctx); err != nil {
		return nil, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.run == nil {
		return nil, nil
	}
	after, full := j.rev.Since(since)
	out := *j.run
	out.Looked, out.Rev, out.Full, out.Songs = 0, j.rev.String(), full, []*Song{}
	for _, s := range j.run.Songs {
		if s.looked {
			out.Looked++
		}
		if full || s.rev > after {
			shown := *s
			out.Songs = append(out.Songs, &shown)
		}
	}
	return &out, nil
}

// phases are the states listed as a task.
var phases = map[string]string{Looking: task.Looking, Writing: task.Writing, Undoing: task.Undoing}

// Tasks is the run while something is done about it, and what failed.
func (j *Job) Tasks() ([]task.Task, []task.Failure) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.run == nil || (phases[j.run.State] == "" && !j.active) {
		return nil, j.failed.All()
	}
	held, atFiles := j.turn.State()
	t := task.Task{Kind: task.Sorting, Phase: phases[j.run.State], Name: j.run.Artist, Done: j.run.Done, Total: j.run.Doing,
		Unit: task.Songs, State: task.Running, Can: []string{task.Stop}, Since: j.since, AtFiles: atFiles}
	if t.Phase == "" { // stopped, and the album at hand is finished
		t.Phase, t.Can = phases[j.phase], []string{}
	}
	t.ID = fmt.Sprintf("%s:%s:%s", task.Sorting, j.run.ID, t.Phase)
	if j.run.State == Looking {
		t.Done, t.Total = 0, j.run.Total
		for _, s := range j.run.Songs {
			if s.looked {
				t.Done++
			}
		}
	}
	switch {
	case held:
		t.Wait(task.ForFiles)
	case j.stuck != "" && !atFiles: // it is over as soon as it is let in
		t.Wait(j.stuck)
	}
	return []task.Task{t}, j.failed.All()
}

// Finished are the times it got through lately.
func (j *Job) Finished() []task.Finished { return j.ends.Finished() }

// tell notes the songs that failed, once nothing is written any more. mu is
// held.
func (j *Job) tell() {
	if j.run == nil || j.active || j.writing() || j.unsaid == 0 {
		return
	}
	j.failed.Add(task.Failure{Kind: task.Sorting, Phase: phases[j.phase], Name: j.run.Artist, Failed: j.unsaid, Total: j.run.Done, Unit: task.Songs})
	j.unsaid = 0
}

// followHistory takes note of what was taken back there.
func (j *Job) followHistory(ctx context.Context) error {
	j.mu.Lock()
	var ids []string
	if j.run != nil && !j.writing() {
		for _, s := range j.run.Songs {
			if s.State == Written && s.ChangeID != "" {
				ids = append(ids, s.ChangeID)
			}
		}
	}
	j.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	undone, err := j.store.TagChangesUndone(ctx, slices.Compact(ids))
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.run == nil || j.writing() {
		return nil
	}
	var changed []*Song
	for _, s := range j.run.Songs {
		if s.State == Written && undone[s.ChangeID] {
			s.State, s.ChangeID = Undone, ""
			changed = append(changed, s)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return j.save(ctx, changed...)
}

// followLibrary takes note of songs others changed, moved or removed. A
// result can lie there for days, and would lead to albums long gone.
func (j *Job) followLibrary(ctx context.Context) error {
	j.mu.Lock()
	if j.run == nil || j.run.State != Ready || j.active {
		j.mu.Unlock()
		return nil
	}
	rev := j.rev
	ids := make([]string, len(j.run.Songs))
	for i, s := range j.run.Songs {
		ids[i] = s.ID
	}
	j.mu.Unlock()
	songs, err := j.store.SortSongs(ctx, ids)
	if err != nil {
		return err
	}
	now := make(map[string]store.SortSong, len(songs))
	for _, n := range songs {
		now[n.ID] = n
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.rev != rev {
		return nil // the next question sees to it
	}
	var changed []*Song
	for _, s := range j.run.Songs {
		n, there := now[s.ID]
		was := *s
		switch {
		case !there:
			if s.State == "" || s.State == Undone {
				s.Place, s.Choice = Place{Why: Gone}, ""
			}
		case s.State == Written || s.Error == KeyChanged || s.Why == Changed || !s.outdated(n):
			s.isOn(n)
		default:
			s.describe(n)
			s.Place, s.Choice, s.State, s.Error, s.Detail = Place{Why: Changed}, "", "", "", ""
			if n.Other {
				s.Why = Strange
			}
		}
		if !reflect.DeepEqual(*s, was) {
			changed = append(changed, s)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return j.save(ctx, changed...)
}
