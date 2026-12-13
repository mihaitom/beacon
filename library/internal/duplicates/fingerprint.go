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

// Match tells whether a and b are one recording: the lowest bit error over
// every alignment their difference in length allows, since extra silence
// at the start shifts one fingerprint against the other.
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
	return fingerprintError(fa, fb, maxShift) <= maxFingerprintError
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
// of one fingerprint against the other up to maxShift values.
func fingerprintError(a, b []uint32, maxShift int) float64 {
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
