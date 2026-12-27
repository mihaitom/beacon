// Package duplicates finds songs the libraries hold more than once and,
// when an administrator decides, keeps one: the others' history goes to
// it, for every account, and their files are moved into the library's
// duplicates folder, never deleted (docs/plans/own-library.md,
// "Duplicates").
package duplicates

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/task"
)

// The kinds of group, as stored.
const (
	KindExact = "exact" // the same file
	KindAudio = "audio" // the same recording, by its MusicBrainz id
	KindTags  = "tags"  // the same artist, title and length
	KindSound = "sound" // the same audio under other names
)

// Fingerprints compares two songs' audio, for lengths too far apart to
// trust the tags alone. Nil compares nothing: such songs stay apart.
type Fingerprints interface {
	Match(ctx context.Context, a, b store.DuplicateCandidate) bool
}

// cacheKeeper is Fingerprints that remember: told each search's songs, it
// forgets the rest.
type cacheKeeper interface {
	Keep(songs []store.DuplicateCandidate)
}

type candidate struct {
	store.DuplicateCandidate
	base     string // the title without its qualifiers, normalized
	version  string
	remaster bool
	copy     bool
	broken   *bool // read when it matters, see isBroken
}

func newCandidate(c store.DuplicateCandidate) *candidate {
	base, _ := splitTitle(c.Title)
	x := &candidate{DuplicateCandidate: c, base: base}
	x.version = versionOf(x)
	x.remaster = remaster.MatchString(qualifiers(x))
	stem := strings.TrimSuffix(path.Base(c.Path), path.Ext(c.Path))
	x.copy = copySuffix.MatchString(stem)
	return x
}

// Group is what a search found: Songs[0] is the copy it suggests keeping.
type Group struct {
	Kind  string
	Songs []*candidate
}

func (g Group) stored() store.DuplicateGroup {
	ids := make([]string, len(g.Songs))
	for i, s := range g.Songs {
		ids[i] = s.ID
	}
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	sum := sha256.Sum256([]byte(g.Kind + "\x00" + strings.Join(sorted, "\x00")))
	return store.DuplicateGroup{ID: hex.EncodeToString(sum[:8]), Kind: g.Kind,
		Suggested: ids[0], SongIDs: ids}
}

// progress is told how far a search is: its phase, and done of total in it.
type progress func(phase string, done, total int)

