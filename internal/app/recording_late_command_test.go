package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/recording"
)

func TestReplayRejectsCommandBeforeCompletionCallback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty")
	w, err := recording.Start(path, recording.Metadata{Channels: []recording.Channel{{Name: "x"}}, TimeBase: "host"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	m, updates := recordingTestModel()
	if err := m.ReplayRecording(path, func(recording.Metadata, recording.Sample) {}); err != nil {
		t.Fatal(err)
	}
	var complete func()
	select {
	case complete = <-updates:
	case <-time.After(5 * time.Second):
		t.Fatal("completion not queued")
	}
	if err := m.ReplaySeek(0); err == nil {
		t.Fatal("accepted command after worker exited")
	}
	complete()
	if m.recording.replay != nil {
		t.Fatal("replay did not finish")
	}
}
