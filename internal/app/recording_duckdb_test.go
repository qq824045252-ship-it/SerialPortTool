package app

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/servi/SerialPortTool/internal/duckdb"
	"github.com/servi/SerialPortTool/internal/recording"
)

// The JSONL recording must survive a missing DuckDB library: the mirror is
// optional, the warning is visible, and no partial database is left behind.
func TestRecordingDuckDBUnavailableFallsBackToJSONL(t *testing.T) {
	t.Setenv(duckdb.EnvLibrary, filepath.Join(t.TempDir(), "missing-duckdb.dll"))
	m, updates := recordingTestModel()
	path := filepath.Join(t.TempDir(), "capture.jsonl")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	m.recordingReceive(TelemetryPacket{Names: []string{"a", "b"}, Values: []float64{1, math.NaN()}}, time.Unix(100, 0))
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })

	if m.RecordingMessage() != "录制已保存" {
		t.Fatalf("message = %q", m.RecordingMessage())
	}
	if !strings.Contains(strings.ToLower(m.recording.duckdbWarning), "duckdb") {
		t.Fatalf("missing DuckDB warning: %q", m.recording.duckdbWarning)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("JSONL missing: %v", err)
	}
	if _, err := os.Stat(recording.DuckDBPath(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial DuckDB file left behind: %v", err)
	}
}

func TestRecordingDuckDBMirror(t *testing.T) {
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
	at := time.Unix(200, 0)
	m.recordingReceive(TelemetryPacket{Names: []string{"a", "b"}, Values: []float64{1.5, 2.5}}, at)
	m.recordingReceive(TelemetryPacket{Names: []string{"a", "b"}, Values: []float64{math.NaN(), 3.5}}, at.Add(time.Millisecond))
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })

	if m.recording.duckdbWarning != "" {
		t.Fatalf("unexpected warning: %s", m.recording.duckdbWarning)
	}
	if m.RecordingMessage() != "录制已保存" {
		t.Fatalf("message = %q", m.RecordingMessage())
	}
	db, err := duckdb.OpenDatabase(recording.DuckDBPath(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if got, err := db.QueryInt64(`SELECT sample_count FROM sessions`); err != nil || got != 2 {
		t.Fatalf("sample_count = %d, %v", got, err)
	}
	if got, err := db.QueryInt64(`SELECT count(*) FROM samples`); err != nil || got != 2 {
		t.Fatalf("samples = %d, %v", got, err)
	}
	res, err := db.Query(`SELECT ch1, ch2, epoch_us(sample_time) FROM samples ORDER BY sample_index`)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	if res.Double(0, 0) != 1.5 || res.Double(1, 0) != 2.5 {
		t.Fatalf("first row = %f %f", res.Double(0, 0), res.Double(1, 0))
	}
	if !res.IsNull(0, 1) || res.Double(1, 1) != 3.5 {
		t.Fatal("missing channel value should be NULL in DuckDB")
	}
	if got, want := res.Int64(2, 0), at.UTC().UnixMicro(); got != want {
		t.Fatalf("timestamp = %d, want %d", got, want)
	}
}

func TestRecordingStartClearsPreviousDuckDBWarning(t *testing.T) {
	t.Setenv(duckdb.EnvLibrary, filepath.Join(t.TempDir(), "missing-duckdb.dll"))
	m, updates := recordingTestModel()
	m.recording.duckdbWarning = "stale warning"
	path := filepath.Join(t.TempDir(), "capture.jsonl")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	if m.recording.duckdbWarning != "" {
		t.Fatalf("warning not cleared: %q", m.recording.duckdbWarning)
	}
	m.recordingReceive(TelemetryPacket{Names: []string{"a"}, Values: []float64{1}}, time.Unix(300, 0))
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })
}
