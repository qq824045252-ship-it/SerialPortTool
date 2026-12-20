package app

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/commands"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/recording"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/telemetry"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestRawReplayUsesBinaryDecoderAndTerminalEncoding(t *testing.T) {
	m, _ := newTestModel(t)
	m.HexMode = true
	m.ShowTimestamp = false
	if err := m.SetBinaryProtocol("justfloat", telemetry.BinaryConfig{
		JustFloat: telemetry.JustFloatConfig{Names: []string{"温度", "压力"}},
	}); err != nil {
		t.Fatal(err)
	}
	frame := telemetry.AppendJustFloatFrame(nil, []float32{3.5, 4.5})
	m.handleReplayRawChunk(frame, time.Unix(10, 0))
	if m.Chart.Samples() != 1 {
		t.Fatalf("raw replay binary chart samples = %d, want 1", m.Chart.Samples())
	}
	if m.captureValues[0] != 3.5 || m.captureValues[1] != 4.5 {
		t.Fatalf("raw replay binary values = %v", m.captureValues[:2])
	}
	if !strings.Contains(m.Term.Text(), "00 00 60 40") {
		t.Fatalf("raw replay HEX did not show raw frame bytes: %q", m.Term.Text())
	}

	// Text raw replay applies the selected terminal encoding (GBK here).
	m2, _ := newTestModel(t)
	m2.ShowTimestamp = false
	if err := m2.SetTerminalEncoding("GBK"); err != nil {
		t.Fatal(err)
	}
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("温度\n"))
	if err != nil {
		t.Fatal(err)
	}
	m2.handleReplayRawChunk(gbk, time.Unix(11, 0))
	if !strings.Contains(m2.Term.Text(), "温度") {
		t.Fatalf("raw replay GBK text = %q, want 温度", m2.Term.Text())
	}
}

func TestBinaryProtocolJustFloatAndModbusIntegration(t *testing.T) {
	m, _ := newTestModel(t)
	if err := m.SetBinaryProtocol("justfloat", telemetry.BinaryConfig{
		JustFloat: telemetry.JustFloatConfig{Names: []string{"温度", "压力"}},
	}); err != nil {
		t.Fatal(err)
	}
	frame := telemetry.AppendJustFloatFrame(nil, []float32{1.5, -2.25})
	m.HandleRX(frame)
	if m.Chart.Samples() != 1 {
		t.Fatalf("justfloat chart samples = %d, want 1", m.Chart.Samples())
	}
	if m.captureValues[0] != 1.5 || m.captureValues[1] != -2.25 {
		t.Fatalf("justfloat capture values = %v", m.captureValues[:2])
	}
	if m.Chart.Channel(0).Name() != "温度" || m.Chart.Channel(1).Name() != "压力" {
		t.Fatalf("justfloat channel names = %q/%q", m.Chart.Channel(0).Name(), m.Chart.Channel(1).Name())
	}

	if err := m.SetBinaryProtocol("modbus-rtu", telemetry.BinaryConfig{
		Modbus: telemetry.ModbusConfig{Slave: 1, Function: 3, DataType: "i16", Scale: 2},
	}); err != nil {
		t.Fatal(err)
	}
	m.HandleRX(telemetry.EncodeModbusResponse(1, 3, []uint16{0xFFFE, 0x0002}))
	if m.Chart.Samples() != 1 {
		t.Fatalf("modbus chart samples = %d, want 1", m.Chart.Samples())
	}
	if m.captureValues[0] != -4 || m.captureValues[1] != 4 {
		t.Fatalf("modbus capture values = %v, want -4/4", m.captureValues[:2])
	}

	// A bad frame does not break the next one.
	m.HandleRX([]byte{0x01, 0x03, 0x02, 0x00, 0x01, 0x00, 0x00})
	m.HandleRX(telemetry.EncodeModbusResponse(1, 3, []uint16{7}))
	if m.Chart.Samples() != 2 || m.captureValues[0] != 14 {
		t.Fatalf("modbus recovery samples=%d value=%v", m.Chart.Samples(), m.captureValues[0])
	}
}

