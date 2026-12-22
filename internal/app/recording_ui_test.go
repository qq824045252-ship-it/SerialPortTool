package app

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/recording"
)

func TestRecordingFileDialogsSetPath(t *testing.T) {
	m, updates := recordingTestModel()
	var lastSave bool
	m.RecordingFileDialog = func(save bool) (string, error) {
		lastSave = save
		if save {
			return filepath.Join(t.TempDir(), "new.db"), nil
		}
		return filepath.Join(t.TempDir(), "old.db"), nil
	}
	m.ChooseRecordingFile(true)
	waitRecording(t, updates, func() bool { return strings.HasSuffix(m.recording.Path, "new.db") })
	if !lastSave {
		t.Fatal("save dialog was not requested for recording")
	}
	m.ChooseRecordingFile(false)
	waitRecording(t, updates, func() bool { return strings.HasSuffix(m.recording.Path, "old.db") })
	if lastSave {
		t.Fatal("open dialog was not requested for replay")
	}

	m.RecordingFileDialog = func(bool) (string, error) { return "", errors.New("denied") }
	m.ChooseRecordingFile(true)
	waitRecording(t, updates, func() bool { return strings.Contains(m.recording.Message, "选择文件失败") })
}

func TestRecordingWarnsOnLowDiskSpace(t *testing.T) {
	old := freeBytes
	defer func() { freeBytes = old }()
	freeBytes = func(string) (uint64, error) { return 1 << 20, nil }

	m, _ := recordingTestModel()
	path := filepath.Join(t.TempDir(), "capture.db")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.recording.spaceWarning, "磁盘剩余空间不足") {
		t.Fatalf("space warning = %q", m.recording.spaceWarning)
	}
	m.RecordingStop()

	freeBytes = func(string) (uint64, error) { return 1 << 40, nil }
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	if m.recording.spaceWarning != "" {
		t.Fatalf("unexpected space warning with plenty of space: %q", m.recording.spaceWarning)
	}
	m.RecordingStop()
}

func TestRecordingControlsShowWALHintAndMessage(t *testing.T) {
	m, _ := recordingTestModel()
	m.recording.Message = "录制已保存"
	tt := ui.NewTester(m.RecordingControls, 1000, 600)
	tt.Frame()
	if !tt.HasText(".db-wal") {
		t.Fatal("WAL copy hint missing from recording controls")
	}
	if !tt.HasText("录制已保存") {
		t.Fatal("recording status message missing from recording controls")
	}
	if !tt.HasText("选择保存路径") || !tt.HasText("选择回放文件") {
		t.Fatal("recording file picker buttons missing")
	}
	if !tt.HasText("导出 CSV") || !tt.HasText("导出原始字节") || !tt.HasText("导出 Parquet") {
		t.Fatal("recording export buttons missing")
	}
	if !tt.HasText("文件大小上限") || !tt.HasText("保留卷数") || !tt.HasText("批量行数") || !tt.HasText("同步") {
		t.Fatal("recording options missing")
	}
}

func TestRecordingExportWritesCSVAndBin(t *testing.T) {
	m, updates := recordingTestModel()
	dir := t.TempDir()
	telemetryPath := filepath.Join(dir, "capture.db")
	if err := m.RecordingStart(telemetryPath); err != nil {
		t.Fatal(err)
	}
	m.recordingReceive(TelemetryPacket{Names: []string{"a"}, Values: []float64{1.5}}, time.Unix(10, 0))
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })
	m.recording.Path = telemetryPath
	csvPath := filepath.Join(dir, "out.csv")
	m.RecordingExportDialog = func(kind string) (string, error) {
		if kind != "csv" {
			return "", errors.New("unexpected kind " + kind)
		}
		return csvPath, nil
	}
	m.ChooseRecordingExport("csv")
	waitRecording(t, updates, func() bool { return !m.recording.exportBusy })
	if !strings.Contains(m.RecordingMessage(), "已导出 CSV") {
		t.Fatal(m.RecordingMessage())
	}
	data, err := os.ReadFile(csvPath)
	if err != nil || !strings.Contains(string(data), "sample_index") || !strings.Contains(string(data), "\n0,") {
		t.Fatalf("csv export = %q err=%v", data, err)
	}

	parquetPath := filepath.Join(dir, "out.parquet")
	m.RecordingExportDialog = func(kind string) (string, error) {
		if kind != "parquet" {
			return "", errors.New("unexpected kind " + kind)
		}
		return parquetPath, nil
	}
	m.ChooseRecordingExport("parquet")
	waitRecording(t, updates, func() bool { return !m.recording.exportBusy })
	if !strings.Contains(m.RecordingMessage(), "已导出 Parquet") {
		t.Fatal(m.RecordingMessage())
	}
	if info, err := os.Stat(parquetPath); err != nil || info.Size() == 0 {
		t.Fatalf("parquet export missing or empty: %v", err)
	}

	rawPath := filepath.Join(dir, "raw.db")
	w, err := recording.StartRaw(rawPath, 8)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.AppendRaw([]byte{0x00, 0xff}, time.Unix(1, 0), false, 0); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	m.recording.Path = rawPath
	binPath := filepath.Join(dir, "out.bin")
	m.RecordingExportDialog = func(kind string) (string, error) {
		if kind != "bin" {
			return "", errors.New("unexpected kind " + kind)
		}
		return binPath, nil
	}
	m.ChooseRecordingExport("bin")
	waitRecording(t, updates, func() bool { return !m.recording.exportBusy })
	if !strings.Contains(m.RecordingMessage(), "已导出原始字节") {
		t.Fatal(m.RecordingMessage())
	}
	data, err = os.ReadFile(binPath)
	if err != nil || string(data) != "\x00\xff" {
		t.Fatalf("bin export = % x err=%v", data, err)
	}

	// A wrong-mode export reports the error and leaves no empty file behind.
	badPath := filepath.Join(dir, "wrong.csv")
	m.recording.Path = rawPath
	m.RecordingExportDialog = func(string) (string, error) { return badPath, nil }
	m.ChooseRecordingExport("csv")
	waitRecording(t, updates, func() bool { return !m.recording.exportBusy })
	if !strings.Contains(m.RecordingMessage(), "导出失败") {
		t.Fatal(m.RecordingMessage())
	}
	if _, err := os.Stat(badPath); !os.IsNotExist(err) {
		t.Fatalf("failed export left %s behind: %v", badPath, err)
	}
}

