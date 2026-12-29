// Package tagbulk matches many albums of the library with MusicBrainz at
// once, and writes what the administrator agrees to (docs/plans/tagging.md).
//
// There is one run at a time: the albums chosen, what was found for each,
// and what became of it. It is kept in the database, so a restart goes on
// where it was. Every album is written as a change of its own through
// internal/tagging, with that one's checks, history and undo.
//
// Albums that may be parts of one are asked about together, and are one album
// of the run where a release holds all of them (join.go).
package tagbulk

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/loudness"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tagrun"
	"github.com/mihaitom/beacon/library/internal/task"
)

// The states of a Run.
const (
	RunSearching = "searching"
	RunStopped   = "stopped" // with albums not looked for yet
	RunReady     = "ready"
	RunWriting   = "writing" // the search pauses meanwhile
	RunUndoing   = "undoing"
)

// The states of an Album.
const (
	Waiting     = "waiting"
	Unavailable = "unavailable" // no answer yet, asked again later
	None        = "none"        // MusicBrainz does not have it
	Found       = "found"
	Queued      = "queued"
	Writing     = "writing" // or being taken back
	Written     = "written"
	Failed      = "failed"
	Undone      = "undone"
	Done        = "done" // settled by hand, or put aside
)

var (
	ErrBusy    = errors.New("albums are being written")
	ErrNothing = errors.New("no album for that")
)

// Effect is what one way of writing would do to an album.
type Effect struct {
	Fields []string `json:"fields"`
	Songs  int      `json:"songs"`
	Cover  bool     `json:"cover"`
	// Regroups: it would split the album or join it with another. Never
	// agreed to here.
	Regroups bool `json:"regroups"`
}

func (e Effect) empty() bool { return len(e.Fields) == 0 && !e.Cover }

// Album is an album of the run, as the page gets it.
type Album struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Artist   string `json:"artist"`
	CoverArt string `json:"coverArt"`
	Songs    int    `json:"songs"`
	State    string `json:"state"`
	Release  string `json:"release"` // its id at MusicBrainz
	Clear    bool   `json:"clear"`
	// Incomplete: sure as well, only songs of the album are missing.
	Incomplete bool              `json:"incomplete"`
	Doubts     []importing.Doubt `json:"doubts"`
	Missing    Effect            `json:"missing"`
	All        Effect            `json:"all"`
	Locked     int               `json:"locked"`
	// Hardlinked files count among Locked unless the run writes them.
	Hardlinked int    `json:"hardlinked"`
	Error      string `json:"error"`
	Detail     string `json:"detail"`
	// ChangeID is the change that wrote into its files, all or some.
	ChangeID string `json:"changeId"`
	// Kept: undone but for values somebody changed since.
	Kept bool `json:"kept"`
	// Retry is what trying a failed one again does, "" for nothing.
	Retry string `json:"retry"`
	// Parts are the albums a joined one is made of, the largest first, whose
	// id it has. Empty for any other.
	Parts []Part `json:"parts"`
	// Joins: one release has a track of its own for every song of them.
	Joins bool `json:"joins"`
	// Akin are albums of the run it was asked for with, and no release
	// showed that they are one.
	Akin []Ref `json:"akin"`
	// Beside are albums not in the run that may be parts of it.
	Beside []Ref `json:"beside"`
	// Unknown is how many of its songs were listened to and AcoustID does
	// not know. No doubt: that is common for rare music.
	Unknown int `json:"unknown"`
}

// Part is an album of the library that is searched for with others as one.
type Part struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Artist   string `json:"artist"`
	CoverArt string `json:"coverArt"`
	Songs    int    `json:"songs"`
}

// Ref names another album.
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// What Retry says.
const (
	RetryWrite  = "write"
	RetrySearch = "search" // looked for anew: its files are other ones by now
	RetryUndo   = "undo"
)

