package spectrum

import (
	"math"
	"testing"
)

func TestSpectrumQuantitativeWindows(t *testing.T) {
	const n = 1024
	for _, window := range []SpectrumWindow{WindowRectangular, WindowHann, WindowBlackmanHarris, WindowFlatTop} {
		t.Run(string(window), func(t *testing.T) {
			a, err := NewSpectrumAnalyzerWithOptions(n, 1024, SpectrumOptions{Window: window})
			if err != nil {
				t.Fatal(err)
			}
			x := make([]float64, n)
			for i := range x {
				x[i] = 2 + 3*math.Cos(2*math.Pi*100*float64(i)/n)
			}
			s, err := a.Analyze(x)
			if err != nil {
				t.Fatal(err)
			}
			near := func(name string, got, want, tol float64) {
				t.Helper()
				if math.Abs(got-want) > tol {
					t.Fatalf("%s: %g want %g", name, got, want)
				}
			}
			near("DC", s.Amplitudes[0], 2, 1e-10)
			near("peak", s.Amplitudes[100], 3, 1e-10)
			near("RMS", s.RMS[100], 3/math.Sqrt2, 1e-10)
			for i := range s.PSD {
				near("ASD squared", s.ASD[i]*s.ASD[i], s.PSD[i], 1e-12)
			}
			power, err := s.BandPower(0, 512)
			if err != nil {
				t.Fatal(err)
			}
			near("total power", power, 8.5, 1e-9)
			tone, err := s.BandPower(95, 105)
			if err != nil {
				t.Fatal(err)
			}
			near("tone power", tone, 4.5, 1e-9)
			p, err := s.Peak(90, 110)
			if err != nil || p.Bin != 100 {
				t.Fatalf("peak: %+v %v", p, err)
			}
			a, err = NewSpectrumAnalyzerWithOptions(n, 1024, SpectrumOptions{Window: window, RemoveDC: true})
			if err != nil {
				t.Fatal(err)
			}
			s, err = a.Analyze(x)
			if err != nil {
				t.Fatal(err)
			}
			near("removed DC", s.Amplitudes[0], 0, 1e-10)
		})
	}
}

func TestSpectrumEndpointPowerAndParseval(t *testing.T) {
	const n = 256
	a, _ := NewSpectrumAnalyzerWithOptions(n, 512, SpectrumOptions{Window: WindowRectangular})
	x := make([]float64, n)
	meanSquare := 0.0
	for i := range x {
		x[i] = 1.2 + 0.7*math.Cos(math.Pi*float64(i)) + 0.25*math.Sin(2*math.Pi*19*float64(i)/n)
		meanSquare += x[i] * x[i] / n
	}
	s, err := a.Analyze(x)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(s.RMS[0]-1.2) > 1e-12 || math.Abs(s.RMS[n/2]-0.7) > 1e-12 {
		t.Fatalf("endpoint RMS: %g %g", s.RMS[0], s.RMS[n/2])
	}
	p, err := s.BandPower(0, 256)
	if err != nil || math.Abs(p-meanSquare) > 1e-12 {
		t.Fatalf("Parseval %g want %g: %v", p, meanSquare, err)
	}
}

func TestSpectrumEdgeMirrorAndWarning(t *testing.T) {
	const n = 256
	// The coefficient at twice the tone bin determines the image contribution.
	cases := []struct {
		window SpectrumWindow
		bin    int
		ratio  float64
		warn   bool
	}{
		{WindowRectangular, 1, 0, false},
		{WindowHann, 1, 0, false},
		{WindowBlackmanHarris, 1, 0.14128 / (2 * 0.35875), true},
		{WindowBlackmanHarris, 2, 0, false},
		{WindowFlatTop, 1, 0.277263158 / (2 * 0.21557895), true},
		{WindowFlatTop, 2, 0.006947368 / (2 * 0.21557895), true},
		{WindowFlatTop, 3, 0, false},
	}
	for _, tc := range cases {
		t.Run(string(tc.window), func(t *testing.T) {
			a, err := NewSpectrumAnalyzerWithOptions(n, n, SpectrumOptions{Window: tc.window})
			if err != nil {
				t.Fatal(err)
			}
			for _, bin := range []int{tc.bin, n/2 - tc.bin} {
				warn, err := a.AmplitudeEdgeWarning(bin)
				if err != nil || warn != tc.warn {
					t.Fatalf("bin %d: warning %v, error %v", bin, warn, err)
				}
				for _, phase := range []float64{0, math.Pi / 2} {
					x := make([]float64, n)
					for i := range x {
						x[i] = math.Cos(2*math.Pi*float64(bin*i)/n + phase)
					}
					s, err := a.Analyze(x)
					if err != nil {
						t.Fatal(err)
					}
					want := math.Abs(1 + tc.ratio*math.Cos(2*phase))
					if math.Abs(s.Amplitudes[bin]-want) > 1e-10 {
						t.Fatalf("bin %d phase %g: amplitude %g want %g", bin, phase, s.Amplitudes[bin], want)
					}
				}
			}
			for _, bin := range []int{0, n / 2} {
				if warn, err := a.AmplitudeEdgeWarning(bin); err != nil || !warn {
					t.Fatalf("endpoint %d: warning %v, error %v", bin, warn, err)
				}
			}
		})
	}
	a, _ := NewSpectrumAnalyzer(4, 4)
	for _, bin := range []int{-1, 3} {
		if _, err := a.AmplitudeEdgeWarning(bin); err == nil {
			t.Fatalf("accepted bin %d", bin)
		}
	}
	var nilAnalyzer *SpectrumAnalyzer
	if _, err := nilAnalyzer.AmplitudeEdgeWarning(0); err == nil {
		t.Fatal("accepted nil analyzer")
	}
}

