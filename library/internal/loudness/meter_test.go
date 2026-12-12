package loudness

import (
	"math"
	"math/rand/v2"
	"testing"
)

func sine(rate int, seconds, freq, amplitude, phase float64) []float32 {
	n := int(seconds * float64(rate))
	out := make([]float32, 2*n)
	for i := range n {
		v := float32(amplitude * math.Sin(2*math.Pi*freq*float64(i)/float64(rate)+phase))
		out[2*i], out[2*i+1] = v, v
	}
	return out
}

func dBFS(db float64) float64 { return math.Pow(10, db/20) }

func measure(t *testing.T, rate int, samples []float32) Track {
	t.Helper()
	m := NewMeter(rate, 2)
	// In uneven pieces, as a pipe delivers them.
	for len(samples) > 0 {
		n := min(len(samples), 2*977)
		m.Feed(samples[:n])
		samples = samples[n:]
	}
	return result(m)
}

// EBU Tech 3341, case 1: a 1 kHz sine at -23 dBFS in both channels reads
// -23 LUFS, within 0.1 LU, at every common rate.
func TestASineAtMinus23DBFSReadsMinus23LUFS(t *testing.T) {
	for _, rate := range []int{44100, 48000, 96000} {
		got := measure(t, rate, sine(rate, 20, 1000, dBFS(-23), 0))
		if !got.Measured || math.Abs(got.LUFS-(-23)) > 0.1 {
			t.Errorf("%d Hz: %.2f LUFS (measured %v), want -23", rate, got.LUFS, got.Measured)
		}
		if math.Abs(got.Gain-5) > 0.1 {
			t.Errorf("%d Hz: gain %.2f dB, want +5 against -18 LUFS", rate, got.Gain)
		}
	}
}

// The K-weighting is what makes bass count less than presence: without it
// every frequency at one level would read the same.
func TestBassCountsLessThanPresence(t *testing.T) {
	low := measure(t, 48000, sine(48000, 10, 40, dBFS(-20), 0))
	high := measure(t, 48000, sine(48000, 10, 3000, dBFS(-20), 0))
	if high.LUFS-low.LUFS < 3 {
		t.Errorf("3 kHz %.2f LUFS, 40 Hz %.2f LUFS: want 3 kHz clearly louder", high.LUFS, low.LUFS)
	}
}

// EBU Tech 3341, case 3: -36 dBFS for 10 s, -23 dBFS for 60 s, -36 dBFS for
// 10 s. The relative gate drops the quiet parts, so it reads -23.
func TestTheRelativeGateLeavesOutQuietParts(t *testing.T) {
	var s []float32
	s = append(s, sine(48000, 10, 1000, dBFS(-36), 0)...)
	s = append(s, sine(48000, 60, 1000, dBFS(-23), 0)...)
	s = append(s, sine(48000, 10, 1000, dBFS(-36), 0)...)
	got := measure(t, 48000, s)
	if math.Abs(got.LUFS-(-23)) > 0.1 {
		t.Errorf("%.2f LUFS, want -23", got.LUFS)
	}
}

func TestSilenceHasNoLoudness(t *testing.T) {
	got := measure(t, 44100, make([]float32, 2*44100*5))
	if got.Measured {
		t.Errorf("silence measured at %.2f LUFS", got.LUFS)
	}
	if got := measure(t, 44100, sine(44100, 0.3, 1000, 0.5, 0)); got.Measured {
		t.Errorf("0.3 s, shorter than a block, measured at %.2f LUFS", got.LUFS)
	}
}

// A sine at a quarter of the rate, 45 degrees off: every sample lands at
// 0.707 of the wave's height, and only oversampling sees its top.
func TestTheTruePeakIsFoundBetweenTheSamples(t *testing.T) {
	got := measure(t, 48000, sine(48000, 2, 12000, 0.5, math.Pi/4))
	if math.Abs(got.Peak-0.5) > 0.01 {
		t.Errorf("true peak %.4f, want 0.5 (the samples reach only %.4f)", got.Peak, 0.5*math.Sqrt2/2)
	}
}

// An album is gated as one: a quiet song does not pull a loud album down
// the way averaging its songs' gains would.
func TestAnAlbumIsGatedOverAllItsSongs(t *testing.T) {
	loud := measure(t, 48000, sine(48000, 60, 1000, dBFS(-20), 0))
	quiet := measure(t, 48000, sine(48000, 10, 1000, dBFS(-40), 0))
	album := MeasureAlbum([]Track{loud, quiet})
	if math.Abs(album.LUFS-loud.LUFS) > 0.1 {
		t.Errorf("album %.2f LUFS, want its loud song's %.2f", album.LUFS, loud.LUFS)
	}
	if album.Peak != loud.Peak {
		t.Errorf("album peak %.4f, want the loudest song's %.4f", album.Peak, loud.Peak)
	}
}

// Skipping the quiet stretches must not change the peak found: the same
// samples through an oversampler that interpolates every one of them.
func TestSkippingQuietStretchesFindsTheSamePeak(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, factor := range []int{2, 4} {
		skipping, full := newOversampler(factor), newOversampler(factor)
		full.gain = math.Inf(1)
		for i := range 200000 {
			// Bursts of noise at changing levels, the loudest late.
			level := 0.1 + 0.9*float64(i/5000%7)/6
			x := level * (2*rng.Float64() - 1)
			skipping.feed(x)
			full.feed(x)
		}
		if skipping.peak != full.peak {
			t.Errorf("factor %d: %.6f with skipping, %.6f interpolating everything", factor, skipping.peak, full.peak)
		}
	}
}
