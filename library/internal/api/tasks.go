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
	// Waiting is how many changes somebody asked for are in line.
	Waiting int `json:"waiting"`
}

// tasks is asked every few seconds by every open window: the jobs answer from
// memory.
func (s *Server) tasks(*http.Request, *caller) (any, error) {
	out := Tasks{Tasks: []task.Task{}, Failed: []task.Failure{}, Waiting: s.turns.planned()}
	add := func(tasks []task.Task, failed []task.Failure) {
		out.Tasks, out.Failed = append(out.Tasks, tasks...), append(out.Failed, failed...)
	}
	if s.setup.Scans != nil {
		add(s.setup.Scans())
	}
	add(s.measure.Tasks())
	if s.duplicates != nil {
		add(s.duplicates.Tasks())
	}
	if s.sounds != nil {
		add(s.sounds.Tasks())
	}
	if s.bulk != nil {
		add(s.bulk.Tasks())
	}
	if s.sorting != nil {
		add(s.sorting.Tasks())
	}
	if s.imports != nil {
		add(s.imports.Tasks())
	}
	if s.tagging != nil {
		add(s.tagging.Tasks())
	}
	if s.takeIn != nil {
		add(s.takeIn.Tasks())
	}
	for i, t := range out.Tasks {
		if t.WaitingFor == task.ForFiles {
			out.Tasks[i].WaitingFor = s.atTheFiles(t.Kind)
		}
	}
	slices.SortStableFunc(out.Tasks, func(a, b task.Task) int {
		return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.ID, b.ID))
	})
	slices.SortStableFunc(out.Failed, func(a, b task.Failure) int { return b.At.Compare(a.At) })
	out.Failed = out.Failed[:min(len(out.Failed), task.Kept)]
	return out, nil
}

// atTheFiles is what a job of that kind waits for.
func (s *Server) atTheFiles(kind string) string {
	switch {
	case kind != task.Measure && s.duplicates != nil && s.duplicates.Status().Running:
		return waitDuplicates
	case kind != task.Measure && s.measure.Status().AtFiles:
		return waitMeasure
	case s.changing.Load() == 0 && s.setup.Scanning != nil && s.setup.Scanning():
		return waitScan
	}
	return waitChange
}
