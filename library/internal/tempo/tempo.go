// Package tempo measures a song's tempo in beats per minute: an onset
// envelope (spectral flux), its autocorrelation, then the period whose beat
// grid the onsets line up on best. The tempo half of connect's beat
// analysis (connect/core/beat_analysis.py), which the beatmix relies on,
// without a server's number to lean towards; its kick envelope and
// downbeats are left out, a tag needs neither.
package tempo

import (
	"math"
	"slices"
)

// Rate is the sample rate the audio is analysed at: all a kick drum needs.
const Rate = 11025

const (
	frameLen = 1024
	hop      = 64
	// The lags searched, as tempos; the result is folded into
	// [MinBPM, MaxBPM] afterwards.
	searchMin, searchMax = 60.0, 200.0
	phaseBins            = 128
)

// fps is envelope values per second. A variable, since its constant
// arithmetic would refuse the truncating conversions below.
var fps = float64(Rate) / hop

// MinBPM and MaxBPM bound what is reported. A tempo has no octave of its
// own (a song at 75 is also one at 150), so one range is picked, the one
// most taggers use, and every value is folded into it.
const (
	MinBPM = 70.0
	MaxBPM = 180.0
)

// Result is one measurement.
type Result struct {
	BPM float64
	// Confidence is 0 to 1: how sharply the onsets pile up on the beat
	// grid. Under ~0.2 there is hardly a beat (an ambient piece, speech).
	Confidence float64
	// Margin is how far the tempo's own score is ahead of the best related
	// tempo in range (relatedTempos); near 1 they are as likely.
	Margin float64
}

// relatedTempos are the ratios a tempo is mistaken for: the octaves, and
// the beat counted in thirds or in triplets (3:2, 4:3), as a shuffle or a
// triplet hi-hat suggests.
var relatedTempos = []float64{2, 0.5, 1.5, 2.0 / 3, 4.0 / 3, 0.75}

// Envelope is the onset strength of mono samples at Rate, one value per
// hop: how much the log spectrum rises from one frame to the next, minus
// its local mean, so a crescendo is not an onset.
func Envelope(samples []float32) []float64 {
	if len(samples) < 2*frameLen {
		return nil
	}
	window := make([]float64, frameLen)
	for i := range window {
		window[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(frameLen-1))
	}
	f := newFFT(frameLen)
	buf := make([]complex128, frameLen)
	bins := frameLen/2 + 1
	prev, cur := make([]float64, bins), make([]float64, bins)
	frames := (len(samples)-frameLen)/hop + 1
	env := make([]float64, 0, frames-1)
	for i := range frames {
		start := i * hop
		for j := range frameLen {
			buf[j] = complex(float64(samples[start+j])*window[j], 0)
		}
		f.transform(buf)
		var rise float64
		for k := range bins {
			re, im := real(buf[k]), imag(buf[k])
			cur[k] = math.Log1p(1000 * math.Sqrt(re*re+im*im))
			if i > 0 && cur[k] > prev[k] {
				rise += cur[k] - prev[k]
			}
		}
		if i > 0 {
			env = append(env, rise)
		}
		prev, cur = cur, prev
	}
	return normalise(env)
}

func normalise(env []float64) []float64 {
	width := max(1, int(0.5*fps))
	// A centred moving average, as numpy's convolve(mode="same") gives it:
	// the window cut off at both ends, still divided by its full width.
	prefix := make([]float64, len(env)+1)
	for i, v := range env {
		prefix[i+1] = prefix[i] + v
	}
	out := make([]float64, len(env))
	left := (width - 1) / 2
	var sum, sumSq float64
	for i, v := range env {
		lo := max(0, i-(width-1-left))
		hi := min(len(env), i+left+1)
		local := (prefix[hi] - prefix[lo]) / float64(width)
		out[i] = math.Max(v-local, 0)
		sum += out[i]
		sumSq += out[i] * out[i]
	}
	n := float64(len(out))
	if n == 0 {
		return out
	}
	mean := sum / n
	std := math.Sqrt(math.Max(sumSq/n-mean*mean, 0))
	if std > 0 {
		for i := range out {
			out[i] /= std
		}
	}
	return out
}

