// Package sorting puts the songs of one artist onto the albums they belong
// on, by the library's settings (docs/plans/tagging.md, "Sorting an artist's
// albums").
//
// There is one run at a time: every song of the artist, where connect says it
// belongs (connect/core/song_sort.py), and what became of it. It is kept in
// the database, so a restart goes on where it was. Every album is written as
// a change of its own through internal/tagging, with that one's checks,
// history and undo.
package sorting

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/task"
)

// The states of a Run.
const (
	Looking = "looking"
	Stopped = "stopped" // with songs not looked up yet
	Ready   = "ready"
	Writing = "writing"
	Undoing = "undoing"
)

// The states of a Song, "" while nothing was done to it.
const (
	Queued  = "queued" // to be written, or taken back
	Written = "written"
	Failed  = "failed"
	Undone  = "undone"
)

// The Whys used here; connect/core/song_sort.py has the others.
const (
	moves   = "moves"
	alone   = "alone"
	Strange = "strange" // it sounds like another song than its tags say
	Gone    = "gone"
	Unknown = "unknown" // also connect's
	Changed = "changed" // by somebody else, since it was looked up
)

// What the administrator can say about a song.
const (
	Skip = "skip" // it stays
	Take = "take" // the other version will do (Place.Maybe)
)

// Why a song was not written, beside the reasons of internal/tagging.
const (
	KeyChanged   = "changed_since"
	KeyTrackGone = "track_gone"
	KeyNoCover   = "cover_unreachable"
	KeyLocked    = "locked"
	KeyTaken     = "track_taken"
	KeyNoAnswer  = "no_answer"
)

var (
	ErrBusy        = errors.New("songs are being written")
	ErrNothing     = errors.New("the artist has no songs")
	ErrUnavailable = errors.New("MusicBrainz cannot be asked")
)

const (
	// connect answers within three minutes, a second or two a song.
	lookedUpAtOnce = 20
	// connect takes 500 files for a release at most.
	writtenAtOnce = 500
	// Songs written are regrouped into their albums after so long at most.
	regroupWithin = 5 * time.Minute
)

// Options are what the administrator sets for a run.
type Options struct {
	// Compilations is dissolve, equal or gather, "" as the settings say.
	Compilations string `json:"compilations"`
	// Whole takes apart what is mostly there as well.
	Whole bool `json:"whole"`
	// Fresh places all songs anew, whatever they are on, for the fullest albums.
	Fresh bool `json:"fresh"`
	// Alone names the album for songs that came out on compilations only, ""
	// to leave them on as few of those as possible.
	Alone string `json:"alone"`
}

// Song is a song of the run, as the page gets it.
type Song struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	AlbumID  string  `json:"albumId"`
	Album    string  `json:"album"`
	CoverArt string  `json:"coverArt"`
	Duration float64 `json:"duration"`
	Release  string  `json:"release"`
	Place
	Choice   string `json:"choice"`
	State    string `json:"state"`
	Error    string `json:"error"`
	Detail   string `json:"detail"`
	ChangeID string `json:"changeId"`

	looked bool
	// unknowable: connect fails on this one, so it is not asked about again.
	unknowable bool
	// recording is the one it was looked up as.
	recording string
	rev       uint64
}

// kept is a Song in the database.
type kept struct {
	Song
	Looked     bool   `json:"looked"`
	Unknowable bool   `json:"unknowable,omitempty"`
	Recording  string `json:"recording,omitempty"`
}

// goal is where a song goes, "" for nowhere, and the track there, nil for the
// album of those set aside.
func (s *Song) goal() (string, *Target) {
	switch {
	case s.Choice == Skip:
	case s.Choice == Take && s.Maybe != nil:
		return s.Maybe.Release, s.Maybe
	case s.Why == moves && s.To != nil:
		return s.To.Release, s.To
	case s.Why == alone && s.By != nil:
		return alone + " " + cmp.Or(s.By.ID, s.By.Name), nil
	}
	return "", nil
}

// suggested is where it would go, nil where that is no release.
func (s *Song) suggested() *Target {
	if s.Why == moves {
		return s.To
	}
	return s.Maybe
}

