package app

import (
	"testing"
	"time"
)

func TestScopeTriggerModePauseAndRearm(t *testing.T) {
	m := New(nil, nil)
	m.ScopeMode, m.ScopePre, m.ScopePost = "正常", "1", "1"
	m.ScopeArm()
	if m.Scope.mode != TriggerNormal || !m.Scope.Armed() {
		t.Fatal("normal mode not armed")
	}
	m.ScopeTogglePause()
	m.ScopeTogglePause()
	if m.Scope.mode != TriggerNormal || !m.Scope.Armed() {
		t.Fatal("resume lost trigger mode")
	}
	for i, value := range []float64{-1, 1, 2} {
		m.scopeReceive(TelemetryPacket{Names: []string{"signal"}, Values: []float64{value}}, time.Unix(int64(i+1), 0))
	}
	if !m.Scope.captureReady || m.Scope.Triggered() {
		t.Fatal("normal capture did not rearm")
	}
	m.ScopeMode = "单次"
	m.ScopeArm()
	if m.Scope.mode != TriggerSingle || !m.Scope.Armed() || len(m.Scope.Frames()) != 0 {
		t.Fatal("switch did not reset capture")
	}
	m.ScopeReset()
	if m.Scope.Armed() || len(m.Scope.Frames()) != 0 {
		t.Fatal("reset did not stop trigger")
	}
}