func TestSpectrumTHDAndValidation(t *testing.T) {
	const n = 1024
	for _, window := range []SpectrumWindow{WindowRectangular, WindowHann, WindowBlackmanHarris, WindowFlatTop} {
		a, _ := NewSpectrumAnalyzerWithOptions(n, n, SpectrumOptions{Window: window})
		x := make([]float64, n)
		for i := range x {
			v := 2 * math.Pi * 32 * float64(i) / n
			x[i] = 4*math.Sin(v) + 0.4*math.Sin(2*v) + 0.2*math.Sin(3*v)
		}
		s, err := a.Analyze(x)
		if err != nil {
			t.Fatal(err)
		}
		thd, err := s.THD(32, 3, 5)
		if err != nil || math.Abs(thd-math.Sqrt(0.0125)) > 1e-10 {
			t.Fatalf("%s THD %g: %v", window, thd, err)
		}
		for _, tc := range [][3]int{{0, 3, 1}, {32, 1, 1}, {32, 3, -1}, {32, 3, 16}, {200, 3, 1}} {
			if _, err := s.THD(tc[0], tc[1], tc[2]); err == nil {
				t.Fatalf("accepted THD %v", tc)
			}
		}
		for _, band := range [][2]float64{{-1, 1}, {2, 1}, {0, 513}, {math.NaN(), 1}, {0.1, 0.2}} {
			if _, err := s.BandPower(band[0], band[1]); err == nil {
				t.Fatalf("accepted band %v", band)
			}
			if _, err := s.Peak(band[0], band[1]); err == nil {
				t.Fatalf("accepted peak band %v", band)
			}
		}
	}
	if _, err := NewSpectrumAnalyzerWithOptions(8, 100, SpectrumOptions{Window: "bad"}); err == nil {
		t.Fatal("accepted unknown window")
	}
	if _, err := (Spectrum{}).THD(1, 2, 0); err == nil {
		t.Fatal("accepted empty spectrum")
	}
}

// TestInterpolatedPeakLogParabolaHann pins the log-parabola three-point
// estimator: a Hann-windowed tone 0.35 bins off the nearest bin center is
// recovered well inside 0.02 bin, which linear-amplitude interpolation misses.
func TestInterpolatedPeakLogParabolaHann(t *testing.T) {
	const n = 256
	const rate = 256.0
	const targetOffset = 0.35
	const bin = 20
	df := rate / n
	target := (bin + targetOffset) * df
	a, err := NewSpectrumAnalyzerWithOptions(n, rate, SpectrumOptions{Window: WindowHann})
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]float64, n)
	for i := range samples {
		samples[i] = math.Sin(2 * math.Pi * target * float64(i) / rate)
	}
	s, err := a.Analyze(samples)
	if err != nil {
		t.Fatal(err)
	}
	peak, estimate, err := s.InterpolatedPeak(0, rate/2)
	if err != nil {
		t.Fatal(err)
	}
	if peak.Bin != bin {
		t.Fatalf("peak bin = %d, want %d", peak.Bin, bin)
	}
	if errBins := math.Abs(estimate-target) / df; errBins >= 0.02 {
		t.Fatalf("log-parabola estimate %g Hz (%g bins off), want < 0.02 bin (target %g)", estimate, errBins, target)
	}
}

func TestSpectrumMeasurementRejectsFrequencyOverflow(t *testing.T) {
	step := math.MaxFloat64 * 0.75
	s := Spectrum{Frequencies: []float64{0, step, math.MaxFloat64}, PSD: []float64{1, 1, 1}, Amplitudes: []float64{1, 1, 1}}
	if _, err := s.Peak(0, step); err == nil {
		t.Error("Peak accepted overflowing frequency grid")
	}
	if _, err := s.BandPower(0, 0); err == nil {
		t.Error("BandPower accepted overflowing frequency grid")
	}
	if _, err := s.THD(1, 2, 0); err == nil {
		t.Error("THD accepted overflowing frequency grid")
	}
	if _, _, err := s.InterpolatedPeak(0, step); err == nil {
		t.Error("InterpolatedPeak accepted overflowing frequency grid")
	}
}