func TestBinaryProtocolTemplateConfigRoundTrip(t *testing.T) {
	m, _ := newTestModel(t)
	tmpl := telemetry.BinaryTemplate{
		Name:     "sensor",
		Header:   "AA 55",
		Length:   &telemetry.BinaryLength{Offset: 2, Size: 1},
		Checksum: &telemetry.BinaryChecksum{Kind: "CRC16-Modbus"},
		Channels: []telemetry.BinaryField{
			{Name: "temp", ByteOffset: 3, Type: "u16", Endian: "little"},
			{Name: "volt", ByteOffset: 5, Type: "f32", Endian: "big", Scale: 0.5},
		},
	}
	if err := m.SetBinaryProtocol("template", telemetry.BinaryConfig{Template: tmpl}); err != nil {
		t.Fatal(err)
	}
	data, err := m.ExportConfig()
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}
	if !bytes.Contains(data, []byte(`"binary_protocol": "template"`)) || !bytes.Contains(data, []byte(`"binary_config"`)) {
		t.Fatalf("exported config lacks binary protocol:\n%s", data)
	}

	m2, _ := newTestModel(t)
	if err := m2.ImportConfig(data); err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	if m2.BinaryProtocol != "template" || m2.binaryDecoder == nil {
		t.Fatalf("restored binary protocol = %q decoder=%v", m2.BinaryProtocol, m2.binaryDecoder)
	}
	// Build a frame and feed it through the restored model.
	frame := []byte{0xAA, 0x55, 9, 0x34, 0x12}
	bits := uint32(0x40000000) // 2.0
	frame = append(frame, byte(bits>>24), byte(bits>>16), byte(bits>>8), byte(bits))
	crc := commands.CRC16Modbus(frame)
	frame = append(frame, byte(crc), byte(crc>>8))
	m2.HandleRX(frame)
	if m2.Chart.Samples() != 1 || m2.captureValues[0] != 0x1234 || m2.captureValues[1] != 1.0 {
		t.Fatalf("template decode samples=%d values=%v", m2.Chart.Samples(), m2.captureValues[:2])
	}

	// Non-text protocol without binary_config is rejected.
	m3, _ := newTestModel(t)
	if err := m3.ImportConfig([]byte(`{"binary_protocol":"justfloat"}`)); err == nil {
		t.Fatal("justfloat without binary_config accepted")
	}
	if err := m3.ImportConfig([]byte(`{"binary_protocol":"bogus","binary_config":{"protocol":"bogus"}}`)); err == nil {
		t.Fatal("unknown binary protocol accepted")
	}
}

