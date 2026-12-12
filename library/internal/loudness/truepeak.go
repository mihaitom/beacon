package loudness

import "math"

// oversampling is how many times a rate is oversampled to find the peaks
// between samples: up to 384 kHz, as libebur128 does.
func oversampling(rate int) int {
	switch {
	case rate < 96000:
		return 4
	case rate < 192000:
		return 2
	default:
		return 1
	}
}

// oversampler interpolates one channel by a whole factor with a windowed
// sinc and keeps the largest absolute value it produces. The filter is
// libebur128's (49 taps, Hann window), so peaks compare with what rsgain
// and foobar2000 write.
type oversampler struct {
	factor int
	// phases[f][d] is the coefficient the sample d steps back contributes
	// to the f-th interpolated value.
	phases [][]float64
	// The last len(phases[0]) samples, twice over, so the newest of them
	// are always one slice, oldest first, without wrapping around.
	ring []float64
	pos  int
	peak float64
	// No interpolated value can exceed gain times the largest sample in
	// the window; while every sample in it is below peak/gain, there is
	// nothing to compute. quiet counts those samples, newest first. Much
	// of a song is well below its peak: twice as fast on real songs.
	gain  float64
	quiet int
}

const interpolationTaps = 49

func newOversampler(factor int) *oversampler {
	o := &oversampler{factor: factor}
	if factor == 1 {
		return o
	}
	n := (interpolationTaps + factor - 1) / factor
	o.phases = make([][]float64, factor)
	for f := range o.phases {
		o.phases[f] = make([]float64, n)
	}
	for j := range interpolationTaps {
		m := float64(j) - float64(interpolationTaps-1)/2
		c := 1.0
		if math.Abs(m) > 1e-9 {
			x := m * math.Pi / float64(factor)
			c = math.Sin(x) / x
		}
		c *= 0.5 * (1 - math.Cos(2*math.Pi*float64(j)/float64(interpolationTaps-1)))
		// Stored oldest first, to run along the ring in order.
		o.phases[j%factor][n-1-j/factor] = c
	}
	for _, phase := range o.phases {
		var sum float64
		for _, c := range phase {
			sum += math.Abs(c)
		}
		o.gain = math.Max(o.gain, sum)
	}
	o.ring = make([]float64, 2*n)
	return o
}

func (o *oversampler) feed(x float64) {
	if o.factor == 1 {
		o.peak = math.Max(o.peak, math.Abs(x))
		return
	}
	n := len(o.phases[0])
	o.ring[o.pos] = x
	o.ring[o.pos+n] = x
	o.pos++
	if o.pos == n {
		o.pos = 0
	}
	if math.Abs(x)*o.gain <= o.peak {
		o.quiet++
		if o.quiet >= n {
			return
		}
	} else {
		o.quiet = 0
	}
	window := o.ring[o.pos : o.pos+n]
	for _, phase := range o.phases {
		var acc float64
		for d, c := range phase {
			acc += window[d] * c
		}
		if acc > o.peak {
			o.peak = acc
		} else if -acc > o.peak {
			o.peak = -acc
		}
	}
}
