package app

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestSpectrumUnresolvedLowFrequency(t *testing.T) {
	for _, tc := range []struct {
		name       string
		frequency  float64
		unresolved bool
	}{
		{"virtual low frequency", 0.127, true},
		{"resolved tone", 19.53125, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(nil, nil)
			s := &m.spectrum
			s.Size, s.Rate, s.Interpolate = "256", "500", true
			m.spectrumApply()
			frames := make([]selectionCaptureFrame, 256)
			for i := range frames {
				frames[i] = selectionCaptureFrame{Time: time.Unix(0, 0).Add(time.Duration(i) * s.interval), Value: math.Sin(2 * math.Pi * tc.frequency * float64(i) / 500)}
			}
			m.spectrumAnalyze(frames, false)
			if tc.unresolved {
				// A strong first-bin peak is still measured; the unresolved low
				// frequency is a caveat on the reading, not a refusal to report it.
				if !strings.Contains(s.Measurement, "频带峰值") || strings.Contains(s.Measurement, "三点插值") {
					t.Fatalf("misleading result: %s", s.Measurement)
				}
				if !strings.Contains(s.Measurement, "不可分辨") || !strings.Contains(s.Measurement, "选区") {
					t.Fatal(s.Measurement)
				}
			} else if !strings.Contains(s.Measurement, "频带峰值 19.5312 Hz") || !strings.Contains(s.Measurement, "三点插值") {
				t.Fatalf("resolved tone rejected: %s; %s", s.Message, s.Measurement)
			}
		})
	}
}
