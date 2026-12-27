// Package task is what the long jobs say about themselves for the one list
// of all that is under way (docs/plans/task-list.md). A job answers from
// memory: the list is asked for every few seconds.
package task

import (
	"fmt"
	"slices"
	"sync"
	"time"
)

// The jobs.
const (
	Scan       = "scan"
	Measure    = "measure"
	Duplicates = "duplicates"
	Sound      = "sound"
	Bulk       = "bulk"
	Sorting    = "sorting"
	Import     = "import"
	Change     = "change"
	Download   = "download"
)

// The phases of those that have some; the duplicate search names its own.
const (
	Searching = "searching"
	Looking   = "looking"
	Writing   = "writing"
	Undoing   = "undoing"
	Replacing = "replacing"

	Tags  = "tags"
	Paths = "paths"
	Undo  = "undo"
)

// What is counted.
const (
	Songs  = "songs"
	Albums = "albums"
	Files  = "files"
)

// How a job stands.
const (
	Running = "running"
	Waiting = "waiting"
	Paused  = "paused"
)

// What a job waits for, beside what the API finds to be at the files.
const (
	ForAnswer = "answer"
	ForFolder = "folder"
	ForScan   = "scan"
	// ForDownload: they run one after the other.
	ForDownload = "download"
	// ForFiles is for the API to say more exactly: a job knows only that
	// something else is at them.
	ForFiles = "files"
)

// What can be done to a job.
const (
	Stop   = "stop"
	Pause  = "pause"
	Resume = "resume"
)

// KeyNeeded is the Error of a job that ended as AcoustID has to be connected
// first.
const KeyNeeded = "acoustid_key"

// Task is a job under way.
type Task struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Phase string `json:"phase"`
	Name  string `json:"name"`
	Done  int    `json:"done"`
	// Total is 0 where it is not known.
	Total      int       `json:"total"`
	Unit       string    `json:"unit"`
	State      string    `json:"state"`
	WaitingFor string    `json:"waitingFor"`
	Can        []string  `json:"can"`
	Since      time.Time `json:"since"`
	// AtFiles: it holds them at this moment, and is what other changes wait
	// for. For the API alone.
	AtFiles bool `json:"-"`
}

// Wait marks it as waiting.
func (t *Task) Wait(what string) { t.State, t.WaitingFor = Waiting, what }

// Failure is a job that ended with an error, or with some of its songs or
// albums left out.
type Failure struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Phase string `json:"phase"`
	Name  string `json:"name"`
	// Failed and Total are 0 where the job failed as a whole.
	Failed int       `json:"failed"`
	Total  int       `json:"total"`
	Unit   string    `json:"unit"`
	Error  string    `json:"error"`
	At     time.Time `json:"at"`
}

// Finished is a job that got through with nothing left out.
type Finished struct {
	ID    string    `json:"id"`
	Kind  string    `json:"kind"`
	Phase string    `json:"phase"`
	Name  string    `json:"name"`
	Total int       `json:"total"`
	Unit  string    `json:"unit"`
	At    time.Time `json:"at"`
}

// Kept is how many failures are remembered, and how many finished jobs.
const Kept = 20

// Noticed is how long a job has to run to be told of when it is finished: a
// shorter one was never in the list.
const Noticed = 2 * time.Second

// Failures are a job's last ones, the latest first. Its zero value is ready.
type Failures struct {
	mu   sync.Mutex
	last []Failure
}

// Add notes one that happened now.
func (f *Failures) Add(one Failure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	one.At = time.Now()
	one.ID = fmt.Sprintf("%s:%d", one.Kind, one.At.UnixNano())
	f.last = slices.Insert(f.last, 0, one)
	f.last = f.last[:min(len(f.last), Kept)]
}

// All of them.
func (f *Failures) All() []Failure {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.last)
}

// Ends are the last times a job got through, the latest first. Its zero value
// is ready.
type Ends struct {
	mu   sync.Mutex
	last []Finished
}

// Add notes that one begun at since is through now. It takes the place of the
// same job's last time: its page shows only how that is now.
func (e *Ends) Add(one Finished, since time.Time) {
	now := time.Now()
	if now.Sub(since) < Noticed {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	one.At = now
	one.ID = fmt.Sprintf("%s:done:%d", one.Kind, now.UnixNano())
	e.last = slices.DeleteFunc(e.last, func(f Finished) bool { return f.Phase == one.Phase && f.Name == one.Name })
	e.last = slices.Insert(e.last, 0, one)
	e.last = e.last[:min(len(e.last), Kept)]
}

// Finished are all of them.
func (e *Ends) Finished() []Finished {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.last)
}
