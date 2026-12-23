package spectrum

import (
	"errors"
	"math"
)

const (
	// decimatorCutoff is the anti-alias low-pass cutoff as a fraction of the
	// input sample rate: fc = decimatorCutoff / factor. It leaves a small
	// transition band below the decimated Nyquist before the stop band starts.
	decimatorCutoff = 0.45
	// The order scales with the factor so the transition band stays narrow in
	// input samples, with a hard cap to bound per-sample work and state.
	decimatorTapsPerFactor = 16
	decimatorMaxTaps       = 257
	// maxDecimationFactor bounds integer overflow in interval multiplication and
	// per-sample work for absurdly small requested spans.
	maxDecimationFactor = 1 << 20
)

// DecimationPlan returns the integer decimation factor and the actual effective
// bandwidth for a requested span. spanHz <= 0 or >= sampleRate/2 means full
// bandwidth and passes through (factor 1). Otherwise M = floor(sampleRate /
// (2*spanHz)), at least one; the actual bandwidth is (sampleRate/M)/2, which
// may differ from the requested value when the requested span does not divide
// sampleRate/2.
func DecimationPlan(sampleRate, spanHz float64) (factor int, effectiveBandwidth float64) {
	if math.IsNaN(sampleRate) || math.IsInf(sampleRate, 0) || sampleRate <= 0 {
		return 1, 0
	}
	full := sampleRate / 2
	if math.IsNaN(spanHz) || math.IsInf(spanHz, 0) || spanHz <= 0 || spanHz >= full {
		return 1, full
	}
	// The tiny epsilon makes a synced-back effective bandwidth round-trip to
	// the same factor despite binary floating-point representation.
	ratio := sampleRate / (2 * spanHz)
	factor = int(math.Floor(ratio + 1e-6))
	if factor < 1 {
		factor = 1
	}
	if factor > maxDecimationFactor {
		factor = maxDecimationFactor
	}
	return factor, sampleRate / float64(factor) / 2
}

// Decimator is a per-channel FIR anti-alias low-pass filter followed by integer
// downsampling. It is deliberately stateful: callers Push every input sample,
// and read Output when a downsampled sample is due (every Factor inputs). The
// filter is a windowed-sinc low-pass with its DC gain normalized to one.
type Decimator struct {
	factor  int
	taps    []float64
	history []float64
	write   int
	count   int
	last    float64
}

// NewDecimator creates an independent anti-alias decimator for one channel.
// A factor of one is a passthrough.
func NewDecimator(factor int) (*Decimator, error) {
	if factor < 1 {
		return nil, errors.New("decimation factor must be at least one")
	}
	d := &Decimator{factor: factor}
	if factor == 1 {
		return d, nil
	}
	taps := factor*decimatorTapsPerFactor + 1
	if taps > decimatorMaxTaps {
		taps = decimatorMaxTaps
	}
	if taps%2 == 0 {
		taps--
	}
	if taps < 3 {
		taps = 3
	}
	d.taps = decimatorTaps(taps, factor)
	d.history = make([]float64, taps)
	return d, nil
}

// decimatorTaps builds an odd-length, linear-phase windowed-sinc low-pass.
// Its cutoff is 0.45 / factor cycles per input sample; the Blackman-Harris
// window gives a deep stop band, and the taps are normalized to DC gain one.
func decimatorTaps(n, factor int) []float64 {
	fc := decimatorCutoff / float64(factor)
	center := float64(n-1) / 2
	taps := make([]float64, n)
	sum := 0.0
	for i := range taps {
		x := float64(i) - center
		sinc := 2 * fc
		if math.Abs(x) > 1e-12 {
			sinc = math.Sin(2*math.Pi*fc*x) / (math.Pi * x)
		}
		t := 2 * math.Pi * float64(i) / float64(n-1)
		w := 0.35875 - 0.48829*math.Cos(t) + 0.14128*math.Cos(2*t) - 0.01168*math.Cos(3*t)
		taps[i] = sinc * w
		sum += taps[i]
	}
	if sum != 0 && !math.IsNaN(sum) && !math.IsInf(sum, 0) {
		for i := range taps {
			taps[i] /= sum
		}
	}
	return taps
}

// Factor returns the integer decimation factor.
func (d *Decimator) Factor() int {
	if d == nil {
		return 1
	}
	return d.factor
}

// Reset clears filter history and phase while keeping the coefficients.
func (d *Decimator) Reset() {
	if d == nil {
		return
	}
	for i := range d.history {
		d.history[i] = 0
	}
	d.write, d.count, d.last = 0, 0, 0
}

// Push feeds one raw input sample into the filter history.
func (d *Decimator) Push(x float64) {
	if d == nil {
		return
	}
	d.last = x
	if d.factor <= 1 {
		return
	}
	d.write++
	if d.write >= len(d.history) {
		d.write = 0
	}
	d.history[d.write] = x
}

// Output returns the filtered value at the current history state. Callers use
// it only when a decimated sample is due, after Push ran on every raw input.
func (d *Decimator) Output() float64 {
	if d == nil || d.factor <= 1 {
		if d == nil {
			return 0
		}
		return d.last
	}
	sum := 0.0
	idx := d.write
	n := len(d.taps)
	for k := 0; k < n; k++ {
		sum += d.taps[k] * d.history[idx]
		idx--
		if idx < 0 {
			idx = n - 1
		}
	}
	return sum
}

// Process feeds one input sample and reports whether a downsampled output is
// due. It is the standalone form of Push plus Output for callers filtering one
// channel at a time.
func (d *Decimator) Process(x float64) (float64, bool) {
	if d == nil {
		return 0, false
	}
	d.Push(x)
	if d.factor <= 1 {
		return d.last, true
	}
	d.count++
	if d.count < d.factor {
		return 0, false
	}
	d.count = 0
	return d.Output(), true
}
