package app

import (
	"errors"
	"io"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/recording"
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
	path := filepath.Join(t.TempDir(), "data.db")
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
func TestRecordingSchemaChangeExtendsChannels(t *testing.T) {
	m, updates := recordingTestModel()
	path := filepath.Join(t.TempDir(), "data.db")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	// Channels appear, disappear and repeat across packets: the recording
	// grows its schema instead of failing, keeps missing channels NULL and
	// lets the last duplicate name in a packet win.
	m.HandleRX([]byte("a:1\n"))
	m.HandleRX([]byte("a:2,b:3\n"))
	m.HandleRX([]byte("b:4\n"))
	m.HandleRX([]byte("a:5,a:6\n"))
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
	if len(reader.Metadata.Channels) != 2 || reader.Metadata.Channels[0].Name != "a" || reader.Metadata.Channels[1].Name != "b" {
		t.Fatalf("channels: %+v", reader.Metadata.Channels)
	}
	want := [][2]float64{{1, math.NaN()}, {2, 3}, {math.NaN(), 4}, {6, math.NaN()}}
	for i, w := range want {
		s, err := reader.Next()
		if err != nil {
			t.Fatalf("sample %d: %v", i, err)
		}
		if len(s.Values) != 2 {
			t.Fatalf("sample %d values: %+v", i, s.Values)
		}
		for ch, expected := range w {
			v := s.Values[ch]
			if math.IsNaN(expected) {
				if v != nil {
					t.Fatalf("sample %d channel %d = %v, want NULL", i, ch, *v)
				}
			} else if v == nil || *v != expected {
				t.Fatalf("sample %d channel %d = %v, want %v", i, ch, v, expected)
			}
		}
	}
	if _, err := reader.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("end: %v", err)
	}
	if reader.Truncated {
		t.Fatalf("clean schema growth marked truncated: %q", reader.TruncationReason)
	}
}
