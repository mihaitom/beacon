// Package measure runs the measuring the admin starts: ReplayGain and BPM
// for the songs that lack them (or a selection), written into the files
// and read back into the library. Album by album, since an album's gain
// needs all of its songs. Never started by a scan (docs/plans/own-library.md,
// "Measuring").
package measure

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mihaitom/beacon/library/internal/loudness"
	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/tempo"
)

// Request is one run.
type Request struct {
	// AlbumIDs to measure; empty for every album with a song not yet
	// measured, or with Overwrite, for every album.
	AlbumIDs  []string
	Loudness  bool
	Tempo     bool
	Overwrite bool
	// Hardlinks allows writing files with other names (tagwrite.Options);
	// without, such a song is measured for its album only.
	Hardlinks bool
}

// Config is how the job runs.
type Config struct {
	FFmpeg  string
	Workers int
}

// Problem is a song left as it was, and why: a key the tools page words
// for itself, and for an unexpected failure the error as it came.
type Problem struct {
	Library string // its name
	Path    string // in the library
	Kind    string
	Detail  string
}

// The kinds of Problem.
const (
	// Changed since the last scan, which reads it first.
	ProblemChanged = "changed"
	// Has other names; see Request.Hardlinks.
	ProblemHardlinked = "hardlinked"
	// A tag this library does not write (tagwrite.ErrUnsupported).
	ProblemUnsupported = "unsupported"
	// Its chunks run into each other (tagwrite.ErrBroken).
	ProblemBroken = "broken"
	// Some songs of the album have an album gain, others not.
	ProblemMixedAlbumGain = "mixed_album_gain"
	// Could not be decoded.
	ProblemUnreadable = "unreadable"
	// Anything else.
	ProblemFailed = "failed"
)

// maxProblems is how many problems a run keeps for the tools page; the
// count goes on.
const maxProblems = 500

// Status is a run's progress.
type Status struct {
	Running    bool
	Paused     bool
	Albums     int
	AlbumsDone int
	// Songs whose file got new values, and songs measured whose file
	// already had them all (kept, not overwritten) or got none (no tempo
	// to be sure of, too short for a loudness).
	Written   int
	Unchanged int
	// Libraries (their names) whose music is mounted read-only: nothing
	// of them is measured.
	ReadOnly     []string
	Problems     []Problem
	ProblemCount int
	Err          string
	Started      time.Time
	Finished     time.Time
}

// Job runs one measuring at a time.
type Job struct {
	store    *store.Store
	scanning func() bool
	cfg      Config
	log      *slog.Logger

	mu      sync.Mutex
	status  Status
	cancel  context.CancelFunc
	resumed chan struct{} // closed when a pause ends; nil when not paused
}

// New makes the job. scanning says whether a scan runs; the job waits
// for it before each album, so the two do not read and write the same
// songs at once.
func New(s *store.Store, scanning func() bool, cfg Config, log *slog.Logger) *Job {
	if cfg.Workers < 1 {
		cfg.Workers = 1
	}
	return &Job{store: s, scanning: scanning, cfg: cfg, log: log}
}

// ErrRunning: a run is already going.
var ErrRunning = errors.New("measuring is already running")

// Start runs in the background.
func (j *Job) Start(ctx context.Context, req Request) error {
	ctx, err := j.begin(ctx)
	if err != nil {
		return err
	}
	go j.run(ctx, req)
	return nil
}

// Run runs in the foreground, for tests.
func (j *Job) Run(ctx context.Context, req Request) error {
	ctx, err := j.begin(ctx)
	if err != nil {
		return err
	}
	return j.run(ctx, req)
}

func (j *Job) begin(ctx context.Context) (context.Context, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.status.Running {
		return nil, ErrRunning
	}
	ctx, j.cancel = context.WithCancel(ctx)
	j.status = Status{Running: true, Started: time.Now()}
	return ctx, nil
}

// Status reports the current or last run.
func (j *Job) Status() Status {
	j.mu.Lock()
	defer j.mu.Unlock()
	st := j.status
	st.Problems = append([]Problem(nil), st.Problems...)
	st.ReadOnly = append([]string(nil), st.ReadOnly...)
	return st
}

// Pause holds the run after the songs being measured.
func (j *Job) Pause() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.status.Running && j.resumed == nil {
		j.resumed = make(chan struct{})
		j.status.Paused = true
	}
}

// Resume lets a paused run go on.
func (j *Job) Resume() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.resumed != nil {
		close(j.resumed)
		j.resumed = nil
		j.status.Paused = false
	}
}

