package tagging

import (
	"context"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/task"
)

// Progress is how far a running change is.
type Progress struct{ Done, Total int }

// Progress is how far a change being written is; false for any other.
func (j *Job) Progress(id string) (Progress, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	p, ok := j.progress[id]
	return p, ok
}

// Tasks are the changes being written, and those that did not get through. A
// run over many albums tells of its own itself.
func (j *Job) Tasks() ([]task.Task, []task.Failure) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []task.Task
	for id, l := range j.writing {
		t := l.task
		t.Done, t.Total = j.progress[id].Done, j.progress[id].Total
		out = append(out, t)
	}
	return out, j.failed.All()
}

func phaseOf(c store.TagChange) string {
	switch {
	case c.Kind == store.TagUndo:
		return task.Undo
	case c.What == store.ChangePaths:
		return task.Paths
	}
	return task.Tags
}

func (j *Job) listed(c store.TagChange) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.writing == nil {
		j.writing = map[string]*listing{}
	}
	// Files: images beside the songs count as well, and move with them.
	j.writing[c.ID] = &listing{task: task.Task{ID: task.Change + ":" + c.ID, Kind: task.Change, Phase: phaseOf(c), Name: c.Name, Unit: task.Files,
		State: task.Running, Can: []string{}, Since: time.Now(), AtFiles: true}}
}

// unlisted is after a change ended: what the history says of it then counts.
func (j *Job) unlisted(ctx context.Context, c store.TagChange, total int) {
	now, err := j.store.TagChangeByID(ctx, c.ID)
	j.mu.Lock()
	defer j.mu.Unlock()
	f := task.Failure{Kind: task.Change, Phase: phaseOf(c), Name: c.Name, Unit: task.Files}
	state := now.State
	if err == nil {
		f.Total, f.Failed, f.Error = total, max(total-now.Written, 0), now.Error
	} else { // how many is not known then
		j.log.Warn("a change cannot be looked up after it ended", "change", c.ID, "err", err)
		state, f.Error = j.writing[c.ID].state, j.writing[c.ID].key
	}
	delete(j.writing, c.ID)
	if ctx.Err() != nil || state == store.TagDone || state == "" {
		return
	}
	if f.Error == "" {
		f.Error = KeyFailed
	}
	j.failed.Add(f)
}

func (j *Job) setProgress(id string, p *Progress) {
	if j.afterProgress != nil {
		defer j.afterProgress()
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if p == nil {
		delete(j.progress, id)
	} else {
		j.progress[id] = *p
	}
}

// listing is a change in the list of tasks, with how it ended.
type listing struct {
	task       task.Task
	state, key string
}