// Run is all of it.
type Run struct {
	ID        string   `json:"id"`
	CreatedAt int64    `json:"createdAt"`
	State     string   `json:"state"`
	Searched  int      `json:"searched"`
	Total     int      `json:"total"`
	Writing   Progress `json:"writing"`
	Undoable  int      `json:"undoable"`
	// Unreachable: a library's folder is, and all waits for it.
	Unreachable bool `json:"unreachable"`
	// Listen is how it listens to the songs, "" for not at all.
	Listen string `json:"listen"`
	// Hardlinks: files with a second name are written too.
	Hardlinks bool `json:"hardlinks"`
	// KeyNeeded: it was stopped as AcoustID wants a key first.
	KeyNeeded bool `json:"keyNeeded"`
	// Rev names this state. Full is false for only what changed since one.
	Rev    string  `json:"rev"`
	Full   bool    `json:"full"`
	Albums []Album `json:"albums"`
}

// Progress is how many albums of a writing or an undo are through.
type Progress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// album is an Album with what is under way. It is replaced as a whole,
// never changed, so whoever holds one sees whether it still counts.
type album struct {
	Album
	// Task is what a queued album waits for: Missing, All or taskUndo.
	Task string `json:"task,omitempty"`
	// Seen are the last changes to its songs when its task began: any other
	// is its own.
	Seen []string `json:"seen,omitempty"`
	// Before is the state it was queued in.
	Before string `json:"before,omitempty"`
	// UndoFailed: it failed at being taken back, not at being written.
	UndoFailed bool `json:"undoFailed,omitempty"`
	// Earlier are changes from before ChangeID, the last one last: what got
	// written of an album before it was tried again.
	Earlier []string `json:"earlier,omitempty"`
	// Pieces are what is kept of each of Parts beside it.
	Pieces []piece `json:"pieces,omitempty"`
	// Group is the release group of what was found.
	Group string `json:"group,omitempty"`
	// Judged is the importing.Judging it was found by.
	Judged int `json:"judged,omitempty"`
	// Cover is who else has one for an album without, where its release has
	// none: coverElsewhere or coverNowhere, "" where that is not known.
	Cover string `json:"cover,omitempty"`
	// Apart are albums it was taken apart from by hand, Asked the unions with
	// it that no release has shown to be one (unionKey).
	Apart []string `json:"apart,omitempty"`
	Asked []string `json:"asked,omitempty"`

	// was is its id until it is put, where that is another.
	was string
	// question: it is none of the run, but some of it to be asked about.
	question *question

	rev    uint64
	awayAt time.Time
	tries  int // no answer although others got one
}

const taskUndo = "undo"

func (a *album) busy() bool { return a.State == Queued || a.State == Writing }

func (a *album) unsearched() bool { return a.State == Waiting || a.State == Unavailable }

// outdated: it may be in doubt by now, or no longer.
func (a *album) outdated() bool {
	return a.State == Found && importing.JudgedAnew(a.Clear || a.Incomplete, a.Judged)
}

// anew is an album to be looked for once more.
func (a *album) anew() *album {
	return &album{Album: Album{ID: a.ID, Name: a.Name, Artist: a.Artist, CoverArt: a.CoverArt, Songs: a.Songs, State: Waiting,
		ChangeID: a.ChangeID, Parts: a.Parts, Akin: a.Akin, Beside: a.Beside},
		Earlier: a.Earlier, Pieces: a.Pieces, Apart: a.Apart, Asked: a.Asked}
}

func (a *album) undoable() bool {
	return a.ChangeID != "" && !a.busy() && a.State != Undone
}

func (a *album) effect(mode string) Effect {
	if mode == All {
		return a.All
	}
	return a.Missing
}

// unqueued is a queued album as it was before.
func (a *album) unqueued() *album {
	next := *a
	switch {
	case a.Before != "":
		next.State = a.Before
	case a.Task == taskUndo:
		next.State = Written
	default:
		next.State = Found
	}
	next.Task, next.Seen, next.Before = "", nil, ""
	return &next
}

// found is what is kept of a match beside the album.
type found struct {
	Release json.RawMessage `json:"release"`
	// The changes of the two ways, with the values they really write.
	Missing []tagging.Change `json:"missing"`
	All     []tagging.Change `json:"all"`
	// Together are all songs of a joined album.
	Together []string `json:"together,omitempty"`
}

