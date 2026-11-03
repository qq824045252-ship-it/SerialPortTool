package app

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func TestScopeIntegrationChannelIdentityAndMissing(t *testing.T) {
	m, _ := newTestModel(t)
	m.HandleRX([]byte("temp:1,pressure:10\npressure:20,te"))
	if got := len(m.Scope.Frames()); got != 1 {
		t.Fatalf("incomplete line produced %d frames", got)
	}
	m.HandleRX([]byte("mp:2\npressure:30\ntemp:4,pressure:\n{\"pressure\":50,\"temp\":5}\n"))
	frames := m.Scope.Frames()
	want := [][2]float64{{1, 10}, {2, 20}, {math.NaN(), 30}, {4, math.NaN()}, {5, 50}}
	if len(frames) != len(want) {
		t.Fatalf("got %d frames, want %d", len(frames), len(want))
	}
	for i, pair := range want {
		for channel, value := range pair {
			got := frames[i].Values[channel]
			if !(got == value || math.IsNaN(got) && math.IsNaN(value)) {
				t.Errorf("frame %d channel %d = %v, want %v", i, channel, got, value)
			}
		}
	}
	if m.ScopePlot.Channel(0).Name() != "temp" || m.ScopePlot.Channel(1).Name() != "pressure" {
		t.Fatalf("scope channel names changed: %q, %q", m.ScopePlot.Channel(0).Name(), m.ScopePlot.Channel(1).Name())
	}
}

func TestScopeIntegrationTiming(t *testing.T) {
	m, _ := newTestModel(t)
	base := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	m.handleRXAt([]byte("1\n2\n"), base)
	m.handleRXAt([]byte("3\n"), base.Add(3*time.Second))
	frames := m.Scope.Frames()
	for i, want := range []time.Time{base, base, base.Add(3 * time.Second)} {
		if !frames[i].Time.Equal(want) {
			t.Errorf("receive time frame %d = %v, want %v", i, frames[i].Time, want)
		}
	}
	m.ScopeTiming, m.ScopeRate, m.ScopeWindow = "固定采样率", "4", "2"
	before := time.Now()
	m.ScopeApplyTiming()
	after := time.Now()
	if m.ScopePlot.Window() != 2*time.Second || len(m.Scope.Frames()) != 0 {
		t.Fatal("applying fixed timing did not reset capture and set window")
	}
	m.handleRXAt([]byte("4\n5\n6\n"), base)
	frames = m.Scope.Frames()
	if len(frames) != 3 {
		t.Fatalf("fixed timing captured %d frames", len(frames))
	}
	if frames[0].Time.Before(before) || frames[0].Time.After(after) {
		t.Errorf("fixed timing epoch %v outside apply interval", frames[0].Time)
	}
	for i := 1; i < len(frames); i++ {
		if got := frames[i].Time.Sub(frames[i-1].Time); got != 250*time.Millisecond {
			t.Errorf("fixed interval %d = %v", i, got)
		}
	}
}

func TestScopeIntegrationTriggerCapture(t *testing.T) {
	m, _ := newTestModel(t)
	m.ScopeChannel, m.ScopeLevel, m.ScopeEdge = "2", "0", "上升沿"
	m.ScopePre, m.ScopePost = "2499", "2500"
	m.ScopeArm()
	if !m.Scope.Armed() {
		t.Fatalf("arming failed: %s", m.ScopeMessage)
	}
	m.HandleRX([]byte("a:100,b:-2\nb:-1,a:101\na:102,b:1\n"))
	if !m.Scope.Armed() || m.Scope.Triggered() || m.Scope.TriggerIndex() != 2 {
		t.Fatalf("crossing state: armed=%v triggered=%v index=%d", m.Scope.Armed(), m.Scope.Triggered(), m.Scope.TriggerIndex())
	}
	var input strings.Builder
	for i := 0; i < 2500; i++ {
		fmt.Fprintf(&input, "a:%d,b:%d\n", 103+i, 2+i)
	}
	m.HandleRX([]byte(input.String()))
	frames := m.Scope.Frames()
	if !m.Scope.Triggered() || m.Scope.Armed() || len(frames) != 2503 || m.Scope.TriggerIndex() != 2 {
		t.Fatalf("capture state: triggered=%v armed=%v frames=%d index=%d", m.Scope.Triggered(), m.Scope.Armed(), len(frames), m.Scope.TriggerIndex())
	}
	if frames[0].Values[1] != -2 || frames[2].Values[1] != 1 || frames[len(frames)-1].Values[1] != 2501 {
		t.Fatal("capture lost pre-trigger, crossing, or post-trigger samples")
	}
	m.HandleRX([]byte("a:9999,b:9999\n"))
	if got := m.Scope.Frames(); len(got) != len(frames) || got[len(got)-1].Values[1] != 2501 {
		t.Fatal("completed trigger capture did not freeze")
	}
}

func TestScopeIntegrationIndependentPause(t *testing.T) {
	m, _ := newTestModel(t)
	m.HandleRX([]byte("1\n"))
	m.ChartPaused = true
	m.HandleRX([]byte("2\n"))
	if m.Chart.Samples() != 1 || len(m.Scope.Frames()) != 2 {
		t.Fatal("chart pause also stopped scope or failed to stop chart")
	}
	m.ChartPaused = false
	m.ScopeTogglePause()
	m.HandleRX([]byte("3\n"))
	if m.Chart.Samples() != 2 || len(m.Scope.Frames()) != 2 || !strings.Contains(m.Term.Text(), "3\n") {
		t.Fatal("scope pause affected chart or terminal, or failed to pause scope")
	}
	m.ScopeTogglePause()
	m.HandleRX([]byte("4\n"))
	frames := m.Scope.Frames()
	if m.Chart.Samples() != 3 || len(frames) != 3 || frames[2].Values[0] != 4 {
		t.Fatal("scope did not resume independently")
	}
}
