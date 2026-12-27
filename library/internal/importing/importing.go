// Package importing files the albums of an import folder into a library
// (docs/plans/tagging.md, "C: Importing"). It watches the folder until an
// album has arrived in full, has connect look for it at MusicBrainz, and,
// once an administrator says so, copies it beside the library's music, tags
// the copies, puts them in place and only then removes the originals.
//
// The folder is a mount of its own. What is offered and what is asked for
// is held in memory; a restart looks again. Only files on their way are
// written down (store.ImportFile).
package importing

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/albumparts"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/takein"
	"github.com/mihaitom/beacon/library/internal/task"
)

// Folder holds the copies until they are named, at the top of their library:
// on the same file system, so putting one in place is a rename, and skipped
// by the scanner. Emptied at every start.
const Folder = ".beacon-import"

// What is up with the import folder as a whole.
const (
	Off         = "off" // nothing mounted
	OK          = "ok"
	Overlap     = "overlap" // it is part of a library, or holds one
	Unreachable = "unreachable"
)

// The states of an album.
const (
	Arriving = "arriving"
	Reading  = "reading" // it has arrived, its tags are being read
	Ready    = "ready"
	Queued   = "queued"
	Taking   = "taking"
	Failed   = "failed"
)

// How far the search for an album's release is.
const (
	MatchWaiting     = "waiting"
	MatchNone        = "none"
	MatchTooMany     = "too_many" // songs to ask for (MaxMatched)
	MatchFound       = "found"
	MatchUnavailable = "unavailable" // tried again
)

// Why a file has to stay, besides tagging's.
const KeyNoSpace = "no_space"

var (
	ErrGone    = errors.New("no such album in the import folder")
	ErrBusy    = errors.New("the album is being taken in")
	ErrNothing = errors.New("no songs to take in")
)

// settle is how long a file has to stay the same to have arrived; the other
// two are how often the folder is looked at, with somebody waiting for it
// and without.
const (
	settleAfter = time.Minute
	lookSoon    = 30 * time.Second
	lookSeldom  = 5 * time.Minute
	lookForScan = 3 * time.Second
	// tryAgain is how soon one that was refused as busy is tried again. A
	// measuring makes way only for a moment (measure's yieldFor).
	tryAgain = time.Second
	// watchedFor is how long after the page last asked it counts as open.
	watchedFor = 2 * time.Minute
)

// readAtOnce is how many files are read at once: on a network share the time
// goes into waiting for it. readShown is how often what was read is shown
// while the rest is, a matter of hours for a whole library.
const (
	readAtOnce = 8
	readShown  = 2 * time.Second
)

// keptTaken is how many albums taken in are still answered for.
const keptTaken = 50

// Album is one album of the import folder as the page shows it.
type Album struct {
	ID       string
	Revision string
	Folder   string // "" for loose files at the top
	// Folders are its parts', more than one for an album joined of several.
	Folders []string
	// Akin are albums it may belong with, though nothing shows it.
	Akin     []Akin
	Name     string
	Artist   string
	Year     int
	State    string
	Done     int
	Total    int
	Error    string
	Detail   string
	Matching string
	Match    *Match

	songs []*song
	// beside are the files that go along: all in the album's folder where it
	// is the only one there (sole), else what is named after its songs.
	beside []*file
	sole   bool
	// files is Revision without the match, for one looked through by hand.
	files string
	// awayAt is when Matching became MatchUnavailable.
	awayAt time.Time
	// againAt is when what was found, or that nothing was, is asked for once
	// more; zero for never.
	againAt time.Time

	dir string // Folder, as the disk writes it
	// parts are the albums it was joined of, nil for one of a single folder;
	// said: by hand. key stands for them (verdict).
	parts []*Album
	said  bool
	key   string
	// What it is compared with others by (compared, unread), and the release
	// found for it.
	part       *albumparts.Part
	near, bare string
	found      release
	grown      time.Time // when an unread one last got a file
}

// Songs are its music files, in the order of their paths.
func (a *Album) Songs() []Song {
	out := make([]Song, len(a.songs))
	for i, s := range a.songs {
		out[i] = s.Song
	}
	return out
}

// Beside are the paths of its other files.
func (a *Album) Beside() []string {
	out := make([]string, len(a.beside))
	for i, f := range a.beside {
		out[i] = f.shown
	}
	return out
}

