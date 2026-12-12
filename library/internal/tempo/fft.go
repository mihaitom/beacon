package tempo

import (
	"math"
	"math/cmplx"
)

// fft is an in-place radix-2 FFT for one fixed power-of-two size, with its
// twiddles and bit reversal worked out once.
type fft struct {
	n        int
	twiddles []complex128
	reversed []int
}

func newFFT(n int) *fft {
	f := &fft{n: n, twiddles: make([]complex128, n/2), reversed: make([]int, n)}
	for i := range f.twiddles {
		f.twiddles[i] = cmplx.Exp(complex(0, -2*math.Pi*float64(i)/float64(n)))
	}
	bits := 0
	for 1<<bits < n {
		bits++
	}
	for i := range f.reversed {
		r := 0
		for b := range bits {
			if i&(1<<b) != 0 {
				r |= 1 << (bits - 1 - b)
			}
		}
		f.reversed[i] = r
	}
	return f
}

func (f *fft) transform(x []complex128) {
	for i, r := range f.reversed {
		if i < r {
			x[i], x[r] = x[r], x[i]
		}
	}
	for size := 2; size <= f.n; size <<= 1 {
		half, step := size/2, f.n/size
		for start := 0; start < f.n; start += size {
			for k := range half {
				t := f.twiddles[k*step] * x[start+k+half]
				x[start+k+half] = x[start+k] - t
				x[start+k] += t
			}
		}
	}
}