// search runs the four passes, each over what the one before left:
//
//  1. exact: the same content (size, then a hash of the whole file),
//     anywhere in the libraries. Hardlinks of one file are one file.
//  2. audio: songs sharing a MusicBrainz recording id, of the same length
//     as the copy kept.
//  3. tags: the same primary artist and title, of the same length.
//  4. sound: AcoustID knows them as one, and the fingerprints agree.
//
// "The same length" is within 2 s, or any length when the fingerprints
// show the same recording, or an edit of it (a radio edit, a longer
// intro). Another version (remix, live, extended, ...) is never a
// duplicate; a remaster is, and is suggested when nothing else tells the
// copies apart.
func search(ctx context.Context, songs []store.DuplicateCandidate, fp Fingerprints, report progress) ([]Group, error) {
	all := make([]*candidate, len(songs))
	for i, s := range songs {
		all[i] = newCandidate(s)
	}
	var groups []Group

	// 1. The same file.
	survivors, exact, err := sameContent(ctx, all, report)
	if err != nil {
		return nil, err
	}
	groups = append(groups, exact...)

	// 2. The same recording.
	var remaining []*candidate
	var byRecording [][]*candidate
	index := map[string]int{}
	for _, c := range survivors {
		if c.Recording == "" {
			remaining = append(remaining, c)
			continue
		}
		i, ok := index[c.Recording]
		if !ok {
			i = len(byRecording)
			index[c.Recording] = i
			byRecording = append(byRecording, nil)
		}
		byRecording[i] = append(byRecording[i], c)
	}
	for i, g := range byRecording {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		report("compare", i+1, len(byRecording))
		for _, set := range splitByLength(ctx, g, true, fp) {
			remaining = append(remaining, set[0])
			if len(set) > 1 {
				groups = append(groups, Group{Kind: KindAudio, Songs: set})
			}
		}
	}

	// 3. The same tags.
	var byTags [][]*candidate
	var unlike []*candidate
	index = map[string]int{}
	for _, c := range remaining {
		key := tagKey(c)
		if key == "" {
			unlike = append(unlike, c)
			continue
		}
		i, ok := index[key]
		if !ok {
			i = len(byTags)
			index[key] = i
			byTags = append(byTags, nil)
		}
		byTags[i] = append(byTags[i], c)
	}
	for i, g := range byTags {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		report("compare", i+1, len(byTags))
		for _, set := range splitByLength(ctx, g, false, fp) {
			unlike = append(unlike, set[0])
			if len(set) > 1 {
				groups = append(groups, Group{Kind: KindTags, Songs: set})
			}
		}
	}

	// 4. The same sound, whatever the tags say.
	if fp == nil {
		return groups, nil
	}
	var bySound [][]*candidate
	index = map[string]int{}
	for _, c := range unlike {
		if c.Sound == "" {
			continue
		}
		i, ok := index[c.Sound]
		if !ok {
			i = len(bySound)
			index[c.Sound] = i
			bySound = append(bySound, nil)
		}
		bySound[i] = append(bySound[i], c)
	}
	bySound = slices.DeleteFunc(bySound, func(g []*candidate) bool { return len(g) < 2 })
	// AcoustID files two songs under one id now and then, so both are always
	// compared here, also at the same length. What calls itself another
	// version stays apart as everywhere.
	alike := func(c, top *candidate) bool {
		return c.version == top.version && fp.Match(ctx, c.DuplicateCandidate, top.DuplicateCandidate)
	}
	for i, g := range bySound {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		report("compare", i+1, len(bySound))
		for _, set := range split(g, alike) {
			if len(set) > 1 {
				groups = append(groups, Group{Kind: KindSound, Songs: set})
			}
		}
	}
	return groups, nil
}

// sameContent groups files with the same bytes. Only files of the same
// size are read, so a library without such copies is barely touched.
// Answers what goes on to the next pass: every file not in a group, and
// each group's suggested copy.
func sameContent(ctx context.Context, all []*candidate, report progress) ([]*candidate, []Group, error) {
	bySize := map[int64][]*candidate{}
	for _, c := range all {
		bySize[c.Size] = append(bySize[c.Size], c)
	}
	var toHash []*candidate
	for _, cs := range bySize {
		if len(cs) > 1 {
			toHash = append(toHash, cs...)
		}
	}
	slices.SortFunc(toHash, func(a, b *candidate) int { return strings.Compare(a.ID, b.ID) })

	hashes := map[*candidate]string{}
	files := map[fileID]*candidate{}
	hardlinked := map[*candidate]bool{}
	for i, c := range toHash {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		report("read", i+1, len(toHash))
		id, sum, err := hashFile(ondisk.Path(c.LibraryPath, c.Path))
		if err != nil {
			continue // gone or unreadable: no group, and on to the other passes
		}
		// Another name of a file already read is the same file, not a copy:
		// moving it would free nothing.
		if _, seen := files[id]; seen {
			hardlinked[c] = true
			continue
		}
		files[id] = c
		hashes[c] = sum
	}

	var survivors []*candidate
	byHash := map[string][]*candidate{}
	var order []string
	for _, c := range all {
		if hardlinked[c] {
			continue
		}
		sum, ok := hashes[c]
		if !ok {
			survivors = append(survivors, c)
			continue
		}
		if _, ok := byHash[sum]; !ok {
			order = append(order, sum)
		}
		byHash[sum] = append(byHash[sum], c)
	}
	var groups []Group
	for _, sum := range order {
		cs := byHash[sum]
		top := best(cs)
		survivors = append(survivors, top)
		if len(cs) > 1 {
			groups = append(groups, Group{Kind: KindExact, Songs: keepFirst(top, cs)})
		}
	}
	return survivors, groups, nil
}

type fileID struct{ dev, ino uint64 }