func (s *Song) open() bool { return s.State != Queued && s.State != Written }

// Run is all of it.
type Run struct {
	ID        string  `json:"id"`
	CreatedAt int64   `json:"createdAt"`
	ArtistID  string  `json:"artistId"`
	Artist    string  `json:"artist"`
	Options   Options `json:"options"`
	// Compilations is what became of Options.Compilations.
	Compilations string `json:"compilations"`
	State        string `json:"state"`
	Looked       int    `json:"looked"`
	Total        int    `json:"total"`
	// Done and Doing are the songs of a writing or an undo.
	Done  int `json:"done"`
	Doing int `json:"doing"`
	// Hardlinks: files with a second name are written too.
	Hardlinks bool `json:"hardlinks"`
	// Waiting for an answer that did not come.
	Waiting bool `json:"waiting"`
	// Unreachable: a library's folder is, and all waits for it.
	Unreachable bool `json:"unreachable"`
	// Rev names this state. Full is false for only what changed since one.
	Rev   string  `json:"rev"`
	Full  bool    `json:"full"`
	Songs []*Song `json:"songs"`
}

// Rules are the API's: when files may be written, and how a refusal is named
// to the app.
type Rules struct {
	Guard tagging.Guard
	Busy  func(error) bool
	Name  func(error) (key, detail string)
}

// Job is the run and the worker on it.
type Job struct {
	store   *store.Store
	tagging *tagging.Job
	sorter  Sorter // nil without connect
	log     *slog.Logger
	rules   Rules

	mu    sync.Mutex
	run   *Run
	at    map[string]*Song
	rev   uint64
	nonce string
	// epoch is another one whenever an answer still to come is of no use.
	epoch  int
	cancel context.CancelFunc
	// active: an album is being written at this moment.
	active bool
	// For the list of tasks: since when the run is in its state, whether a
	// change waits for the files, and the songs that failed in this phase.
	since  time.Time
	held   bool
	phase  string
	unsaid int
	failed task.Failures
	ends   task.Ends
	atFile bool
	// entered is for tests only.
	entered func()
	batch   int    // songs of the album being written
	stuck   string // what a step that did not work waits for
	odd     int    // steps in a row that failed for no reason to wait for

	// The worker's alone.
	ungrouped time.Time           // since when, zero for none
	ahead     map[string]*fetched // by release

	wake     chan struct{}
	atOnce   int           // songs written together
	patience time.Duration // before the library is asked again
	pause    time.Duration // before MusicBrainz is
}

// New is a job without a run until Load.
func New(s *store.Store, t *tagging.Job, sorter Sorter, log *slog.Logger) *Job {
	return &Job{store: s, tagging: t, sorter: sorter, log: log, at: map[string]*Song{}, nonce: store.NewID(), ahead: map[string]*fetched{},
		wake: make(chan struct{}, 1), atOnce: writtenAtOnce, patience: time.Second, pause: 20 * time.Second}
}

// WithRules is needed before Run.
func (j *Job) WithRules(r Rules) *Job {
	j.rules = r
	return j
}