// A song is given no tempo rather than a doubtful one: with less
// confidence than this, or a related tempo nearly as likely. Chosen on
// ~630 songs of 16 genres against essentia's values and checked on
// another ~630: 4 in 5 songs get a tempo, ~97% of them essentia's
// (docs/plans/own-library.md, "Phase 2 so far").
const (
	minConfidence = 0.3
	minMargin     = 1.1
)

// Measure finds the tempo of mono samples at Rate; false when there is no
// beat to find (too short, silent) or no tempo to be sure of.
func Measure(samples []float32) (Result, bool) {
	return FromEnvelope(Envelope(samples))
}

// FromEnvelope finds the tempo of an onset envelope, as Measure does.
func FromEnvelope(env []float64) (Result, bool) {
	if float64(len(env)) < 8*fps {
		return Result{}, false
	}
	coarse, weightedAt, ok := coarsePeriod(env)
	if !ok {
		return Result{}, false
	}
	// Then the period, within 2% of it, whose grid the onsets pile up on
	// most sharply: the autocorrelation's peak is broad.
	best, bestSharp := coarse, 0.0
	for i := range 161 {
		p := coarse * (0.98 + 0.04*float64(i)/160)
		if s := sharpness(fold(env, p)); s > bestSharp {
			best, bestSharp = p, s
		}
	}
	bpm := 60 * fps / best
	for bpm < MinBPM {
		bpm *= 2
	}
	for bpm > MaxBPM {
		bpm /= 2
	}
	own := weightedAt(bpm)
	alt := math.Inf(-1)
	for _, r := range relatedTempos {
		if b := bpm * r; b >= MinBPM && b <= MaxBPM {
			alt = math.Max(alt, weightedAt(b))
		}
	}
	// Nothing related in range, or nothing related with a beat at all:
	// no rival. Whether there is a beat at all is the confidence's
	// question, below.
	margin := math.Inf(1)
	if alt > 0 {
		margin = own / alt
	}
	confidence := math.Min(math.Max((bestSharp-1.5)/2.5, 0), 1)
	// A few onsets fold sharply onto almost any period, so sharpness
	// alone can be sure of a beat that is not there: a real one is played
	// on most of its beats. And where the two halves of the song put the
	// beat a third of one apart, the onsets fall on a triplet grid and the
	// tempo is likely 3:2 off.
	if beatCoverage(env, best) < minCoverage || isTripletShift(halvesShift(env, best)) {
		confidence = 0
	}
	r := Result{BPM: bpm, Confidence: confidence, Margin: margin}
	return r, r.Confidence >= minConfidence && r.Margin >= minMargin
}

// The share of a grid's beats with an onset on them.
const minCoverage = 0.25

// isTripletShift tells a shift between the halves (in beats, 0 to 0.5)
// that puts them a third of a beat apart. Half a beat is not one: on
// ~1,260 real songs that is the offbeat taking over in one half (the
// snare on 2 and 4), with the tempo right nearly every time, while the
// wrong tempi sat within 0.02 of a third.
func isTripletShift(shift float64) bool {
	return math.IsInf(shift, 1) || math.Abs(shift-1.0/3) < 0.03
}

// peakBin is where a fold's peak is.
func peakBin(hist []float64) int {
	best := 0
	for i, v := range hist {
		if v > hist[best] {
			best = i
		}
	}
	return best
}

// beatCoverage is the share of the beats of a period's grid with an onset
// stronger than the envelope's mean within two hops of them.
func beatCoverage(env []float64, period float64) float64 {
	var mean float64
	for _, v := range env {
		mean += v
	}
	mean /= float64(len(env))
	phase := (float64(peakBin(fold(env, period))) + 0.5) / phaseBins * period
	var beats, played int
	for at := phase; at < float64(len(env)); at += period {
		beats++
		c := int(at)
		for i := max(0, c-2); i <= min(len(env)-1, c+2); i++ {
			if env[i] > mean {
				played++
				break
			}
		}
	}
	if beats == 0 {
		return 0
	}
	return float64(played) / float64(beats)
}

