package measure

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"go.senan.xyz/taglib"

	"github.com/mihaitom/beacon/library/internal/scanner"
	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/tags"
	"github.com/mihaitom/beacon/library/internal/tagwrite"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

type fixture struct {
	t     *testing.T
	root  string
	store *store.Store
	scan  *scanner.Scanner
	job   *Job
}

func newFixture(t *testing.T, cfg Config) *fixture {
	t.Helper()
	testmusic.Require(t)
	root := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.EnsureLibrary(context.Background(), "Music", root); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sc := scanner.New(st, 2, log)
	cfg.FFmpeg = cmp.Or(cfg.FFmpeg, "ffmpeg")
	return &fixture{t: t, root: root, store: st, scan: sc, job: New(st, func() bool { return false }, cfg, log)}
}

// tone writes a second of tone; level in dB below full scale, so songs
// of one album differ in loudness.
func (f *fixture) tone(rel, album string, track, level int, extra ...string) string {
	f.t.Helper()
	return f.encode(rel, "sine=frequency=440:duration=3", album, track,
		append([]string{"-af", "volume=-" + strconv.Itoa(level) + "dB"}, extra...)...)
}

// clicks writes 20 s of clicks at 120 BPM.
func (f *fixture) clicks(rel, album string, track int) string {
	f.t.Helper()
	return f.encode(rel, "aevalsrc=exprs='if(lt(mod(t\\,0.5)\\,0.02)\\,sin(2*PI*1000*t)\\,0)':d=20", album, track)
}