// Load takes up the run there was.
func (j *Job) Load(ctx context.Context) error {
	r, songs, err := j.store.LoadSortRun(ctx)
	if err != nil || r == nil {
		return err
	}
	var run Run
	if err := json.Unmarshal(r.Shown, &run); err != nil {
		return err
	}
	for _, row := range songs {
		var k kept
		if err := json.Unmarshal(row.Shown, &k); err != nil {
			return err
		}
		k.Song.looked, k.Song.unknowable, k.Song.recording = k.Looked, k.Unknowable, k.Recording
		run.Songs = append(run.Songs, &k.Song)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.begin(&run)
	return nil
}

// begin makes run the one there is. mu is held.
func (j *Job) begin(run *Run) {
	j.outdate()
	j.run, j.at, j.nonce, j.rev = run, map[string]*Song{}, store.NewID(), 0
	j.since, j.held, j.unsaid, j.stuck, j.odd = time.Now(), false, 0, "", 0
	if run != nil {
		run.Waiting, run.Unreachable, j.phase = false, false, run.State
		for _, s := range run.Songs {
			j.at[s.ID] = s
		}
	}
}

func (j *Job) outdate() {
	j.epoch++
	if j.cancel != nil {
		j.cancel()
	}
}

func rowOf(s *Song) (store.SortRunSong, error) {
	shown, err := json.Marshal(kept{*s, s.looked, s.unknowable, s.recording})
	return store.SortRunSong{ID: s.ID, Shown: shown}, err
}

func runRow(r *Run) (store.SortRun, error) {
	bare := *r
	bare.Songs = nil
	shown, err := json.Marshal(bare)
	return store.SortRun{ID: r.ID, CreatedAt: r.CreatedAt, Shown: shown}, err
}

// save keeps the run and the songs changed. mu is held. In memory they are
// changed even when the database refuses: what was written into files is so
// either way.
func (j *Job) save(ctx context.Context, songs ...*Song) error {
	j.rev++
	rows := make([]store.SortRunSong, len(songs))
	for i, s := range songs {
		s.rev = j.rev
		var err error
		if rows[i], err = rowOf(s); err != nil {
			return err
		}
	}
	run, err := runRow(j.run)
	if err != nil {
		return err
	}
	return j.store.SaveSortRun(context.WithoutCancel(ctx), run, rows)
}

func (j *Job) poke() {
	select {
	case j.wake <- struct{}{}:
	default:
	}
}

// Writing says whether songs are being written or taken back.
func (j *Job) Writing() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.writing()
}

func (j *Job) writing() bool {
	return j.active || (j.run != nil && (j.run.State == Writing || j.run.State == Undoing))
}

// Start sorts the songs of an artist, in place of any run before.
func (j *Job) Start(ctx context.Context, artistID, artist string, o Options) error {
	if j.sorter == nil {
		return ErrUnavailable
	}
	songs, err := j.store.SongsToSort(ctx, artistID, true)
	if err != nil {
		return err
	}
	if len(songs) == 0 {
		return ErrNothing
	}
	run := &Run{ID: store.NewID(), CreatedAt: time.Now().Unix(), ArtistID: artistID, Artist: artist, Options: o,
		State: Looking, Total: len(songs)}
	rows := make([]store.SortRunSong, len(songs))
	for i, s := range songs {
		song := &Song{ID: s.ID}
		song.describe(s)
		run.Songs = append(run.Songs, song)
		if rows[i], err = rowOf(song); err != nil {
			return err
		}
	}
	row, err := runRow(run)
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.writing() {
		return ErrBusy
	}
	if err := j.store.ReplaceSortRun(ctx, &row, rows); err != nil {
		return err
	}
	j.begin(run)
	j.poke()
	return nil
}

func (s *Song) describe(now store.SortSong) {
	s.Title, s.Artist, s.Duration, s.Release, s.recording = now.Title, now.Artist, now.Duration, now.Release, now.Recording
	s.isOn(now)
}

func (s *Song) isOn(now store.SortSong) {
	s.AlbumID, s.Album, s.CoverArt = now.AlbumID, now.Album, now.CoverArt
}

// outdated: its tags are not those it was sorted by.
func (s *Song) outdated(now store.SortSong) bool {
	return s.Title != now.Title || s.Release != now.Release || (s.recording != "" && s.recording != now.Recording) ||
		(s.Why == Strange) != now.Other
}

// Discard forgets the run. What it wrote stays, and is in the history.
func (j *Job) Discard(ctx context.Context) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.writing() {
		return ErrBusy
	}
	if err := j.store.ReplaceSortRun(ctx, nil, nil); err != nil {
		return err
	}
	j.begin(nil)
	return nil
}

// change is f on the run there is, if any, unless songs are being written.
func (j *Job) change(f func(*Run) ([]*Song, error), ctx context.Context) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	switch {
	case j.run == nil:
		return nil
	case j.writing():
		return ErrBusy
	}
	before := j.run.State
	songs, err := f(j.run)
	if err != nil {
		return err
	}
	if j.run.State != before {
		j.since, j.phase, j.unsaid = time.Now(), j.run.State, 0
	}
	j.poke()
	return j.save(ctx, songs...)
}

