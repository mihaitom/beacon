package duplicates

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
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