// Rules are the API's: when files may be written, and how a refusal is
// named to the app.
type Rules = tagrun.Rules

// Job is the run and the worker on it.
type Job struct {
	store   *store.Store
	tagging *tagging.Job
	matcher importing.Matcher
	log     *slog.Logger
	turn    tagrun.Turn

	// changing is held for as long as albums are changed in the database
	// and then in memory; mu only for the memory, so a page is answered
	// while the database is busy.
	changing sync.Mutex
	mu       sync.Mutex
	run      *store.BulkRun
	albums   []*album
	at       map[string]int
	late     []*question
	rev      tagrun.Revision
	progress Progress
	// halted: Stop came while an album waited for its turn.
	halted    bool
	cancelAsk context.CancelFunc
	// asked is the album searched for at the moment.
	asked    *album
	answered time.Time // by MusicBrainz, the last time
	pausedTo time.Time
	// unreachable: pausedTo is for a library's folder to come back.
	unreachable bool
	keyNeeded   bool
	// For the list of tasks: since when it does what it does, and the
	// albums that failed in this phase.
	since  time.Time
	tally  map[string]*tally // by phase
	failed task.Failures
	ends   task.Ends

	// The worker's alone: albums written since the last regrouping, when the
	// first of them was, and until when nothing is tried after a refusal.
	ungrouped    []string
	ungroupedAt  time.Time
	regroupAfter time.Time

	wake chan struct{}
	now  func() time.Time
	// fingerprint is what AcoustID looks a file up by.
	fingerprint func(ctx context.Context, path string) (string, error)
}

// New is a job without a run until Load; matcher may be nil without connect.
func New(s *store.Store, t *tagging.Job, matcher importing.Matcher, log *slog.Logger) *Job {
	return &Job{store: s, tagging: t, matcher: matcher, log: log, at: map[string]int{}, tally: map[string]*tally{},
		wake: make(chan struct{}, 1), now: time.Now, turn: tagrun.Turn{Patience: time.Second},
		fingerprint: func(ctx context.Context, path string) (string, error) {
			return duplicates.LookupFingerprint(ctx, loudness.FFmpeg(), path)
		}}
}

// WithRules is needed before Run.
func (j *Job) WithRules(r Rules) *Job {
	j.turn.Rules = r
	return j
}

// Available says whether MusicBrainz can be asked at all.
func (j *Job) Available() bool { return j.matcher != nil }

// Writing says whether albums are being written or taken back.
func (j *Job) Writing() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.ContainsFunc(j.albums, (*album).busy)
}

// begin makes albums the run, in memory. mu is held.
func (j *Job) begin(run *store.BulkRun, albums []*album) {
	if j.cancelAsk != nil {
		j.cancelAsk()
	}
	j.run, j.late, j.keyNeeded = run, nil, false
	j.rev.N, j.progress = 0, Progress{}
	j.turn.Hold(false)
	j.since, j.tally = time.Now(), map[string]*tally{}
	j.list(albums)
}

// list makes albums those of the run. The page is told of changed albums
// only, not of any that are gone, so it gets all of them the next time. mu
// is held.
func (j *Job) list(albums []*album) {
	j.albums, j.at, j.rev.Nonce = albums, make(map[string]int, len(albums)), store.NewID()
	for i, a := range albums {
		j.at[a.ID] = i
	}
}

func (j *Job) poke() {
	tagrun.Poke(j.wake)
}

func row(a *album, f *found) (store.BulkAlbum, error) {
	shown, err := json.Marshal(a)
	out := store.BulkAlbum{AlbumID: a.ID, Was: a.was, Shown: shown}
	if err != nil || f == nil {
		return out, err
	}
	out.Found, err = store.Pack(f)
	return out, err
}

func (j *Job) found(ctx context.Context, id string) (found, error) {
	var f found
	packed, err := j.store.BulkFound(ctx, id)
	if err != nil || len(packed) == 0 {
		return f, err
	}
	return f, store.Unpack(packed, &f)
}

