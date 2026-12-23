package duplicates

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"math/bits"
	"os/exec"
	"strings"
	"sync"

	"github.com/mihaitom/beacon/library/internal/ondisk"
	"github.com/mihaitom/beacon/library/internal/store"
)

const (
	// Share of differing bits two fingerprints of one recording stay under:
	// re-encodes of the same audio stay well below, different songs land
	// near half.
	maxFingerprintError = 0.15
	// A fingerprint covering less of the song than this could match on the
	// intro alone (a file that stops decoding half-way).
	minFingerprintCoverage = 0.9
	// chromaprint's default algorithm gives one 32-bit value per ~124 ms,
	// none for about its first 2.6 s, which its filters need as a run-up
	// (30 s of audio give 221 values, 27.4 s).
	fingerprintItemSeconds = 0.1238
	fingerprintRunUp       = 3.0

	// An edit of a recording (the radio edit against the album version, a
	// longer intro, a cut verse) fits no single alignment as a whole, but
	// piece by piece the shorter is found in the longer. A piece is
	// editWindow values (about 4 s), found under maxEditWindowError at any
	// offset; the shorter has to be found to minEditShare. Measured on
	// 1,110 pairs of a 19,700-song library ("Fingerprints" in
	// docs/plans/own-library.md): from 0.25 per piece, different songs
	// start to pass.
	editWindow         = 32
	maxEditWindowError = 0.2
	minEditShare       = 0.8
)

// Chromaprint fingerprints songs with ffmpeg's chromaprint muxer, AcoustID's
// fingerprint (of a stereo downmix, which fpcalc may make differently from
// more channels; both sides go the same way here), and compares them bit
// by bit. A song that cannot be fingerprinted matches nothing.
type Chromaprint struct {
	FFmpeg string
	Log    *slog.Logger

	probe     sync.Once
	available bool
	mu        sync.Mutex
	cache     map[fingerprintKey][]uint32
}

type fingerprintKey struct {
	id          string
	mtime, size int64
}

// Keep forgets the fingerprints of every song not among songs, the
// candidates of a new search: an edited file is a new key, and the old one
// would otherwise stay as long as the process.
func (c *Chromaprint) Keep(songs []store.DuplicateCandidate) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cache) == 0 {
		return
	}
	current := make(map[fingerprintKey]bool, len(songs))
	for _, s := range songs {
		current[fingerprintKey{s.ID, s.Mtime, s.Size}] = true
	}
	for key := range c.cache {
		if !current[key] {
			delete(c.cache, key)
		}
	}
}

// Match tells whether a and b are one recording, or one an edit of the
// other: the lowest bit error over every alignment their difference in
// length allows (extra silence at the start shifts one fingerprint against
// the other), or else how much of the shorter is found in the longer.
func (c *Chromaprint) Match(ctx context.Context, a, b store.DuplicateCandidate) bool {
	fa, fb := c.fingerprint(ctx, a), c.fingerprint(ctx, b)
	if len(fa) == 0 || len(fb) == 0 {
		return false
	}
	diff := a.Duration - b.Duration
	if diff < 0 {
		diff = -diff
	}
	maxShift := int((diff + durationTolerance) / fingerprintItemSeconds)
	if fingerprintError(fa, fb, maxShift) <= maxFingerprintError {
		return true
	}
	return editShare(fa, fb) >= minEditShare
}

// MatchRemembered is Match for a song whose file is gone: its fingerprint
// only from what an earlier search kept, none computed, so nothing is
// tried on a file that is not there.
func (c *Chromaprint) MatchRemembered(ctx context.Context, remembered, b store.DuplicateCandidate) bool {
	c.mu.Lock()
	fa := c.cache[fingerprintKey{remembered.ID, remembered.Mtime, remembered.Size}]
	c.mu.Unlock()
	if len(fa) == 0 {
		return false
	}
	fb := c.fingerprint(ctx, b)
	if len(fb) == 0 {
		return false
	}
	diff := remembered.Duration - b.Duration
	if diff < 0 {
		diff = -diff
	}
	return fingerprintError(fa, fb, int((diff+durationTolerance)/fingerprintItemSeconds)) <= maxFingerprintError
}

func (c *Chromaprint) fingerprint(ctx context.Context, s store.DuplicateCandidate) []uint32 {
	c.probe.Do(func() { c.available = c.hasChromaprint() })
	if !c.available {
		return nil
	}
	key := fingerprintKey{s.ID, s.Mtime, s.Size}
	c.mu.Lock()
	if fp, ok := c.cache[key]; ok {
		c.mu.Unlock()
		return fp
	}
	c.mu.Unlock()

	fp, err := c.compute(ctx, ondisk.Path(s.LibraryPath, s.Path))
	if ctx.Err() != nil {
		return nil
	}
	if err == nil && float64(len(fp))*fingerprintItemSeconds+fingerprintRunUp < s.Duration*minFingerprintCoverage {
		err = fmt.Errorf("covers %.0f s of %.0f s", float64(len(fp))*fingerprintItemSeconds, s.Duration)
		fp = nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.Log.Warn("could not fingerprint", "path", s.Path, "err", err)
	}
	if c.cache == nil {
		c.cache = map[fingerprintKey][]uint32{}
	}
	c.cache[key] = fp
	return fp
}

