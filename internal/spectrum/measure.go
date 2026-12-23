package spectrum

import (
	"errors"
	"math"
)

// SpectrumPeak describes the largest calibrated peak-amplitude bin in a range.
// Frequency is the bin center; interpolation is reported separately.
type SpectrumPeak struct {
	Bin                  int
	Frequency, Amplitude float64
}

func (s Spectrum) validateMeasurement() error {
	n := len(s.Frequencies)
	if n < 3 || len(s.PSD) != n || len(s.Amplitudes) != n {
		return errors.New("incomplete spectrum")
	}
	step := s.Frequencies[1]
	if math.IsNaN(step) || math.IsInf(step, 0) || step <= 0 || s.Frequencies[0] != 0 {
		return errors.New("invalid spectrum frequencies")
	}
	for i := 0; i < n; i++ {
		f, p, a := s.Frequencies[i], s.PSD[i], s.Amplitudes[i]
		expected := float64(i) * step
		if math.IsInf(expected, 0) || math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f-expected) > 1e-10*math.Max(expected, step) || math.IsNaN(p) || math.IsInf(p, 0) || p < 0 || math.IsNaN(a) || math.IsInf(a, 0) || a < 0 {
			return errors.New("invalid spectrum values")
		}
	}
	return nil
}

// BandPower sums PSD*binWidth over inclusive bin centers in [lowHz, highHz].
// It returns mean square in input units², not watts unless the input is already
// calibrated accordingly. End bins are counted fully, including DC and Nyquist.
// A windowed result is window-energy normalized; isolate the entire main lobe
// to measure a tone. Overlapping signals and leakage cannot be separated here.
func (s Spectrum) BandPower(lowHz, highHz float64) (float64, error) {
	if err := s.validateMeasurement(); err != nil {
		return 0, err
	}
	if math.IsNaN(lowHz) || math.IsNaN(highHz) || math.IsInf(lowHz, 0) || math.IsInf(highHz, 0) || lowHz < 0 || highHz < lowHz || highHz > s.Frequencies[len(s.Frequencies)-1] {
		return 0, errors.New("invalid frequency band")
	}
	sum := 0.0
	found := false
	step := s.Frequencies[1]
	for i, f := range s.Frequencies {
		if f >= lowHz && f <= highHz {
			sum += s.PSD[i] * step
			found = true
		}
	}
	if !found || math.IsInf(sum, 0) || math.IsNaN(sum) {
		return 0, errors.New("empty or overflowing frequency band")
	}
	return sum, nil
}

// Peak finds the largest peak-amplitude bin in the inclusive frequency band.
// Ties choose the lowest frequency. DC and Nyquist are eligible when included.
func (s Spectrum) Peak(lowHz, highHz float64) (SpectrumPeak, error) {
	if err := s.validateMeasurement(); err != nil {
		return SpectrumPeak{}, err
	}
	if math.IsNaN(lowHz) || math.IsNaN(highHz) || math.IsInf(lowHz, 0) || math.IsInf(highHz, 0) || lowHz < 0 || highHz < lowHz || highHz > s.Frequencies[len(s.Frequencies)-1] {
		return SpectrumPeak{}, errors.New("invalid frequency band")
	}
	peak := SpectrumPeak{Bin: -1}
	for i, f := range s.Frequencies {
		if f >= lowHz && f <= highHz && (peak.Bin < 0 || s.Amplitudes[i] > peak.Amplitude) {
			peak = SpectrumPeak{Bin: i, Frequency: f, Amplitude: s.Amplitudes[i]}
		}
	}
	if peak.Bin < 0 {
		return SpectrumPeak{}, errors.New("empty frequency band")
	}
	return peak, nil
}

// InterpolatedPeak estimates a peak frequency with a three-point parabola. When
// all three bins are strictly positive it fits log(amplitude), which is the
// exact shape near the top of a Hann or Blackman-Harris main lobe; otherwise it
// falls back to a linear-amplitude parabola. It requires a strict interior
// maximum with both neighbors inside the requested band and keeps the bin
// amplitude unchanged; noise, nearby tones and window shape can bias the
// estimate.
func (s Spectrum) InterpolatedPeak(lowHz, highHz float64) (SpectrumPeak, float64, error) {
	peak, err := s.Peak(lowHz, highHz)
	if err != nil {
		return peak, 0, err
	}
	k := peak.Bin
	if k <= 1 || k >= len(s.Amplitudes)-2 || s.Frequencies[k-1] < lowHz || s.Frequencies[k+1] > highHz {
		return peak, 0, errors.New("峰值靠近 DC、Nyquist 或频带边界")
	}
	left, center, right := s.Amplitudes[k-1]/peak.Amplitude, 1.0, s.Amplitudes[k+1]/peak.Amplitude
	if peak.Amplitude == 0 || left >= center || right >= center {
		return peak, 0, errors.New("峰值为零或不具备严格局部最大值")
	}
	var offset float64
	if left > 0 && right > 0 {
		lL, lC, lR := math.Log(left), math.Log(center), math.Log(right)
		denom := lL - 2*lC + lR
		if denom >= -1e-12 {
			return peak, 0, errors.New("峰值过于平坦")
		}
		offset = 0.5 * (lL - lR) / denom
	} else {
		denom := left - 2*center + right
		if denom >= -1e-12 {
			return peak, 0, errors.New("峰值过于平坦")
		}
		offset = 0.5 * (left - right) / denom
	}
	frequency := peak.Frequency + offset*s.Frequencies[1]
	if math.IsNaN(frequency) || math.IsInf(frequency, 0) || math.Abs(offset) > 0.5 {
		return peak, 0, errors.New("插值结果无效")
	}
	return peak, frequency, nil
}

// THD computes sqrt(sum harmonic powers / fundamental power), as a ratio, not
// percent or dB. The caller supplies a bin-centered fundamental, maximum
// harmonic order (>=2), and half-width in bins for each tone's PSD integration.
// Bands must be disjoint, exclude DC and fit entirely below or at Nyquist;
// harmonics above Nyquist are rejected rather than treated as aliased tones.
// Choose widths to capture window leakage; noise in these bands is included.
func (s Spectrum) THD(fundamentalBin, maxOrder, halfWidth int) (float64, error) {
	if err := s.validateMeasurement(); err != nil {
		return 0, err
	}
	last := len(s.PSD) - 1
	if fundamentalBin <= 0 || maxOrder < 2 || halfWidth < 0 || halfWidth >= fundamentalBin || fundamentalBin > last/maxOrder || halfWidth > last-maxOrder*fundamentalBin || halfWidth >= fundamentalBin-halfWidth {
		return 0, errors.New("invalid or overlapping harmonic bands")
	}
	power := func(center int) float64 {
		total := 0.0
		for k := center - halfWidth; k <= center+halfWidth; k++ {
			total += s.PSD[k] * s.Frequencies[1]
		}
		return total
	}
	base := power(fundamentalBin)
	sum := 0.0
	for h := 2; h <= maxOrder; h++ {
		sum += power(h * fundamentalBin)
	}
	if base <= 0 || math.IsInf(base, 0) || math.IsInf(sum, 0) || math.IsNaN(sum) {
		return 0, errors.New("invalid harmonic power")
	}
	result := math.Sqrt(sum / base)
	if math.IsInf(result, 0) || math.IsNaN(result) {
		return 0, errors.New("THD overflow")
	}
	return result, nil
}