// put replaces albums, in the database first. changing is held. In memory
// they change even when the database refuses: what was written into files
// is so either way, and the worker must get on.
func (j *Job) put(ctx context.Context, f *found, albums ...*album) error {
	if len(albums) == 0 {
		return nil
	}
	rows := make([]store.BulkAlbum, len(albums))
	for i, a := range albums {
		var err error
		if rows[i], err = row(a, f); err != nil {
			return err
		}
	}
	err := j.store.SaveBulkAlbums(context.WithoutCancel(ctx), rows)
	j.mu.Lock()
	defer j.mu.Unlock()
	renamed := false
	for _, a := range albums {
		if i, ok := j.at[cmp.Or(a.was, a.ID)]; ok {
			j.rev.N++
			renamed = renamed || a.was != ""
			a.rev, a.was = j.rev.N, ""
			j.albums[i] = a
		}
	}
	if renamed {
		j.list(j.albums)
	}
	return err
}

// replace puts next in was's place, unless something else happened to it.
func (j *Job) replace(ctx context.Context, was, next *album, f *found) bool {
	j.changing.Lock()
	defer j.changing.Unlock()
	j.mu.Lock()
	i, ok := j.at[was.ID]
	still := ok && j.albums[i] == was
	j.mu.Unlock()
	if !still {
		return false
	}
	if err := j.put(ctx, f, next); err != nil {
		j.log.Error("an album of the bulk run not recorded", "album", was.Name, "err", err)
	}
	return true
}

// change replaces every album f answers another one for, and says how many.
func (j *Job) change(ctx context.Context, f func(*album) *album) (int, error) {
	j.mu.Lock()
	all := slices.Clone(j.albums)
	j.mu.Unlock()
	var next []*album
	for _, a := range all {
		if n := f(a); n != nil {
			next = append(next, n)
		}
	}
	return len(next), j.put(ctx, nil, next...)
}

// Status is the run, or only its albums changed after the state since
// names; nil without a run.
func (j *Job) Status(ctx context.Context, since string) (*Run, error) {
	if err := j.followHistory(ctx); err != nil {
		return nil, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.run == nil {
		return nil, nil
	}
	after, full := j.rev.Since(since)
	out := &Run{ID: j.run.ID, CreatedAt: j.run.CreatedAt, State: j.state(), Total: len(j.albums),
		Rev: j.rev.String(), Full: full, Listen: j.run.Listen, Hardlinks: j.run.Hardlinks, KeyNeeded: j.keyNeeded, Albums: []Album{}}
	out.Unreachable = j.unreachable && out.State != RunReady && out.State != RunStopped
	if out.State == RunWriting || out.State == RunUndoing {
		out.Writing = j.progress
	}
	for _, a := range j.albums {
		if !a.unsearched() {
			out.Searched++
		}
		if a.undoable() {
			out.Undoable++
		}
		if full || a.rev > after {
			out.Albums = append(out.Albums, a.shown())
		}
	}
	return out, nil
}

func (a *album) shown() Album {
	out := a.Album
	// Kept while it waits to be tried again, for Stop.
	if a.State != Failed {
		out.Error, out.Detail = "", ""
	}
	out.Retry = a.retry()
	out.Doubts = append([]importing.Doubt{}, a.Doubts...)
	out.Parts = append([]Part{}, a.Parts...)
	out.Akin, out.Beside = append([]Ref{}, a.Akin...), append([]Ref{}, a.Beside...)
	for _, e := range []*Effect{&out.Missing, &out.All} {
		e.Fields = append([]string{}, e.Fields...)
	}
	return out
}

// state is the run's. mu is held.
func (j *Job) state() string {
	for _, a := range j.albums {
		if a.busy() {
			if a.Task == taskUndo {
				return RunUndoing
			}
			return RunWriting
		}
	}
	switch {
	case j.searched():
		return RunReady
	case j.run.Searching:
		return RunSearching
	}
	return RunStopped
}

// searched: nothing is left to ask about. mu is held.
func (j *Job) searched() bool {
	return !slices.ContainsFunc(j.albums, (*album).unsearched) &&
		!slices.ContainsFunc(j.late, func(q *question) bool { _, still := j.asking(q); return still })
}

// Tasks is the run while something is done about it, and what failed.
func (j *Job) Tasks() ([]task.Task, []task.Failure) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.run == nil {
		return nil, j.failed.All()
	}
	held, atFiles := j.turn.State()
	t := task.Task{Kind: task.Bulk, Done: j.progress.Done, Total: j.progress.Total, Unit: task.Albums, State: task.Running,
		Can: []string{task.Stop}, Since: j.since, AtFiles: atFiles}
	switch j.state() {
	case RunWriting:
		t.Phase = task.Writing
	case RunUndoing:
		t.Phase = task.Undoing
	case RunSearching:
		t.Phase, t.Done, t.Total = task.Searching, 0, len(j.albums)
		next := false
		for _, a := range j.albums {
			if !a.unsearched() {
				t.Done++
			}
			next = next || a.State == Waiting
		}
		// Those without an answer are asked for again minutes later.
		if j.pausedTo.After(j.now()) || (!next && j.cancelAsk == nil) {
			t.Wait(task.ForAnswer)
		}
	default:
		return nil, j.failed.All()
	}
	t.ID = fmt.Sprintf("%s:%s:%s", task.Bulk, j.run.ID, t.Phase)
	switch {
	case j.unreachable:
		t.Wait(task.ForFolder)
	case held:
		t.Wait(task.ForFiles)
	}
	return []task.Task{t}, j.failed.All()
}