// Taken is an album that is in its library.
type Taken struct {
	ID        string
	Name      string
	Artist    string
	Library   string
	LibraryID int64
	Songs     int
	// Left are the songs that stayed because the library has them.
	Left int
	// Replaced is how many came in for one the library had.
	Replaced int
	At       time.Time
	// Path of its first song, below the library.
	Path string
}

// Status is everything there is to show.
type Status struct {
	State string
	// Removes: originals can be removed; else they are only copied.
	Removes bool
	// Kept is how many files stayed although they are in a library.
	Kept int
	// Looking: the folder is walked for the first time, so what is there is
	// not known yet.
	Looking bool
	// Read is how many of the ToRead songs have been read by this look; both
	// are 0 with none to read.
	Read, ToRead int
	// Through is how many of the InLine albums being taken in are done, those
	// that failed as well, since the line was last empty.
	Through, InLine int
	Albums          []Album
	Taken           []Taken
}

// Job is the import folder.
type Job struct {
	root      string
	store     *store.Store
	tagging   *tagging.Job
	matcher   Matcher
	copies    Copies
	whileIdle func(func() error) error
	log       *slog.Logger
	// written has the files put in place scanned, scannedAt says when the
	// last scan ended.
	written   func()
	scannedAt func() time.Time
	// For tests.
	now       func() time.Time
	free      func(root string) (uint64, error)
	settle    time.Duration
	pause     time.Duration
	shown     time.Duration
	mountInfo string

	// working is held while files are put in place or a stop is made up for.
	working   sync.Mutex
	lookNow   chan struct{}
	askNow    chan struct{}
	takeNow   chan struct{}
	listenNow chan struct{}

	mu      sync.Mutex
	state   string
	removes bool
	kept    int
	looking bool
	have    int // songs read, of toRead
	toRead  int
	albums  map[string]*Album
	changes int // albums taken in: what was seen before one is out of date
	taken   []Taken
	queue   []plan
	at      *plan // being taken in
	// Status's.
	through, inLine int
	// For the list of tasks: since when albums are taken in, and how many of
	// them were not, with the last reason.
	taking   time.Time
	unsaid   int
	lastWhy  string
	lastName string
	old      replacing
	// afterEntering is for tests only.
	afterEntering func()
	failures      task.Failures
	ends          task.Ends
	// halted: Stop took albums out of the line.
	halted bool
	// unscanned: songs were put in place since a scan was last asked for.
	unscanned bool
	scanAsked time.Time
	watched   time.Time
	looked    time.Time
	shelves   map[int64]*shelf
	shelved   time.Time
	// placed are the songs no scan may have read yet, by library.
	placed map[int64][]placed
	// waiting: songs are to replace others once a scan has read them.
	waiting bool
	// refused: at least one could, but for a scan or a measuring.
	refused bool
	// What the sound said, and what is still to be listened to.
	answers   map[string]bool
	asked     map[string]bool
	unheard   map[string]failure
	questions []question
	// What somebody said about two albums, by their ids: joined, or taken
	// apart. decisions counts up with every change.
	decided   map[pair]bool
	decisions int
	// Answers about parts asked for together (keyOf), and the last one that
	// showed a part to belong with others.
	verdicts map[string]*verdict
	// matched are the answers about single albums, by keyOf them, nil for not
	// found; the map itself is nil until they were read (recall). forgotten
	// are keys to be dropped from the database.
	matched   map[string]known
	forgotten []string
	proven    map[string]string
	// Of the last arrange: what was worked out, what to ask together, and
	// which albums wait with being asked for.
	groupings map[string]*grouping
	maybes    []inquiry
	held      map[string]bool

	// The looker's own: every file as it was last seen.
	seen map[string]*file
}

// replacing is what the list of tasks says of old songs being replaced.
type replacing struct {
	since time.Time
	// Of those that left it, failed stay beside the new one; why is the last
	// reason.
	left, done, failed int
	why                string
	waits              string
	atFiles            bool
}

// New is the job for the import folder at root. matcher may be nil: albums
// are then offered without a match.
func New(root string, s *store.Store, t *tagging.Job, m Matcher, written func(), scannedAt func() time.Time, log *slog.Logger) *Job {
	return &Job{root: root, store: s, tagging: t, matcher: m, log: log, written: written, scannedAt: scannedAt,
		now: time.Now, free: takein.FreeSpace, settle: settleAfter, pause: 1500 * time.Millisecond, shown: readShown,
		mountInfo: "/proc/self/mountinfo", state: Off, albums: map[string]*Album{}, seen: map[string]*file{}, placed: map[int64][]placed{}, answers: map[string]bool{}, asked: map[string]bool{}, unheard: map[string]failure{},
		verdicts: map[string]*verdict{}, proven: map[string]string{},
		lookNow: make(chan struct{}, 1), askNow: make(chan struct{}, 1), takeNow: make(chan struct{}, 1),
		listenNow: make(chan struct{}, 1), whileIdle: func(f func() error) error { return f() }}
}

