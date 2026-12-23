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
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/takein"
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
	Ready    = "ready"
	Queued   = "queued"
	Taking   = "taking"
	Failed   = "failed"
)

// How far the search for an album's release is.
const (
	MatchWaiting     = "waiting"
	MatchNone        = "none"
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
	// watchedFor is how long after the page last asked it counts as open.
	watchedFor = 2 * time.Minute
)

// keptTaken is how many albums taken in are still answered for.
const keptTaken = 50

// Album is one album of the import folder as the page shows it.
type Album struct {
	ID       string
	Revision string
	Folder   string // "" for loose files at the top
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
	At   time.Time
	// Path of its first song, below the library.
	Path string
}

// Status is everything there is to show.
type Status struct {
	State string
	// Removes: originals can be removed; else they are only copied.
	Removes bool
	// Kept is how many files stayed although they are in a library.
	Kept   int
	Albums []Album
	Taken  []Taken
}

// Job is the import folder.
type Job struct {
	root    string
	store   *store.Store
	tagging *tagging.Job
	matcher Matcher
	log     *slog.Logger
	// written has the files put in place scanned, scannedAt says when the
	// last scan ended.
	written   func()
	scannedAt func() time.Time
	// For tests.
	now       func() time.Time
	free      func(root string) (uint64, error)
	settle    time.Duration
	pause     time.Duration
	mountInfo string

	// working is held while files are put in place or a stop is made up for.
	working sync.Mutex
	lookNow chan struct{}
	askNow  chan struct{}
	takeNow chan struct{}

	mu      sync.Mutex
	state   string
	removes bool
	kept    int
	albums  map[string]*Album
	changes int // albums taken in: what was seen before one is out of date
	taken   []Taken
	queue   []plan
	watched time.Time
	looked  time.Time
	indexes map[int64]*store.TakeInIndex
	indexed time.Time
	// placed are the songs no scan may have read yet, by library.
	placed map[int64][]placed

	// The looker's own: every file as it was last seen.
	seen map[string]*file
}

// New is the job for the import folder at root. matcher may be nil: albums
// are then offered without a match.
func New(root string, s *store.Store, t *tagging.Job, m Matcher, written func(), scannedAt func() time.Time, log *slog.Logger) *Job {
	return &Job{root: root, store: s, tagging: t, matcher: m, log: log, written: written, scannedAt: scannedAt,
		now: time.Now, free: takein.FreeSpace, settle: settleAfter, pause: 1500 * time.Millisecond,
		mountInfo: "/proc/self/mountinfo", state: Off, albums: map[string]*Album{}, seen: map[string]*file{}, placed: map[int64][]placed{},
		lookNow: make(chan struct{}, 1), askNow: make(chan struct{}, 1), takeNow: make(chan struct{}, 1)}
}

func wake(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// Run looks, asks and takes in until ctx ends.
func (j *Job) Run(ctx context.Context) {
	j.clean(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { j.runMatches(ctx) })
	wg.Go(func() { j.runTakes(ctx) })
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

func (j *Job) nextLook() time.Duration {
	j.mu.Lock()
	defer j.mu.Unlock()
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
	st := Status{State: j.state, Removes: j.removes, Kept: j.kept, Taken: slices.Clone(j.taken)}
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

// indexAge is how long what the libraries have is taken as read: tags can
// change without a scan.
const indexAge = 5 * time.Minute

// Present says for each library which of an album's songs it has: the path
// there, by the song's id.
func (j *Job) Present(ctx context.Context, albums []Album) (map[int64]map[string]string, error) {
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	out := map[int64]map[string]string{}
	for _, lib := range libs {
		x, err := j.index(ctx, lib)
		if err != nil {
			return nil, err
		}
		out[lib.ID] = map[string]string{}
		for _, a := range albums {
			for _, s := range a.songs {
				if at := j.presentAs(x, &a, s); at != "" {
					out[lib.ID][s.ID] = at
				}
			}
		}
	}
	return out, nil
}

// presentAs: by its own tags, or by those its match would give it.
func (j *Job) presentAs(x *store.TakeInIndex, a *Album, s *song) string {
	if at := x.OnAlbum(s.known); at != "" || a.Match == nil {
		return at
	}
	if as, there := a.Match.as[s.ID]; there {
		return x.OnAlbum(as)
	}
	return ""
}

func (j *Job) index(ctx context.Context, lib store.Library) (*store.TakeInIndex, error) {
	j.mu.Lock()
	if scanned := j.scannedAt(); scanned.After(j.indexed) || j.now().Sub(j.indexed) > indexAge {
		j.indexes, j.indexed = map[int64]*store.TakeInIndex{}, j.now()
	}
	x := j.indexes[lib.ID]
	j.mu.Unlock()
	if x != nil {
		return x, nil
	}
	x, err := j.store.TakeInIndex(ctx, lib.ID)
	if err != nil {
		return nil, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	fresh := slices.DeleteFunc(j.placed[lib.ID], func(p placed) bool { return j.now().Sub(p.at) > placedFor })
	j.placed[lib.ID] = fresh
	for _, p := range fresh {
		if _, err := os.Lstat(ondisk.Path(lib.Path, p.path)); err == nil {
			x.Add("", p.path, p.song, p.path)
		}
	}
	j.indexes[lib.ID] = x
	return x, nil
}

// placed is a song put in place, known here until a scan surely has read it.
type placed struct {
	song store.MoveInSong
	path string
	at   time.Time
}

const placedFor = time.Hour

// ErrorKey is why an album was not taken in, for the page.
func ErrorKey(err error) string {
	switch {
	case errors.Is(err, takein.ErrNoSpace), errors.Is(err, unix.ENOSPC):
		return KeyNoSpace
	case errors.Is(err, takein.ErrOutOfReach):
		return tagging.KeyUnreachable
	case errors.Is(err, ErrGone):
		return "not_found"
	case errors.Is(err, ErrBusy):
		return "busy"
	case errors.Is(err, ErrNothing):
		return "nothing"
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
