package app

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestSpectrumPeakEdgeWarnings(t *testing.T) {
	for _, tc := range []struct {
		name, window string
		bin          int
		warn         bool
	}{
		{"dc", "矩形", 0, true}, {"nyquist", "矩形", 16, true},
		{"wide window near edge", "Flat-top", 1, true}, {"interior", "Hann", 8, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(nil, nil)
			s := &m.spectrum
			s.Size, s.Rate, s.Window, s.RemoveDC = "32", "64", tc.window, false
			m.spectrumApply()
			frames := make([]selectionCaptureFrame, 32)
			for i := range frames {
				frames[i] = selectionCaptureFrame{Time: time.Unix(0, 0).Add(time.Duration(i) * s.interval), Value: math.Cos(2 * math.Pi * float64(tc.bin*i) / 32)}
			}
			m.spectrumAnalyze(frames, false)
			// The edge caveat belongs to the measured band peak, so it is part of
			// the measurement line and not the acquisition status line.
			if got := strings.Contains(s.Measurement, "幅度可能有偏差"); got != tc.warn {
				t.Errorf("warning = %v, want %v: %s", got, tc.warn, s.Measurement)
			}
		})
	}
}

func TestSpectrumBandPeakWarningUsesSelectedBin(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Window, s.RemoveDC = "32", "64", "矩形", false
	m.spectrumApply()
	frames := make([]selectionCaptureFrame, 32)
	for i := range frames {
		frames[i] = selectionCaptureFrame{Time: time.Unix(0, 0).Add(time.Duration(i) * s.interval), Value: 2 + math.Cos(2*math.Pi*8*float64(i)/32)}
	}
	m.spectrumAnalyze(frames, false)
	if !strings.Contains(s.Measurement, "幅度可能有偏差") {
		t.Fatalf("DC peak warning missing: %s", s.Measurement)
	}
	s.BandLow, s.BandHigh = "14", "18"
	m.spectrumMeasure()
	if strings.Contains(s.Measurement, "幅度可能有偏差") || !strings.Contains(s.Measurement, "频带峰值 16 Hz") {
		t.Fatalf("warning must follow the band peak: %s", s.Measurement)
	}
}
