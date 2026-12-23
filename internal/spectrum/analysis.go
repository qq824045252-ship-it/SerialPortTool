package spectrum

import (
	"errors"
	"math"
	"math/cmplx"
)

// Spectrum contains one-sided spectra of a real frame. Amplitudes are FFT bin
// magnitudes normalized by window coherent gain and doubled at interior bins;
// RMS divides these interior values by sqrt(2), but leaves DC and Nyquist
// unchanged. These are not necessarily the actual peak or RMS of a tone:
// off-bin leakage, other signals, mean removal, and overlap of the positive and
// negative frequency window responses can bias them, including for bin-centered
// tones near DC and Nyquist. PSD has units input²/Hz and ASD input/sqrt(Hz).
// Each slice is independent of subsequent analyses. An individual bin is not
// generally the total power of a windowed or off-bin tone.
type Spectrum struct {
	Frequencies []float64
	Amplitudes  []float64
	RMS         []float64
	PSD         []float64
	ASD         []float64
}

type SpectrumWindow string

const (
	WindowRectangular    SpectrumWindow = "rectangular"
	WindowHann           SpectrumWindow = "hann"
	WindowBlackmanHarris SpectrumWindow = "blackman-harris"
	WindowFlatTop        SpectrumWindow = "flat-top"
)

// SpectrumOptions chooses a periodic window and whether to subtract the
// unweighted frame mean before windowing.
type SpectrumOptions struct {
	Window   SpectrumWindow
	RemoveDC bool
}

// SpectrumAnalyzer precomputes window coefficients for equal-length frames.
// It can be reused concurrently; Analyze does not modify its input or analyzer.
type SpectrumAnalyzer struct {
	size         int
	sampleRate   float64
	window       []float64
	windowSum    float64
	windowEnergy float64
	removeDC     bool
	windowOrder  int
}

// NextFrameSize returns the smallest radix-2 frame size, at least four, that
// can hold size samples. The analyzer is radix-2, so callers round an arbitrary
// requested point count up instead of rejecting it or implementing a slower
// arbitrary-length FFT.
func NextFrameSize(size int) int {
	frame := 4
	for frame < size {
		frame <<= 1
	}
	return frame
}

// Size returns the FFT frame size the analyzer was built for.
func (a *SpectrumAnalyzer) Size() int { return a.size }

// SampleRate returns the sample rate in Hz the analyzer was built for.
func (a *SpectrumAnalyzer) SampleRate() float64 { return a.sampleRate }

// RemoveDC reports whether the analyzer subtracts the frame mean before windowing.
func (a *SpectrumAnalyzer) RemoveDC() bool { return a.removeDC }

// NewSpectrumAnalyzer preserves the original periodic Hann, mean-removed API.
func NewSpectrumAnalyzer(size int, sampleRate float64) (*SpectrumAnalyzer, error) {
	return NewSpectrumAnalyzerWithOptions(size, sampleRate, SpectrumOptions{Window: WindowHann, RemoveDC: true})
}

// NewSpectrumAnalyzerWithOptions creates an analyzer for a power-of-two frame
// of at least four samples and a finite positive sample rate. Windows are
// periodic (denominator N); the flat-top coefficients are the five-term
// amplitude-calibrated flat-top window.
func NewSpectrumAnalyzerWithOptions(size int, sampleRate float64, options SpectrumOptions) (*SpectrumAnalyzer, error) {
	if size < 4 || size&(size-1) != 0 {
		return nil, errors.New("spectrum frame size must be a power of two and at least 4")
	}
	if math.IsNaN(sampleRate) || math.IsInf(sampleRate, 0) || sampleRate <= 0 {
		return nil, errors.New("spectrum sample rate must be finite and positive")
	}
	window, windowSum, windowEnergy, windowOrder, err := spectrumWindowCoefficients(options.Window, size)
	if err != nil {
		return nil, err
	}
	return &SpectrumAnalyzer{
		size: size, sampleRate: sampleRate, window: window,
		windowSum: windowSum, windowEnergy: windowEnergy,
		removeDC: options.RemoveDC, windowOrder: windowOrder,
	}, nil
}

