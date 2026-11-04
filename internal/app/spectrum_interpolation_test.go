package app

import (
	"math"
	"testing"
)

func TestInterpolatedSpectrumPeak(t *testing.T) {
	const n = 256
	const target = 20.3
	analyzer, err := NewSpectrumAnalyzer(n, n)
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]float64, n)
	for i := range samples {
		samples[i] = math.Sin(2 * math.Pi * target * float64(i) / n)
	}
	spectrum, err := analyzer.Analyze(samples)
	if err != nil {
		t.Fatal(err)
	}
	peak, estimate, err := spectrum.InterpolatedPeak(0, n/2)
	if err != nil {
		t.Fatal(err)
	}
	if peak.Bin != 20 || math.Abs(estimate-target) >= math.Abs(peak.Frequency-target) || math.Abs(estimate-target) > 0.08 {
		t.Fatalf("bin=%v estimate=%v", peak, estimate)
	}
	if _, _, err := spectrum.InterpolatedPeak(20, 20); err == nil {
		t.Fatal("accepted band without neighbors")
	}
}

func TestInterpolatedSpectrumPeakEdges(t *testing.T) {
	for _, amplitudes := range [][]float64{{1, 0, 0, 0, 0}, {0, 1, 0, 0, 0}, {0, 0, 0, 1, 0}, {0, 0, 0, 0, 1}, {0, 0, 0, 0, 0}, {0, 0, 1, 1, 0}} {
		s := Spectrum{Frequencies: []float64{0, 1, 2, 3, 4}, Amplitudes: amplitudes, PSD: make([]float64, 5)}
		if _, _, err := s.InterpolatedPeak(0, 4); err == nil {
			t.Fatalf("accepted %v", amplitudes)
		}
	}
}