// SetOptions sorts the songs anew that are not written.
func (j *Job) SetOptions(ctx context.Context, o Options) error {
	return j.change(func(r *Run) ([]*Song, error) {
		j.outdate()
		r.Options = o
		if r.State == Ready {
			r.State = Looking
		}
		return r.lookAgain(), nil
	}, ctx)
}

// Resume goes on after Stop, or with the songs changed since.
func (j *Job) Resume(ctx context.Context) error {
	return j.change(func(r *Run) ([]*Song, error) {
		again := r.lookAgain()
		if r.State == Stopped || len(again) > 0 {
			r.State = Looking
		}
		return again, nil
	}, ctx)
}

// lookAgain has the songs looked up anew that others changed.
func (r *Run) lookAgain() []*Song {
	var out []*Song
	for _, s := range r.Songs {
		if s.open() && s.looked && (s.Why == Changed || s.Error == KeyChanged) {
			s.looked, s.unknowable, s.State, s.Error, s.Detail = false, false, "", "", ""
			out = append(out, s)
		}
	}
	return out
}

// Choose says something about songs, "" to take it back. A song taken by
// itself gets its track from the one that had it. Of many the one closest in
// length gets a track, and none that is given already: nobody chose between
// them.
func (j *Job) Choose(ctx context.Context, songs []string, choice string) error {
	var places []store.SortPlace
	err := j.change(func(*Run) ([]*Song, error) {
		var changed []*Song
		many := choice == Take && len(songs) > 1
		if many {
			songs = j.closestFirst(songs)
		}
		for _, id := range songs {
			if s := j.at[id]; s != nil && s.open() && s.Choice != choice && (choice != Take || s.Maybe != nil) {
				if many && len(j.givenTo(s.Maybe)) > 0 {
					continue
				}
				if choice == Take {
					changed = append(changed, j.release(s.Maybe)...)
				}
				s.Choice = choice
				changed = append(changed, s)
				if t := s.suggested(); t != nil {
					places = append(places, store.SortPlace{Song: s.ID, Release: t.Release})
				}
			}
		}
		return changed, nil
	}, ctx)
	if err != nil || len(places) == 0 {
		return err
	}
	return j.store.LeaveSorted(ctx, places, choice == Skip)
}

// release takes the track from the song it was to be given to. mu is held.
func (j *Job) release(t *Target) []*Song {
	had := j.givenTo(t)
	for _, s := range had {
		s.Choice = ""
	}
	return had
}

// givenTo are the songs chosen for a track. mu is held.
func (j *Job) givenTo(t *Target) []*Song {
	var out []*Song
	for _, s := range j.run.Songs {
		if s.Choice == Take && s.open() && s.Maybe != nil && s.Maybe.Release == t.Release && s.Maybe.Track == t.Track {
			out = append(out, s)
		}
	}
	return out
}

// closestFirst sorts songs by how far their length is from the track's they
// may take. mu is held.
func (j *Job) closestFirst(songs []string) []string {
	off := func(id string) float64 {
		if s := j.at[id]; s != nil && s.Maybe != nil {
			return math.Abs(s.Duration - s.Maybe.Length)
		}
		return 0
	}
	return slices.SortedStableFunc(slices.Values(songs), func(a, b string) int { return cmp.Compare(off(a), off(b)) })
}

// Write moves the songs that have somewhere to go.
// hardlinks has files with a second name written too.
func (j *Job) Write(ctx context.Context, hardlinks bool) error {
	return j.queue(ctx, Writing, hardlinks, func(s *Song) bool {
		goal, _ := s.goal()
		return goal != "" && s.open()
	})
}

// Undo takes back all the run has written.
func (j *Job) Undo(ctx context.Context) error {
	return j.queue(ctx, Undoing, false, func(s *Song) bool { return s.State == Written && s.ChangeID != "" })
}

func (j *Job) queue(ctx context.Context, state string, hardlinks bool, which func(*Song) bool) error {
	return j.change(func(r *Run) ([]*Song, error) {
		var some []*Song
		for _, s := range r.Songs {
			if r.State == Ready && which(s) {
				s.State, s.Error, s.Detail = Queued, "", ""
				some = append(some, s)
			}
		}
		if len(some) > 0 {
			r.State, r.Done, r.Doing, r.Hardlinks = state, 0, len(some), hardlinks
		}
		return some, nil
	}, ctx)
}

