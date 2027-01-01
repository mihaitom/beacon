// Package soundcheck compares what every song of the library sounds like,
// by AcoustID, with what its tags say (docs/plans/tagging.md, "Checking the
// tags by sound"). It writes into no file: it only names the songs that are
// another one than their tags claim.
package soundcheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/mihaitom/beacon/library/internal/task"
)

const (
	// AcoustID takes three songs a second: so many are eight seconds.
	atOnce = 24
	// Each is two minutes of a song read and decoded. More than AcoustID
	// takes, from a network share too.
	fingerprintsAtOnce = 3
	// What did not answer is asked again after this part of Job.patience, then
	// after twice as long each time: at a start of Beacon connect is only a few
	// seconds behind the library.
	soonest = 32
	// After so many failures the songs are asked about one by one, in case it
	// is one of them AcoustID stumbles over.
	togetherFor = 3
	// Asked for to learn whether AcoustID answers and takes the key. Nothing
	// is known under it.
	nobody = "00000000-0000-4000-8000-000000000000"
	// How long a start waits for that.
	probeTime = 10 * time.Second
	// How long whoever asks for the status waits for songs tagged anew to be
	// judged. Those left are judged in the background.
	statusTime = 2 * time.Second
	// How often songs tagged anew are looked for with nobody asking: sorting
	// an artist goes by the verdicts too.
	judgeEvery = 5 * time.Minute
)

// ErrUnavailable: nobody to ask, as the library runs without connect.
var ErrUnavailable = errors.New("AcoustID cannot be asked")

var errNoFingerprints = errors.New("this ffmpeg cannot make fingerprints")

// Why a check ended before it was through (Status.Failure).
const (
	Failed         = "failed" // the log says why
	NoFingerprints = "no_fingerprints"
)

// What a check waits for (Job.waiting).
const (
	forFiles   = "files"
	forAnswers = "answers"
)

// Status is how the check stands.
type Status struct {
	Running bool
	// Waiting for AcoustID or the music folder to be back.
	Waiting bool
	// KeyNeeded: stopped, as AcoustID has to be connected first.
	KeyNeeded bool
	Failure   string
	store.SoundCounts
}

// Job runs one check at a time. What it finds is kept song by song, so one
// that was stopped goes on where it was.
type Job struct {
	store    *store.Store
	listener importing.Listener // nil without connect
	judges   importing.Judge    // nil without connect
	lengths  importing.Lengths  // nil without connect
	log      *slog.Logger

	fingerprint func(ctx context.Context, path string) (string, error)
	able        func() bool // to make fingerprints
	// likeness is Chromaprint.Likeness, and forget drops what it kept for it.
	likeness  func(ctx context.Context, a, b store.DuplicateCandidate) (float64, error)
	forget    func()
	reachable func(root string) bool
	patience  time.Duration

	mu        sync.Mutex // also over what is recorded of running
	running   bool
	asked     int             // counts the starts
	waiting   map[string]bool // for what
	keyNeeded bool
	failure   string
	cancel    context.CancelFunc
	wake      chan struct{}
	// For the list of tasks: since when, and how many of the songs have been
	// heard, kept while it runs as counting goes over all of them.
	since       time.Time
	heard, last int
	failed      task.Failures
	ends        task.Ends

	judging sync.Mutex // one at a time gives songs tagged anew their verdict
	// judgeNext is when connect is asked again after it did not answer.
	judgeNext time.Time
	// The rivals the listed ones were found among, for Run alone.
	settled    bool
	settledFor [][]store.Rival
	settledAt  time.Time
	// unread are pairs with a file that could not be read, and when that was.
	unread map[store.RivalPair]time.Time
}

// New is a job that does nothing until Run.
func New(s *store.Store, matcher importing.Matcher, log *slog.Logger) *Job {
	listener, _ := matcher.(importing.Listener)
	judges, _ := matcher.(importing.Judge)
	lengths, _ := matcher.(importing.Lengths)
	prints := &duplicates.Chromaprint{FFmpeg: loudness.FFmpeg(), Log: log}
	return &Job{store: s, listener: listener, judges: judges, lengths: lengths, log: log, wake: make(chan struct{}, 1),
		waiting: map[string]bool{}, unread: map[store.RivalPair]time.Time{}, patience: time.Minute, reachable: ondisk.Reachable,
		likeness: prints.Likeness, forget: func() { prints.Keep(nil) },
		able: func() bool { return duplicates.CanFingerprint(loudness.FFmpeg()) },
		fingerprint: func(ctx context.Context, path string) (string, error) {
			return duplicates.LookupFingerprint(ctx, loudness.FFmpeg(), path)
		}}
}