// Finished are the times it got through lately.
func (j *Job) Finished() []task.Finished { return j.ends.Finished() }

// phaseOf is what a queued album's task makes the run do.
func phaseOf(what string) string {
	if what == taskUndo {
		return task.Undoing
	}
	return task.Writing
}

// tell notes how writing the albums went, once none is written any more. mu is
// held.
func (j *Job) tell() {
	if slices.ContainsFunc(j.albums, (*album).busy) {
		return
	}
	// Trying albums again can be both.
	for _, phase := range []string{task.Writing, task.Undoing} {
		if t := j.tally[phase]; t != nil && t.failed > 0 {
			j.failed.Add(task.Failure{Kind: task.Bulk, Phase: phase, Failed: t.failed, Total: t.total, Unit: task.Albums})
			t.failed = 0
		} else if t != nil && t.total > 0 && !t.stopped {
			j.ends.Add(task.Finished{Kind: task.Bulk, Phase: phase, Total: t.total, Unit: task.Albums}, j.since)
		}
		delete(j.tally, phase)
	}
}

// tally is how many albums a phase was about, and how many of them failed.
type tally struct {
	total, failed int
	stopped       bool // some of them were called off
}

func (j *Job) count(phase string) *tally {
	if j.tally[phase] == nil {
		j.tally[phase] = &tally{}
	}
	return j.tally[phase]
}

// followHistory: a single album can be taken back in the history too, and
// that be taken back again.
func (j *Job) followHistory(ctx context.Context) error {
	var ids []string
	j.mu.Lock()
	for _, a := range j.albums {
		if a.ChangeID != "" && (a.State == Written || a.State == Undone) {
			ids = append(ids, a.ChangeID)
		}
	}
	j.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	undone, err := j.store.TagChangesUndone(ctx, ids)
	if err != nil {
		return err
	}
	differs := func(a *album) *album {
		is, known := undone[a.ChangeID]
		if !known || (a.State != Written && a.State != Undone) || is == (a.State == Undone) {
			return nil
		}
		next := *a
		if next.State = Written; is && !next.earlier() {
			next.State = Undone
		}
		return &next
	}
	j.mu.Lock()
	stale := slices.ContainsFunc(j.albums, func(a *album) bool { return differs(a) != nil })
	j.mu.Unlock()
	if !stale {
		return nil
	}
	j.changing.Lock()
	defer j.changing.Unlock()
	_, err = j.change(ctx, differs)
	return err
}