// Stop ends the run after the songs being measured.
func (j *Job) Stop() {
	j.mu.Lock()
	cancel := j.cancel
	j.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	j.Resume()
}

func (j *Job) run(ctx context.Context, req Request) (err error) {
	started := time.Now()
	defer func() {
		j.mu.Lock()
		j.status.Running, j.status.Paused = false, false
		j.status.Finished = time.Now()
		if err != nil && !errors.Is(err, context.Canceled) {
			j.status.Err = err.Error()
		}
		st := j.status
		j.cancel()
		j.mu.Unlock()
		if err != nil && !errors.Is(err, context.Canceled) {
			j.log.Error("measuring failed", "err", err)
			return
		}
		j.log.Info("measuring done", "albums", st.AlbumsDone, "written", st.Written,
			"unchanged", st.Unchanged, "problems", st.ProblemCount, "took", time.Since(started).Round(time.Second))
	}()

	if !req.Loudness && !req.Tempo {
		return nil
	}
	waiting, err := j.recoverWrites(ctx)
	if err != nil {
		return err
	}
	albums := req.AlbumIDs
	if len(albums) == 0 {
		albums, err = j.store.AlbumsToMeasure(ctx, tagwrite.Suffixes(), req.Loudness, req.Tempo, req.Overwrite)
		if err != nil {
			return err
		}
	}
	j.update(func(s *Status) { s.Albums = len(albums) })
	j.log.Info("measuring", "albums", len(albums), "loudness", req.Loudness, "tempo", req.Tempo,
		"overwrite", req.Overwrite)

	readOnly := map[string]bool{}
	for _, id := range albums {
		if err := j.waitForScan(ctx); err != nil {
			return err
		}
		if err := j.album(ctx, id, req, readOnly, waiting); err != nil {
			return err
		}
		j.update(func(s *Status) { s.AlbumsDone++ })
	}
	return nil
}

// recoverWrites finishes the writes a crash left, held back while their
// music was out of reach, and answers the files whose write is still not
// finished: written over again, it could not be undone, so they are left
// alone.
func (j *Job) recoverWrites(ctx context.Context) (map[string]bool, error) {
	libs, err := j.store.Libraries(ctx)
	if err != nil {
		return nil, err
	}
	roots := make([]string, len(libs))
	for i, l := range libs {
		roots[i] = l.Path
	}
	if err := tagwrite.Recover(ctx, j.store.Journal(), roots); err != nil {
		j.log.Warn("unfinished tag writes not finished yet", "err", err)
	}
	pending, err := j.store.Journal().Pending(ctx)
	if err != nil {
		return nil, fmt.Errorf("the journal of tag writes: %w", err)
	}
	waiting := map[string]bool{}
	for _, e := range pending {
		waiting[e.Path] = true
	}
	return waiting, nil
}

func (j *Job) update(f func(*Status)) {
	j.mu.Lock()
	f(&j.status)
	j.mu.Unlock()
}

func (j *Job) problem(song store.MeasureSong, kind, detail string) {
	// Logged too: the tools page lists only the first maxProblems.
	j.log.Info("left as it was", "library", song.LibraryName, "path", song.Path, "kind", kind, "detail", detail)
	j.update(func(s *Status) {
		s.ProblemCount++
		if len(s.Problems) < maxProblems {
			s.Problems = append(s.Problems, Problem{Library: song.LibraryName, Path: song.Path, Kind: kind, Detail: detail})
		}
	})
}

// scanPoll is how often a run waiting for a scan looks again.
var scanPoll = time.Second

func (j *Job) waitForScan(ctx context.Context) error {
	for j.scanning() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(scanPoll):
		}
	}
	return nil
}

func (j *Job) waitIfPaused(ctx context.Context) error {
	j.mu.Lock()
	resumed := j.resumed
	j.mu.Unlock()
	if resumed != nil {
		select {
		case <-ctx.Done():
		case <-resumed:
		}
	}
	return ctx.Err()
}

// song is one song of an album being measured.
type song struct {
	store.MeasureSong
	abs    string
	expect tagwrite.Expect
	write  bool // false: measured for the album's gain only

	loudness, tempo bool // what to measure
	track           loudness.Track
	bpm             tempo.Result
	bpmOK           bool
	failed          bool
}