// Start checks the songs that were not yet, or with again all of them.
func (j *Job) Start(ctx context.Context, again bool) error {
	if j.listener == nil {
		return ErrUnavailable
	}
	// Before the results there are count as old.
	probe, cancel := context.WithTimeout(ctx, probeTime)
	defer cancel()
	if err := j.probe(probe); errors.Is(err, importing.ErrSoundKey) {
		j.mu.Lock()
		defer j.mu.Unlock()
		if !j.running {
			j.keyNeeded, j.failure = true, ""
		}
		return nil
	}
	if err := j.store.HearAgain(ctx, again); err != nil {
		return err
	}
	if err := j.asks(ctx); err != nil {
		return err
	}
	j.wakeUp()
	return nil
}

// Accepted tells it that tags were said to be right, or no longer are: whose
// those of the files beside are may be another one's now.
func (j *Job) Accepted() { j.wakeUp() }

func (j *Job) wakeUp() {
	select {
	case j.wake <- struct{}{}:
	default:
	}
}

// probe is nil when AcoustID answers and takes the key.
func (j *Job) probe(ctx context.Context) error {
	_, err := j.listener.Listen(ctx, []importing.SongSound{{ID: "probe", AcoustID: nobody}})
	return err
}

func (j *Job) asks(ctx context.Context) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.store.SetSoundCheckRunning(ctx, true); err != nil {
		return err
	}
	if !j.running {
		j.since, j.heard, j.last = time.Now(), 0, 0
	}
	j.running, j.keyNeeded, j.failure = true, false, ""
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

// Tasks is the check under way, and those that ended before they were
// through.
func (j *Job) Tasks() ([]task.Task, []task.Failure) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.running {
		return nil, j.failed.All()
	}
	t := task.Task{ID: fmt.Sprintf("%s:%d", task.Sound, j.since.UnixNano()), Kind: task.Sound, Done: min(j.heard, j.last), Total: j.last,
		Unit: task.Songs, State: task.Running, Can: []string{task.Stop}, Since: j.since}
	switch {
	case j.waiting[forFiles]:
		t.Wait(task.ForFolder)
	case j.waiting[forAnswers]:
		t.Wait(task.ForAnswer)
	}
	return []task.Task{t}, j.failed.All()
}

// Finished are the times it got through lately.
func (j *Job) Finished() []task.Finished { return j.ends.Finished() }

// count starts the counting of a round.
func (j *Job) count(ctx context.Context) error {
	n, err := j.store.SoundCounts(ctx)
	j.mu.Lock()
	defer j.mu.Unlock()
	j.heard, j.last = n.Checked, n.Songs
	return err
}

// Status counts too.
func (j *Job) Status(ctx context.Context) (Status, error) {
	j.mu.Lock()
	running := j.running
	j.mu.Unlock()
	// Whoever changed the tags meanwhile: saving, a scan, another program. A
	// check does it by itself.
	if !running && j.judging.TryLock() {
		soon, cancel := context.WithTimeout(ctx, statusTime)
		j.settle(soon)
		j.judging.Unlock()
		if soon.Err() != nil && ctx.Err() == nil {
			j.wakeUp()
		}
		cancel()
	}
	counts, err := j.store.SoundCounts(ctx)
	j.mu.Lock()
	defer j.mu.Unlock()
	return Status{Running: j.running, Waiting: j.running && len(j.waiting) > 0, KeyNeeded: j.keyNeeded,
		Failure: j.failure, SoundCounts: counts}, err
}

