package app

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestScopeControllerChannelBounds(t *testing.T) {
	for _, tc := range []struct {
		channel string
		valid   bool
	}{
		{"1", true}, {"20", true}, {"0", false}, {"21", false}, {"-1", false}, {"abc", false},
	} {
		t.Run(tc.channel, func(t *testing.T) {
			m, _ := newTestModel(t)
			m.ScopeChannel = tc.channel
			m.ScopeArm()
			if m.Scope.Armed() != tc.valid {
				t.Fatalf("channel %s: armed=%v, message=%q", tc.channel, m.Scope.Armed(), m.ScopeMessage)
			}
			if tc.valid && !strings.Contains(m.ScopeMessage, fmt.Sprintf("通道 %s：", tc.channel)) {
				t.Fatalf("incorrect channel in message: %s", m.ScopeMessage)
			}
		})
	}
}

func TestScopeControllerWindowAndTiming(t *testing.T) {
	m, _ := newTestModel(t)
	base := time.Unix(100, 0)
	m.handleRXAt([]byte("a:1\n"), base)
	m.ScopeTogglePause()
	m.ScopeWindow = "2"
	m.ScopeApplyTiming()
	if len(m.Scope.Frames()) != 1 || !m.ScopePaused || !m.Scope.Paused() || m.ScopePlot.Window() != 2*time.Second {
		t.Fatal("window-only apply changed capture or pause state")
	}
	m.ScopeTiming, m.ScopeRate = "固定采样率", "4"
	m.ScopeApplyTiming()
	if len(m.Scope.Frames()) != 0 || m.ScopePaused || m.Scope.Paused() {
		t.Fatal("timing change did not reset capture")
	}
}

func TestScopeControllerOrderingAndResumeMapping(t *testing.T) {
	m, _ := newTestModel(t)
	base := time.Unix(100, 0)
	m.handleRXAt([]byte("a:-1,b:1\n"), base)
	m.handleRXAt([]byte("c:1\n"), base.Add(-time.Second))
	if len(m.Scope.Frames()) != 1 || len(m.scopeNames) != 2 {
		t.Fatal("out-of-order frame changed capture or mapping")
	}
	m.ScopePre, m.ScopePost = "1", "0"
	m.ScopeArm()
	m.handleRXAt([]byte("a:-1,b:1\n"), base)
	m.handleRXAt([]byte("a:1,b:2\n"), base.Add(12*time.Second))
	if !m.Scope.Triggered() || m.ScopePlot.Window() != 12*time.Second || m.ScopeWindow != "12" || m.ScopePauseLabel() != "继续" {
		t.Fatal("captured state or effective window is incorrect")
	}
	m.ScopeWindow = "1"
	m.ScopeApplyTiming()
	if !m.Scope.Triggered() || m.ScopePlot.Window() != 12*time.Second || m.ScopeWindow != "12" {
		t.Fatal("window apply lost captured span")
	}
	m.ScopeTogglePause()
	m.handleRXAt([]byte("b:3,a:4\n"), base.Add(13*time.Second))
	frames := m.Scope.Frames()
	if len(frames) != 1 || frames[0].Values[0] != 4 || frames[0].Values[1] != 3 || m.ScopePlot.Channel(0).Name() != "a" {
		t.Fatal("resume lost channel mapping")
	}
	m.ScopeReset()
	if len(m.scopeNames) != 0 || m.ScopePlot.Channel(0).Name() != "CH1" {
		t.Fatal("clear did not reset mapping")
	}
}
