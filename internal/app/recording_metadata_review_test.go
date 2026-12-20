package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/recording"
)

func TestRecordingMetadataBoundariesReplay(t *testing.T) {
	m, updates := recordingTestModel()
	cfg := &TelemetryMetadataConfig{SequenceField: "seq", SequenceBits: 8, TimestampField: "ts", TimestampSecondsPerUnit: 1}
	if err := m.ConfigureTelemetryMetadata(cfg); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "capture.db")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	exported, err := m.ExportConfig()
	if err != nil {
		t.Fatal(err)
	}
	checkBlocked := func() {
		t.Helper()
		before := m.Decoder.Metadata
		if err := m.ConfigureTelemetryMetadata(nil); err == nil {
			t.Fatal("metadata change allowed")
		}
		if err := m.ImportConfig(exported); err == nil {
			t.Fatal("config import allowed")
		}
		if m.Decoder.Metadata != before {
			t.Fatal("mapping changed")
		}
	}
	checkBlocked()
	for _, line := range []string{"seq:1,ts:10,x:1\n", "seq:2,ts:9,x:2\n", "seq:bad,ts:10,x:3\n", "seq:100,ts:11,x:4\n", "seq:102,ts:12,x:5\n"} {
		m.HandleRX([]byte(line))
	}
	m.RecordingStop()
	checkBlocked()
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })
	var samples []recording.Sample
	if err := m.ReplayRecording(path, func(_ recording.Metadata, s recording.Sample) { samples = append(samples, s) }); err != nil {
		t.Fatal(err)
	}
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	if len(samples) != 5 {
		t.Fatalf("samples: %+v, %s", samples, m.RecordingMessage())
	}
	for i, want := range []string{"", "timestamp rollback", "invalid or missing", "", "sequence discontinuity"} {
		if want == "" && samples[i].Gap != "" || want != "" && !strings.Contains(samples[i].Gap, want) {
			t.Errorf("sample %d gap=%q, want %q", i, samples[i].Gap, want)
		}
	}
}