func TestRecordingRotatesSegmentsAndRetainsNewest(t *testing.T) {
	m, updates := recordingTestModel()
	dir := t.TempDir()
	path := filepath.Join(dir, "limit.db")
	m.RecordingMaxMB = 0.000001 // 1 byte: each committed batch crosses the cap
	m.RecordingBatchRows = 2
	m.RecordingBatchMs = 1
	m.RecordingRetention = 2
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(100, 0)
	deadline := time.Now().Add(20 * time.Second)
	for i := 0; i < 60; i++ {
		m.recordingReceive(TelemetryPacket{Names: []string{"a"}, Values: []float64{float64(i)}}, at.Add(time.Duration(i)*time.Millisecond))
		select {
		case f := <-updates:
			f()
		default:
		}
		time.Sleep(time.Millisecond)
	}
	// Wait until the oldest segment has actually been deleted by retention:
	// that proves at least three segments were created and the policy ran.
	// A segment rotates lazily on the next sample, so keep the stream alive
	// while the writer catches up; a finite burst can otherwise fill the
	// queue before the size-cap signal is observed on a slower disk.
	next := 60
	for {
		select {
		case f := <-updates:
			f()
		default:
		}
		if _, err := os.Stat(path); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no rotation observed: %q", m.RecordingMessage())
		}
		m.recordingReceive(TelemetryPacket{Names: []string{"a"}, Values: []float64{float64(next)}}, at.Add(time.Duration(next)*time.Millisecond))
		next++
		time.Sleep(time.Millisecond)
	}
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.active == nil && m.recording.closing == nil })
	if !strings.Contains(m.RecordingMessage(), "录制已保存") || !strings.Contains(m.RecordingMessage(), "卷") {
		t.Fatalf("message = %q", m.RecordingMessage())
	}
	files, err := filepath.Glob(filepath.Join(dir, "limit*.db"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("retained files = %v, want 2", files)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("oldest segment %s survived: %v", path, err)
	}
	last := m.recording.currentPath
	if last == path || last == "" {
		t.Fatalf("currentPath = %q, want a rotated segment", last)
	}
	r, err := recording.Open(last)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.Truncated {
		t.Fatalf("rotated segment marked truncated: %q", r.TruncationReason)
	}
	for {
		_, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("replay %s: %v", last, err)
		}
	}
}