func hashFile(p string) (fileID, string, error) {
	f, err := os.Open(p)
	if err != nil {
		return fileID{}, "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return fileID{}, "", err
	}
	var id fileID
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		id = fileID{uint64(st.Dev), st.Ino}
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fileID{}, "", err
	}
	return id, hex.EncodeToString(h.Sum(nil)), nil
}

func keepFirst(top *candidate, cs []*candidate) []*candidate {
	out := []*candidate{top}
	for _, c := range cs {
		if c != top {
			out = append(out, c)
		}
	}
	return out
}

// splitByLength splits songs taken for one into sets of the same song and
// length. allowMissing lets a song of no known length join.
func splitByLength(ctx context.Context, songs []*candidate, allowMissing bool, fp Fingerprints) [][]*candidate {
	return split(songs, func(c, top *candidate) bool {
		return sameSong(c, top) && sameLength(ctx, c, top, allowMissing, fp)
	})
}

// split makes sets of songs that are the same as each set's best copy, first
// in it. It goes on over the rest, so with the best copy an outlier (another
// edit) the duplicates among the others are still found.
func split(songs []*candidate, same func(c, top *candidate) bool) [][]*candidate {
	pool := slices.Clone(songs)
	var out [][]*candidate
	for len(pool) > 0 {
		top := best(pool)
		set := []*candidate{top}
		var rest []*candidate
		for _, c := range pool {
			if c == top {
				continue
			}
			if same(c, top) {
				set = append(set, c)
			} else {
				rest = append(rest, c)
			}
		}
		out = append(out, set)
		pool = rest
	}
	return out
}

// sameLength: lengths further apart than durationTolerance cannot tell
// the same song cut differently from another song under the same tags
// (files mistagged with one recording id, ten different songs at a time,
// are real), so the fingerprints decide those. A song of no known length
// has nothing to compare: allowMissing decides, true where a recording id
// already says which song it is.
func sameLength(ctx context.Context, a, b *candidate, allowMissing bool, fp Fingerprints) bool {
	if a.Duration <= 0 || b.Duration <= 0 {
		return allowMissing
	}
	diff := a.Duration - b.Duration
	if diff < 0 {
		diff = -diff
	}
	if diff <= durationTolerance {
		return true
	}
	return fp != nil && fp.Match(ctx, a.DuplicateCandidate, b.DuplicateCandidate)
}

// Status is a search's progress, or the last one's outcome.
type Status struct {
	Running bool
	// read (hashing files of the same size), compare
	Phase string
	Done  int
	Total int
	// Groups the last search found; while one runs, the one before's.
	Groups int
	// Searched within each library, Part of Parts is the one being
	// searched.
	Part     int
	Parts    int
	Err      string
	Started  time.Time
	Finished time.Time
}

// ErrRunning refuses a second search, a search while a decision is made,
// or a decision while a search runs.
var ErrRunning = errors.New("a duplicate search is running")

// Job runs one search at a time and resolves groups.
type Job struct {
	store *store.Store
	fp    Fingerprints
	log   *slog.Logger

	mu        sync.Mutex
	status    Status
	cancel    context.CancelFunc
	resolving bool
	failed    task.Failures
	ends      task.Ends
	// afterMove runs after each file moved; tests only.
	afterMove func()
}

func New(s *store.Store, fp Fingerprints, log *slog.Logger) *Job {
	return &Job{store: s, fp: fp, log: log}
}

func (j *Job) Status() Status {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.status
}

// Tasks is the search under way, and those that failed.
func (j *Job) Tasks() ([]task.Task, []task.Failure) {
	st := j.Status()
	if !st.Running {
		return nil, j.failed.All()
	}
	return []task.Task{{ID: fmt.Sprintf("%s:%d", task.Duplicates, st.Started.UnixNano()), Kind: task.Duplicates, Phase: st.Phase,
		Done: st.Done, Total: st.Total, Unit: task.Songs, State: task.Running, Can: []string{task.Stop}, Since: st.Started}}, j.failed.All()
}

// Finished are the times it got through lately.
func (j *Job) Finished() []task.Finished { return j.ends.Finished() }