func TestVirtualBinaryJustFloatFullChain(t *testing.T) {
	backend := serial.NewAppBackend(serial.NewMockBackend())
	updates := make(chan func(), 8192)
	m := New(backend, func(fn func()) { updates <- fn })
	defer func() {
		_ = m.Shutdown()
	}()
	m.SelectedPort = serial.VirtualIOTBinPortName
	m.PortNames = append(m.PortNames, serial.VirtualIOTBinPortName)
	m.SelectedBaud = "115200"
	m.SelectedRate = "1000 Hz (自定义)"
	m.ShowTimestamp = false
	if err := m.SetBinaryProtocol("justfloat", telemetry.BinaryConfig{
		JustFloat: telemetry.JustFloatConfig{MaxChannels: 20},
	}); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(t.TempDir(), "chain.db")
	if err := m.RecordingStart(dbPath); err != nil {
		t.Fatalf("RecordingStart: %v", err)
	}
	if err := m.Open(); err != nil {
		t.Fatalf("Open: %v", err)
	}

	drain := func() {
		for {
			select {
			case fn := <-updates:
				fn()
			default:
				return
			}
		}
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		drain()
		if m.Chart.Samples() >= 450 && m.spectrum.lastAnalyzer != nil && len(m.spectrum.history) > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	samples := m.Chart.Samples()
	analyzer := m.spectrum.lastAnalyzer
	history := len(m.spectrum.history)
	if samples < 450 {
		t.Fatalf("binary simulator delivered only %d samples (state %v, err %v)", samples, m.Session.State(), m.Session.LastError())
	}
	if analyzer == nil || history == 0 {
		t.Fatalf("spectrum did not analyze binary stream: analyzer=%v history=%d", analyzer, history)
	}
	if m.Session.State() != serial.StateConnected {
		t.Fatalf("session state = %v, want Connected", m.Session.State())
	}

	m.RecordingStop()
	stopDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(stopDeadline) {
		drain()
		if m.recording.active == nil && m.recording.closing == nil && m.recording.rawActive == nil && m.recording.rawClosing == nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if m.recording.closing != nil {
		t.Fatalf("recording did not finish saving: %s", m.recording.Message)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	rep, err := recording.Open(dbPath)
	if err != nil {
		t.Fatalf("open recording: %v", err)
	}
	if len(rep.Metadata.Channels) != 20 {
		t.Fatalf("recorded channels = %d, want 20", len(rep.Metadata.Channels))
	}
	count := 0
	for {
		s, err := rep.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("replay sample %d: %v", count, err)
		}
		if len(s.Values) != 20 {
			t.Fatalf("sample %d has %d values, want 20", count, len(s.Values))
		}
		count++
	}
	if err := rep.Close(); err != nil {
		t.Fatalf("close replay: %v", err)
	}
	if count < 400 {
		t.Fatalf("recorded samples = %d, want at least 400", count)
	}

	parquetPath := filepath.Join(t.TempDir(), "chain.parquet")
	if err := m.exportRecordingFile("parquet", dbPath, parquetPath); err != nil {
		t.Fatalf("export parquet: %v", err)
	}
	parquet, err := os.ReadFile(parquetPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(parquet) < 12 || string(parquet[:4]) != "PAR1" || string(parquet[len(parquet)-4:]) != "PAR1" {
		t.Fatalf("parquet file has invalid magic (%d bytes)", len(parquet))
	}
}

func TestDiskFullRecordingFailureShowsUIAndKeepsSerialUsable(t *testing.T) {
	mb := serial.NewMockBackend(serial.PortInfo{Name: "COM1", Description: "Test"})
	m, updates := queuedModel(mb)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	waitForState(t, m, updates, serial.StateConnected)
	path := filepath.Join(t.TempDir(), "disk.db")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	m.HandleRX([]byte("温度:24.5\n"))
	r := m.recording.active
	if r == nil {
		t.Fatal("recording did not become active")
	}
	// Simulate the writer reporting a full disk.
	m.recordingFail(r, errors.New("disk full (ENOSPC)"))
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		drainUpdates(updates)
		if m.recording.closing == nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	drainUpdates(updates)
	if !strings.Contains(m.RecordingMessage(), "录制错误") || !strings.Contains(m.RecordingMessage(), "disk full") {
		t.Fatalf("recording message = %q, want disk-full failure", m.RecordingMessage())
	}
	if m.RecordingActive() {
		t.Fatal("recording still active after failure")
	}

	// The UI renders the failure reason in the chart settings rail.
	m.Tab = 1
	m.ChartSettingsOpen = true
	tt := ui.NewTester(m.View, 1120, 760)
	tt.Frame()
	if !tt.HasText("录制错误: disk full (ENOSPC)") {
		t.Fatalf("UI did not show the recording failure: %q", tt.Texts())
	}

	// Serial sending still works after the recording failure.
	m.SendInput = "PING"
	m.SendNewline = "None"
	if err := m.Send(); err != nil {
		t.Fatalf("Send after recording failure: %v", err)
	}
	if port := mb.LastPort(); port == nil || port.WrittenString() != "PING" {
		t.Fatalf("port write after failure = %v", port)
	}
	_ = m.Close()
}