func TestRawRecordingRotatesSegmentsAndRetainsNewest(t *testing.T) {
	m, updates := recordingTestModel()
	m.RecordingRaw = true
	m.RecordingMaxMB = 0.000001
	m.RecordingBatchRows = 2
	m.RecordingBatchMs = 1
	m.RecordingRetention = 2
	dir := t.TempDir()
	path := filepath.Join(dir, "raw.db")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	r := m.rawRecording.Load()
	if r == nil {
		t.Fatal("raw recorder not armed")
	}
	deadline := time.Now().Add(20 * time.Second)
	for i := 0; i < 20; i++ {
		r.enqueue([]byte{byte(i)}, time.Unix(int64(i), 0), false, 0)
		select {
		case f := <-updates:
			f()
		default:
		}
		time.Sleep(time.Millisecond)
	}
	// Rotation is lazy on the next chunk, so keep feeding until retention has
	// deleted the oldest segment; a finite burst is not enough when the disk
	// writer is slower than the producer.
	next := 20
	for {
		select {
		case f := <-updates:
			f()
		default:
		}
		if _, err := os.Stat(path); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("raw rotation not observed: %q", m.RecordingMessage())
		}
		r.enqueue([]byte{byte(next)}, time.Unix(int64(next), 0), false, 0)
		next++
		time.Sleep(time.Millisecond)
	}
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.rawActive == nil && m.recording.rawClosing == nil })
	if !strings.Contains(m.RecordingMessage(), "卷") {
		t.Fatalf("message = %q", m.RecordingMessage())
	}
	files, err := filepath.Glob(filepath.Join(dir, "raw*.db"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("retained files = %v, want 2", files)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("oldest raw segment %v survived: %v", path, err)
	}
	last := m.recording.currentPath
	reader, err := recording.Open(last)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if reader.Truncated {
		t.Fatalf("raw rotated segment marked truncated: %q", reader.TruncationReason)
	}
	for {
		_, err := reader.NextRaw()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("raw replay: %v", err)
		}
	}
}

func TestRecordingSettingsConfigRoundTrip(t *testing.T) {
	m, _ := recordingTestModel()
	m.RecordingMaxMB = 12
	m.RecordingRetention = 3
	m.RecordingBatchRows = 50
	m.RecordingBatchMs = 25
	m.RecordingSync = "NORMAL"
	data, err := m.ExportConfig()
	if err != nil {
		t.Fatal(err)
	}
	other, _ := recordingTestModel()
	if err := other.ImportConfig(data); err != nil {
		t.Fatal(err)
	}
	if other.RecordingMaxMB != 12 || other.RecordingRetention != 3 || other.RecordingBatchRows != 50 || other.RecordingBatchMs != 25 || other.RecordingSync != "NORMAL" {
		t.Fatalf("recording config round trip: %+v", other)
	}
	if err := other.ImportConfig([]byte(`{"recording_sync":"BOGUS"}`)); err == nil {
		t.Fatal("invalid recording sync accepted")
	}
	if err := other.ImportConfig([]byte(`{"recording_max_mb":-1}`)); err == nil {
		t.Fatal("negative recording size accepted")
	}
	other.RecordingSync = "BOGUS"
	if err := other.RecordingStart(filepath.Join(t.TempDir(), "bad.db")); err == nil {
		t.Fatal("recording started with invalid sync mode")
	}
	if !other.Session.SetPause(false) && other.Session.Paused() {
		t.Fatal("failed start left pause blocked")
	}
}

func TestTelemetryReplayPacingFollowsRecordedTimestamps(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.db")
	w, err := recording.Start(path, recording.Metadata{Channels: []recording.Channel{{Name: "x"}}, TimeBase: "host"}, 16)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(100, 0)
	for i := 0; i < 4; i++ {
		v := float64(i)
		if err := w.Append(recording.Sample{Time: at.Add(time.Duration(i) * 30 * time.Millisecond), Values: []*float64{&v}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	m, updates := recordingTestModel()
	m.recording.replayPaced = true
	got := 0
	started := time.Now()
	if err := m.ReplayRecording(path, func(_ recording.Metadata, _ recording.Sample) { got++ }); err != nil {
		t.Fatal(err)
	}
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	if elapsed := time.Since(started); elapsed < 60*time.Millisecond {
		t.Fatalf("paced telemetry replay finished in %v, want the 90ms recorded cadence", elapsed)
	}
	if got != 4 {
		t.Fatalf("delivered %d samples, want 4", got)
	}
}

func TestRecordingReplayLabelsDistinguishChunksAndSamples(t *testing.T) {
	m, _ := recordingTestModel()
	raw := &replayRun{cancel: make(chan struct{}), commands: make(chan replayCommand, 4)}
	raw.raw.Store(true)
	m.recording.replay = raw
	tt := ui.NewTester(m.RecordingControls, 1000, 700)
	tt.Frame()
	if !tt.HasText("跳转块序号") || !tt.HasText("块选区起点") || tt.HasText("跳转样本序号") {
		t.Fatalf("raw replay labels: %q", tt.Texts())
	}
	if !tt.HasText("按记录时间回放") {
		t.Fatal("pacing toggle missing for raw replay")
	}
	telemetry := &replayRun{cancel: make(chan struct{}), commands: make(chan replayCommand, 4)}
	m.recording.replay = telemetry
	tt.Frame()
	if !tt.HasText("跳转样本序号") || !tt.HasText("样本选区起点") || tt.HasText("跳转块序号") {
		t.Fatalf("telemetry replay labels: %q", tt.Texts())
	}
	if !tt.HasText("按记录时间回放") {
		t.Fatal("pacing toggle missing for telemetry replay")
	}
}
