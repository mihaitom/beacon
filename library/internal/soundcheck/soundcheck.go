// Package soundcheck compares what every song of the library sounds like,
// by AcoustID, with what its tags say (docs/plans/tagging.md, "Checking the
// tags by sound"). It writes into no file: it only names the songs that are
// another one than their tags claim.
package soundcheck

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/duplicates"
	"github.com/mihaitom/beacon/library/internal/importing"
	"github.com/mihaitom/beacon/library/internal/loudness"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
)

const (
	// AcoustID takes three songs a second: so many are eight seconds.
	atOnce = 24
	// Each is two minutes of a song read and decoded. More than AcoustID
	// takes, from a network share too.
	fingerprintsAtOnce = 3
)

// ErrUnavailable: nobody to ask, as the library runs without connect.
var ErrUnavailable = errors.New("AcoustID cannot be asked")

// Status is how the check stands.
type Status struct {
	Running bool
	// Waiting for AcoustID or the music folder to be back.
	Waiting bool
	// KeyNeeded: stopped, as AcoustID has to be connected first.
	KeyNeeded bool
	store.SoundCounts
}

// Job runs one check at a time. What it finds is kept song by song, so one
// that was stopped goes on where it was.
type Job struct {
	store    *store.Store
	listener importing.Listener // nil without connect
	log      *slog.Logger

	fingerprint func(ctx context.Context, path string) (string, error)
	reachable   func(root string) bool
	patience    time.Duration

	mu        sync.Mutex // also over what is recorded of running
	running   bool
	asked     int             // counts the starts
	waiting   map[string]bool // for what
	keyNeeded bool
	cancel    context.CancelFunc
	wake      chan struct{}
}

// New is a job that does nothing until Run.
func New(s *store.Store, matcher importing.Matcher, log *slog.Logger) *Job {
	listener, _ := matcher.(importing.Listener)
	return &Job{store: s, listener: listener, log: log, wake: make(chan struct{}, 1),
		waiting: map[string]bool{}, patience: time.Minute, reachable: ondisk.Reachable,
		fingerprint: func(ctx context.Context, path string) (string, error) {
			return duplicates.LookupFingerprint(ctx, loudness.FFmpeg(), path)
		}}
}

// Start checks the songs that were not yet, or with again all of them.
func (j *Job) Start(ctx context.Context, again bool) error {
	if j.listener == nil {
		return ErrUnavailable
	}
	if again {
		if err := j.store.HearAgain(ctx); err != nil {
			return err
		}
	}
	if err := j.asks(ctx); err != nil {
		return err
	}
	select {
	case j.wake <- struct{}{}:
	default:
	}
	return nil
}

func (j *Job) asks(ctx context.Context) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.store.SetSoundCheckRunning(ctx, true); err != nil {
		return err
	}
	j.running, j.keyNeeded = true, false
	j.asked++
	return nil
}

// Stop holds the check. Start goes on with it.
func (j *Job) Stop(ctx context.Context) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.store.SetSoundCheckRunning(ctx, false); err != nil {
		return err
	}
	j.running = false
	if j.cancel != nil {
		j.cancel()
	}
	return nil
}

// Status counts too.
func (j *Job) Status(ctx context.Context) (Status, error) {
	counts, err := j.store.SoundCounts(ctx)
	j.mu.Lock()
	defer j.mu.Unlock()
	return Status{Running: j.running, Waiting: j.running && len(j.waiting) > 0, KeyNeeded: j.keyNeeded,
		SoundCounts: counts}, err
}

// Run works until ctx ends, first on a check a stop of the service cut off.
func (j *Job) Run(ctx context.Context) {
	if on, err := j.store.SoundCheckRunning(ctx); err != nil {
		j.log.Error("whether a sound check was under way is not known", "err", err)
	} else if on && j.listener != nil {
		j.mu.Lock()
		j.running = true
		j.mu.Unlock()
	}
	for {
		if run, stop, asked := j.begin(ctx); run != nil {
			err := j.check(run)
			stopped := run.Err() != nil
			stop()
			if !stopped {
				j.end(ctx, asked, err)
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-j.wake:
		}
	}
}

// begin is the context of a check and which start it answers, nil without one
// to do.
func (j *Job) begin(ctx context.Context) (context.Context, context.CancelFunc, int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.running || ctx.Err() != nil {
		return nil, nil, 0
	}
	run, cancel := context.WithCancel(ctx)
	j.cancel, j.waiting = cancel, map[string]bool{}
	return run, cancel, j.asked
}

func (j *Job) end(ctx context.Context, asked int, err error) {
	needed := errors.Is(err, importing.ErrSoundKey)
	switch {
	case needed:
		j.log.Warn("the sound check stopped: AcoustID needs to be connected")
	case err != nil:
		j.log.Error("the sound check failed", "err", err)
	default:
		j.log.Info("the sound check is through")
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.asked != asked && !needed {
		return // started again meanwhile
	}
	if err := j.store.SetSoundCheckRunning(context.WithoutCancel(ctx), false); err != nil {
		j.log.Error("the sound check is not recorded as over", "err", err)
	}
	j.running, j.keyNeeded = false, needed
}

// check goes over the songs until none is left. Again after a round, as
// tags may have been changed under it; a round nothing came of is the last.
func (j *Job) check(ctx context.Context) error {
	for {
		songs, err := j.store.SongsToHear(ctx)
		if err != nil || len(songs) == 0 {
			return err
		}
		j.log.Info("checking songs by their sound", "songs", len(songs))
		saved, err := j.round(ctx, songs)
		if err != nil || saved == 0 {
			return err
		}
	}
}

// batch is songs with their fingerprints, "" for one that has none.
type batch struct {
	songs  []store.SoundSong
	prints []string
}

// round reads files while AcoustID answers about those before.
func (j *Job) round(ctx context.Context, songs []store.SoundSong) (saved int, err error) {
	ctx, cancel := context.WithCancel(ctx)
	read := make(chan batch, 1)
	var reading sync.WaitGroup
	defer reading.Wait()
	defer cancel()
	reading.Go(func() {
		defer close(read)
		for some := range slices.Chunk(songs, atOnce) {
			b := j.read(ctx, some)
			select {
			case read <- b:
			case <-ctx.Done():
				return
			}
		}
	})
	for b := range read {
		checks, err := j.judge(ctx, b)
		if err != nil {
			return saved, err
		}
		if err := j.store.SaveSoundChecks(ctx, checks); err != nil {
			return saved, err
		}
		saved += len(checks)
	}
	return saved, ctx.Err()
}

func (j *Job) read(ctx context.Context, songs []store.SoundSong) batch {
	b := batch{prints: make([]string, len(songs))}
	there := make([]bool, len(songs))
	var wg sync.WaitGroup
	limit := make(chan struct{}, fingerprintsAtOnce)
	for i, song := range songs {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			b.prints[i], there[i] = j.print(ctx, song)
		})
	}
	wg.Wait()
	var prints []string
	for i, song := range songs {
		if there[i] {
			b.songs, prints = append(b.songs, song), append(prints, b.prints[i])
		}
	}
	b.prints = prints
	return b
}

