package app

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestRecordingReplayAnalysisAndIsolation(t *testing.T) {
	m, updates := recordingTestModel()
	m.spectrum.Size, m.spectrum.Rate = "8", "100"
	m.spectrumApply()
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
	if name := m.Chart.Channel(0).Name(); name != "a" {
		t.Fatalf("replay curve has channel name %q, want the saved name a", name)
	}
	frames := m.selection.Frames()
	if len(frames) != 2 || !frames[0].Time.Equal(at.Add(time.Second)) || !frames[1].Time.Equal(at.Add(2*time.Second)) || frames[0].Value != 2 || frames[1].Value != 4 {
		t.Fatalf("frames: %#v", frames)
	}
	m.handleRXAt([]byte("a:99\n"), at.Add(3*time.Second))
	if len(m.selection.Frames()) != 2 {
		t.Fatal("live input contaminated replay")
	}
	if err := m.RecordingStart(path); err == nil {
		t.Fatal("recording allowed during replay display")
	}
	if err := m.ImportConfig([]byte(`{"chart_window":"500"}`)); err == nil || m.Chart.Samples() != 2 {
		t.Fatal("a config import changed the completed replay")
	}
	m.handleRXAt([]byte("12"), at.Add(4*time.Second))
	tt := ui.NewTester(m.RecordingControls, 1000, 600)
	tt.Frame()
	if err := tt.Click("返回实时采集"); err != nil {
		t.Fatal(err)
	}
	if m.recording.replayDisplay || len(m.selection.Frames()) != 0 || m.spectrum.interval != 10*time.Millisecond {
		t.Fatal("return did not restore the live spectrum time base")
	}
	m.handleRXAt([]byte("34\n56\n"), at.Add(5*time.Second))
	if m.Chart.Samples() != 1 {
		t.Fatal("return accepted a partial line from the replay interval")
	}
	if !strings.Contains(m.RecordingMessage(), "校验通过") {
		t.Fatal(m.RecordingMessage())
	}
}
