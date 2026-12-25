package duplicates

import (
	"bytes"
	"context"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mihaitom/beacon/library/internal/store"
	"github.com/mihaitom/beacon/library/internal/testmusic"
)

func tune(t *testing.T, dir, name string, voice int, seconds, silence float64) store.DuplicateCandidate {
	t.Helper()
	testmusic.Tune(t, filepath.Join(dir, name), voice, seconds, silence)
	return store.DuplicateCandidate{ID: name, LibraryPath: dir, Path: name, Duration: seconds + silence, Size: 1}
}

// The case fingerprints are for: the same recording with seconds of
// silence more, from another source and format, against another tune of
// the same length.
func TestFingerprintsMatchOneRecordingAndNotAnother(t *testing.T) {
	ff := testmusic.RequireChromaprint(t)
	dir := t.TempDir()
	song := tune(t, dir, "song.flac", 0, 30, 0)
	later := tune(t, dir, "song-later.mp3", 0, 30, 5)
	other := tune(t, dir, "other.flac", 1, 30, 0)
	var log bytes.Buffer
	c := &Chromaprint{FFmpeg: ff, Log: slog.New(slog.NewTextHandler(&log, nil))}
	ctx := context.Background()

	if !c.Match(ctx, song, later) {
		t.Error("the same recording 5 s later does not match")
	}
	if c.Match(ctx, song, other) {
		t.Error("another tune matches")
	}
	if log.Len() != 0 {
		t.Errorf("logged: %s", log.String())
	}
	if len(c.cache) != 3 {
		t.Errorf("%d fingerprints kept, want one per song", len(c.cache))
	}
}

// A file that decodes only half-way could match on its intro alone.
func TestAFingerprintCoveringTooLittleOfTheSongIsNotUsed(t *testing.T) {
	ff := testmusic.RequireChromaprint(t)
	dir := t.TempDir()
	song := tune(t, dir, "song.flac", 0, 30, 0)
	cut := tune(t, dir, "cut.flac", 0, 15, 0)
	cut.Duration = 30 // what its tags claim
	var log bytes.Buffer
	c := &Chromaprint{FFmpeg: ff, Log: slog.New(slog.NewTextHandler(&log, nil))}
	if c.Match(context.Background(), song, cut) {
		t.Error("matched on half a song")
	}
	if !strings.Contains(log.String(), "covers") {
		t.Errorf("not logged: %s", log.String())
	}
}