// print is false for a file that is not where it was: a scan has to find it
// first.
func (j *Job) print(ctx context.Context, song store.SoundSong) (string, bool) {
	path := ondisk.Path(song.LibraryPath, song.Path)
	for {
		value, err := j.fingerprint(ctx, path)
		if err == nil {
			return value, true
		}
		if ctx.Err() != nil {
			return "", false
		}
		if j.reachable(song.LibraryPath) {
			if _, gone := os.Stat(path); gone != nil {
				return "", false
			}
			j.log.Warn("no fingerprint for a song", "path", song.Path, "err", err)
			return "", true
		}
		if !j.wait(ctx, "files") {
			return "", false
		}
	}
}

// wait is false once the check is stopped.
func (j *Job) wait(ctx context.Context, what string) bool {
	j.setWaiting(what, true)
	defer j.setWaiting(what, false)
	select {
	case <-ctx.Done():
		return false
	case <-time.After(j.patience):
		return true
	}
}

func (j *Job) setWaiting(what string, on bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if on {
		j.waiting[what] = true
	} else {
		delete(j.waiting, what)
	}
}

func (j *Job) judge(ctx context.Context, b batch) ([]store.SoundCheck, error) {
	var asked []importing.SongSound
	for i, song := range b.songs {
		if b.prints[i] != "" {
			asked = append(asked, importing.SongSound{ID: song.ID, Fingerprint: b.prints[i], Duration: song.Duration,
				Title: song.Title, Artist: artistOf(song), Recording: song.Recording})
		}
	}
	sounds := map[string]importing.Sound{}
	for len(asked) > 0 {
		heard, err := j.listener.Listen(ctx, asked)
		if err == nil {
			sounds = heard
			break
		}
		if errors.Is(err, importing.ErrSoundKey) {
			return nil, err
		}
		if ctx.Err() == nil {
			j.log.Warn("AcoustID did not answer, asked again later", "err", err)
		}
		if !j.wait(ctx, "answers") {
			return nil, ctx.Err()
		}
	}
	checks := make([]store.SoundCheck, len(b.songs))
	for i, song := range b.songs {
		checks[i] = store.SoundCheck{Song: song, Verdict: store.SoundUnreadable}
		if b.prints[i] != "" {
			checks[i] = verdict(song, sounds[song.ID])
		}
	}
	return checks, nil
}

func artistOf(song store.SoundSong) string {
	if len(song.Artists) > 0 {
		return strings.Join(song.Artists, "; ")
	}
	return song.Artist
}

func verdict(song store.SoundSong, sound importing.Sound) store.SoundCheck {
	check := store.SoundCheck{Song: song, Verdict: store.SoundUnsure}
	var heard []struct {
		Title   string `json:"title"`
		Artists []struct {
			Name string `json:"name"`
		} `json:"artists"`
	}
	// Not its form: then nothing is known about it.
	_ = json.Unmarshal(sound.Songs, &heard)
	if sound.ID == "" || len(heard) == 0 {
		check.Verdict = store.SoundUnknown
		return check
	}
	for _, h := range heard {
		// Remixes and strays are listed with it, and have longer titles.
		if h.Title == "" || (check.HeardTitle != "" && len(h.Title) >= len(check.HeardTitle)) {
			continue
		}
		var names []string
		for _, a := range h.Artists {
			names = append(names, a.Name)
		}
		check.HeardTitle, check.HeardArtist = h.Title, strings.Join(names, ", ")
	}
	if sound.Tagged == store.SoundSame || sound.Tagged == store.SoundOther {
		check.Verdict = sound.Tagged
	}
	return check
}
