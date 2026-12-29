// Package sorting puts the songs of artists onto the albums they belong on, by the library's settings (docs/plans/tagging.md, "Sorting an artist's
// albums").
//
// There is one run at a time: every song of its artists, where connect says it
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
	"maps"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/tagrun"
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
	ErrNothing     = errors.New("the artists have no songs")
	ErrTooMany     = errors.New("too many songs for one run")
	ErrUnavailable = errors.New("MusicBrainz cannot be asked")
)

const (
	// connect answers within three minutes, a second or two a song.
	lookedUpAtOnce = 20
	// connect takes 500 files for a release at most.
	writtenAtOnce = 500
	// connect places all songs of a run together, this many at most.
	maxSongs = 50_000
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
	// Join puts editions of one album together and nothing else, whatever the
	// others say.
	Join bool `json:"join"`
	// Alone names the album for songs that came out on compilations only, ""
	// to leave them on as few of those as possible.
	Alone string `json:"alone"`
}

// Of is an artist a run is about.
type Of struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Song is a song of the run, as the page gets it.
type Song struct {
	ID string `json:"id"`
	// For is the id of the artist it is sorted for.
	For string `json:"for"`
	// Also are the other artists of its album that are in the run.
	Also []string `json:"also,omitempty"`
	// Library is where its album is: one in another library is not the same.
	Library  int64   `json:"library"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	AlbumID  string  `json:"albumId"`
	Album    string  `json:"album"`
	CoverArt string  `json:"coverArt"`
	Duration float64 `json:"duration"`
	Release  string  `json:"release"`
	// Others is how many songs its album has that are not in the run.
	Others int `json:"others"`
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
	ID        string `json:"id"`
	CreatedAt int64  `json:"createdAt"`
	Artists   []Of   `json:"artists"`
	// ArtistID is that of the only one, "" with several, and Artist what the
	// run is called.
	ArtistID string  `json:"artistId"`
	Artist   string  `json:"artist"`
	Options  Options `json:"options"`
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
type Rules = tagrun.Rules

// Job is the run and the worker on it.
type Job struct {
	store   *store.Store
	tagging *tagging.Job
	sorter  Sorter // nil without connect
	log     *slog.Logger
	turn    tagrun.Turn

	mu  sync.Mutex
	run *Run
	at  map[string]*Song
	rev tagrun.Revision
	// epoch is another one whenever an answer still to come is of no use.
	epoch  int
	cancel context.CancelFunc
	// active: an album is being written at this moment.
	active bool
	// For the list of tasks: since when the run is in its state, and the songs that failed in this phase.
	since  time.Time
	phase  string
	unsaid int
	failed task.Failures
	ends   task.Ends
	batch  int    // songs of the album being written
	stuck  string // what a step that did not work waits for
	odd    int    // steps in a row that failed for no reason to wait for

	// The worker's alone.
	ungrouped time.Time           // since when, zero for none
	ahead     map[string]*fetched // by release

	wake   chan struct{}
	atOnce int           // songs written together
	pause  time.Duration // before MusicBrainz is
}

// New is a job without a run until Load.
func New(s *store.Store, t *tagging.Job, sorter Sorter, log *slog.Logger) *Job {
	j := &Job{store: s, tagging: t, sorter: sorter, log: log, at: map[string]*Song{}, rev: tagrun.Revision{Nonce: store.NewID()}, ahead: map[string]*fetched{},
		wake: make(chan struct{}, 1), atOnce: writtenAtOnce, turn: tagrun.Turn{Patience: time.Second}, pause: 20 * time.Second}
	j.turn.Entered = j.entered
	return j
}

// WithRules is needed before Run.
func (j *Job) WithRules(r Rules) *Job {
	j.turn.Rules = r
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
	if run.Artists == nil { // from before a run could have several
		run.Artists = []Of{{run.ArtistID, run.Artist}}
		for _, s := range run.Songs {
			s.For = run.ArtistID
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.begin(&run)
	return nil
}

// begin makes run the one there is. mu is held.
func (j *Job) begin(run *Run) {
	j.outdate()
	j.run, j.at, j.rev = run, map[string]*Song{}, tagrun.Revision{Nonce: store.NewID()}
	j.turn.Hold(false)
	j.since, j.unsaid, j.stuck, j.odd = time.Now(), 0, "", 0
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
	j.rev.N++
	rows := make([]store.SortRunSong, len(songs))
	for i, s := range songs {
		s.rev = j.rev.N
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
	tagrun.Poke(j.wake)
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

// Start sorts the songs of artists, in place of any run before.
func (j *Job) Start(ctx context.Context, artists []Of, o Options) error {
	if j.sorter == nil {
		return ErrUnavailable
	}
	ids := make([]string, len(artists))
	for i, a := range artists {
		ids[i] = a.ID
	}
	songs, err := j.store.SongsToSort(ctx, ids, true)
	if err != nil {
		return err
	}
	switch {
	case len(songs) == 0:
		return ErrNothing
	case len(songs) > maxSongs:
		return ErrTooMany
	}
	sortedFor, err := j.store.SortedFor(ctx, ids)
	if err != nil {
		return err
	}
	run := &Run{ID: store.NewID(), CreatedAt: time.Now().Unix(), Artists: artists, Artist: artists[0].Name, Options: o,
		State: Looking, Total: len(songs)}
	if len(artists) == 1 {
		run.ArtistID = artists[0].ID
	} else {
		run.Artist = fmt.Sprintf("%s +%d", artists[0].Name, len(artists)-1)
	}
	rows := make([]store.SortRunSong, len(songs))
	for i, s := range songs {
		song := &Song{ID: s.ID}
		if of := sortedFor[s.ID]; len(of) > 0 {
			song.For, song.Also = of[0], of[1:]
		}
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
	s.AlbumID, s.Album, s.CoverArt, s.Library = now.AlbumID, now.Album, now.CoverArt, now.Library
}

// outdated: its tags are not those it was sorted by.
func (s *Song) outdated(now store.SortSong) bool {
	return s.Title != now.Title || s.Artist != now.Artist || s.Release != now.Release || (s.recording != "" && s.recording != now.Recording) ||
		(s.Why == Strange) != now.Other
}

// Discard forgets the run. What it wrote stays, and is in the history.
func (j *Job) Discard(ctx context.Context) error {
	id, artists := j.foundNothing()
	var doubles store.Doubles
	if len(artists) > 0 {
		var err error
		if doubles, err = j.tagging.Doubles(ctx); err != nil {
			return err
		}
	}
	return j.discard(ctx, id, artists, doubles)
}

// discard is Discard once the albums there twice are counted, of a run with
// that id that found nothing for the artists, if there are any.
func (j *Job) discard(ctx context.Context, id string, artists []string, doubles store.Doubles) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.writing() {
		return ErrBusy
	}
	if len(artists) > 0 && j.run != nil {
		// Counting takes a while, and the run may go on meanwhile.
		if now, still := j.nothingFound(); now != id || !slices.Equal(still, artists) {
			return ErrBusy
		}
		if err := j.store.ArtistsSearched(ctx, artists, store.Settling{Joined: j.run.Options.Join, Doubles: doubles}); err != nil {
			return err
		}
	}
	if err := j.store.ReplaceSortRun(ctx, nil, nil); err != nil {
		return err
	}
	j.begin(nil)
	return nil
}

func (j *Job) foundNothing() (string, []string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.nothingFound()
}

// nothingFound are the artists of a run that is over with no song left to move
// for whom it found nothing. One that wrote something settled them itself.
func (j *Job) nothingFound() (string, []string) {
	if j.run == nil || j.run.State != Ready {
		return "", nil
	}
	did, nothing, open := j.run.outcome()
	if open || len(did) > 0 {
		return "", nil
	}
	return j.run.ID, nothing
}

// outcome is what became of the artists: those with songs written, and those
// nothing better was found for. One with songs that still could move, or that
// failed or have changed, is neither, and open says that there are any. Nor is
// one without a song written whose better place somebody turned down, or who has
// a doubt nobody decided: that is not to have found nothing.
func (r *Run) outcome() (did, nothing []string, open bool) {
	type tally struct{ wrote, open, offered bool }
	of := map[string]*tally{}
	for _, s := range r.Songs {
		goal, _ := s.goal()
		is := tally{
			wrote: s.State == Written,
			open:  s.State != Written && (goal != "" || s.State == Failed || s.Why == Changed || s.Why == ""),
			offered: s.Choice == Skip && (s.Why == moves || s.Why == alone) ||
				s.Choice == "" && s.Maybe != nil,
		}
		for _, id := range append([]string{s.For}, s.Also...) {
			t := of[id]
			if t == nil {
				t = &tally{}
				of[id] = t
			}
			t.wrote, t.open, t.offered = t.wrote || is.wrote, t.open || is.open, t.offered || is.offered
		}
	}
	for _, id := range slices.Sorted(maps.Keys(of)) {
		switch t := of[id]; {
		case t.open:
			open = true
		case t.wrote:
			did = append(did, id)
		case !t.offered:
			nothing = append(nothing, id)
		}
	}
	return did, nothing, open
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
				if many && len(j.givenTo(s)) > 0 {
					continue
				}
				if choice == Take {
					changed = append(changed, j.release(s)...)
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

// release takes the track a song may have from the one it was to be given to.
// mu is held.
func (j *Job) release(to *Song) []*Song {
	had := j.givenTo(to)
	for _, s := range had {
		s.Choice = ""
	}
	return had
}

// givenTo are the songs chosen for the track this one may have. In another
// library the album is another one. mu is held.
func (j *Job) givenTo(to *Song) []*Song {
	var out []*Song
	for _, s := range j.run.Songs {
		if s.Choice == Take && s.open() && s.Maybe != nil && s.Library == to.Library && s.Maybe.Release == to.Maybe.Release && s.Maybe.Track == to.Maybe.Track {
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
