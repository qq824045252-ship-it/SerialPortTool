package app

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/recording"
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

func TestRecordingSnapshotsPathAndReplayClearsSelection(t *testing.T) {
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
	m.spectrum.Size, m.spectrum.Rate = "8", "100"
	m.spectrumApply()
	m.SpectrumTogglePause()
	if err := m.ReplayRecording(path, m.recordingReplaySample); err != nil {
		t.Fatal(err)
	}
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	if m.spectrum.paused || len(m.selection.Frames()) != 1 {
		t.Fatalf("replay state: paused=%v frames=%d message=%s", m.spectrum.paused, len(m.selection.Frames()), m.RecordingMessage())
	}
}

func TestShutdownFlushesSchemaGrowth(t *testing.T) {
	m, _ := recordingTestModel()
	path := filepath.Join(t.TempDir(), "growth")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	m.recordingReceive(TelemetryPacket{Names: []string{"a"}, Values: []float64{1}}, time.Now())
	m.recordingReceive(TelemetryPacket{Names: []string{"a", "b"}, Values: []float64{2, 3}}, time.Now())
	if err := m.Shutdown(); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	r, err := recording.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if len(r.Metadata.Channels) != 2 {
		t.Fatalf("channels: %+v", r.Metadata.Channels)
	}
	for i := 0; i < 2; i++ {
		if _, err := r.Next(); err != nil {
			t.Fatalf("sample %d: %v", i, err)
		}
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("end: %v", err)
	}
}
