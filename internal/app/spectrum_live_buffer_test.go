package app

import (
	"math"
	"testing"
	"time"
)

// Pausing freezes the retained selection samples and the live spectrum; a
// paused capture is exactly what 选区 analysis reads.
func TestSpectrumPauseFreezesCapture(t *testing.T) {
	m := New(nil, nil)
	m.spectrum.Size, m.spectrum.Rate = "8", "64"
	m.spectrumApply()
	feed := func(i int) {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8)}}, time.Now())
	}
	for i := 0; i < 8; i++ {
		feed(i)
	}
	m.SpectrumTogglePause()
	if !m.spectrum.paused {
		t.Fatal("pause did not take effect")
	}
	frozen := m.selection.Count()
	for i := 0; i < 16; i++ {
		feed(i)
	}
	if m.selection.Count() != frozen {
		t.Fatalf("paused capture changed: %d → %d", frozen, m.selection.Count())
	}
	m.spectrum.Start, m.spectrum.End = "0", "7"
	m.spectrumSelection()
	if len(m.spectrum.last.Frequencies) != 5 || math.Abs(m.spectrum.last.Amplitudes[1]-1) > 1e-9 {
		t.Fatalf("selection failed: %s %v", m.spectrum.Message, m.spectrum.last.Amplitudes)
	}
	m.SpectrumTogglePause()
	for i := 0; i < 8; i++ {
		feed(i)
	}
	if m.spectrum.paused || m.selection.Count() != 8 {
		t.Fatalf("resume did not restart capture: paused=%v count=%d", m.spectrum.paused, m.selection.Count())
	}
}