// Stop holds the looking up, or the writing after the album at hand.
func (j *Job) Stop(ctx context.Context) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.run == nil {
		return nil
	}
	return j.save(ctx, j.halt()...)
}

// halt is Stop, and answers the songs changed. mu is held.
func (j *Job) halt() []*Song {
	var changed []*Song
	switch j.run.State {
	case Looking:
		j.outdate()
		j.run.State = Stopped
	case Writing, Undoing:
		if j.cancel != nil {
			j.cancel() // only what is asked, never a file being written
		}
		for _, s := range j.run.Songs {
			if s.State == Queued {
				s.State = before(j.run.State)
				changed = append(changed, s)
			}
		}
		j.run.State, j.run.Doing = Ready, j.run.Done
		if j.active {
			j.run.Doing += j.batch
		}
		j.tell()
	}
	j.run.Waiting, j.run.Unreachable, j.stuck, j.odd = false, false, "", 0
	return changed
}

// before is what a song queued in this state of the run was.
func before(state string) string {
	if state == Undoing {
		return Written
	}
	return ""
}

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
	after, full := uint64(0), true
	if nonce, n, ok := strings.Cut(since, "."); ok && nonce == j.nonce {
		if v, err := strconv.ParseUint(n, 10, 64); err == nil && v <= j.rev {
			after, full = v, false
		}
	}
	out := *j.run
	out.Looked, out.Rev, out.Full, out.Songs = 0, fmt.Sprintf("%s.%d", j.nonce, j.rev), full, []*Song{}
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
	t := task.Task{Kind: task.Sorting, Phase: phases[j.run.State], Name: j.run.Artist, Done: j.run.Done, Total: j.run.Doing,
		Unit: task.Songs, State: task.Running, Can: []string{task.Stop}, Since: j.since, AtFiles: j.atFile}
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
	case j.held:
		t.Wait(task.ForFiles)
	case j.stuck != "":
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

func (j *Job) hold(on bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.held = on
}

// guard is the rules', with the list of tasks told when it lets in.
func (j *Job) guard(f func() error) error {
	return j.rules.Guard(func() error {
		j.enter(true)
		defer j.enter(false)
		if j.entered != nil {
			j.entered()
		}
		return f()
	})
}

