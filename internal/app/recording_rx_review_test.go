package app

import (
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/recording"
)

func TestRecordingDiscardedTelemetryBecomesGap(t *testing.T) {
	for _, tc := range []struct{ name, bad, flush string }{
		{"invalid", "not telemetry\n", ""},
		{"overflow", strings.Repeat("x", 32769), "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, updates := recordingTestModel()
			path := filepath.Join(t.TempDir(), "capture")
			if err := m.RecordingStart(path); err != nil {
				t.Fatal(err)
			}
			m.HandleRX([]byte("1\n"))
			m.HandleRX([]byte(tc.bad))
			if tc.flush != "" {
				m.HandleRX([]byte(tc.flush))
			}
			if m.recording.active == nil {
				t.Fatal("discarded telemetry failed the recording")
			}
			m.HandleRX([]byte("2\n"))
			m.RecordingStop()
			waitRecording(t, updates, func() bool { return m.recording.closing == nil })
			if m.RecordingMessage() != "录制已保存" {
				t.Fatal(m.RecordingMessage())
			}
			r, err := recording.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			first, err := r.Next()
			if err != nil || first.Gap != "" {
				t.Fatalf("first: %+v %v", first, err)
			}
			second, err := r.Next()
			if err != nil || !strings.Contains(second.Gap, "discarded") {
				t.Fatalf("second: %+v %v", second, err)
			}
			if _, err := r.Next(); !errors.Is(err, io.EOF) {
				t.Fatalf("end: %v", err)
			}
			if r.Truncated {
				t.Fatalf("gap consumed by a sample but marked truncated: %q", r.TruncationReason)
			}
		})
	}
}

func TestRecordingPendingDiscardMarksTruncatedAtStop(t *testing.T) {
	m, updates := recordingTestModel()
	path := filepath.Join(t.TempDir(), "capture")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	m.HandleRX([]byte("1\n"))
	m.HandleRX([]byte("not telemetry\n"))
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })
	r, err := recording.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if !r.Truncated || !strings.Contains(r.TruncationReason, "discarded") {
		t.Fatalf("truncated=%v reason=%q", r.Truncated, r.TruncationReason)
	}
	if _, err := r.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("end: %v", err)
	}
}

func TestRecordingClearChartKeepsPartialLine(t *testing.T) {
	m, updates := recordingTestModel()
	path := filepath.Join(t.TempDir(), "capture")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	m.HandleRX([]byte("12"))
	m.ClearChart()
	m.HandleRX([]byte("3\n"))
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })
	r, err := recording.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s, err := r.Next()
	if err != nil || s.Values[0] == nil || *s.Values[0] != 123 {
		t.Fatalf("sample=%+v error=%v", s, err)
	}
	if _, err = r.Next(); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
}

func TestRecordingStopMarksDiscardedTail(t *testing.T) {
	for _, tc := range []struct {
		name    string
		partial bool
	}{{"pending RX", false}, {"partial line", true}} {
		t.Run(tc.name, func(t *testing.T) {
			m, updates := recordingTestModel()
			path := filepath.Join(t.TempDir(), "capture")
			if err := m.RecordingStart(path); err != nil {
				t.Fatal(err)
			}
			m.HandleRX([]byte("1\n"))
			if tc.partial {
				m.HandleRX([]byte("2"))
			} else {
				m.rxMu.Lock()
				m.rxPending++
				m.rxMu.Unlock()
			}
			m.RecordingStop()
			waitRecording(t, updates, func() bool { return m.recording.closing == nil })
			if !strings.Contains(m.RecordingMessage(), "截断") {
				t.Fatal(m.RecordingMessage())
			}
			r, err := recording.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			s, err := r.Next()
			if err != nil || len(s.Values) != 1 || s.Values[0] == nil || *s.Values[0] != 1 {
				t.Fatalf("sample=%+v error=%v", s, err)
			}
			if _, err = r.Next(); !errors.Is(err, io.EOF) {
				t.Fatalf("expected EOF, got %v", err)
			}
			if !r.Truncated || r.TruncationReason == "" {
				t.Fatalf("truncated=%v reason=%q", r.Truncated, r.TruncationReason)
			}
		})
	}
}
