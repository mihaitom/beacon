package api

import (
	"cmp"
	"net/http"
	"slices"

	"github.com/mihaitom/beacon/library/internal/task"
)

// Tasks is all that is under way in the library, for the list the app shows
// everywhere (docs/plans/task-list.md).
type Tasks struct {
	Tasks  []task.Task    `json:"tasks"`
	Failed []task.Failure `json:"failed"`
	// Finished are those that got through, for the app to show until somebody
	// has seen to them.
	Finished []task.Finished `json:"finished"`
	// Waiting is how many changes somebody asked for are in line.
	Waiting int `json:"waiting"`
	// InTheWay is the id of the task they wait for, "" with nobody waiting or
	// where it is none of these.
	InTheWay string `json:"inTheWay"`
}

type job interface {
	Tasks() ([]task.Task, []task.Failure)
}

// finisher is a job with something to come back to when it is through. A
// single change and a download have none: a notice tells of them.
type finisher interface{ Finished() []task.Finished }

// tasks is asked every few seconds by every open window: the jobs answer from
// memory.
func (s *Server) tasks(*http.Request, *caller) (any, error) {
	out := Tasks{Tasks: []task.Task{}, Failed: []task.Failure{}, Finished: []task.Finished{}, Waiting: s.turns.planned()}
	if s.setup.Scans != nil {
		// Not told of when finished: one runs after every new file.
		tasks, _ := s.setup.Scans()
		out.Tasks = append(out.Tasks, tasks...)
	}
	add := func(j job) {
		tasks, failed := j.Tasks()
		out.Tasks, out.Failed = append(out.Tasks, tasks...), append(out.Failed, failed...)
		// After its tasks: one that ends in between is in both, not in neither.
		if f, ok := j.(finisher); ok {
			out.Finished = append(out.Finished, f.Finished()...)
		}
	}
	add(s.measure)
	if s.duplicates != nil {
		add(s.duplicates)
	}
	if s.sounds != nil {
		add(s.sounds)
	}
	if s.bulk != nil {
		add(s.bulk)
	}
	if s.sorting != nil {
		add(s.sorting)
	}
	if s.imports != nil {
		add(s.imports)
	}
	if s.tagging != nil {
		add(s.tagging)
	}
	if s.takeIn != nil {
		add(s.takeIn)
	}
	for i, t := range out.Tasks {
		if t.WaitingFor == task.ForFiles {
			out.Tasks[i].WaitingFor = cmp.Or(s.atTheFiles(t.Kind), waitChange)
		}
	}
	if out.Waiting > 0 {
		out.InTheWay = s.inTheWay(out.Tasks)
	}
	slices.SortStableFunc(out.Tasks, func(a, b task.Task) int {
		return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.ID, b.ID))
	})
	slices.SortStableFunc(out.Failed, func(a, b task.Failure) int { return b.At.Compare(a.At) })
	out.Failed = out.Failed[:min(len(out.Failed), task.Kept)]
	slices.SortStableFunc(out.Finished, func(a, b task.Finished) int { return b.At.Compare(a.At) })
	out.Finished = out.Finished[:min(len(out.Finished), task.Kept)]
	return out, nil
}

// atTheFiles is what a job of that kind, or a click for "", waits for; "" when
// nothing is in the way right now.
func (s *Server) atTheFiles(kind string) string {
	switch {
	case kind != task.Measure && s.duplicates != nil && s.duplicates.Status().Running:
		return waitDuplicates
	case kind != task.Measure && s.measure.Status().AtFiles:
		// Without how far it is: it lets go after the song it is at.
		return waitMeasure
	case s.changing.Load() > 0:
		return waitChange
	case s.setup.Scanning != nil && s.setup.Scanning():
		return waitScan
	}
	return ""
}

// inTheWay is the id of the task clicks wait for, "" where it is none of them.
func (s *Server) inTheWay(tasks []task.Task) string {
	what := s.atTheFiles("")
	kinds := map[string]string{waitDuplicates: task.Duplicates, waitMeasure: task.Measure, waitScan: task.Scan}
	for _, t := range tasks {
		if t.Kind == kinds[what] || (what == waitChange && t.AtFiles) {
			return t.ID
		}
	}
	return ""
}
