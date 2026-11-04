package app

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/servi/SerialPortTool/internal/recording"
)

func TestShutdownWaitsForWriter(t *testing.T) {
	for _, stopping := range []bool{false, true} {
		t.Run(map[bool]string{false: "active", true: "stopping"}[stopping], func(t *testing.T) {
			m, _ := recordingTestModel()
			r := &recordingRun{queue: make(chan recording.Sample), done: make(chan struct{}), channels: []recording.Channel{{Name: "a"}}}
			if stopping {
				m.recording.closing = r
			} else {
				m.recording.active = r
			}
			completed := make(chan error, 1)
			go func() { completed <- m.Shutdown() }()
			select {
			case <-completed:
				t.Fatal("shutdown returned before writer finished")
			case <-time.After(30 * time.Millisecond):
			}
			expected := errors.New("delayed sync failure")
			r.result = expected
			close(r.done)
			select {
			case err := <-completed:
				if !errors.Is(err, expected) {
					t.Fatalf("shutdown error: %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("shutdown blocked")
			}
		})
	}
}

func TestRecordingSnapshotsPathAndReplayResetsScope(t *testing.T) {
	m, updates := recordingTestModel()
	path := filepath.Join(t.TempDir(), "original")
	other := filepath.Join(t.TempDir(), "changed")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	m.recording.Path = other
	m.recordingReceive(TelemetryPacket{Names: []string{"a"}, Values: []float64{1}}, time.Now())
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Fatalf("changed path exists: %v", err)
	}
	if err := m.Scope.ArmMode(TriggerSingle, 0, RisingEdge, 100, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	m.Scope.SetPaused(true)
	m.ScopePaused = true
	if err := m.ReplayRecording(path, m.recordingReplaySample); err != nil {
		t.Fatal(err)
	}
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	if m.Scope.Armed() || m.Scope.Paused() || m.ScopePaused || len(m.Scope.Frames()) != 1 {
		t.Fatalf("scope replay state: armed=%v paused=%v frames=%d message=%s", m.Scope.Armed(), m.Scope.Paused(), len(m.Scope.Frames()), m.RecordingMessage())
	}
}

func TestShutdownPreservesFailedRecording(t *testing.T) {
	m, _ := recordingTestModel()
	path := filepath.Join(t.TempDir(), "incomplete")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	m.recordingReceive(TelemetryPacket{Names: []string{"a"}, Values: []float64{1}}, time.Now())
	m.recordingReceive(TelemetryPacket{Names: []string{"b"}, Values: []float64{2}}, time.Now())
	err := m.Shutdown()
	if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "schema changed") {
		t.Fatalf("shutdown error: %v", err)
	}
	r, err := recording.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for err == nil {
		_, err = r.Next()
	}
	if !errors.Is(err, recording.ErrIncomplete) || errors.Is(err, io.EOF) {
		t.Fatalf("expected incomplete: %v", err)
	}
}
