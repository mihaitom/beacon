package soundcheck

import (
	"cmp"
	"context"
	"errors"
	"math"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/store"
)

// Which of the songs with the tags of one recording has them rightly
// (store/soundrivals.go). It starts by itself once the songs were heard, and
// takes no place in the list of tasks: each pair is compared once.

const (
	// A file is as long as its track but for so many seconds.
	fits = 3.0
	// Another one has to fit so much worse, or either could be it.
	apart = 2.0
	// Two files of which one could not be read are tried again after that.
	unreadFor = time.Hour
	// MusicBrainz may have learned of another version after that. Most of its
	// answers connect has kept.
	settledFor = 24 * time.Hour
)

var errStarted = errors.New("a check was started")

// findRivals compares what was not yet, and has the songs listed whose tags
// are another file's.
func (j *Job) findRivals(ctx context.Context) {
	if err := j.compareRivals(ctx); err != nil {
		if ctx.Err() == nil {
			j.log.Warn("songs with the same tags are compared later", "err", err)
		}
		return
	}
	if err := j.settleRivals(ctx); err != nil && ctx.Err() == nil {
		j.log.Warn("whose the tags of several files are is looked up later", "err", err)
	}
}

// compareRivals leaves out what cannot be read now. That holds up neither the
// other pairs nor what is known already.
func (j *Job) compareRivals(ctx context.Context) error {
	if j.likeness == nil || !j.able() {
		return nil
	}
	pairs, err := j.store.RivalsToCompare(ctx)
	if err != nil {
		return err
	}
	pairs = slices.DeleteFunc(pairs, func(p store.RivalPair) bool { return time.Since(j.unread[p]) < unreadFor })
	if len(pairs) == 0 {
		return nil
	}
	defer j.forget()
	var mu sync.Mutex
	compared, unread := 0, 0
	var last, unsaved error
	defer func() {
		if compared > 0 {
			j.log.Info("compared songs tagged as one recording", "pairs", compared)
		}
		if unread > 0 {
			j.log.Warn("some songs tagged as one recording could not be compared", "pairs", unread, "err", last)
		}
	}()
	for some := range slices.Chunk(pairs, atOnce) {
		var ids []string
		for _, p := range some {
			ids = append(ids, p.Song, p.Other)
		}
		songs, err := j.store.CandidatesOf(ctx, ids)
		if err != nil {
			return err
		}
		byID := map[string]store.DuplicateCandidate{}
		for _, song := range songs {
			byID[song.ID] = song
		}
		var wg sync.WaitGroup
		limit := make(chan struct{}, fingerprintsAtOnce)
		for _, p := range some {
			a, here := byID[p.Song]
			b, too := byID[p.Other]
			if !here || !too {
				continue
			}
			inReach := func() bool { return j.reachable(a.LibraryPath) && j.reachable(b.LibraryPath) }
			wg.Go(func() {
				limit <- struct{}{}
				defer func() { <-limit }()
				if j.hasStarted() || ctx.Err() != nil || !inReach() {
					return
				}
				likeness, err := j.likeness(ctx, a, b)
				if err != nil {
					// Not the files' fault where the folder went away meanwhile.
					if ctx.Err() == nil && inReach() {
						mu.Lock()
						defer mu.Unlock()
						j.unread[p] = time.Now()
						unread, last = unread+1, err
					}
					return
				}
				known := p
				known.Likeness = likeness
				err = j.store.SaveRivalPair(ctx, known)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					unsaved = err
				} else {
					compared++
				}
			})
		}
		wg.Wait()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if unsaved != nil {
			return unsaved
		}
		if j.hasStarted() {
			return errStarted
		}
	}
	return nil
}

func (j *Job) hasStarted() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.running
}

