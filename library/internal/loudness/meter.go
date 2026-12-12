// Package loudness measures ReplayGain 2.0: the gated loudness of ITU-R
// BS.1770 over a song or an album, and the song's true peak.
package loudness

import (
	"math"
)

// ReferenceLUFS is ReplayGain 2.0's target loudness: a song measured at
// -18 LUFS gets a gain of 0 dB.
const ReferenceLUFS = -18.0

const (
	absoluteGate = -70.0 // LUFS
	relativeGate = -10.0 // LU below the absolutely gated loudness
	// A gating block is 400 ms, stepping by 100 ms (75% overlap).
	blockSteps = 4
)

// biquad is one second-order section in direct form I.
type biquad struct {
	b0, b1, b2, a1, a2 float64
	x1, x2, y1, y2     float64
}

func (f *biquad) run(x float64) float64 {
	y := f.b0*x + f.b1*f.x1 + f.b2*f.x2 - f.a1*f.y1 - f.a2*f.y2
	f.x2, f.x1 = f.x1, x
	f.y2, f.y1 = f.y1, y
	return y
}

// kWeighting is BS.1770's filter for any sample rate: the high shelf that
// models the head, then the high-pass. The standard gives coefficients at
// 48 kHz only; these are the analogue prototypes they come from, so a
// 44.1 kHz file is measured as it is instead of resampled first.
func kWeighting(rate float64) (shelf, highPass biquad) {
	f0, gain, q := 1681.974450955533, 3.999843853973347, 0.7071752369554196
	k := math.Tan(math.Pi * f0 / rate)
	vh := math.Pow(10, gain/20)
	vb := math.Pow(vh, 0.4996667741545416)
	a0 := 1 + k/q + k*k
	shelf = biquad{
		b0: (vh + vb*k/q + k*k) / a0,
		b1: 2 * (k*k - vh) / a0,
		b2: (vh - vb*k/q + k*k) / a0,
		a1: 2 * (k*k - 1) / a0,
		a2: (1 - k/q + k*k) / a0,
	}
	f0, q = 38.13547087602444, 0.5003270373238773
	k = math.Tan(math.Pi * f0 / rate)
	a0 = 1 + k/q + k*k
	highPass = biquad{
		b0: 1, b1: -2, b2: 1,
		a1: 2 * (k*k - 1) / a0,
		a2: (1 - k/q + k*k) / a0,
	}
	return shelf, highPass
}

// Meter takes interleaved samples, mono or stereo, and keeps the energy of
// every gating block and the peaks.
type Meter struct {
	channels  int
	filters   [2][2]biquad
	stepLen   int
	stepFill  int
	stepSum   float64
	steps     [blockSteps]float64 // the last steps' energies, a ring
	stepCount int
	blocks    []float64
	peak      float64
	truePeaks [2]*oversampler
}

// NewMeter returns a meter for audio at rate Hz with one or two channels.
func NewMeter(rate, channels int) *Meter {
	m := &Meter{
		channels: channels,
		// 100 ms, rounded as libebur128 rounds it: 11025 Hz has no whole
		// number of samples in 100 ms.
		stepLen: (rate + 5) / 10,
	}
	for c := range m.filters {
		shelf, highPass := kWeighting(float64(rate))
		m.filters[c] = [2]biquad{shelf, highPass}
		m.truePeaks[c] = newOversampler(oversampling(rate))
	}
	return m
}

// Feed adds interleaved samples, whole frames only.
func (m *Meter) Feed(samples []float32) {
	for i := 0; i+m.channels <= len(samples); i += m.channels {
		var energy float64
		for c := range m.channels {
			x := float64(samples[i+c])
			if a := math.Abs(x); a > m.peak {
				m.peak = a
			}
			m.truePeaks[c].feed(x)
			y := m.filters[c][1].run(m.filters[c][0].run(x))
			// Both channels weigh 1 in BS.1770.
			energy += y * y
		}
		if m.channels == 1 {
			// Counted as the two equal channels it plays on ("dual mono"):
			// BS.1770 alone counts it once, 3 dB quieter than the same
			// song in stereo sounds, and it would be turned up too far.
			energy *= 2
		}
		m.stepSum += energy
		m.stepFill++
		if m.stepFill == m.stepLen {
			m.endStep()
		}
	}
}

func (m *Meter) endStep() {
	m.steps[m.stepCount%blockSteps] = m.stepSum / float64(m.stepLen)
	m.stepCount++
	m.stepSum, m.stepFill = 0, 0
	if m.stepCount >= blockSteps {
		var sum float64
		for _, e := range m.steps {
			sum += e
		}
		m.blocks = append(m.blocks, sum/blockSteps)
	}
}

// Blocks are the mean square energies of the song's 400 ms gating blocks,
// what an album's loudness is gated over together.
func (m *Meter) Blocks() []float64 { return m.blocks }

// SamplePeak is the largest sample, 1 at full scale.
func (m *Meter) SamplePeak() float64 { return m.peak }

// TruePeak is the largest value between the samples as well, found by
// oversampling (BS.1770 annex 2); never below the sample peak.
func (m *Meter) TruePeak() float64 {
	p := m.peak
	for _, o := range m.truePeaks {
		p = math.Max(p, o.peak)
	}
	return p
}

// Integrated is BS.1770's gated loudness in LUFS over the blocks of one
// song or of all of an album's songs, and false when there is none: too
// short a song, or silence.
func Integrated(blocks []float64) (float64, bool) {
	absolute := energyOf(absoluteGate)
	var sum float64
	var n int
	for _, b := range blocks {
		if b > absolute {
			sum += b
			n++
		}
	}
	if n == 0 {
		return 0, false
	}
	relative := energyOf(lufsOf(sum/float64(n)) + relativeGate)
	gate := math.Max(absolute, relative)
	sum, n = 0, 0
	for _, b := range blocks {
		if b > gate {
			sum += b
			n++
		}
	}
	if n == 0 {
		return 0, false
	}
	return lufsOf(sum / float64(n)), true
}

func lufsOf(energy float64) float64 { return -0.691 + 10*math.Log10(energy) }

func energyOf(lufs float64) float64 { return math.Pow(10, (lufs+0.691)/10) }

// Gain is the ReplayGain for a loudness, in dB.
func Gain(lufs float64) float64 { return ReferenceLUFS - lufs }
