package app

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestSpectrumSelectionWholeAndWindowed(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Overlap, s.Window, s.RemoveDC = "16", "64", "50", "矩形", false
	m.ScopeTiming, m.ScopeRate = "固定采样率", s.Rate
	m.ScopeApplyTiming()
	m.spectrumApply()
	for i := 0; i < 24; i++ {
		v := 0.0
		if i < 8 {
			v = math.Sin(2 * math.Pi * float64(i) / 8)
		}
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{v}}, time.Now())
	}
	m.ScopeTogglePause()
	s.Start, s.End, s.SelectionMode = "0", "15", "选区整体频谱"
	m.spectrumSelection()
	if s.Mode != "频谱" || len(s.history) != 0 || !strings.Contains(s.Message, "选区整体频谱") || s.last.Amplitudes[2] < 0.4 {
		t.Fatalf("whole selection: mode=%s history=%d message=%s spectrum=%v", s.Mode, len(s.history), s.Message, s.last.Amplitudes)
	}
	s.End = "23"
	m.spectrumSelection()
	if !strings.Contains(s.Message, "恰好包含 16") {
		t.Fatalf("length restriction: %s", s.Message)
	}
	s.SelectionMode = "分窗时频"
	m.spectrumSelection()
	if s.Mode != "时频图" || len(s.history) != 2 || !strings.Contains(s.Message, "分窗时频") || s.last.Amplitudes[2] > 1e-10 {
		t.Fatalf("windowed: mode=%s history=%d message=%s spectrum=%v", s.Mode, len(s.history), s.Message, s.last.Amplitudes)
	}
}
