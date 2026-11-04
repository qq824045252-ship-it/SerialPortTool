package app

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestContinuousPublishedCaptureRemainsStable(t *testing.T) {
	for _, mode := range []TriggerMode{TriggerNormal, TriggerAuto} {
		o, _ := NewOscilloscope(8)
		if err := o.ArmMode(mode, 0, RisingEdge, 0, 0, 1, 1); err != nil {
			t.Fatal(err)
		}
		base := time.Unix(100, 0)
		for i, v := range []float64{-1, 1, 2} {
			o.Add(OscilloscopeSample{Time: base.Add(time.Duration(i) * time.Second), Value: v})
		}
		o.Add(OscilloscopeSample{Time: base.Add(3 * time.Second), Value: -9})
		got := o.DisplayFrames()
		m, ok := o.DisplayMeasurements(0)
		model := &Model{Scope: o, ScopeChannel: "1", ScopePaused: true}
		model.cursor.A, model.cursor.B = "0", "2"
		model.scopeApplyCursor()
		if !strings.Contains(model.cursor.Result, "Δ值 = 3") || !strings.Contains(model.scopeGraphCursorText(base, base.Add(2*time.Second)), "ΔY 3") {
			t.Fatalf("mode %v: cursors disagree with displayed capture: %s", mode, model.cursor.Result)
		}
		if len(got) != 3 || got[0].Values[0] != -1 || got[2].Values[0] != 2 || !ok || m.Min != -1 || m.Max != 2 {
			t.Fatalf("mode %v: frames %v measurements %+v", mode, got, m)
		}
		if o.Frames()[len(o.Frames())-1].Values[0] != -9 {
			t.Fatal("acquisition did not advance")
		}
		o.Clear()
		if len(o.DisplayFrames()) != 0 {
			t.Fatal("clear retained display")
		}
	}
}

func TestContinuousHysteresisQualificationAcrossPostSamples(t *testing.T) {
	for _, edge := range []TriggerEdge{RisingEdge, FallingEdge} {
		for _, mode := range []TriggerMode{TriggerNormal, TriggerAuto} {
			for _, missing := range []bool{false, true} {
				o, _ := NewOscilloscope(10)
				if err := o.ArmMode(mode, 0, edge, 0, 1, 1, 2); err != nil {
					t.Fatal(err)
				}
				sign := 1.0
				if edge == FallingEdge {
					sign = -1
				}
				values := []float64{-2, 1, -2, -0.5}
				if missing {
					values[3] = math.NaN()
				}
				for _, v := range values {
					o.Add(OscilloscopeSample{Value: v * sign})
				}
				if !o.captureReady {
					t.Fatal("first capture missing")
				}
				o.Add(OscilloscopeSample{Value: sign})
				if (o.TriggerIndex() >= 0) == missing {
					t.Fatalf("edge %v mode %v missing %v: trigger index %d", edge, mode, missing, o.TriggerIndex())
				}
			}
		}
	}
}