func (j *Job) album(ctx context.Context, albumID string, req Request, readOnly, waiting map[string]bool) error {
	rows, err := j.store.MeasureSongs(ctx, albumID)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	lib := rows[0].LibraryPath
	if ro, known := readOnly[lib]; !known {
		ro, err = tagwrite.ReadOnly(lib)
		if err != nil {
			return fmt.Errorf("%s: %w", rows[0].LibraryName, err)
		}
		readOnly[lib] = ro
		if ro {
			j.update(func(s *Status) { s.ReadOnly = append(s.ReadOnly, rows[0].LibraryName) })
		}
	}
	if readOnly[lib] {
		return nil
	}

	albumGain := req.Loudness && j.albumGainWanted(rows, req)
	var songs []*song
	for _, r := range rows {
		s := &song{MeasureSong: r, write: tagwrite.Supported(r.Path)}
		s.tempo = req.Tempo && s.write && (req.Overwrite || (!r.HasBPM && !r.TempoChecked))
		s.loudness = req.Loudness && (albumGain ||
			(s.write && (req.Overwrite || (!r.HasTrackGain && !r.LoudnessChecked))))
		if !s.loudness && !s.tempo {
			continue
		}
		s.abs = ondisk.Path(r.LibraryPath, r.Path)
		fi, err := os.Lstat(s.abs)
		switch {
		case err != nil:
			j.problem(r, ProblemFailed, err.Error())
			s.failed = true
		case waiting[s.abs]:
			j.problem(r, ProblemFailed, "an earlier write into it is not finished")
			s.failed = true
		case fi.ModTime().Unix() != r.Mtime || fi.Size() != r.Size:
			// The next scan reads it; measured after that.
			j.problem(r, ProblemChanged, "")
			s.failed = true
		default:
			s.expect = tagwrite.Expect{ModTime: fi.ModTime(), Size: fi.Size()}
		}
		songs = append(songs, s)
	}

	if err := j.measureAll(ctx, songs); err != nil {
		return err
	}

	var album loudness.Album
	if albumGain {
		var tracks []loudness.Track
		complete := true
		for _, s := range songs {
			complete = complete && !s.failed && s.loudness
			tracks = append(tracks, s.track)
		}
		if complete && len(songs) == len(rows) {
			album = loudness.MeasureAlbum(tracks)
		}
	}

	for _, s := range songs {
		if s.failed || !s.write {
			continue
		}
		if err := j.writeSong(ctx, s, album, req); err != nil {
			return err
		}
	}
	return nil
}

// albumGainWanted: an album gets one when overwriting, or when none of
// its songs has one yet. Where some have and some lack it, a new value
// next to the old ones would make the album's songs disagree.
func (j *Job) albumGainWanted(rows []store.MeasureSong, req Request) bool {
	if req.Overwrite {
		return true
	}
	have, lack := 0, 0
	for _, r := range rows {
		if !tagwrite.Supported(r.Path) {
			continue
		}
		if r.HasAlbumGain {
			have++
		} else if !r.LoudnessChecked {
			lack++
		}
	}
	if have > 0 && lack > 0 {
		j.problem(rows[0], ProblemMixedAlbumGain, "")
		return false
	}
	return lack > 0
}

func (j *Job) measureAll(ctx context.Context, songs []*song) error {
	work := make(chan *song)
	var wg sync.WaitGroup
	for range j.cfg.Workers {
		wg.Go(func() {
			for s := range work {
				j.measureOne(ctx, s)
			}
		})
	}
	var err error
	for _, s := range songs {
		if s.failed {
			continue
		}
		if err = j.waitIfPaused(ctx); err != nil {
			break
		}
		work <- s
	}
	close(work)
	wg.Wait()
	if err == nil {
		err = ctx.Err()
	}
	return err
}

func (j *Job) measureOne(ctx context.Context, s *song) {
	if s.loudness {
		t, err := loudness.MeasureFile(ctx, j.cfg.FFmpeg, s.abs, s.SampleRate, s.Channels)
		if err != nil {
			if ctx.Err() == nil {
				j.problem(s.MeasureSong, ProblemUnreadable, err.Error())
			}
			s.failed = true
			return
		}
		s.track = t
	}
	if s.tempo {
		r, ok, err := tempo.MeasureFile(ctx, j.cfg.FFmpeg, s.abs, s.Duration)
		if err != nil {
			if ctx.Err() == nil {
				j.problem(s.MeasureSong, ProblemUnreadable, err.Error())
			}
			s.failed = true
			return
		}
		s.bpm, s.bpmOK = r, ok
	}
}