func (f *fixture) encode(rel, source, album string, track int, extra ...string) string {
	f.t.Helper()
	p := filepath.Join(f.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	args := []string{"-loglevel", "error", "-y", "-f", "lavfi", "-i", source,
		"-metadata", "album=" + album, "-metadata", "artist=Someone",
		"-metadata", "title=" + filepath.Base(rel), "-metadata", "track=" + strconv.Itoa(track)}
	args = append(args, extra...)
	if out, err := exec.Command("ffmpeg", append(args, p)...).CombinedOutput(); err != nil {
		f.t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	return p
}

func (f *fixture) scanNow() {
	f.t.Helper()
	if err := f.scan.Run(context.Background()); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) measure(req Request) Status {
	f.t.Helper()
	if err := f.job.Run(context.Background(), req); err != nil {
		f.t.Fatal(err)
	}
	return f.job.Status()
}

func (f *fixture) tags(p string) map[string][]string {
	f.t.Helper()
	tags, err := taglib.ReadTags(p)
	if err != nil {
		f.t.Fatal(err)
	}
	return tags
}

func (f *fixture) row(rel string) (trackGain, albumGain sql.NullFloat64, bpm int, mtime int64) {
	f.t.Helper()
	err := f.store.DB().QueryRow(`SELECT rg_track_gain, rg_album_gain, bpm, mtime FROM song WHERE path = ?`, rel).
		Scan(&trackGain, &albumGain, &bpm, &mtime)
	if err != nil {
		f.t.Fatal(err)
	}
	return
}

var everything = Request{Loudness: true, Tempo: true}

func TestAnAlbumGetsItsValuesInTheFilesAndTheLibrary(t *testing.T) {
	f := newFixture(t, Config{Workers: 2})
	a := f.tone("A/1.mp3", "A", 1, 6)
	b := f.tone("A/2.flac", "A", 2, 18)
	c := f.clicks("A/3.mp3", "A", 3)
	f.scanNow()

	st := f.measure(everything)
	if st.Written != 3 || st.ProblemCount != 0 || st.AlbumsDone != 1 {
		t.Fatalf("status %+v", st)
	}
	var albumGain float64
	for _, p := range []string{a, b, c} {
		rel, _ := filepath.Rel(f.root, p)
		tg, ag, _, mtime := f.row(rel)
		if !tg.Valid || !ag.Valid {
			t.Errorf("%s: no gain in the library", rel)
		}
		if albumGain == 0 {
			albumGain = ag.Float64
		} else if ag.Float64 != albumGain {
			t.Errorf("%s: album gain %.2f, another song %.2f", rel, ag.Float64, albumGain)
		}
		if fi, _ := os.Stat(p); fi.ModTime().Unix() != mtime {
			t.Errorf("%s: the library has the file before the write", rel)
		}
		if got := f.tags(p)["REPLAYGAIN_ALBUM_GAIN"]; len(got) != 1 {
			t.Errorf("%s: album gain in the file: %q", rel, got)
		}
	}
	if tg1, _, _, _ := f.row("A/1.mp3"); tg1.Valid {
		if tg2, _, _, _ := f.row("A/2.flac"); tg2.Float64-tg1.Float64 < 11 {
			t.Errorf("12 dB quieter, but gains %.2f and %.2f", tg1.Float64, tg2.Float64)
		}
	}
	if _, _, bpm, _ := f.row("A/3.mp3"); bpm != 120 {
		t.Errorf("clicks: %d BPM in the library, want 120", bpm)
	}
	if got := f.tags(c)["BPM"]; len(got) != 1 || got[0] != "120" {
		t.Errorf("clicks: BPM %q in the file", got)
	}
	if got := f.tags(a)["BPM"]; len(got) != 0 {
		t.Errorf("a tone got a tempo: %q", got)
	}

	// The library's own writes are not changes: the next scan reads none
	// of the files, so a title changed in the library only stays.
	if _, err := f.store.DB().Exec(`UPDATE song SET title = 'kept'`); err != nil {
		t.Fatal(err)
	}
	f.scanNow()
	var n int
	f.store.DB().QueryRow(`SELECT COUNT(*) FROM song WHERE title = 'kept'`).Scan(&n)
	if n != 3 {
		t.Errorf("the scan read %d of the written files again", 3-n)
	}
}

// A tone has no tempo; it is not decoded again on every run for it.
func TestASecondRunFindsNothingLeft(t *testing.T) {
	f := newFixture(t, Config{})
	f.tone("A/1.mp3", "A", 1, 6)
	f.tone("B/1.mp3", "B", 1, 6)
	f.scanNow()
	f.measure(everything)
	if st := f.measure(everything); st.Albums != 0 {
		t.Errorf("second run: %+v", st)
	}
}

// A selection is measured, and only it.
func TestASelectionIsMeasured(t *testing.T) {
	f := newFixture(t, Config{})
	a := f.tone("A/1.mp3", "A", 1, 6)
	b := f.tone("B/1.mp3", "B", 1, 6)
	f.scanNow()
	var album string
	if err := f.store.DB().QueryRow(`SELECT album_id FROM song WHERE path = 'B/1.mp3'`).Scan(&album); err != nil {
		t.Fatal(err)
	}
	f.measure(Request{Loudness: true, AlbumIDs: []string{album}})
	if len(f.tags(a)["REPLAYGAIN_TRACK_GAIN"]) != 0 || len(f.tags(b)["REPLAYGAIN_TRACK_GAIN"]) != 1 {
		t.Error("not the selection measured")
	}
}

func TestAValueThereIsKeptUnlessOverwriting(t *testing.T) {
	f := newFixture(t, Config{})
	a := f.tone("A/1.mp3", "A", 1, 6, "-metadata", "REPLAYGAIN_TRACK_GAIN=+1.00 dB")
	f.scanNow()
	if st := f.measure(Request{Loudness: true}); st.Written != 1 {
		t.Fatalf("status %+v", st)
	}
	tags := f.tags(a)
	if got := tags["REPLAYGAIN_TRACK_GAIN"]; len(got) != 1 || got[0] != "+1.00 dB" {
		t.Errorf("track gain %q, want the old one kept", got)
	}
	if len(tags["REPLAYGAIN_ALBUM_GAIN"]) != 1 {
		t.Error("no album gain")
	}

	// Overwriting without a selection is every album, measured or not.
	if st := f.measure(Request{Loudness: true, Overwrite: true}); st.Albums != 1 || st.Written != 1 {
		t.Errorf("overwriting: %+v", st)
	}
	if got := f.tags(a)["REPLAYGAIN_TRACK_GAIN"]; len(got) != 1 || got[0] == "+1.00 dB" {
		t.Errorf("overwriting: track gain %q", got)
	}
}

func TestAnAlbumHalfWithAlbumGainGetsNoNewOne(t *testing.T) {
	f := newFixture(t, Config{})
	f.tone("A/1.mp3", "A", 1, 6, "-metadata", "REPLAYGAIN_ALBUM_GAIN=-3.00 dB")
	b := f.tone("A/2.mp3", "A", 2, 6)
	f.scanNow()
	st := f.measure(Request{Loudness: true})
	if len(f.tags(b)["REPLAYGAIN_ALBUM_GAIN"]) != 0 {
		t.Error("an album gain next to another one")
	}
	if len(f.tags(b)["REPLAYGAIN_TRACK_GAIN"]) != 1 {
		t.Error("no track gain")
	}
	if st.ProblemCount != 1 {
		t.Errorf("problems: %+v", st.Problems)
	}
}

// Its album gets no album gain either: it would be one without that song.
func TestAFileChangedSinceTheScanIsLeftForTheNextScan(t *testing.T) {
	f := newFixture(t, Config{})
	a := f.tone("A/1.mp3", "A", 1, 6)
	b := f.tone("A/2.mp3", "A", 2, 6)
	f.scanNow()
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(a, later, later); err != nil {
		t.Fatal(err)
	}
	st := f.measure(everything)
	if st.Written != 1 || st.ProblemCount != 1 || st.Problems[0].Kind != ProblemChanged {
		t.Errorf("status %+v", st)
	}
	if len(f.tags(a)["REPLAYGAIN_TRACK_GAIN"]) != 0 {
		t.Error("written")
	}
	if tags := f.tags(b); len(tags["REPLAYGAIN_TRACK_GAIN"]) != 1 || len(tags["REPLAYGAIN_ALBUM_GAIN"]) != 0 {
		t.Errorf("the other song: %v", tags)
	}
}

// A hardlinked song is not written, but still counts for its album.
func TestAHardlinkedSongIsMeasuredForItsAlbumOnly(t *testing.T) {
	f := newFixture(t, Config{})
	a := f.tone("A/1.mp3", "A", 1, 6)
	b := f.tone("A/2.mp3", "A", 2, 18)
	if err := os.Link(a, filepath.Join(t.TempDir(), "seeding.mp3")); err != nil {
		t.Skip(err)
	}
	f.scanNow()
	st := f.measure(everything)
	if len(f.tags(a)["REPLAYGAIN_TRACK_GAIN"]) != 0 {
		t.Error("the hardlinked song was written")
	}
	if len(f.tags(b)["REPLAYGAIN_ALBUM_GAIN"]) != 1 {
		t.Error("the other song got no album gain")
	}
	if st.ProblemCount != 1 || st.Problems[0].Kind != ProblemHardlinked {
		t.Errorf("problems: %+v", st.Problems)
	}

	f2 := newFixture(t, Config{})
	alone := f2.tone("A/1.mp3", "A", 1, 6)
	if err := os.Link(alone, filepath.Join(t.TempDir(), "seeding.mp3")); err != nil {
		t.Fatal(err)
	}
	f2.scanNow()
	f2.measure(Request{Loudness: true, Hardlinks: true})
	if len(f2.tags(alone)["REPLAYGAIN_TRACK_GAIN"]) != 1 {
		t.Error("allowed, but not written")
	}
}

// A song in a format not written still counts for its album's gain, and
// does not bring the album back on the next run.
func TestASongNotWrittenCountsForItsAlbum(t *testing.T) {
	f := newFixture(t, Config{})
	a := f.tone("A/1.mp3", "A", 1, 30)
	// FLAC in Ogg: read, but not written.
	f.tone("A/2.oga", "A", 2, 0, "-c:a", "flac")
	f.scanNow()
	f.measure(Request{Loudness: true})
	tg, ag, _, _ := f.row("A/1.mp3")
	if !tg.Valid || !ag.Valid || ag.Float64 > tg.Float64-10 {
		t.Errorf("track gain %v, album gain %v: the loud oga did not count", tg, ag)
	}
	if len(f.tags(a)["REPLAYGAIN_ALBUM_GAIN"]) != 1 {
		t.Error("no album gain in the file")
	}
	if st := f.measure(Request{Loudness: true}); st.Albums != 0 {
		t.Errorf("second run: %+v", st)
	}
}

// Opus keeps gains as R128, rounded to 1/256 dB, and no peaks: neither
// reads back as a difference.
func TestOpusReadsBackAsWritten(t *testing.T) {
	f := newFixture(t, Config{})
	// An odd level, so the gain is no multiple of 1/256 dB and rounds.
	p := f.encode("A/1.opus", "sine=frequency=440:duration=3", "A", 1,
		"-af", "volume=-6.3dB", "-c:a", "libopus")
	f.scanNow()
	if st := f.measure(Request{Loudness: true}); st.Written != 1 || st.ProblemCount != 0 {
		t.Fatalf("status %+v", st)
	}
	if got := f.tags(p)["R128_TRACK_GAIN"]; len(got) != 1 {
		t.Errorf("R128 track gain in the file: %q", got)
	}
}

// A file that says something else after the write is listed, and the
// library holds what the file says.
func TestAValueReadBackDifferentlyIsAProblem(t *testing.T) {
	f := newFixture(t, Config{})
	f.clicks("A/1.mp3", "A", 1)
	f.scanNow()
	t.Cleanup(func() { readFile = scanner.ReadFile })
	readFile = func(root, rel string) (store.SongWrite, error) {
		sw, err := scanner.ReadFile(root, rel)
		sw.Track.BPM = 60
		return sw, err
	}

	st := f.measure(Request{Tempo: true})
	if st.Written != 0 || st.ProblemCount != 1 || st.Problems[0].Kind != ProblemFailed {
		t.Fatalf("status %+v", st)
	}
	if _, _, bpm, _ := f.row("A/1.mp3"); bpm != 60 {
		t.Errorf("the library has %d BPM, not what the file says", bpm)
	}
}

func TestItWaitsForAScanAndAPause(t *testing.T) {
	f := newFixture(t, Config{})
	a := f.tone("A/1.mp3", "A", 1, 6)
	f.scanNow()
	scanPoll = time.Millisecond
	t.Cleanup(func() { scanPoll = time.Second })

	var scanning atomic.Bool
	scanning.Store(true)
	polled := make(chan struct{}, 1)
	f.job.scanning = func() bool {
		select {
		case polled <- struct{}{}:
		default:
		}
		return scanning.Load()
	}
	if err := f.job.Start(context.Background(), everything); err != nil {
		t.Fatal(err)
	}
	select {
	case <-polled:
	case <-time.After(10 * time.Second):
		t.Fatal("never asked whether a scan runs")
	}
	f.job.Pause()
	scanning.Store(false)
	// Long enough to measure and write the song ten times over.
	time.Sleep(500 * time.Millisecond)
	if st := f.job.Status(); !st.Paused || !st.Running {
		t.Fatalf("status %+v", st)
	}
	if len(f.tags(a)["REPLAYGAIN_TRACK_GAIN"]) != 0 {
		t.Fatal("written during the scan or the pause")
	}
	if err := f.job.Start(context.Background(), everything); err != ErrRunning {
		t.Errorf("a second run: %v", err)
	}
	f.job.Resume()
	deadline := time.Now().Add(10 * time.Second)
	for f.job.Status().Running && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if st := f.job.Status(); st.Running || st.Written != 1 {
		t.Errorf("status %+v", st)
	}
}

func TestStoppingLeavesTheRestUntouched(t *testing.T) {
	f := newFixture(t, Config{})
	a := f.tone("A/1.mp3", "A", 1, 6)
	f.scanNow()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.job.Run(ctx, everything); err == nil {
		t.Error("a cancelled run reported no error")
	}
	if len(f.tags(a)["REPLAYGAIN_TRACK_GAIN"]) != 0 {
		t.Error("written")
	}
}

// A write a crash cut short while the music was out of reach waits in the
// journal; measuring finishes it before writing the file again, which
// would leave nothing to put back.
func TestAnUnfinishedWriteIsFinishedBeforeMeasuring(t *testing.T) {
	f := newFixture(t, Config{})
	a := f.tone("A/1.mp3", "A", 1, 6)
	f.scanNow()
	before, _ := os.ReadFile(a)
	torn := append([]byte(nil), before...)
	copy(torn[3:], "\xff\xff\xff") // ID3 version and size: no tag a reader takes
	os.WriteFile(a, torn, 0o644)
	// The second run never got written.
	second := []byte{before[20] ^ 0xff, before[21] ^ 0xff}
	if _, err := f.store.Journal().Begin(context.Background(), tagwrite.JournalEntry{Path: a, Runs: []tagwrite.Run{
		{Offset: 3, Old: before[3:6], New: []byte("\xff\xff\xff")},
		{Offset: 20, Old: before[20:22], New: second},
	}}); err != nil {
		t.Fatal(err)
	}

	// Taken as changed since the scan, so measuring leaves it alone after.
	f.store.DB().Exec(`UPDATE song SET mtime = 0`)
	f.measure(everything)
	if got, _ := os.ReadFile(a); !bytes.Equal(got, before) {
		t.Error("the torn write is not undone")
	}
	if left, _ := f.store.Journal().Pending(context.Background()); len(left) != 0 {
		t.Errorf("%d entries left", len(left))
	}
}

// A write whose journal entry cannot be finished leaves its file alone:
// written over, the entry could no longer put it back.
func TestAFileWithAnUnfinishedWriteIsLeftAlone(t *testing.T) {
	f := newFixture(t, Config{})
	a := f.tone("A/1.mp3", "A", 1, 6)
	f.scanNow()
	before, _ := os.ReadFile(a)
	// A copy's name taken by a folder with something in it: not cleared.
	temp := filepath.Join(f.root, "A", ".beacon-write-1.tmp")
	os.MkdirAll(filepath.Join(temp, "x"), 0o755)
	if _, err := f.store.Journal().Begin(context.Background(), tagwrite.JournalEntry{Path: a, Temp: temp}); err != nil {
		t.Fatal(err)
	}

	st := f.measure(everything)
	if got, _ := os.ReadFile(a); !bytes.Equal(got, before) {
		t.Error("written over")
	}
	if st.ProblemCount != 1 || st.Problems[0].Kind != ProblemFailed {
		t.Errorf("status %+v", st)
	}
}

// A journal that cannot be read stops measuring before anything is
// written.
func TestAnUnreadableJournalStopsMeasuring(t *testing.T) {
	f := newFixture(t, Config{})
	a := f.tone("A/1.mp3", "A", 1, 6)
	f.scanNow()
	before, _ := os.ReadFile(a)
	if _, err := f.store.DB().Exec(`INSERT INTO write_journal (path, runs, temp_path) VALUES (?, ?, '')`,
		a, []byte("short")); err != nil {
		t.Fatal(err)
	}
	if err := f.job.Run(context.Background(), everything); err == nil {
		t.Error("measured")
	}
	if got, _ := os.ReadFile(a); !bytes.Equal(got, before) {
		t.Error("written")
	}
}

// An album gain is one for all its songs: with one unreadable there is
// none, and that song is not marked as measured.
func TestAnUnreadableSongLeavesItsAlbumWithoutAlbumGain(t *testing.T) {
	f := newFixture(t, Config{})
	a := f.tone("A/1.flac", "A", 1, 6)
	broken := f.tone("A/2.flac", "A", 2, 6)
	f.scanNow()
	// As a failing disk leaves it: same size and time, other bytes.
	fi, err := os.Stat(broken)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, make([]byte, fi.Size()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(broken, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}

	st := f.measure(Request{Loudness: true})
	if st.Written != 1 || st.ProblemCount != 1 || st.Problems[0].Kind != ProblemUnreadable {
		t.Errorf("status %+v", st)
	}
	tags := f.tags(a)
	if len(tags["REPLAYGAIN_TRACK_GAIN"]) != 1 || len(tags["REPLAYGAIN_ALBUM_GAIN"]) != 0 {
		t.Errorf("the other song's tags %v", tags)
	}
	var marked int
	f.store.DB().QueryRow(`SELECT loudness_checked_mtime FROM song WHERE path = 'A/2.flac'`).Scan(&marked)
	if marked != 0 {
		t.Error("the unreadable song is marked as measured")
	}
}

func TestOverwritingRenewsAnAlbumGainThatDisagrees(t *testing.T) {
	f := newFixture(t, Config{})
	a := f.tone("A/1.mp3", "A", 1, 6, "-metadata", "REPLAYGAIN_ALBUM_GAIN=-3.00 dB")
	b := f.tone("A/2.mp3", "A", 2, 18)
	f.scanNow()
	if st := f.measure(Request{Loudness: true, Overwrite: true}); st.Written != 2 || st.ProblemCount != 0 {
		t.Fatalf("status %+v", st)
	}
	one, two := f.tags(a)["REPLAYGAIN_ALBUM_GAIN"], f.tags(b)["REPLAYGAIN_ALBUM_GAIN"]
	if len(one) != 1 || len(two) != 1 || one[0] != two[0] || one[0] == "-3.00 dB" {
		t.Errorf("album gains %q and %q", one, two)
	}
}

func TestAKeptValueDoesNotHideOneReadBackDifferently(t *testing.T) {
	gain := -7.0
	var read tags.Track
	read.ReplayGain.TrackGain, read.ReplayGain.AlbumGain = &gain, &gain
	got := readBackDiffers([]tagwrite.Field{{Key: tagwrite.TrackGain, Value: "-6.50 dB"}, {Key: tagwrite.AlbumGain, Value: "-6.50 dB"}},
		[]string{tagwrite.TrackGain}, read)
	if len(got) != 1 || got[0] != tagwrite.AlbumGain {
		t.Errorf("differing %q", got)
	}
}

// Pausing with nothing running must not hold up the next run.
func TestAPauseWithNothingRunningHoldsNothingUp(t *testing.T) {
	f := newFixture(t, Config{})
	f.tone("A/1.mp3", "A", 1, 6)
	f.scanNow()
	f.job.Pause()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := f.job.Run(ctx, Request{Loudness: true}); err != nil || f.job.Status().Written != 1 {
		t.Errorf("%v, status %+v", err, f.job.Status())
	}
}

// held has the songs measured one at a time, each waiting for a word: begun
// answers when one is being measured, next lets it go on.
func held(t *testing.T) (cfg Config, begun func(*fixture), next func()) {
	t.Helper()
	real, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	at, on := filepath.Join(dir, "at"), filepath.Join(dir, "on")
	script := "#!/bin/sh\n: > '" + at + "'\nwhile ! mv '" + on + "' '" + on + ".used' 2>/dev/null; do sleep 0.01; done\nexec '" + real + "' \"$@\"\n"
	path := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	begun = func(f *fixture) {
		t.Helper()
		for until := time.Now().Add(10 * time.Second); os.Remove(at) != nil; time.Sleep(time.Millisecond) {
			if time.Now().After(until) {
				t.Fatalf("no song is measured: %+v", f.job.Status())
			}
		}
	}
	next = func() {
		if err := os.WriteFile(on, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	scanPoll, yieldFor = time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { scanPoll, yieldFor = time.Second, 3*time.Second })
	return Config{FFmpeg: path, Workers: 1}, begun, next
}

func (f *fixture) over() Status {
	f.t.Helper()
	for until := time.Now().Add(10 * time.Second); f.job.Status().Running; time.Sleep(time.Millisecond) {
		if time.Now().After(until) {
			f.t.Fatalf("never over: %+v", f.job.Status())
		}
	}
	return f.job.Status()
}

// getIn tries as a waiting change does.
func (f *fixture) getIn(change func()) {
	f.t.Helper()
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		err := f.job.Aside(func() error { change(); return nil })
		if err == nil {
			return
		}
		if !errors.Is(err, scanner.ErrBusy) || time.Now().After(until) {
			f.t.Fatal(err)
		}
	}
}

var loud = Request{Loudness: true}

func TestAChangeGetsInBetweenTwoSongs(t *testing.T) {
	cfg, begun, next := held(t)
	f := newFixture(t, cfg)
	a, b := f.tone("A/1.mp3", "A", 1, 6), f.tone("A/2.mp3", "A", 2, 6)
	f.scanNow()
	if err := f.job.Start(context.Background(), loud); err != nil {
		t.Fatal(err)
	}
	begun(f)
	if err := f.job.Aside(func() error { t.Error("let in beside a song"); return nil }); !errors.Is(err, scanner.ErrBusy) {
		t.Fatalf("beside a song: %v", err)
	}
	next()
	f.getIn(func() {
		if st := f.job.Status(); st.AtFiles || !st.Running || st.AlbumsDone != 0 {
			t.Errorf("while the change runs: %+v", st)
		}
	})
	// The first song is not measured again.
	begun(f)
	next()
	if st := f.over(); st.Written != 2 || st.ProblemCount != 0 {
		t.Errorf("%+v", st)
	}
	if len(f.tags(a)["REPLAYGAIN_ALBUM_GAIN"]) != 1 || len(f.tags(b)["REPLAYGAIN_ALBUM_GAIN"]) != 1 {
		t.Error("the album has no gain")
	}
}

func TestAnAlbumThatLetGoIsReadAnew(t *testing.T) {
	cfg, begun, next := held(t)
	f := newFixture(t, cfg)
	a, b := f.tone("A/1.mp3", "A", 1, 6), f.tone("A/2.mp3", "A", 2, 6)
	f.scanNow()
	if err := f.job.Start(context.Background(), loud); err != nil {
		t.Fatal(err)
	}
	begun(f)
	_ = f.job.Aside(func() error { return nil })
	next()
	f.getIn(func() {
		if err := os.Remove(b); err != nil {
			t.Error(err)
		}
		if err := os.Rename(a, filepath.Join(filepath.Dir(a), "new.mp3")); err != nil {
			t.Error(err)
		}
		f.scanNow()
	})
	// Under its new name it is measured again: nothing else is known of it.
	begun(f)
	next()
	if st := f.over(); st.Written != 1 || st.ProblemCount != 0 {
		t.Errorf("%+v", st)
	}
	if len(f.tags(filepath.Join(filepath.Dir(a), "new.mp3"))["REPLAYGAIN_TRACK_GAIN"]) != 1 {
		t.Error("the renamed song was not written")
	}
}

func TestAPausedRunHoldsNobodyUp(t *testing.T) {
	cfg, begun, next := held(t)
	f := newFixture(t, cfg)
	f.tone("A/1.mp3", "A", 1, 6)
	f.tone("A/2.mp3", "A", 2, 6)
	f.scanNow()
	if err := f.job.Start(context.Background(), loud); err != nil {
		t.Fatal(err)
	}
	begun(f)
	f.job.Pause()
	next()
	// By itself, before anybody asks.
	for until := time.Now().Add(5 * time.Second); f.job.Status().AtFiles && time.Now().Before(until); {
		time.Sleep(time.Millisecond)
	}
	if err := f.job.Aside(func() error { return nil }); err != nil {
		t.Errorf("beside a paused run: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if st := f.job.Status(); st.AtFiles || !st.Paused {
		t.Errorf("paused: %+v", st)
	}
	f.job.Resume()
	begun(f)
	next()
	if st := f.over(); st.Written != 2 {
		t.Errorf("%+v", st)
	}
}

func TestAProblemIsCountedOnceHoweverOftenAnAlbumIsBegun(t *testing.T) {
	cfg, begun, next := held(t)
	f := newFixture(t, cfg)
	a := f.tone("A/1.mp3", "A", 1, 6)
	f.tone("A/2.mp3", "A", 2, 6)
	f.tone("A/3.mp3", "A", 3, 6)
	f.scanNow()
	if err := os.Chtimes(a, time.Unix(1, 0), time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if err := f.job.Start(context.Background(), loud); err != nil {
		t.Fatal(err)
	}
	begun(f)
	_ = f.job.Aside(func() error { return nil })
	next()
	f.getIn(func() {})
	begun(f)
	next()
	if st := f.over(); st.ProblemCount != 1 || len(st.Problems) != 1 || st.Written != 2 {
		t.Errorf("%+v", st)
	}
}

// Pressed too late, a pause would hold the next run without showing.
func TestAPauseAtTheLastSongDoesNotHoldTheNextRun(t *testing.T) {
	cfg, begun, next := held(t)
	f := newFixture(t, cfg)
	f.tone("A/1.mp3", "A", 1, 6)
	f.scanNow()
	real := readFile
	t.Cleanup(func() { readFile = real })
	readFile = func(root, rel string) (store.SongWrite, error) {
		f.job.Pause() // measured, and being written
		return real(root, rel)
	}
	if err := f.job.Start(context.Background(), loud); err != nil {
		t.Fatal(err)
	}
	begun(f)
	next()
	if st := f.over(); st.Written != 1 || st.Paused {
		t.Fatalf("%+v", st)
	}
	readFile = real
	if err := f.job.Start(context.Background(), Request{Loudness: true, Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	begun(f)
	next()
	if st := f.over(); st.Written != 1 {
		t.Errorf("%+v", st)
	}
}

func TestAPausedRunIsNotAtWork(t *testing.T) {
	for _, c := range []struct {
		st   Status
		want bool
	}{
		{Status{}, false},
		{Status{Running: true}, true},
		{Status{Running: true, Paused: true}, false},
		{Status{Running: true, Paused: true, AtFiles: true}, true},
	} {
		if c.st.AtWork() != c.want {
			t.Errorf("%+v", c.st)
		}
	}
}