func (j *Job) enter(files bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.atFile, j.held = files, false
	// Regrouping comes in between while an album still waits.
	if j.active && j.run != nil {
		j.stuck = ""
		j.run.Waiting, j.run.Unreachable = false, false
	}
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
	nonce, rev := j.nonce, j.rev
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
	if j.nonce != nonce || j.rev != rev {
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
		if *s != was {
			changed = append(changed, s)
		}
	}
	if len(changed) == 0 {
		return nil
	}
	return j.save(ctx, changed...)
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

// reached: every library with some of the songs can be looked into. What is
// not found there says nothing otherwise.
func (j *Job) reached(ctx context.Context, ids []string) error {
	songs, err := j.store.TagSongs(ctx, ids, nil)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, s := range songs {
		if !seen[s.LibraryPath] && !ondisk.Reachable(s.LibraryPath) {
			return ondisk.ErrOutOfReach
		}
		seen[s.LibraryPath] = true
	}
	return nil
}

// look has the next songs looked up, or all placed once they are.
func (j *Job) look(ctx context.Context, epoch int) error {
	var ids []string
	j.mu.Lock()
	for _, s := range j.run.Songs {
		if !s.looked && len(ids) < lookedUpAtOnce {
			ids = append(ids, s.ID)
		}
	}
	j.mu.Unlock()
	if len(ids) == 0 {
		return j.place(ctx, epoch)
	}
	songs, err := j.store.SortSongs(ctx, ids)
	if err != nil {
		return err
	}
	var ask []Asked
	for _, s := range songs {
		if !s.Other && s.Recording != "" {
			ask = append(ask, asked(s))
		}
	}
	failed, err := j.lookUp(ctx, ask)
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.epoch != epoch {
		return nil
	}
	var changed []*Song
	for _, id := range ids {
		if s := j.at[id]; s != nil {
			s.looked, s.unknowable = true, failed[id]
			changed = append(changed, s)
		}
	}
	return j.save(ctx, changed...)
}

// lookUp gives the songs connect fails on.
func (j *Job) lookUp(ctx context.Context, ask []Asked) (map[string]bool, error) {
	if len(ask) == 0 {
		return nil, nil
	}
	err := j.sorter.LookUp(ctx, ask)
	if !errors.Is(err, ErrFailed) {
		return nil, unanswered(err)
	}
	failed := map[string]bool{}
	for _, one := range ask {
		switch err := j.sorter.LookUp(ctx, []Asked{one}); {
		case errors.Is(err, ErrFailed):
			j.log.Warn("a song cannot be looked up", "song", one.ID, "err", err)
			failed[one.ID] = true
		case err != nil:
			return nil, unanswered(err)
		}
	}
	return failed, nil
}

// place decides about all songs not written, together.
func (j *Job) place(ctx context.Context, epoch int) error {
	j.mu.Lock()
	o := j.run.Options
	var ids []string
	unknowable := map[string]bool{}
	for _, s := range j.run.Songs {
		if s.State != Written {
			ids = append(ids, s.ID)
			unknowable[s.ID] = s.unknowable
		}
	}
	j.mu.Unlock()
	songs, err := j.store.SortSongs(ctx, ids)
	if err != nil {
		return err
	}
	now := map[string]store.SortSong{}
	req := PlacesRequest{Compilations: o.Compilations, Whole: o.Whole, Alone: o.Alone != "", Fresh: o.Fresh}
	for _, s := range songs {
		now[s.ID] = s
		if !s.Other && !unknowable[s.ID] {
			req.Songs = append(req.Songs, asked(s))
		}
	}
	there, err := j.store.ReleaseTracks(ctx, "")
	if err != nil {
		return err
	}
	for _, r := range there {
		req.There = append(req.There, There(r))
	}
	if req.Groups, err = j.store.ReleaseGroups(ctx); err != nil {
		return err
	}
	if req.TagPreferences, err = importing.TagPreferences(ctx, j.store); err != nil {
		return err
	}
	placed := &Places{Compilations: o.Compilations}
	if len(req.Songs) > 0 {
		if placed, err = j.sorter.Places(ctx, req); err != nil {
			return unanswered(err)
		}
	}
	left, err := j.store.SortedLeft(ctx)
	if err != nil {
		return err
	}
	have := map[string]int{}
	for _, r := range there {
		if p, sorted := placed.Places[r.Song]; !sorted || p.Why != moves {
			have[r.Release]++
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.epoch != epoch {
		return nil
	}
	var changed []*Song
	for _, id := range ids {
		s := j.at[id]
		n, there := now[id]
		switch {
		case !there:
			s.Place = Place{Why: Gone}
		case n.Other:
			s.describe(n)
			s.Place = Place{Why: Strange}
		case unknowable[id]:
			s.describe(n)
			s.Place = Place{Why: Unknown}
		default:
			s.describe(n)
			s.Place = placed.Places[id]
			for _, t := range []*Target{s.To, s.Maybe, s.Now} {
				if t != nil {
					t.Have = have[t.Release]
				}
			}
		}
		if s.Choice == Take && s.Maybe == nil {
			s.Choice = ""
		}
		if t := s.suggested(); s.Choice == "" && t != nil && left[store.SortPlace{Song: s.ID, Release: t.Release}] {
			s.Choice = Skip
		}
		changed = append(changed, s)
	}
	j.run.State, j.run.Compilations = Ready, placed.Compilations
	j.ends.Add(task.Finished{Kind: task.Sorting, Phase: task.Looking, Name: j.run.Artist, Total: j.run.Total, Unit: task.Songs}, j.since)
	j.log.Info("an artist's songs are sorted", "artist", j.run.Artist, "songs", len(ids))
	return j.save(ctx, changed...)
}