func (j *Job) writeSong(ctx context.Context, s *song, album loudness.Album, req Request) error {
	var fields []tagwrite.Field
	if s.loudness && s.track.Measured {
		fields = append(fields,
			tagwrite.Field{Key: tagwrite.TrackGain, Value: gain(s.track.Gain)},
			tagwrite.Field{Key: tagwrite.TrackPeak, Value: peak(s.track.Peak)})
	}
	if album.Measured {
		fields = append(fields,
			tagwrite.Field{Key: tagwrite.AlbumGain, Value: gain(album.Gain)},
			tagwrite.Field{Key: tagwrite.AlbumPeak, Value: peak(album.Peak)})
	}
	if s.tempo && s.bpmOK {
		fields = append(fields, tagwrite.Field{Key: tagwrite.BPM, Value: strconv.Itoa(int(math.Round(s.bpm.BPM)))})
	}

	mtime := s.Mtime
	written := false
	if len(fields) > 0 {
		res, err := tagwrite.Write(ctx, j.store.Journal(), s.abs, s.expect, fields,
			tagwrite.Options{Overwrite: req.Overwrite, Hardlinks: req.Hardlinks})
		switch {
		case errors.Is(err, tagwrite.ErrUnsupported):
			// Measured, and the next run would find the same tag.
			kind := ProblemUnsupported
			if errors.Is(err, tagwrite.ErrBroken) {
				kind = ProblemBroken
			}
			j.problem(s.MeasureSong, kind, err.Error())
		case err != nil:
			j.problem(s.MeasureSong, problemKind(err), errDetail(err))
			return nil
		case res.Written:
			sw, err := readFile(s.LibraryPath, s.Path)
			if err != nil {
				j.problem(s.MeasureSong, ProblemFailed, "written, but not read again: "+err.Error())
				return nil
			}
			sw.ID, sw.LibraryID = s.ID, s.LibraryID
			if _, err := j.store.WriteSongs(ctx, []store.SongWrite{sw}); err != nil {
				return err
			}
			// The library holds what the file says; the tools page lists
			// the difference.
			if keys := readBackDiffers(fields, res.Kept, sw.Track); len(keys) > 0 {
				j.problem(s.MeasureSong, ProblemFailed,
					"written, but read back differently: "+strings.Join(keys, ", "))
				return nil
			}
			mtime, written = sw.Mtime, true
		}
	}
	if err := j.store.MarkMeasured(ctx, s.ID, mtime, s.loudness, s.tempo); err != nil {
		return err
	}
	j.update(func(st *Status) {
		if written {
			st.Written++
		} else {
			st.Unchanged++
		}
	})
	return nil
}

// readFile reads a written file back as the scan would. A test puts a
// stand-in for a reader that sees something else.
var readFile = scanner.ReadFile

// gainStep is how close a gain read back has to be: Opus keeps gains as
// R128, in 1/256 dB.
const gainStep = 1.0 / 256

// readBackDiffers names the fields the file does not say as they were
// written, read the way the library reads them. Fields the file kept are
// not asked about.
func readBackDiffers(fields []tagwrite.Field, kept []string, t tags.Track) []string {
	var differ []string
	for _, f := range fields {
		if slices.Contains(kept, f.Key) {
			continue
		}
		want, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(f.Value, " dB")), 64)
		if err != nil {
			differ = append(differ, f.Key)
			continue
		}
		var got *float64
		tolerance := 1e-6
		switch f.Key {
		case tagwrite.TrackGain:
			got, tolerance = t.ReplayGain.TrackGain, gainStep
		case tagwrite.AlbumGain:
			got, tolerance = t.ReplayGain.AlbumGain, gainStep
		case tagwrite.TrackPeak:
			got = t.ReplayGain.TrackPeak
		case tagwrite.AlbumPeak:
			got = t.ReplayGain.AlbumPeak
		case tagwrite.BPM:
			bpm := float64(t.BPM)
			got = &bpm
		}
		if got == nil || math.Abs(*got-want) > tolerance {
			differ = append(differ, f.Key)
		}
	}
	return differ
}

func problemKind(err error) string {
	switch {
	case errors.Is(err, tagwrite.ErrChanged):
		return ProblemChanged
	case errors.Is(err, tagwrite.ErrHardlinked):
		return ProblemHardlinked
	}
	return ProblemFailed
}

func errDetail(err error) string {
	if problemKind(err) != ProblemFailed {
		return ""
	}
	return err.Error()
}

// gain and peak are written as ReplayGain's taggers write them.
func gain(db float64) string { return strconv.FormatFloat(db, 'f', 2, 64) + " dB" }
func peak(p float64) string  { return strconv.FormatFloat(p, 'f', 6, 64) }
