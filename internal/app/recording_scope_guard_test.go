package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/servi/SerialPortTool/internal/recording"
)

func TestReplayRejectsScopePauseAndTriggerWithoutLosingSamples(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture")
	w, err := recording.Start(path, recording.Metadata{Channels: []recording.Channel{{Name: "x"}}, TimeBase: "host"}, 16)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		v := float64(i)
		if err := w.Append(recording.Sample{Time: time.Unix(int64(i+1), 0), Values: []*float64{&v}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	m, updates := recordingTestModel()
	if err := m.ReplayRecording(path, m.recordingReplaySample); err != nil {
		t.Fatal(err)
	}
	m.ScopeTogglePause()
	if m.ScopePaused || m.Scope.Paused() || !strings.Contains(m.ScopeMessage, "回放期间") {
		t.Fatalf("scope pause was not rejected: %s", m.ScopeMessage)
	}
	m.ScopeArm()
	if m.Scope.Armed() || !strings.Contains(m.ScopeMessage, "回放期间") {
		t.Fatalf("scope trigger was not rejected: %s", m.ScopeMessage)
	}
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	frames := m.Scope.Frames()
	if len(frames) != 5 {
		t.Fatalf("replayed %d scope frames, want 5", len(frames))
	}
	for i, frame := range frames {
		if frame.Values[0] != float64(i) {
			t.Fatalf("frame %d value %v", i, frame.Values[0])
		}
	}
	m.ScopeTogglePause()
	if !m.Scope.Paused() {
		t.Fatal("scope pause rejected after replay completed")
	}
}