// WithCopies tells songs a library has as the duplicates are told, and
// replaces them the same way; whileIdle runs that with no scan going.
func (j *Job) WithCopies(c Copies, whileIdle func(func() error) error) *Job {
	j.copies, j.whileIdle = c, whileIdle
	return j
}

// SettleAfter is how long a file has to stay the same, before Run: for tests
// that cannot wait a minute.
func (j *Job) SettleAfter(d time.Duration) *Job {
	j.settle = d
	return j
}

func wake(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// Run looks, asks and takes in until ctx ends.
func (j *Job) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Go(func() { j.runMatches(ctx) })
	wg.Go(func() { j.runTakes(ctx) })
	wg.Go(func() { j.runListening(ctx) })
	wg.Go(func() { j.runRefused(ctx) })
	for {
		j.look(ctx)
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case <-j.lookNow:
		case <-time.After(j.nextLook()):
		}
	}
}

// runRefused replaces what was refused as busy. Not with the next look: that
// walks the whole folder, and would miss each moment there is.
func (j *Job) runRefused(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(tryAgain):
		}
		j.mu.Lock()
		refused := j.refused
		j.mu.Unlock()
		if refused && j.working.TryLock() {
			j.replaceOld(ctx)
			j.working.Unlock()
		}
	}
}

func (j *Job) nextLook() time.Duration {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.waiting {
		return lookForScan
	}
	if j.now().Sub(j.watched) < watchedFor {
		return lookSoon
	}
	for _, a := range j.albums {
		if a.State == Arriving {
			return lookSoon
		}
	}
	return lookSeldom
}

// Status is the folder as last looked at; asking has it looked at again
// soon.
func (j *Job) Status() Status {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.watched = j.now()
	if j.now().Sub(j.looked) > lookSoon {
		j.looked = j.now() // not once more for every ask until it is done
		wake(j.lookNow)
	}
	st := Status{State: j.state, Removes: j.removes, Kept: j.kept, Looking: j.looking, Read: j.have, ToRead: j.toRead, Through: j.through, InLine: j.inLine, Taken: slices.Clone(j.taken)}
	for _, a := range j.albums {
		st.Albums = append(st.Albums, *a)
	}
	slices.SortFunc(st.Albums, func(a, b Album) int {
		if by := strings.Compare(strings.ToLower(a.Folder), strings.ToLower(b.Folder)); by != 0 {
			return by
		}
		return strings.Compare(strings.ToLower(a.Name)+a.ID, strings.ToLower(b.Name)+b.ID)
	})
	return st
}

// Album is one of them, or ErrGone.
func (j *Job) Album(id string) (Album, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.watched = j.now()
	if a := j.albums[id]; a != nil {
		return *a, nil
	}
	return Album{}, ErrGone
}

// SongPath is where the song of this id is, for its fingerprint.
func (j *Job) SongPath(id string) (abs string, duration float64, ok bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, a := range j.albums {
		for _, s := range a.songs {
			if s.ID == id {
				return s.abs, s.Duration, true
			}
		}
	}
	return "", 0, false
}

// ErrorKey is why an album was not taken in, for the page.
func ErrorKey(err error) string {
	switch {
	case ondisk.IsFull(err):
		return KeyNoSpace
	case errors.Is(err, takein.ErrOutOfReach):
		return tagging.KeyUnreachable
	case errors.Is(err, ErrGone):
		return "not_found"
	case errors.Is(err, ErrBusy):
		return "busy"
	case errors.Is(err, ErrNothing):
		return "nothing"
	case errors.Is(err, ErrOverlap):
		return "overlap"
	case errors.Is(err, ErrUnheard):
		return "unheard"
	case errors.Is(err, ErrDamaged):
		return "damaged"
	case errors.Is(err, tagging.ErrNoCover):
		return "cover_gone"
	}
	return tagging.ErrorKey(err)
}

// ErrorDetail is what goes with it.
func ErrorDetail(err error) string {
	var file *tagging.FileError
	if errors.As(err, &file) || ErrorKey(err) == tagging.KeyFailed {
		return tagging.Detail(err)
	}
	return ""
}