// Run works until ctx ends, first on a check a stop of the service cut off.
func (j *Job) Run(ctx context.Context) {
	if on, err := j.store.SoundCheckRunning(ctx); err != nil {
		j.log.Error("whether a sound check was under way is not known", "err", err)
	} else if on && j.listener != nil {
		j.mu.Lock()
		j.running, j.since = true, time.Now()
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
		j.settleAll(ctx)
		j.findRivals(ctx)
		select {
		case <-ctx.Done():
			return
		case <-j.wake:
		case <-time.After(judgeEvery):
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
	needed, failure := errors.Is(err, importing.ErrSoundKey), ""
	switch {
	case needed:
		j.log.Warn("the sound check stopped: AcoustID needs to be connected")
	case errors.Is(err, errNoFingerprints):
		failure = NoFingerprints
		j.log.Error("the sound check cannot be done", "err", err)
	case err != nil:
		failure = Failed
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
	j.running, j.keyNeeded, j.failure = false, needed, failure
	if needed {
		failure = task.KeyNeeded
	}
	if failure != "" {
		j.failed.Add(task.Failure{Kind: task.Sound, Error: failure})
	} else {
		j.ends.Add(task.Finished{Kind: task.Sound, Total: j.last, Unit: task.Songs}, j.since)
	}
}

// check goes over the songs until none is left. Again after a round, as
// tags may have been changed under it; a round nothing came of is the last,
// unless a music folder was away.
func (j *Job) check(ctx context.Context) error {
	if !j.able() {
		return errNoFingerprints
	}
	for {
		j.settleAll(ctx)
		songs, err := j.store.SongsToHear(ctx)
		if err != nil || len(songs) == 0 {
			return err
		}
		j.log.Info("checking songs by their sound", "songs", len(songs))
		if err := j.count(ctx); err != nil {
			return err
		}
		saved, away, err := j.round(ctx, songs)
		if err != nil {
			return err
		}
		if saved == 0 && (!away || !j.wait(ctx, forFiles, j.patience)) {
			return ctx.Err()
		}
	}
}

// settle gives songs tagged anew their verdict by what was heard in them
// before. What it does not get to stays to be heard. For whoever holds
// j.judging.
func (j *Job) settle(ctx context.Context) {
	err := j.store.SettleSounds(ctx)
	if err == nil {
		err = j.judgeAnew(ctx)
	}
	if err != nil && ctx.Err() == nil {
		j.log.Warn("songs tagged anew keep waiting for the sound check", "err", err)
	}
}

func (j *Job) settleAll(ctx context.Context) {
	j.judging.Lock()
	defer j.judging.Unlock()
	j.settle(ctx)
}

func (j *Job) judgeAnew(ctx context.Context) error {
	if j.judges == nil || time.Now().Before(j.judgeNext) {
		return nil
	}
	songs, err := j.store.SongsToJudge(ctx)
	if err != nil {
		return err
	}
	for some := range slices.Chunk(songs, importing.MaxSounds) {
		asked := make([]importing.HeardSong, len(some))
		for i, song := range some {
			asked[i] = importing.HeardSong{ID: song.ID, Title: song.Title, Artist: artistOf(song), Recording: song.Recording,
				Sound: importing.Sound{ID: song.Known.ID, Sure: song.Known.Sure, Songs: song.Known.Songs}}
		}
		tagged, err := j.judges.Judge(ctx, asked)
		if err != nil {
			if ctx.Err() == nil {
				j.judgeNext = time.Now().Add(j.patience)
			}
			if errors.Is(err, importing.ErrFailed) {
				j.log.Warn("songs tagged anew cannot be judged", "err", err)
				continue // the others may
			}
			return err
		}
		checks := make([]store.SoundCheck, len(some))
		for i, song := range some {
			sound := asked[i].Sound
			sound.Tagged = tagged[song.ID]
			checks[i] = verdict(song, sound)
		}
		if err := j.store.SaveVerdicts(ctx, checks); err != nil {
			return err
		}
	}
	return nil
}

// taken is a song with its fingerprint, or without one the verdict that
// follows from that.
type taken struct {
	song    store.SoundSong
	print   string
	verdict string
}

// folders are those found away in a round, so that their songs are passed
// over without a try for each.
type folders struct {
	mu   sync.Mutex
	away map[string]bool
}

func (f *folders) isAway(root string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.away[root]
}

func (f *folders) lost(root string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.away[root] = true
}

// round reads files while AcoustID answers about those before. away: a music
// folder was not there, and its songs were left out.
func (j *Job) round(ctx context.Context, songs []store.SoundSong) (saved int, away bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	read := make(chan []taken, 1)
	gone := &folders{away: map[string]bool{}}
	var reading sync.WaitGroup
	defer reading.Wait()
	defer cancel()
	reading.Go(func() {
		defer close(read)
		for some := range slices.Chunk(songs, atOnce) {
			b := j.read(ctx, some, gone)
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
			return saved, false, err
		}
		if err := j.store.SaveSoundChecks(ctx, checks); err != nil {
			return saved, false, err
		}
		saved += len(checks)
		j.mu.Lock()
		j.heard += len(checks)
		j.mu.Unlock()
	}
	return saved, len(gone.away) > 0, ctx.Err()
}

func (j *Job) read(ctx context.Context, songs []store.SoundSong, gone *folders) []taken {
	all := make([]*taken, len(songs))
	var wg sync.WaitGroup
	limit := make(chan struct{}, fingerprintsAtOnce)
	for i, song := range songs {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			all[i] = j.take(ctx, song, gone)
		})
	}
	wg.Wait()
	var out []taken
	for _, t := range all {
		if t != nil {
			out = append(out, *t)
		}
	}
	return out
}

// take is nil for a file that is not where it was: a scan has to find it
// first, or its folder has to be back.
func (j *Job) take(ctx context.Context, song store.SoundSong, gone *folders) *taken {
	if gone.isAway(song.LibraryPath) || ctx.Err() != nil {
		return nil
	}
	path := ondisk.Path(song.LibraryPath, song.Path)
	value, err := j.fingerprint(ctx, path)
	if err == nil {
		return &taken{song: song, print: value}
	}
	if ctx.Err() != nil {
		return nil
	}
	if errors.Is(err, duplicates.ErrTooShort) {
		return &taken{song: song, verdict: store.SoundUnknown}
	}
	if !j.reachable(song.LibraryPath) {
		gone.lost(song.LibraryPath)
		return nil
	}
	if _, missing := os.Stat(path); missing != nil {
		return nil
	}
	j.log.Warn("no fingerprint for a song", "path", song.Path, "err", err)
	return &taken{song: song, verdict: store.SoundUnreadable}
}

// wait is false once the check is stopped.
func (j *Job) wait(ctx context.Context, what string, pause time.Duration) bool {
	j.setWaiting(what, true)
	defer j.setWaiting(what, false)
	select {
	case <-ctx.Done():
		return false
	case <-time.After(pause):
		// Both may have come at once, and select takes either.
		return ctx.Err() == nil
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

func (j *Job) judge(ctx context.Context, b []taken) ([]store.SoundCheck, error) {
	var asked []importing.SongSound
	for _, t := range b {
		if t.print != "" {
			asked = append(asked, importing.SongSound{ID: t.song.ID, Fingerprint: t.print, Duration: t.song.Duration,
				Title: t.song.Title, Artist: artistOf(t.song), Recording: t.song.Recording})
		}
	}
	sounds, err := j.listen(ctx, asked)
	if err != nil {
		return nil, err
	}
	checks := make([]store.SoundCheck, len(b))
	for i, t := range b {
		checks[i] = store.SoundCheck{Song: t.song, Verdict: t.verdict}
		if t.print == "" {
			continue
		}
		if sound, heard := sounds[t.song.ID]; heard {
			checks[i] = verdict(t.song, sound)
		} else {
			checks[i].Verdict = store.SoundUnreadable
		}
	}
	return checks, nil
}

// listen has what AcoustID says about the songs, however long it is away. One
// it fails over while it answers otherwise is left out.
func (j *Job) listen(ctx context.Context, asked []importing.SongSound) (map[string]importing.Sound, error) {
	sounds := map[string]importing.Sound{}
	pause := j.patience / soonest
	for failures := 0; len(asked) > 0; {
		some := asked
		if failures >= togetherFor {
			some = asked[:1]
		}
		heard, err := j.listener.Listen(ctx, some)
		if err == nil {
			for _, s := range some {
				sounds[s.ID] = heard[s.ID]
			}
			asked = asked[len(some):]
			continue
		}
		if errors.Is(err, importing.ErrSoundKey) {
			return nil, err
		}
		if failures >= togetherFor && j.probe(ctx) == nil {
			j.log.Warn("AcoustID cannot be asked about a song", "id", some[0].ID, "err", err)
			asked = asked[1:]
			continue
		}
		if ctx.Err() == nil {
			j.log.Warn("AcoustID did not answer, asked again later", "err", err)
		}
		if !j.wait(ctx, forAnswers, pause) {
			return nil, ctx.Err()
		}
		// A short outage says nothing about the songs.
		if pause = min(2*pause, j.patience); pause == j.patience {
			failures++
		}
	}
	return sounds, nil
}

func artistOf(song store.SoundSong) string {
	if len(song.Artists) > 0 {
		return strings.Join(song.Artists, "; ")
	}
	return song.Artist
}

func verdict(song store.SoundSong, sound importing.Sound) store.SoundCheck {
	check := store.SoundCheck{Song: song, Verdict: store.SoundUnsure,
		Sound: store.Sound{ID: sound.ID, Sure: sound.Sure, Songs: sound.Songs}}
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
		// The first with a title is what to call it (connect/core/acoustid.py).
		if h.Title == "" {
			continue
		}
		var names []string
		for _, a := range h.Artists {
			names = append(names, a.Name)
		}
		check.HeardTitle, check.HeardArtist = h.Title, strings.Join(names, ", ")
		break
	}
	if sound.Tagged == store.SoundSame || sound.Tagged == store.SoundOther {
		check.Verdict = sound.Tagged
	}
	return check
}
