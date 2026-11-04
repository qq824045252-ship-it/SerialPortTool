package app

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecordingReplayAnalysisAndIsolation(t *testing.T) {
	m, updates := recordingTestModel()
	path := filepath.Join(t.TempDir(), "capture.jsonl")
	at := time.Unix(100, 0)
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	m.recordingReceive(TelemetryPacket{Names: []string{"a", "b"}, Values: []float64{1, math.NaN()}}, at)
	m.recordingReceive(TelemetryPacket{Names: []string{"a", "b"}, Values: []float64{2, 3}, Metadata: TelemetryMetadata{Invalid: true}}, at.Add(time.Second))
	m.recordingReceive(TelemetryPacket{Names: []string{"a", "b"}, Values: []float64{4, 5}}, at.Add(2*time.Second))
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })
	if err := m.ReplayRecording(path, m.recordingReplaySample); err != nil {
		t.Fatal(err)
	}
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	frames := m.Scope.Frames()
	if len(frames) != 2 || !frames[0].Time.Equal(at.Add(time.Second)) || !frames[1].Time.Equal(at.Add(2*time.Second)) || frames[0].Values[0] != 2 || frames[1].Values[1] != 5 {
		t.Fatalf("frames: %#v", frames)
	}
	if values, ok := m.Scope.Measurements(0); !ok || values.Count != 2 || values.Mean != 3 {
		t.Fatalf("measurements: %#v", values)
	}
	m.handleRXAt([]byte("a:99\n"), at.Add(3*time.Second))
	if len(m.Scope.Frames()) != 2 {
		t.Fatal("live input contaminated replay")
	}
	if err := m.RecordingStart(path); err == nil {
		t.Fatal("recording allowed during replay display")
	}
	m.ReplayStop()
	if m.recording.replayDisplay || len(m.Scope.Frames()) != 0 {
		t.Fatal("stop did not release replay capture")
	}
	if !strings.Contains(m.RecordingMessage(), "校验通过") {
		t.Fatal(m.RecordingMessage())
	}
}