// spectrumWindowCoefficients builds the periodic window of length size and
// returns its coefficients, coherent sum, energy and cosine-term order.
func spectrumWindowCoefficients(window SpectrumWindow, size int) ([]float64, float64, float64, int, error) {
	windowOrder := 0
	switch window {
	case WindowRectangular, WindowHann, WindowBlackmanHarris, WindowFlatTop:
	default:
		return nil, 0, 0, 0, errors.New("unknown spectrum window")
	}
	switch window {
	case WindowHann:
		windowOrder = 1
	case WindowBlackmanHarris:
		windowOrder = 3
	case WindowFlatTop:
		windowOrder = 4
	}
	coeffs := make([]float64, size)
	var sum, energy float64
	for i := range coeffs {
		x := 2 * math.Pi * float64(i) / float64(size)
		var w float64
		switch window {
		case WindowRectangular:
			w = 1
		case WindowHann:
			w = 0.5 - 0.5*math.Cos(x)
		case WindowBlackmanHarris:
			w = 0.35875 - 0.48829*math.Cos(x) + 0.14128*math.Cos(2*x) - 0.01168*math.Cos(3*x)
		case WindowFlatTop:
			w = 0.21557895 - 0.41663158*math.Cos(x) + 0.277263158*math.Cos(2*x) - 0.083578947*math.Cos(3*x) + 0.006947368*math.Cos(4*x)
		}
		coeffs[i] = w
		sum += w
		energy += w * w
	}
	return coeffs, sum, energy, windowOrder, nil
}

// AmplitudeEdgeWarning reports whether a bin lies at an endpoint or where a
// bin-centered real tone's positive and negative frequency window responses
// overlap. For these periodic cosine-sum windows, the window DFT has support
// through windowOrder bins, so overlap occurs when twice the distance to DC or
// Nyquist is at most that order. Endpoints are flagged because they use different
// scaling and have no independently observable sinusoidal quadrature.
//
// This is a UI warning criterion, not an accuracy guarantee: off-bin tones,
// nearby components, and mean removal can cause errors outside the flagged
// bins. A flagged bin need not be wrong for every signal or phase. Invalid bins
// and a nil analyzer return an error.
func (a *SpectrumAnalyzer) AmplitudeEdgeWarning(bin int) (bool, error) {
	if a == nil || bin < 0 || bin > a.size/2 {
		return false, errors.New("invalid spectrum bin")
	}
	distance := bin
	if other := a.size/2 - bin; other < distance {
		distance = other
	}
	return distance <= a.windowOrder/2, nil
}

// Analyze applies the selected preprocessing and returns normalized one-sided
// spectra. PSD integrates over bins with spacing sampleRate/N to the windowed
// mean-square divided by the mean-square window gain (not coherent gain).
func (a *SpectrumAnalyzer) Analyze(samples []float64) (Spectrum, error) {
	if a == nil || len(samples) != a.size {
		return Spectrum{}, errors.New("spectrum frame length does not match analyzer")
	}
	mean := 0.0
	for _, x := range samples {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return Spectrum{}, errors.New("spectrum samples must be finite")
		}
		if a.removeDC {
			mean += x / float64(a.size)
		}
	}
	if math.IsInf(mean, 0) || math.IsNaN(mean) {
		return Spectrum{}, errors.New("spectrum mean overflow")
	}
	data := make([]complex128, a.size)
	for i, x := range samples {
		v := (x - mean) * a.window[i]
		if math.IsInf(v, 0) || math.IsNaN(v) {
			return Spectrum{}, errors.New("spectrum window overflow")
		}
		data[i] = complex(v, 0)
	}
	fftSpectrum(data)
	return spectrumFromFFT(data, a.sampleRate, a.windowSum, a.windowEnergy)
}

