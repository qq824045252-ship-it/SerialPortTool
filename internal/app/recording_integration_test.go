package app

import (
	"errors"
	"io"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/servi/SerialPortTool/internal/recording"
)

func recordingTestModel() (*Model, chan func()) {
	updates := make(chan func(), 100)
	return New(nil, func(f func()) { updates <- f }), updates
}
func waitRecording(t *testing.T, updates chan func(), done func() bool) {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for !done() {
		select {
		case f := <-updates:
			f()
		case <-timer.C:
			t.Fatal("timed out waiting for recording worker")
		}
	}
}
func TestRecordingDecodedSamplesAndReplay(t *testing.T) {
	m, updates := recordingTestModel()
	path := filepath.Join(t.TempDir(), "data.jsonl")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(100, 123)
	m.recordingReceive(TelemetryPacket{Names: []string{"a", "b"}, Values: []float64{1, math.NaN()}}, at)
	m.recordingReceive(TelemetryPacket{Names: []string{"b", "a"}, Values: []float64{2, 3}}, at.Add(time.Second))
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })
	if m.RecordingMessage() != "录制已保存" {
		t.Fatal(m.RecordingMessage())
	}
	reader, err := recording.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	a, err := reader.Next()
	if err != nil || !a.Time.Equal(at) || *a.Values[0] != 1 || a.Values[1] != nil {
		t.Fatalf("first: %#v %v", a, err)
	}
	b, err := reader.Next()
	if err != nil || *b.Values[0] != 3 || *b.Values[1] != 2 {
		t.Fatalf("second: %#v %v", b, err)
	}
	if _, err = reader.Next(); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	if reader.Truncated {
		t.Fatalf("clean stop marked truncated: %q", reader.TruncationReason)
	}
	var got []recording.Sample
	if err = m.ReplayRecording(path, func(_ recording.Metadata, s recording.Sample) { got = append(got, s) }); err != nil {
		t.Fatal(err)
	}
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	if len(got) != 2 || !got[1].Time.Equal(at.Add(time.Second)) || !strings.Contains(m.RecordingMessage(), "校验通过") {
		t.Fatalf("%#v %s", got, m.RecordingMessage())
	}
}
func TestRecordingSchemaChangeFails(t *testing.T) {
	m, updates := recordingTestModel()
	path := filepath.Join(t.TempDir(), "data.jsonl")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	m.recordingReceive(TelemetryPacket{Names: []string{"a"}, Values: []float64{1}}, time.Now())
	m.recordingReceive(TelemetryPacket{Names: []string{"new"}, Values: []float64{2}}, time.Now())
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })
	if !strings.Contains(m.RecordingMessage(), "channel schema changed") {
		t.Fatal(m.RecordingMessage())
	}
	reader, err := recording.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for err == nil {
		_, err = reader.Next()
	}
	if !errors.Is(err, recording.ErrIncomplete) || !strings.Contains(m.RecordingMessage(), path) {
		t.Fatalf("incomplete recording: %v, %s", err, m.RecordingMessage())
	}
}
