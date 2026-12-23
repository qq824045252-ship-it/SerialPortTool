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
	m.spectrumApply()
	for i := 0; i < 24; i++ {
		v := 0.0
		if i < 8 {
			v = math.Sin(2 * math.Pi * float64(i) / 8)
		}
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{v}}, time.Now())
	}
	m.SpectrumTogglePause()
	s.Start, s.End, s.SelectionMode = "0", "15", "选区整体频谱"
	m.spectrumSelection()
	if s.Mode != "频谱" || len(s.history) != 0 || !strings.Contains(s.Message, "选区整体频谱") || s.last.Amplitudes[2] < 0.4 {
		t.Fatalf("whole selection: mode=%s history=%d message=%s spectrum=%v", s.Mode, len(s.history), s.Message, s.last.Amplitudes)
	}
	s.End = "23"
	m.spectrumSelection()
	// Zero padding normalizes by the original 24-sample window, not the 32-point
	// FFT, so one sine cycle over 24 samples coherently reads 8/24 = 1/3.
	if s.lastAnalyzer == nil || s.lastAnalyzer.Size() != 32 || s.lastPadded != 8 || len(s.last.Amplitudes) != 17 || math.Abs(s.last.Amplitudes[4]-1.0/3) > 1e-6 || !strings.Contains(s.Message, "零填充") {
		t.Fatalf("padded whole selection: analyzer=%v padded=%d spectrum=%v message=%s", s.lastAnalyzer, s.lastPadded, s.last.Amplitudes, s.Message)
	}
	s.SelectionMode = "分窗时频"
	m.spectrumSelection()
	if s.Mode != "时频图" || len(s.history) != 2 || !s.historyRaw || !strings.Contains(s.Message, "分窗时频") || s.last.Amplitudes[2] > 1e-10 {
		t.Fatalf("windowed: mode=%s history=%d raw=%v message=%s spectrum=%v", s.Mode, len(s.history), s.historyRaw, s.Message, s.last.Amplitudes)
	}
	if math.Abs(s.history[0][2]-0.5) > 1e-9 || s.history[1][2] > 1e-10 {
		t.Fatalf("selected history is not the raw spectrum of each window: %v", s.history)
	}
}