// AnalyzeZeroPadded analyzes samples after zero-padding the frame to paddedSize.
// The sample count len(samples) is the frame length N for DC removal, windowing
// and normalization: the mean is taken over the original samples only, the
// periodic window and its coherent sum/energy have length N, and only the first
// N bins receive windowed samples. The padded region stays exact zero, so zero
// padding only interpolates the spectrum without adding a DC step or changing
// amplitude/power normalization.
func AnalyzeZeroPadded(samples []float64, paddedSize int, sampleRate float64, options SpectrumOptions) (Spectrum, error) {
	n := len(samples)
	if n < 4 {
		return Spectrum{}, errors.New("spectrum samples must contain at least four values")
	}
	if paddedSize < n || (paddedSize&(paddedSize-1)) != 0 {
		return Spectrum{}, errors.New("spectrum zero-padded size must be a power of two at least the sample count")
	}
	if math.IsNaN(sampleRate) || math.IsInf(sampleRate, 0) || sampleRate <= 0 {
		return Spectrum{}, errors.New("spectrum sample rate must be finite and positive")
	}
	window, windowSum, windowEnergy, _, err := spectrumWindowCoefficients(options.Window, n)
	if err != nil {
		return Spectrum{}, err
	}
	mean := 0.0
	for _, x := range samples {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return Spectrum{}, errors.New("spectrum samples must be finite")
		}
		if options.RemoveDC {
			mean += x / float64(n)
		}
	}
	if math.IsInf(mean, 0) || math.IsNaN(mean) {
		return Spectrum{}, errors.New("spectrum mean overflow")
	}
	data := make([]complex128, paddedSize)
	for i, x := range samples {
		v := (x - mean) * window[i]
		if math.IsInf(v, 0) || math.IsNaN(v) {
			return Spectrum{}, errors.New("spectrum window overflow")
		}
		data[i] = complex(v, 0)
	}
	fftSpectrum(data)
	return spectrumFromFFT(data, sampleRate, windowSum, windowEnergy)
}

// spectrumFromFFT builds the one-sided normalized spectra from a forward FFT.
// fftSize is len(data), while windowSum and windowEnergy belong to the original
// N-point window used for amplitude and PSD/ASD normalization.
func spectrumFromFFT(data []complex128, sampleRate, windowSum, windowEnergy float64) (Spectrum, error) {
	size := len(data)
	bins := size/2 + 1
	// Two blocks avoid an oversized allocator size class for large frames.
	// Limit each slice's capacity so append cannot overwrite another output.
	first := make([]float64, 3*bins)
	second := make([]float64, 2*bins)
	result := Spectrum{
		Frequencies: first[0:bins:bins],
		Amplitudes:  first[bins : 2*bins : 2*bins],
		RMS:         first[2*bins : 3*bins : 3*bins],
		PSD:         second[0:bins:bins],
		ASD:         second[bins : 2*bins : 2*bins],
	}
	for k := 0; k < bins; k++ {
		result.Frequencies[k] = (float64(k) / float64(size)) * sampleRate
		magnitude := cmplx.Abs(data[k])
		factor := 1.0
		if k != 0 && k != size/2 {
			factor = 2
		}
		amplitude := magnitude / windowSum * factor
		rms := amplitude
		if factor == 2 {
			rms /= math.Sqrt2
		}
		// Divide before squaring to avoid overflowing |FFT|² unnecessarily.
		densityAmplitude := (magnitude / math.Sqrt(windowEnergy)) / math.Sqrt(sampleRate) * math.Sqrt(factor)
		psd := densityAmplitude * densityAmplitude
		if math.IsInf(amplitude, 0) || math.IsNaN(amplitude) || math.IsInf(psd, 0) || math.IsNaN(psd) {
			return Spectrum{}, errors.New("spectrum FFT overflow")
		}
		result.Amplitudes[k] = amplitude
		result.RMS[k] = rms
		result.PSD[k] = psd
		result.ASD[k] = math.Sqrt(psd)
	}
	return result, nil
}

// fftSpectrum computes an in-place radix-2 forward FFT.
func fftSpectrum(data []complex128) {
	n := len(data)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			data[i], data[j] = data[j], data[i]
		}
	}
	for length := 2; ; length <<= 1 {
		step := cmplx.Exp(complex(0, -2*math.Pi/float64(length)))
		for start := 0; start < n; start += length {
			w := complex(1, 0)
			for j := 0; j < length/2; j++ {
				u, v := data[start+j], w*data[start+j+length/2]
				data[start+j], data[start+j+length/2] = u+v, u-v
				w *= step
			}
		}
		if length == n {
			break
		}
	}
}
