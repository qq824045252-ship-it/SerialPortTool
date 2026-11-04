package app

import (
	"math"
	"testing"
	"time"
)

func TestSpectrumContinuesWhileScopeFrozen(t *testing.T) {
	for _, triggered := range []bool{false, true} {
		t.Run(map[bool]string{false: "paused", true: "single"}[triggered], func(t *testing.T) {
			m := New(nil, nil)
			m.spectrum.Size, m.spectrum.Rate = "8", "64"
			m.spectrumApply()
			feed := func(i int) {
				m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8)}}, time.Now())
			}
			if triggered {
				m.ScopeChannel, m.ScopeLevel, m.ScopeEdge = "1", "0", "上升沿"
				m.ScopePre, m.ScopePost = "1", "0"
				m.ScopeArm()
				feed(-1)
				feed(1)
				if !m.Scope.Triggered() {
					t.Fatal("single trigger did not freeze")
				}
			} else {
				for i := 0; i < 8; i++ {
					feed(i)
				}
				m.ScopeTogglePause()
			}
			frozen := m.Scope.Frames()
			for i := 0; i < 16; i++ {
				feed(i)
			}
			if len(m.Scope.Frames()) != len(frozen) {
				t.Fatal("frozen scope changed")
			}
			if len(m.spectrum.history) < 2 || math.Abs(m.spectrum.last.Amplitudes[1]-1) > 1e-9 {
				t.Fatalf("spectrum stopped: %v", m.spectrum.last.Amplitudes)
			}
			if !triggered {
				m.spectrum.Start, m.spectrum.End = "0", "7"
				m.spectrumSelection()
				if math.Abs(m.spectrum.last.Amplitudes[1]-1) > 1e-9 {
					t.Fatal("selection no longer analyzes frozen scope")
				}
			}
		})
	}
}
