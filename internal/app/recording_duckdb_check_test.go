package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/servi/SerialPortTool/internal/duckdb"
	"github.com/servi/SerialPortTool/internal/recording"
)

func waitDuckDBCheck(t *testing.T, m *Model, updates chan func()) {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for m.recording.duckdbCheckBusy {
		select {
		case fn := <-updates:
			fn()
		case <-timer.C:
			t.Fatal("timed out waiting for the DuckDB check")
		}
	}
}

func TestCheckDuckDBReportsSampleRows(t *testing.T) {
	lib, err := duckdb.Load()
	if err != nil {
		t.Skipf("DuckDB native library not available: %v", err)
	}
	dll := lib.Path()
	_ = lib.Close()
	t.Setenv(duckdb.EnvLibrary, dll)

	m, updates := recordingTestModel()
	path := filepath.Join(t.TempDir(), "capture.jsonl")
	if err = m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(500, 0)
	m.recordingReceive(TelemetryPacket{Names: []string{"a"}, Values: []float64{1}}, at)
	m.recordingReceive(TelemetryPacket{Names: []string{"a"}, Values: []float64{2}}, at.Add(time.Millisecond))
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })

	m.CheckDuckDB()
	waitDuckDBCheck(t, m, updates)
	if !m.recording.duckdbCheckOK || !strings.Contains(m.recording.duckdbCheck, "样本 2 行") {
		t.Fatalf("unexpected check result: ok=%v %q", m.recording.duckdbCheckOK, m.recording.duckdbCheck)
	}
	if !strings.Contains(m.recording.duckdbCheck, recording.DuckDBPath(path)) {
		t.Fatalf("check does not name the mirror path: %q", m.recording.duckdbCheck)
	}
}

func TestCheckDuckDBExplainsMissingMirror(t *testing.T) {
	t.Setenv(duckdb.EnvLibrary, filepath.Join(t.TempDir(), "missing-duckdb.dll"))
	m, updates := recordingTestModel()
	path := filepath.Join(t.TempDir(), "capture.jsonl")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	m.recordingReceive(TelemetryPacket{Names: []string{"a"}, Values: []float64{1}}, time.Unix(600, 0))
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })

	m.CheckDuckDB()
	waitDuckDBCheck(t, m, updates)
	if m.recording.duckdbCheckOK || !strings.Contains(m.recording.duckdbCheck, "文件不存在") {
		t.Fatalf("unexpected check result: ok=%v %q", m.recording.duckdbCheckOK, m.recording.duckdbCheck)
	}
	if !strings.Contains(m.recording.duckdbCheck, "仅 JSONL 可用") {
		t.Fatalf("missing JSONL fallback note: %q", m.recording.duckdbCheck)
	}
}

func TestCheckDuckDBRefusesWhileRecording(t *testing.T) {
	m, updates := recordingTestModel()
	path := filepath.Join(t.TempDir(), "capture.jsonl")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		m.RecordingStop()
		waitRecording(t, updates, func() bool { return m.recording.closing == nil })
	})
	m.recordingReceive(TelemetryPacket{Names: []string{"a"}, Values: []float64{1}}, time.Unix(700, 0))
	m.CheckDuckDB()
	if m.recording.duckdbCheckBusy || m.recording.duckdbCheckOK {
		t.Fatalf("check ran during recording: %+v", m.recording)
	}
	if !strings.Contains(m.recording.duckdbCheck, "先停止") {
		t.Fatalf("unexpected message: %q", m.recording.duckdbCheck)
	}
}