// FingerprintArgs are the arguments that fingerprint a file: its first
// audio stream, at most stereo (the muxer takes no more), as raw 32-bit
// values. build/ffmpeg/required-components has to name what they use.
func FingerprintArgs(path string) []string {
	return []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-i", path,
		"-vn", "-map", "0:a:0", "-ac", "2", "-f", "chromaprint", "-fp_format", "raw", "-"}
}

// LookupFingerprintArgs are the arguments for the fingerprint AcoustID
// looks a song up by: of its first two minutes, as fpcalc makes it, in the
// compressed form.
func LookupFingerprintArgs(path string) []string {
	return []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-i", path,
		"-vn", "-map", "0:a:0", "-t", "120", "-ac", "2", "-f", "chromaprint", "-fp_format", "base64", "-"}
}

func (c *Chromaprint) compute(ctx context.Context, path string) ([]uint32, error) {
	cmd := exec.CommandContext(ctx, c.FFmpeg, FingerprintArgs(path)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			lines := strings.Split(msg, "\n")
			return nil, fmt.Errorf("%w: %s", err, lines[len(lines)-1])
		}
		return nil, err
	}
	raw := stdout.Bytes()
	// The muxer writes the machine's byte order. Read in the other one, the
	// bit errors between two fingerprints would still be the same.
	fp := make([]uint32, len(raw)/4)
	for i := range fp {
		fp[i] = binary.NativeEndian.Uint32(raw[i*4:])
	}
	return fp, nil
}

// hasChromaprint asks ffmpeg, once, whether it was built with the muxer:
// one without it (a development machine's, often) fails every file alike.
func (c *Chromaprint) hasChromaprint() bool {
	out, err := exec.Command(c.FFmpeg, "-hide_banner", "-muxers").Output()
	if err == nil && strings.Contains(string(out), " chromaprint ") {
		return true
	}
	c.Log.Warn("this ffmpeg cannot fingerprint: lengths more than 2 s apart are not compared",
		"ffmpeg", c.FFmpeg, "err", err)
	return false
}

// fingerprintError is the lowest share of differing bits over every shift
// of one fingerprint against the other up to maxShift values. A shift
// that leaves less than minEditShare of the shorter overlapping does not
// count: with lengths far apart, a few values at the very end would
// otherwise match by chance.
func fingerprintError(a, b []uint32, maxShift int) float64 {
	minOverlap := max(1, int(float64(min(len(a), len(b)))*minEditShare))
	best := 1.0
	for shift := -maxShift; shift <= maxShift; shift++ {
		x, y := a, b
		if shift >= 0 {
			if shift >= len(a) {
				continue
			}
			x = a[shift:]
		} else {
			if -shift >= len(b) {
				continue
			}
			y = b[-shift:]
		}
		n := min(len(x), len(y))
		if n < minOverlap {
			continue
		}
		differing := 0
		for i := range n {
			differing += bits.OnesCount32(x[i] ^ y[i])
		}
		if e := float64(differing) / float64(32*n); e < best {
			best = e
		}
	}
	return best
}

// editShare is the share of the shorter fingerprint found in the longer one
// in pieces of editWindow values, each at whatever offset fits it. A song
// shorter than one piece is never an edit; only fingerprintError decides it.
func editShare(a, b []uint32) float64 {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(a) < editWindow {
		return 0
	}
	windowBits := float64(32 * editWindow)
	maxBits := int(windowBits * maxEditWindowError)
	// +1 where a found piece starts, -1 where it ends: one pass over all
	// shifts, then the running sum says which values are covered.
	marks := make([]int, len(a)+1)
	for shift := editWindow - len(a); shift <= len(b)-editWindow; shift++ {
		lo, hi := max(0, -shift), min(len(a), len(b)-shift)
		if hi-lo < editWindow {
			continue
		}
		sum := 0
		for i := lo; i < hi; i++ {
			sum += bits.OnesCount32(a[i] ^ b[i+shift])
			if i-lo >= editWindow {
				j := i - editWindow
				sum -= bits.OnesCount32(a[j] ^ b[j+shift])
			}
			if i-lo >= editWindow-1 && sum <= maxBits {
				marks[i-editWindow+1]++
				marks[i+1]--
			}
		}
	}
	covered, open := 0, 0
	for _, m := range marks[:len(a)] {
		open += m
		if open > 0 {
			covered++
		}
	}
	return float64(covered) / float64(len(a))
}