// halvesShift is how far apart, in beats (0 to 0.5), the two halves of
// the onsets put the beat; infinite when the song is too short to tell.
// Halved by onset strength, not time, so a song half of which is an
// ambient tail is not checked against a half with no beat.
func halvesShift(env []float64, period float64) float64 {
	var total float64
	for _, v := range env {
		total += v
	}
	half, sum := 0, 0.0
	for i, v := range env {
		sum += v
		if sum >= total/2 {
			half = i
			break
		}
	}
	half = min(max(half, int(4*period)), len(env)-int(4*period))
	if half <= 0 || half >= len(env) {
		return math.Inf(1)
	}
	first := peakBin(fold(env[:half], period))
	// The second half's phase counts from its own start; shift it back.
	shift := int(math.Round(math.Mod(float64(half), period) / period * phaseBins))
	second := (peakBin(fold(env[half:], period)) + shift) % phaseBins
	bins := abs(first - second)
	bins = min(bins, phaseBins-bins)
	return float64(bins) / phaseBins
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// coarsePeriod is the beat period in hops from the envelope's
// autocorrelation, each lag scored with its multiples (a real period
// repeats at 2x and 3x too) and weighted gently towards 120 BPM.
func coarsePeriod(env []float64) (float64, func(bpm float64) float64, bool) {
	n := len(env)
	var mean float64
	for _, v := range env {
		mean += v
	}
	mean /= float64(n)
	x := make([]float64, n)
	for i, v := range env {
		x[i] = v - mean
	}
	ac := func(lag int) float64 {
		var s float64
		for i := lag; i < n; i++ {
			s += x[i] * x[i-lag]
		}
		return s
	}
	zero := ac(0)
	if zero <= 0 {
		return 0, nil, false
	}
	minLag, maxLag := int(fps*60/searchMax), int(fps*60/searchMin)
	if maxLag*3 >= n {
		maxLag = (n - 1) / 3
	}
	if maxLag < minLag {
		return 0, nil, false
	}
	cache := map[int]float64{}
	acn := func(lag int) float64 {
		lag = min(lag, n-1)
		if v, ok := cache[lag]; ok {
			return v
		}
		v := ac(lag) / zero
		cache[lag] = v
		return v
	}
	lags := make([]int, 0, maxLag-minLag+1)
	score := make([]float64, 0, cap(lags))
	for lag := minLag; lag <= maxLag; lag++ {
		lags = append(lags, lag)
		score = append(score, acn(lag)+0.5*acn(2*lag)+0.33*acn(3*lag))
	}
	weighted := make([]float64, len(lags))
	for i, lag := range lags {
		bpm := 60 * fps / float64(lag)
		prior := math.Exp(-0.5 * math.Pow(math.Log2(bpm/120), 2))
		weighted[i] = score[i] * (0.2 + prior)
	}
	best := 0
	for i, w := range weighted {
		if w > weighted[best] {
			best = i
		}
	}
	lag := float64(lags[best])
	if best > 0 && best < len(lags)-1 {
		a, b, c := score[best-1], score[best], score[best+1]
		if d := a - 2*b + c; d != 0 {
			lag += 0.5 * (a - c) / d
		}
	}
	// The best weighted score within 1.5% of a tempo.
	weightedAt := func(bpm float64) float64 {
		at := 60 * fps / bpm
		w := math.Inf(-1)
		for i, l := range lags {
			if math.Abs(float64(l)-at) <= 0.015*at+0.5 {
				w = math.Max(w, weighted[i])
			}
		}
		return w
	}
	return lag, weightedAt, true
}

// fold sums the envelope by its phase against a period in hops, smoothed
// over neighbouring bins so a peak split across two counts whole.
func fold(env []float64, period float64) []float64 {
	var hist [phaseBins]float64
	for t, v := range env {
		ph := math.Mod(float64(t)/period, 1)
		b := min(int(ph*phaseBins), phaseBins-1)
		hist[b] += v
	}
	out := make([]float64, phaseBins)
	for i := range out {
		out[i] = (hist[(i+phaseBins-1)%phaseBins] + hist[i] + hist[(i+1)%phaseBins]) / 3
	}
	return out
}

// sharpness is a fold's peak against its mean.
func sharpness(hist []float64) float64 {
	var sum float64
	for _, v := range hist {
		sum += v
	}
	if sum <= 0 {
		return 0
	}
	return slices.Max(hist) / (sum / float64(len(hist)))
}