// Search starts a run over albums, in place of the one there is. listen is
// "", ListenKnown or ListenAll.
func (j *Job) Search(ctx context.Context, chosen []store.AlbumGap, listen string) error {
	j.changing.Lock()
	defer j.changing.Unlock()
	if j.Writing() {
		return ErrBusy
	}
	if len(chosen) == 0 {
		return ErrNothing
	}
	run := &store.BulkRun{ID: store.NewID(), CreatedAt: j.now().Unix(), Searching: true, Listen: listen}
	albums, err := j.gather(ctx, chosen)
	if err != nil {
		return err
	}
	rows := make([]store.BulkAlbum, len(albums))
	for i, a := range albums {
		if rows[i], err = row(a, nil); err != nil {
			return err
		}
	}
	if err := j.store.ReplaceBulkRun(ctx, *run, rows); err != nil {
		return err
	}
	j.mu.Lock()
	j.begin(run, albums)
	j.pausedTo = time.Time{}
	j.mu.Unlock()
	j.poke()
	return nil
}

// Discard forgets the run.
func (j *Job) Discard(ctx context.Context) error {
	j.changing.Lock()
	defer j.changing.Unlock()
	if j.Writing() {
		return ErrBusy
	}
	if err := j.store.DropBulkRun(ctx); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.begin(nil, nil)
	return nil
}

// Stop ends the writing after the album it is at, or else the search.
func (j *Job) Stop(ctx context.Context) error {
	j.changing.Lock()
	defer j.changing.Unlock()
	if !j.Writing() {
		return j.setSearching(ctx, false)
	}
	off := map[string]int{}
	n, err := j.change(ctx, func(a *album) *album {
		if a.State != Queued {
			return nil
		}
		off[phaseOf(a.Task)]++
		return a.unqueued()
	})
	j.mu.Lock()
	defer j.mu.Unlock()
	j.halted = true
	j.progress.Total -= n
	for phase, n := range off {
		j.count(phase).total -= n
		j.count(phase).stopped = true
	}
	j.tell()
	return err
}

// Resume goes on searching.
func (j *Job) Resume(ctx context.Context) error {
	j.changing.Lock()
	defer j.changing.Unlock()
	return j.setSearching(ctx, true)
}

func (j *Job) setSearching(ctx context.Context, on bool) error {
	if err := j.store.SetBulkSearching(ctx, on); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.run == nil {
		return nil
	}
	run := *j.run
	if on && !run.Searching {
		j.since = time.Now()
	}
	run.Searching = on
	j.run = &run
	j.pausedTo, j.keyNeeded = time.Time{}, false
	if !on && j.cancelAsk != nil {
		j.cancelAsk()
	}
	j.poke()
	return nil
}

// SetHardlinks says whether files with a second name are written too. The
// albums with any are looked at anew, as what a match would do to them is
// something else now.
func (j *Job) SetHardlinks(ctx context.Context, on bool) error {
	j.changing.Lock()
	defer j.changing.Unlock()
	if j.Writing() {
		return ErrBusy
	}
	j.mu.Lock()
	same := j.run == nil || j.run.Hardlinks == on
	j.mu.Unlock()
	if same {
		return nil
	}
	if err := j.store.SetBulkHardlinks(ctx, on); err != nil {
		return err
	}
	j.mu.Lock()
	run := *j.run
	run.Hardlinks = on
	j.run = &run
	var asked *album
	if run.Searching {
		asked = j.asked
	}
	j.mu.Unlock()
	n, err := j.change(ctx, func(a *album) *album {
		if a == asked {
			// Its files were read as the switch was before: another one in its
			// place has that search count for nothing (replace).
			again := *a
			return &again
		}
		if a.Hardlinked == 0 || a.State != Found && a.retry() != RetryWrite {
			return nil
		}
		return a.anew()
	})
	if n == 0 || err != nil {
		return err
	}
	return j.setSearching(ctx, true)
}

func (j *Job) hardlinks() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.run != nil && j.run.Hardlinks
}

