package tagbulk

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tagging"
	"github.com/mihaitom/beacon/library/internal/task"
)

// Tags can all be right for an album and lie on the songs of another one.
// Only the sound tells, so a run can have AcoustID compared with them
// (docs/plans/tagging.md).

// How a run listens; "" is not at all.
const (
	// ListenKnown goes by the AcoustID a file names, and hears only the others.
	ListenKnown = "known"
	// ListenAll hears every song, whatever its file says.
	ListenAll = "all"
)

var errNoSound = errors.New("no answer from AcoustID")

// fingerprintsAtOnce: each is two minutes of a song read and decoded.
const fingerprintsAtOnce = 3

var acoustID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// recognise asks for a match, with what the songs sound like: as they were
// heard before, and the others where the run listens.
func (j *Job) recognise(ctx context.Context, files []tagging.File, together bool) (*importing.Match, map[string]importing.Sound, error) {
	listener, able := j.matcher.(importing.Listener)
	listen := j.listens()
	sounds := map[string]importing.Sound{}
	if listen != ListenAll {
		sounds = heardBefore(files)
	}
	if !able || listen == "" || len(files) > importing.MaxMatched {
		match, err := j.ask(ctx, files, together, sounds)
		return match, sounds, err
	}
	known := map[string]string{}
	if listen == ListenKnown {
		known = knownSounds(files)
		maps.DeleteFunc(known, func(id, _ string) bool { return sounds[id].ID != "" })
		if err := lookUp(ctx, listener, bySoundID(files, known), sounds); err != nil {
			return nil, nil, err
		}
	}
	unheard := slices.DeleteFunc(slices.Clone(files), func(f tagging.File) bool { return sounds[f.ID].ID != "" })
	if err := j.hear(ctx, listener, unheard, sounds); err != nil {
		return nil, nil, err
	}
	match, err := j.ask(ctx, files, together, sounds)
	if err != nil || match == nil || !slices.ContainsFunc(match.Doubts, func(d importing.Doubt) bool { return d.Kind == importing.DoubtLengths }) {
		return match, sounds, err
	}
	// The files may be another album's, and then their AcoustIDs are as
	// wrong as the other tags.
	trusted := slices.DeleteFunc(slices.Clone(files), func(f tagging.File) bool {
		return known[f.ID] == "" || slices.ContainsFunc(unheard, func(u tagging.File) bool { return u.ID == f.ID })
	})
	if len(trusted) == 0 {
		return match, sounds, nil
	}
	sounds = maps.Clone(sounds)
	for _, f := range trusted {
		delete(sounds, f.ID)
	}
	if err := j.hear(ctx, listener, trusted, sounds); err != nil {
		return nil, nil, err
	}
	match, err = j.ask(ctx, files, together, sounds)
	return match, sounds, err
}

// heardBefore are the sounds kept of the files.
func heardBefore(files []tagging.File) map[string]importing.Sound {
	out := map[string]importing.Sound{}
	for _, f := range files {
		if s := f.Sound; s.ID != "" {
			out[f.ID] = importing.Sound{ID: s.ID, Sure: s.Sure, Songs: s.Songs}
		}
	}
	return out
}

// unknown is how many songs AcoustID has nothing about.
func unknown(sounds map[string]importing.Sound) int {
	n := 0
	for _, s := range sounds {
		if s.ID == "" {
			n++
		}
	}
	return n
}

func (j *Job) listens() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.run == nil {
		return ""
	}
	return j.run.Listen
}

// knownSounds are the AcoustIDs the files name, by the song's id.
func knownSounds(files []tagging.File) map[string]string {
	out := map[string]string{}
	for _, f := range files {
		if ids := importing.Clean("acoustid", f.Fields["acoustid"]); len(ids) == 1 {
			if id := strings.ToLower(ids[0]); acoustID.MatchString(id) {
				out[f.ID] = id
			}
		}
	}
	return out
}

func bySoundID(files []tagging.File, known map[string]string) []importing.SongSound {
	var out []importing.SongSound
	for _, f := range files {
		if id := known[f.ID]; id != "" {
			out = append(out, importing.SongSound{ID: f.ID, AcoustID: id, Duration: f.Duration})
		}
	}
	return out
}

// hear has songs recognised by their fingerprints. One that cannot be
// decoded says nothing. What is heard is kept.
func (j *Job) hear(ctx context.Context, listener importing.Listener, files []tagging.File, into map[string]importing.Sound) error {
	prints := make([]importing.SongSound, len(files))
	var wg sync.WaitGroup
	limit := make(chan struct{}, fingerprintsAtOnce)
	for i, f := range files {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			if ctx.Err() != nil || f.Locked == tagging.LockedUnreadable {
				return
			}
			value, err := j.fingerprint(ctx, ondisk.Path(f.LibraryPath, f.Path))
			if err == nil {
				prints[i] = importing.SongSound{ID: f.ID, Fingerprint: value, Duration: f.Duration}
			} else if ctx.Err() == nil {
				j.log.Warn("no fingerprint for a song", "path", f.Path, "err", err)
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	prints = slices.DeleteFunc(prints, func(p importing.SongSound) bool { return p.ID == "" })
	heard := map[string]importing.Sound{}
	if err := lookUp(ctx, listener, prints, heard); err != nil {
		return err
	}
	maps.Copy(into, heard)
	keep := make([]store.HeardSong, len(prints))
	for i, p := range prints {
		s := heard[p.ID]
		keep[i] = store.HeardSong{ID: p.ID, Duration: p.Duration, Sound: store.Sound{ID: s.ID, Sure: s.Sure, Songs: s.Songs}}
	}
	if err := j.store.SaveSounds(ctx, keep); err != nil {
		j.log.Warn("what songs sound like was not kept", "err", err)
	}
	return ctx.Err()
}

func lookUp(ctx context.Context, listener importing.Listener, songs []importing.SongSound, into map[string]importing.Sound) error {
	for some := range slices.Chunk(songs, importing.MaxSounds) {
		heard, err := listener.Listen(ctx, some)
		if errors.Is(err, importing.ErrSoundKey) {
			return err
		}
		if err != nil {
			return errors.Join(errNoSound, err)
		}
		maps.Copy(into, heard)
	}
	return nil
}

// awaitKey stops the search: without a key no album is recognised.
func (j *Job) awaitKey(ctx context.Context) {
	j.log.Warn("matching many albums stopped: AcoustID needs to be connected")
	j.changing.Lock()
	defer j.changing.Unlock()
	if err := j.setSearching(context.WithoutCancel(ctx), false); err != nil {
		j.log.Error("the search is not recorded as stopped", "err", err)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.keyNeeded = true
	j.failed.Add(task.Failure{Kind: task.Bulk, Phase: task.Searching, Error: task.KeyNeeded, Unit: task.Albums})
}
