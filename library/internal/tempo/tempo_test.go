package tempo

import (
	"math"
	"math/cmplx"
	"math/rand/v2"
	"testing"
)

func TestTheFFTMatchesTheDefinition(t *testing.T) {
	const n = 64
	rng := rand.New(rand.NewPCG(3, 4))
	x := make([]complex128, n)
	for i := range x {
		x[i] = complex(rng.Float64()-0.5, 0)
	}
	got := append([]complex128(nil), x...)
	newFFT(n).transform(got)
	for k := range n {
		var want complex128
		for j := range n {
			want += x[j] * cmplx.Exp(complex(0, -2*math.Pi*float64(j*k)/n))
		}
		if cmplx.Abs(got[k]-want) > 1e-9 {
			t.Fatalf("bin %d: %v, want %v", k, got[k], want)
		}
	}
}

// clicks is a drum-like pattern at a tempo: a kick on every beat, a
// hi-hat between, over quiet noise, for seconds at Rate.
func clicks(bpm, seconds float64, seed uint64) []float32 {
	rng := rand.New(rand.NewPCG(seed, 1))
	n := int(seconds * Rate)
	out := make([]float32, n)
	for i := range out {
		out[i] = float32(0.02 * (rng.Float64() - 0.5))
	}
	beat := 60 / bpm * Rate
	for b := 0; float64(b)*beat/2 < float64(n); b++ {
		at := int(float64(b) * beat / 2)
		kick := b%2 == 0
		for j := 0; j < 2000 && at+j < n; j++ {
			decay := math.Exp(-float64(j) / 300)
			if kick {
				out[at+j] += float32(0.8 * decay * math.Sin(2*math.Pi*60*float64(j)/Rate))
			} else {
				out[at+j] += float32(0.3 * decay * (rng.Float64() - 0.5) * math.Exp(-float64(j)/60))
			}
		}
	}
	return out
}

func TestClickTracksMeasureAtTheirTempo(t *testing.T) {
	for _, bpm := range []float64{72, 90, 100, 117, 128, 140} {
		got, ok := Measure(clicks(bpm, 40, uint64(bpm)))
		if !ok {
			t.Errorf("%v BPM: no tempo found", bpm)
			continue
		}
		if math.Abs(got.BPM-bpm) > 0.5 {
			t.Errorf("%v BPM measured as %.2f", bpm, got.BPM)
		}
		if got.Confidence < 0.5 {
			t.Errorf("%v BPM: confidence %.2f for a plain beat", bpm, got.Confidence)
		}
	}
}

// A tempo outside the range is reported as its double or half inside it.
func TestATempoIsFoldedIntoTheRange(t *testing.T) {
	got, ok := Measure(clicks(64, 40, 9))
	if !ok || math.Abs(got.BPM-128) > 0.5 {
		t.Errorf("64 BPM measured as %.2f (ok %v), want 128", got.BPM, ok)
	}
}

func TestNoiseAndSilenceHaveNoConfidentTempo(t *testing.T) {
	if _, ok := Measure(make([]float32, Rate*20)); ok {
		t.Error("silence has a tempo")
	}
	rng := rand.New(rand.NewPCG(5, 6))
	noise := make([]float32, Rate*20)
	for i := range noise {
		noise[i] = float32(rng.Float64() - 0.5)
	}
	if got, ok := Measure(noise); ok {
		t.Errorf("white noise: %.1f BPM (confidence %.2f)", got.BPM, got.Confidence)
	}
	if _, ok := Measure(clicks(120, 5, 1)); ok {
		t.Error("5 s, too short for a tempo, measured")
	}
}

// envelope builds an onset envelope directly: a soft onset (two hops wide)
// at each of the given times, so no hop grid favours one period.
func envelope(seconds float64, onsets func(yield func(at, strength float64))) []float64 {
	env := make([]float64, int(seconds*fps))
	onsets(func(at, strength float64) {
		c := at * fps
		for i := max(0, int(c)-8); i < min(len(env), int(c)+9); i++ {
			d := float64(i) - c
			env[i] += strength * math.Exp(-d*d/8)
		}
	})
	return env
}

// An even pulse at 160 a minute is a beat at 80 or at 160, nothing in it
// says which: no tempo, rather than a coin toss.
func TestAnAmbiguousTempoGetsNone(t *testing.T) {
	even := envelope(40, func(yield func(at, strength float64)) {
		for at := 0.0; at < 40; at += 60.0 / 160 {
			yield(at, 1)
		}
	})
	if got, ok := FromEnvelope(even); ok {
		t.Errorf("an even pulse got %.2f BPM (margin %.3f)", got.BPM, got.Margin)
	}
	// The same pulse with every other hit stronger is a beat at 80.
	accented := envelope(40, func(yield func(at, strength float64)) {
		for i := 0; float64(i)*60/160 < 40; i++ {
			yield(float64(i)*60/160, 1+float64(1-i%2))
		}
	})
	got, ok := FromEnvelope(accented)
	if !ok || math.Abs(got.BPM-80) > 0.5 {
		t.Errorf("accented pulse: %.2f BPM, ok %v (margin %.3f), want 80", got.BPM, ok, got.Margin)
	}
}

// Onsets without a beat: one hit in 20 s, or a few at random. Almost any
// period folds a handful of onsets into a sharp peak, so sharpness alone
// would be sure of a tempo here.
func TestSparseOrIrregularOnsetsGetNone(t *testing.T) {
	single := envelope(20, func(yield func(at, strength float64)) { yield(7.3, 5) })
	if got, ok := FromEnvelope(single); ok {
		t.Errorf("one hit: %.2f BPM (confidence %.2f, margin %.3f)", got.BPM, got.Confidence, got.Margin)
	}
	irregular := envelope(20, func(yield func(at, strength float64)) {
		for _, at := range []float64{0.7, 2.9, 3.4, 6.8, 9.1, 12.6, 13.3, 17.9} {
			yield(at, 1)
		}
	})
	if got, ok := FromEnvelope(irregular); ok {
		t.Errorf("8 irregular hits: %.2f BPM (confidence %.2f, margin %.3f)", got.BPM, got.Confidence, got.Margin)
	}
}

// A beat that jumps in the middle (two pieces cut together, or the
// offbeat taking over). Half a beat is the same tempo still; a third of
// one is a triplet grid, and the tempo is not to be trusted.
func TestABeatTheHalvesPutAThirdApartGetsNone(t *testing.T) {
	jump := func(by float64) []float64 {
		return envelope(40, func(yield func(at, strength float64)) {
			for at := 0.0; at < 40; at += 0.5 {
				if at >= 20 {
					yield(at+by, 1)
				} else {
					yield(at, 1)
				}
			}
		})
	}
	if got, ok := FromEnvelope(jump(0.5 / 3)); ok {
		t.Errorf("a beat jumping a third: %.2f BPM (confidence %.2f)", got.BPM, got.Confidence)
	}
	if got, ok := FromEnvelope(jump(0.25)); !ok || math.Abs(got.BPM-120) > 0.5 {
		t.Errorf("a beat jumping half a beat: %.2f BPM, ok %v, want 120", got.BPM, ok)
	}
}