// Start begins a search of what scope takes in, in the background; it
// ends with ctx.
func (j *Job) Start(ctx context.Context, scope store.DuplicateScope) error {
	j.mu.Lock()
	// A search hashing files while a decision moves them would find some
	// gone and store a list without them.
	if j.status.Running || j.resolving {
		j.mu.Unlock()
		return ErrRunning
	}
	ctx, cancel := context.WithCancel(ctx)
	j.cancel = cancel
	j.status = Status{Running: true, Phase: "read", Groups: j.status.Groups, Started: time.Now()}
	j.mu.Unlock()
	go func() {
		defer cancel()
		j.run(ctx, scope)
	}()
	return nil
}

// Stop ends a running search; the last search's groups stay.
func (j *Job) Stop() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.cancel != nil {
		j.cancel()
	}
}

func (j *Job) run(ctx context.Context, scope store.DuplicateScope) {
	groups, err := j.find(ctx, scope)
	j.mu.Lock()
	defer j.mu.Unlock()
	j.status.Running = false
	j.status.Finished = time.Now()
	switch {
	case errors.Is(err, context.Canceled):
		j.log.Info("duplicate search stopped")
	case err != nil:
		j.status.Err = err.Error()
		j.failed.Add(task.Failure{Kind: task.Duplicates, Phase: j.status.Phase, Error: err.Error()})
		j.log.Error("duplicate search failed", "err", err)
	default:
		j.status.Groups = groups
		// Without a phase: all of them are over.
		j.ends.Add(task.Finished{Kind: task.Duplicates, Total: j.status.Total, Unit: task.Songs}, j.status.Started)
		j.log.Info("duplicate search done", "groups", groups)
	}
}

func (j *Job) find(ctx context.Context, scope store.DuplicateScope) (int, error) {
	songs, err := j.store.DuplicateCandidates(ctx, scope.Libraries)
	if err != nil {
		return 0, err
	}
	if keeper, ok := j.fp.(cacheKeeper); ok {
		// Every song's fingerprint is kept, not only those searched: a
		// search of one library must not lose the others', which take
		// long to compute again. A missing song's too: the only way to
		// know its audio again when a new file may be it (Successors).
		present := songs
		if len(scope.Libraries) > 0 {
			if present, err = j.store.DuplicateCandidates(ctx, nil); err != nil {
				return 0, err
			}
		}
		missing, err := j.store.MissingCandidates(ctx)
		if err != nil {
			return 0, err
		}
		keeper.Keep(append(slices.Clone(present), missing...))
	}
	parts := [][]store.DuplicateCandidate{songs}
	if scope.Within {
		parts = byLibrary(songs)
	}
	j.log.Info("searching duplicates", "songs", len(songs), "libraries", scope.Libraries, "within", scope.Within)
	var groups []Group
	for i, part := range parts {
		j.mu.Lock()
		j.status.Part, j.status.Parts = i+1, len(parts)
		j.mu.Unlock()
		found, err := search(ctx, part, j.fp, func(phase string, done, total int) {
			j.mu.Lock()
			j.status.Phase, j.status.Done, j.status.Total = phase, done, total
			j.mu.Unlock()
		})
		if err != nil {
			return 0, err
		}
		groups = append(groups, found...)
	}
	stored := make([]store.DuplicateGroup, len(groups))
	for i, g := range groups {
		stored[i] = g.stored()
	}
	if err := j.store.ReplaceDuplicates(ctx, stored, scope, time.Now()); err != nil {
		return 0, err
	}
	return len(groups), nil
}

// byLibrary splits songs by their library, in the order the libraries
// first appear.
func byLibrary(songs []store.DuplicateCandidate) [][]store.DuplicateCandidate {
	index := map[int64]int{}
	var parts [][]store.DuplicateCandidate
	for _, s := range songs {
		i, ok := index[s.LibraryID]
		if !ok {
			i = len(parts)
			index[s.LibraryID] = i
			parts = append(parts, nil)
		}
		parts[i] = append(parts[i], s)
	}
	return parts
}
