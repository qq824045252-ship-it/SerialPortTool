package app

import (
	"strings"
	"testing"
	"time"
)

func TestScopeWindowCapacityValidation(t *testing.T) {
	m, _ := newTestModel(t)
	m.ScopeTiming, m.ScopeRate, m.ScopeWindow = "固定采样率", "500", "30"
	m.ScopeApplyTiming()
	if m.Scope.interval != 2*time.Millisecond || m.ScopePlot.Window() != 30*time.Second {
		t.Fatalf("boundary rejected: %s", m.ScopeMessage)
	}
	m.ScopeWindow = "100"
	m.ScopeApplyTiming()
	if m.ScopePlot.Window() != 30*time.Second || !strings.Contains(m.ScopeMessage, "30s") {
		t.Fatalf("invalid window applied or limit missing: %s", m.ScopeMessage)
	}
	m.ScopeRate, m.ScopeWindow = "1000", "30"
	m.ScopeApplyTiming()
	if m.Scope.interval != 2*time.Millisecond || m.ScopePlot.Window() != 30*time.Second {
		t.Fatal("invalid rate/window combination changed applied settings")
	}
	m.ScopeReset()
	if m.ScopePlot.Window() != 30*time.Second {
		t.Fatal("reset applied pending window")
	}
	if !m.scopeLimitWindow(time.Millisecond) || m.ScopePlot.Window() != 15*time.Second || m.ScopeWindow != "15" {
		t.Fatal("rate change did not clamp applied window")
	}
}

func TestScopeThirtySecondCapacityAndWindowMeasurements(t *testing.T) {
	o, err := NewOscilloscope(scopeFrameCapacity)
	if err != nil {
		t.Fatal(err)
	}
	origin := time.Unix(1, 0)
	for i := 0; i <= 16000; i++ {
		value := 1.0
		if i == 1500 {
			value = 100
		}
		o.Add(OscilloscopeSample{Time: origin.Add(time.Duration(i) * 2 * time.Millisecond), Value: value})
	}
	frames := o.Frames()
	if len(frames) != 15001 || frames[len(frames)-1].Time.Sub(frames[0].Time) != 30*time.Second {
		t.Fatalf("retained %d frames over %v", len(frames), frames[len(frames)-1].Time.Sub(frames[0].Time))
	}
	all, ok := o.DisplayWindowMeasurements(0, 30*time.Second)
	if !ok || all.Count != 15001 || all.Max != 100 {
		t.Fatalf("30-second measurements: %+v, %v", all, ok)
	}
	short, ok := o.DisplayWindowMeasurements(0, 10*time.Second)
	if !ok || short.Count != 5001 || short.Max != 1 {
		t.Fatalf("10-second measurements: %+v, %v", short, ok)
	}
}