func (j *Job) settleRivals(ctx context.Context) error {
	groups, err := j.store.Rivals(ctx)
	if err != nil {
		return err
	}
	if j.settled && time.Since(j.settledAt) < settledFor && reflect.DeepEqual(groups, j.settledFor) {
		return nil
	}
	var asked []importing.TaggedTrack
	for _, group := range groups {
		for _, song := range group {
			asked = append(asked, importing.TaggedTrack{ID: song.ID, Recording: song.Recording, Track: song.Track})
		}
	}
	lengths := map[string]float64{}
	if j.lengths != nil {
		for some := range slices.Chunk(asked, importing.MaxSounds) {
			if j.hasStarted() {
				return errStarted
			}
			told, err := j.lengths.Lengths(ctx, some)
			if err != nil {
				return err
			}
			for id, length := range told {
				lengths[id] = length
			}
		}
	}
	var found []store.RivalFound
	for _, group := range groups {
		found = append(found, whoseTags(group, lengths)...)
	}
	// Before the longer question, which may go unanswered: until then a new one
	// would pass for the recording its tags name.
	if err := j.store.SaveRivals(ctx, found, false); err != nil {
		return err
	}
	if err := j.askWhereBetter(ctx, groups, found); err != nil {
		return err
	}
	if err := j.store.SaveRivals(ctx, found, true); err != nil {
		return err
	}
	j.settled, j.settledFor, j.settledAt = true, groups, time.Now()
	return nil
}

// askWhereBetter leaves those to somebody that may be another version than
// their tags name. For the rest there would be nothing to choose: the title is
// right, and which version it is nobody knows.
func (j *Job) askWhereBetter(ctx context.Context, groups [][]store.Rival, found []store.RivalFound) error {
	if j.lengths == nil {
		return nil
	}
	songs := map[string]store.Rival{}
	for _, group := range groups {
		for _, song := range group {
			songs[song.ID] = song
		}
	}
	var ids []string
	for i := range found {
		if found[i].Asks {
			ids = append(ids, found[i].ID)
		}
	}
	better := map[string]bool{}
	for some := range slices.Chunk(ids, importing.MaxSounds) {
		if j.hasStarted() {
			return errStarted
		}
		sounds, err := j.store.Sounds(ctx, some)
		if err != nil {
			return err
		}
		var asked []importing.RivalSong
		for _, id := range some {
			song, sound := songs[id], sounds[id]
			asked = append(asked, importing.RivalSong{ID: id, Title: song.Title, Artist: song.Artist, Recording: song.Recording,
				Duration: song.Duration, Sound: importing.Sound{ID: sound.ID, Sure: sound.Sure, Songs: sound.Songs}})
		}
		told, err := j.lengths.Versions(ctx, asked)
		if err != nil {
			return err
		}
		for _, id := range told {
			better[id] = true
		}
	}
	for i := range found {
		found[i].Asks = better[found[i].ID]
	}
	return nil
}

// whoseTags answers which songs of a recording have the tags of another one.
// It is the file as long as its track that has its own, or the one somebody
// said so of. Where neither tells, all of them are listed as doubtful, but
// nobody is asked about one as long as its track.
func whoseTags(group []store.Rival, lengths map[string]float64) []store.RivalFound {
	off := func(song store.Rival) float64 {
		if length := lengths[song.ID]; length > 0 && song.Duration > 0 {
			return math.Abs(length - song.Duration)
		}
		return math.Inf(1)
	}
	byID := map[string]store.Rival{}
	for _, song := range group {
		byID[song.ID] = song
	}
	isRight := func(song store.Rival) bool {
		if song.Accepted {
			return true
		}
		if off(song) > fits {
			return false
		}
		return !slices.ContainsFunc(song.Pairs, func(p store.RivalPair) bool {
			its := off(byID[p.Other])
			// Of one without a length nobody knows how badly it fits.
			return byID[p.Other].Accepted || math.IsInf(its, 1) || its <= fits || its < off(song)+apart
		})
	}
	right := map[string]bool{}
	for _, song := range group {
		right[song.ID] = isRight(song)
	}
	var out []store.RivalFound
	for _, song := range group {
		if right[song.ID] {
			continue
		}
		found := store.RivalFound{ID: song.ID, Recording: song.Recording, Asks: off(song) > fits}
		owners := slices.DeleteFunc(slices.Clone(song.Pairs), func(p store.RivalPair) bool { return !right[p.Other] })
		if len(owners) > 0 {
			// Several only where somebody said so of them.
			owner := slices.MinFunc(owners, func(a, b store.RivalPair) int {
				if a.Differ() != b.Differ() {
					if a.Differ() {
						return -1
					}
					return 1
				}
				return cmp.Or(cmp.Compare(off(byID[a.Other]), off(byID[b.Other])), cmp.Compare(a.Other, b.Other))
			})
			found.Owner, found.Sure = owner.Other, owner.Differ()
			// Not one as long as its track, only because somebody said so of the
			// other: whoever leaves one as it is would be asked about the next.
			found.Asks = off(song) > fits || off(byID[owner.Other]) <= fits
		}
		out = append(out, found)
	}
	return out
}
