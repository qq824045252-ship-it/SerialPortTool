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
			frames := make([]ScopeFrame, 256)
			for i := range frames {
				frames[i] = ScopeFrame{Time: time.Unix(0, 0).Add(time.Duration(i) * s.interval), Values: []float64{math.Sin(2 * math.Pi * tc.frequency * float64(i) / 500)}}
			}
			m.spectrumAnalyze(frames, false)
			if tc.unresolved {
				for _, text := range []string{s.Message, s.Measurement} {
					if !strings.Contains(text, "无可靠谱峰") || strings.Contains(text, "插值") {
						t.Fatalf("misleading result: %s", text)
					}
				}
				if !strings.Contains(s.Message, "0.512 秒") || !strings.Contains(s.Message, "1.95312 Hz") || !strings.Contains(s.Message, "不可分辨") {
					t.Fatal(s.Message)
				}
			} else if !strings.Contains(s.Message, "最高谱峰频点 19.5312 Hz") || !strings.Contains(s.Measurement, "频带峰值") || !strings.Contains(s.Measurement, "三点插值") {
				t.Fatalf("resolved tone rejected: %s; %s", s.Message, s.Measurement)
			}
		})
	}
}
