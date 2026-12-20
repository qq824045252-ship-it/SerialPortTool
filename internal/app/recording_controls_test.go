package app

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/recording"
)

func TestReplayWorkerControls(t *testing.T) {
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
	var got []float64
	if err := m.ReplayRecording(path, func(_ recording.Metadata, s recording.Sample) { got = append(got, *s.Values[0]) }); err != nil {
		t.Fatal(err)
	}
	// Wait for a delivery to be queued, then invalidate it before executing it.
	var first func()
	select {
	case first = <-updates:
	case <-time.After(5 * time.Second):
		t.Fatal("no delivery")
	}
	if err := m.ReplayPause(true); err != nil {
		t.Fatal(err)
	}
	if err := m.ReplaySelect(1, 4); err != nil {
		t.Fatal(err)
	}
	if err := m.ReplaySeek(2); err != nil {
		t.Fatal(err)
	}
	first()
	if len(got) != 0 {
		t.Fatalf("stale delivery: %v", got)
	}
	if err := m.ReplayPause(false); err != nil {
		t.Fatal(err)
	}
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	if len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Fatalf("samples %v", got)
	}
	if !strings.Contains(m.RecordingMessage(), "未完全校验") {
		t.Fatal(m.RecordingMessage())
	}
	if err := m.ReplayPause(true); err == nil {
		t.Fatal("pause accepted after completion")
	}
	if err := m.ReplaySelect(4, 3); err == nil {
		t.Fatal("invalid selection accepted")
	}
}

func TestReplayOpenFailureReturnsToLiveCapture(t *testing.T) {
	m, updates := recordingTestModel()
	m.HandleRX([]byte("1,2\n"))
	missing := filepath.Join(t.TempDir(), "missing")
	if err := m.ReplayRecording(missing, m.recordingReplaySample); err != nil {
		t.Fatal(err)
	}
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	if m.recording.replayDisplay {
		t.Fatal("replay display remained active after open failure")
	}
	if !strings.Contains(m.RecordingMessage(), "回放错误") {
		t.Fatal(m.RecordingMessage())
	}
	m.HandleRX([]byte("3,4\n"))
	if m.Chart.Samples() == 0 {
		t.Fatal("live sample was not plotted after open failure")
	}
}

func TestReplayFailureAfterDeliveryKeepsReplayDisplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture")
	w, err := recording.Start(path, recording.Metadata{Channels: []recording.Channel{{Name: "x"}}, TimeBase: "host"}, 16)
	if err != nil {
		t.Fatal(err)
	}
	v := 1.0
	if err := w.Append(recording.Sample{Time: time.Unix(1, 0), Values: []*float64{&v}}); err != nil {
		w.Abort(err)
		t.Fatal(err)
	}
	abortErr := errors.New("test")
	if err := w.Abort(abortErr); !errors.Is(err, abortErr) {
		t.Fatalf("Abort returned %v, want %v", err, abortErr)
	}
	m, updates := recordingTestModel()
	defer m.ReplayStop()
	if err := m.ReplayRecording(path, m.recordingReplaySample); err != nil {
		t.Fatal(err)
	}
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	if got := m.Chart.Samples(); got != 1 {
		t.Fatalf("plotted samples = %d, want 1", got)
	}
	if !m.recording.replayDisplay {
		t.Fatal("replay display was cleared after delivering a sample")
	}
	if !strings.Contains(m.RecordingMessage(), "回放错误") {
		t.Fatal(m.RecordingMessage())
	}
}
