package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecordingRejectsAllReceptionPausePaths(t *testing.T) {
	m, updates := recordingTestModel()
	m.SetPause(true)
	if err := m.RecordingStart(filepath.Join(t.TempDir(), "paused")); err == nil {
		t.Fatal("recording started while paused")
	}
	m.SetPause(false)
	if err := m.RecordingStart(filepath.Join(t.TempDir(), "capture")); err != nil {
		t.Fatal(err)
	}
	m.SetPause(true)
	if m.Paused || m.Session.Paused() || !strings.Contains(m.RecordingMessage(), "无法暂停") {
		t.Fatal("model pause was not rejected visibly")
	}
	m.Session.Pause()
	if m.Session.Paused() || m.Session.SetPause(true) || m.Session.TogglePause() {
		t.Fatal("direct pause bypassed recording guard")
	}
	m.recordingReceive(TelemetryPacket{Names: []string{"a"}, Values: []float64{1}}, time.Now())
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })
	if !m.Session.SetPause(true) {
		t.Fatal("pause remained blocked after recording")
	}
}

func TestRecordingFailureShutdownDoesNotRequireUpdater(t *testing.T) {
	m, _ := recordingTestModel()
	// The missing parent forces writer creation to fail; an updater which never
	// returns models a UI thread already waiting in Shutdown.
	m.Updater = func(func()) { select {} }
	if err := m.RecordingStart(filepath.Join(t.TempDir(), "missing", "capture")); err != nil {
		t.Fatal(err)
	}
	m.recordingReceive(TelemetryPacket{Names: []string{"a"}, Values: []float64{1}}, time.Now())
	done := make(chan error, 1)
	go func() { done <- m.Shutdown() }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected creation failure")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown blocked on updater")
	}
}