func TestWithoutChromaprintNothingMatchesAndItIsSaidOnce(t *testing.T) {
	dir := t.TempDir()
	// An ffmpeg without the muxer, and none at all.
	without := filepath.Join(dir, "ffmpeg-without")
	if err := os.WriteFile(without, []byte("#!/bin/sh\necho ' E mp3   MP3'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, ff := range []string{without, filepath.Join(dir, "no-ffmpeg")} {
		var log bytes.Buffer
		c := &Chromaprint{FFmpeg: ff, Log: slog.New(slog.NewTextHandler(&log, nil))}
		a := store.DuplicateCandidate{ID: "a", Path: "a.mp3", Duration: 200}
		b := store.DuplicateCandidate{ID: "b", Path: "b.mp3", Duration: 205}
		for range 3 {
			if c.Match(context.Background(), a, b) {
				t.Fatal("matched without fingerprints")
			}
		}
		if n := strings.Count(log.String(), "cannot fingerprint"); n != 1 || strings.Contains(log.String(), "could not") {
			t.Errorf("%s: %s", filepath.Base(ff), log.String())
		}
	}
}

func TestTheFingerprintErrorIsTheBestAlignment(t *testing.T) {
	a := []uint32{1, 2, 3, 4, 5, 6, 7, 8}
	shifted := append([]uint32{0xffffffff, 0xffffffff}, a...)
	if e := fingerprintError(a, shifted, 0); e < 0.1 {
		t.Errorf("unshifted error %v", e)
	}
	if e := fingerprintError(a, shifted, 2); e != 0 {
		t.Errorf("error %v at the right shift", e)
	}
	if e := fingerprintError(shifted, a, 2); e != 0 {
		t.Errorf("error %v the other way round", e)
	}
	if e := fingerprintError(a, shifted, 20); e != 0 {
		t.Errorf("a shift past the end: %v", e)
	}
}

// Lengths far apart allow shifts that leave a value or two overlapping,
// which match by chance: a 30 s clip against a song of a minute and more,
// two different songs mistagged with one recording id.
func TestAFewValuesOverlappingAreNoMatch(t *testing.T) {
	short := noise(4, 220)
	long := slices.Concat(noise(5, 499), short[:1])
	if e := fingerprintError(short, long, len(long)); e <= maxFingerprintError {
		t.Errorf("matched on the last value: %v", e)
	}
}

// A radio edit: the album version with a verse cut out and the outro
// shortened, so no one alignment fits; and another song entirely.
func TestAnEditIsFoundPieceByPiece(t *testing.T) {
	album := noise(1, 2000)
	edit := slices.Concat(album[:600], album[900:1700])
	for i := range edit {
		edit[i] ^= 1 << (i % 32) // a re-encode's few differing bits
	}
	if e := fingerprintError(album, edit, 400); e <= maxFingerprintError {
		t.Fatalf("one alignment fits the edit (%v): not the case to test", e)
	}
	if s := editShare(album, edit); s < minEditShare {
		t.Errorf("edit found to %v", s)
	}
	if s := editShare(edit, album); s < minEditShare {
		t.Errorf("the other way round: %v", s)
	}
	if s := editShare(album, noise(2, 1800)); s >= minEditShare {
		t.Errorf("another song found to %v", s)
	}
	// One that only shares the intro, a sample or a medley's opening.
	if s := editShare(album, slices.Concat(album[:200], noise(3, 1600))); s >= minEditShare {
		t.Errorf("a shared intro found to %v", s)
	}
}

// noise is a fingerprint of n random values, the same for the same seed.
func noise(seed uint64, n int) []uint32 {
	r := rand.New(rand.NewPCG(seed, seed))
	fp := make([]uint32, n)
	for i := range fp {
		fp[i] = r.Uint32()
	}
	return fp
}

// chromaprint gives no value for its first seconds: a short song is still
// covered whole.
func TestAShortSongIsFingerprintedToo(t *testing.T) {
	ff := testmusic.RequireChromaprint(t)
	dir := t.TempDir()
	song := tune(t, dir, "song.flac", 2, 20, 0)
	later := tune(t, dir, "later.mp3", 2, 20, 4)
	c := &Chromaprint{FFmpeg: ff, Log: slog.New(slog.DiscardHandler)}
	if !c.Match(context.Background(), song, later) {
		t.Error("a 20 s song does not match itself 4 s later")
	}
}

func TestChromaprintKeepsOnlyTheCurrentSongs(t *testing.T) {
	c := &Chromaprint{cache: map[fingerprintKey][]uint32{
		{"a", 1, 10}: {1},
		{"a", 2, 10}: {2},
		{"b", 1, 10}: {3},
	}}
	c.Keep([]store.DuplicateCandidate{{ID: "a", Mtime: 2, Size: 10}})
	if len(c.cache) != 1 || c.cache[fingerprintKey{"a", 2, 10}] == nil {
		t.Fatalf("cache = %v, want only a's current fingerprint", c.cache)
	}
}

// A song whose file is gone is compared by the fingerprint an earlier
// search kept for exactly that file, never by one computed now.
func TestARememberedFingerprintMatchesOnlyAsItWasKept(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	recording := make([]uint32, 300)
	for i := range recording {
		recording[i] = rng.Uint32()
	}
	other := make([]uint32, 300)
	for i := range other {
		other[i] = rng.Uint32()
	}
	gone := store.DuplicateCandidate{ID: "gone", Mtime: 10, Size: 100, Duration: 37}
	// The same recording with 5 values (0.6 s) less at the start.
	later := store.DuplicateCandidate{ID: "later", Mtime: 20, Size: 200, Duration: 37 - 5*fingerprintItemSeconds}
	different := store.DuplicateCandidate{ID: "different", Mtime: 30, Size: 300, Duration: 37}
	c := &Chromaprint{FFmpeg: "/nonexistent/ffmpeg", Log: slog.New(slog.DiscardHandler)}
	c.probe.Do(func() { c.available = true })
	c.cache = map[fingerprintKey][]uint32{
		{gone.ID, gone.Mtime, gone.Size}:                recording,
		{later.ID, later.Mtime, later.Size}:             recording[5:],
		{different.ID, different.Mtime, different.Size}: other,
	}
	ctx := context.Background()

	if !c.MatchRemembered(ctx, gone, later) {
		t.Error("the same recording, shifted, does not match")
	}
	if c.MatchRemembered(ctx, gone, different) {
		t.Error("another recording matches")
	}
	// Kept for another state of the file: nothing to compare by.
	changed := gone
	changed.Mtime++
	if c.MatchRemembered(ctx, changed, later) {
		t.Error("matched without a fingerprint kept for it")
	}
	if len(c.cache) != 3 {
		t.Errorf("%d fingerprints kept, want the three there were", len(c.cache))
	}
}

// A file that is away for a moment is no other song for good. A stand-in for
// ffmpeg prints the file as its fingerprint, so that this runs everywhere.
func TestAFileThatCannotBeReadIsAskedAgain(t *testing.T) {
	dir := t.TempDir()
	ff := filepath.Join(dir, "ffmpeg")
	script := `#!/bin/sh
case "$*" in *-muxers*) echo " E chromaprint Chromaprint"; exit;; esac
while [ "$1" != "-i" ]; do shift; done
exec cat "$2"
`
	if err := os.WriteFile(ff, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	print := make([]byte, 4*300)
	for i := range print {
		print[i] = byte(rand.IntN(256))
	}
	at, away := filepath.Join(dir, "b.flac"), filepath.Join(dir, "away")
	for _, p := range []string{filepath.Join(dir, "a.flac"), at} {
		if err := os.WriteFile(p, print, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := store.DuplicateCandidate{ID: "a", LibraryPath: dir, Path: "a.flac", Duration: 30, Size: 1}
	b := store.DuplicateCandidate{ID: "b", LibraryPath: dir, Path: "b.flac", Duration: 33, Size: 1}
	c := &Chromaprint{FFmpeg: ff, Log: slog.New(slog.DiscardHandler)}
	os.Rename(at, away)
	if _, err := c.Heard(t.Context(), a, b); err == nil {
		t.Error("no word that it could not be read")
	}
	os.Rename(away, at)
	if same, err := c.Heard(t.Context(), a, b); !same || err != nil {
		t.Errorf("%v %v", same, err)
	}
}

// An ffmpeg that is killed says nothing about the song, and is asked again.
func TestAnFFmpegThatWasStoppedIsAskedAgain(t *testing.T) {
	dir := t.TempDir()
	ff := filepath.Join(dir, "ffmpeg")
	script := `#!/bin/sh
case "$*" in *-muxers*) echo " E chromaprint Chromaprint"; exit;; esac
kill -9 $$
`
	if err := os.WriteFile(ff, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.flac"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := store.DuplicateCandidate{ID: "a", LibraryPath: dir, Path: "a.flac", Duration: 30, Size: 1}
	c := &Chromaprint{FFmpeg: ff, Log: slog.New(slog.DiscardHandler)}
	if _, err := c.Heard(t.Context(), a, a); err == nil || len(c.cache) != 0 {
		t.Errorf("%v, %d kept", err, len(c.cache))
	}
}

// What AcoustID refused on 2026-12-25 for songs of up to three seconds.
func TestAFingerprintOfNothingIsRecognised(t *testing.T) {
	for value, empty := range map[string]bool{"AQAAAA": true, "AQADtEmS": false, "": false, "?": false} {
		if noItems(value) != empty {
			t.Errorf("%q", value)
		}
	}
}