// Write queues the albums among ids that mode does something to; none is
// no error. Those that failed are tried again, each as retry says.
func (j *Job) Write(ctx context.Context, ids []string, mode string) error {
	chosen := set(ids)
	err := j.queue(ctx, mode, RunUndoing, func(a *album) bool {
		return chosen[a.ID] && (a.State == Found || a.retry() == RetryWrite) && !a.effect(mode).empty()
	})
	if err != nil {
		return err
	}
	if err := j.queue(ctx, taskUndo, RunUndoing, func(a *album) bool { return chosen[a.ID] && a.retry() == RetryUndo }); err != nil {
		return err
	}
	j.changing.Lock()
	defer j.changing.Unlock()
	n, err := j.change(ctx, func(a *album) *album {
		if !chosen[a.ID] || a.retry() != RetrySearch {
			return nil
		}
		return a.anew()
	})
	if n == 0 || err != nil {
		return err
	}
	return j.setSearching(ctx, true)
}

// again are the failures that only another look at the files or another
// question gets past.
var again = []string{tagging.KeyChanged, keyNoAnswer, keyNoSound, keyUnreadable, keyCoverLeft, keyTooMany}

// retry is what trying a failed album again comes down to. Once anything was
// written into its files, the values worked out before are for other ones.
func (a *album) retry() string {
	switch {
	case a.State != Failed:
		return ""
	case a.UndoFailed && a.ChangeID != "":
		return RetryUndo
	case a.UndoFailed, a.ChangeID != "", slices.Contains(again, a.Error),
		// Songs came to its parts, or left them.
		a.joined() && a.Error == keyRegroups:
		return RetrySearch
	}
	return RetryWrite
}

// earlier goes on to the change before ChangeID, false without one.
func (a *album) earlier() bool {
	n := len(a.Earlier)
	if n == 0 {
		return false
	}
	a.ChangeID, a.Earlier = a.Earlier[n-1], a.Earlier[:n-1:n-1]
	return true
}

func set(ids []string) map[string]bool {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}

// Undo queues every album written to be taken back.
func (j *Job) Undo(ctx context.Context) error {
	return j.queue(ctx, taskUndo, RunWriting, (*album).undoable)
}

// queue gives albums a task, refused while the opposite is under way.
func (j *Job) queue(ctx context.Context, what, not string, which func(*album) bool) error {
	j.changing.Lock()
	defer j.changing.Unlock()
	j.mu.Lock()
	refused := j.run != nil && j.state() == not
	j.mu.Unlock()
	if refused {
		return ErrBusy
	}
	n, err := j.change(ctx, func(a *album) *album {
		if a.busy() || !which(a) {
			return nil
		}
		next := *a
		next.State, next.Task, next.Before = Queued, what, a.State
		return &next
	})
	if n == 0 {
		return err // pressed twice, or settled meanwhile
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.halted = false
	if j.progress.Total == 0 {
		j.since, j.tally = time.Now(), map[string]*tally{}
	}
	j.count(phaseOf(what)).total += n
	j.progress.Total += n
	// Writing goes first, and MusicBrainz can take minutes.
	if j.cancelAsk != nil {
		j.cancelAsk()
	}
	j.poke()
	return err
}

// Done puts albums aside that are not being written.
func (j *Job) Done(ctx context.Context, ids []string) error {
	chosen := set(ids)
	j.changing.Lock()
	defer j.changing.Unlock()
	_, err := j.change(ctx, func(a *album) *album {
		if a.busy() || a.State == Written || a.State == Undone || a.State == Done || !chosen[a.ID] {
			return nil
		}
		next := *a
		next.State = Done
		return &next
	})
	return err
}

// Back puts albums that were put aside in line again. They are searched for
// anew, as they may have been changed on their own page.
func (j *Job) Back(ctx context.Context, ids []string) error {
	chosen := set(ids)
	j.changing.Lock()
	defer j.changing.Unlock()
	n, err := j.change(ctx, func(a *album) *album {
		if a.State != Done || !chosen[a.ID] {
			return nil
		}
		return a.anew()
	})
	if n == 0 || err != nil {
		return err
	}
	return j.setSearching(ctx, true)
}

// Release is the release found for an album, null without one.
func (j *Job) Release(ctx context.Context, id string) (json.RawMessage, error) {
	f, err := j.found(ctx, id)
	if len(f.Release) == 0 {
		return json.RawMessage("null"), err
	}
	return f.Release, err
}
