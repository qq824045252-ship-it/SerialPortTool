package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/recording"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

func TestTerminalSendShowsRejectedHex(t *testing.T) {
	m, port, _ := connectedTestTerminal(t)
	m.SendFormat, m.SendInput = "HEX", "GG"
	tt := ui.NewTester(m.View, 1120, 760)
	tt.Frame()
	if err := tt.Click("发送 (Send)"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), " "), "发送失败") {
		t.Errorf("terminal did not show a send error: %q", tt.Texts())
	}
	if len(port.Written()) != 0 || m.SendHistory[0] == "GG" {
		t.Error("rejected HEX was sent or added to history")
	}
}

func TestTerminalTimedSendRunsFromCheckbox(t *testing.T) {
	m, port, queue := connectedTestTerminal(t)
	m.SendInput, m.SendNewline, m.TimedSendIntervalMs = "tick", "None", 5
	tt := ui.NewTester(m.View, 1120, 760)
	tt.Frame()
	if err := tt.Click("定时发送"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for deadline := time.Now().Add(250 * time.Millisecond); len(port.Written()) == 0 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
		queue.drain()
	}
	written := port.Written()
	if len(written) == 0 || string(written[0]) != "tick" {
		t.Fatalf("timed checkbox did not send %q: %q", "tick", written)
	}
	if err := tt.Click("定时发送"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// A tick may already be inside Write when the checkbox is cleared; let it
	// land, then require that no further send starts.
	time.Sleep(30 * time.Millisecond)
	queue.drain()
	settled := len(port.Written())
	time.Sleep(50 * time.Millisecond)
	queue.drain()
	if m.TimedSendEnabled || len(port.Written()) != settled {
		t.Fatal("timed send continued after the checkbox was cleared")
	}
}

func TestChartCustomDelimiterDecodesLiveSamples(t *testing.T) {
	m, _ := newTestModel(t)
	m.HandleRX([]byte("temp:1,humidity:2\n"))
	m.ChartDelimiter, m.CustomDelimiter = "自定义", "|"
	m.ApplyChartSettings()
	m.HandleRX([]byte("left:1|right:2\n"))
	if m.Chart.Samples() != 1 || m.Chart.Channel(1).Name() != "right" {
		t.Fatalf("custom delimiter did not decode two channels: %d samples, channel 2 %q", m.Chart.Samples(), m.Chart.Channel(1).Name())
	}
	m.CustomDelimiter = "分号 (;)"
	m.ApplyChartSettings()
	data, err := m.ExportConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := m.ImportConfig(data); err != nil {
		t.Fatal(err)
	}
	m.HandleRX([]byte("left:1分号 (;)right:2\n"))
	if name := m.Chart.Channel(1).Name(); name != "right" {
		t.Fatalf("the custom literal looked like a preset and changed meaning: %q", name)
	}
}

func TestChartUIAppliesOnlyTheSelectedGroup(t *testing.T) {
	m, _, _ := connectedTestTerminal(t)
	m.Tab = 1
	m.ChartSettingsOpen = true
	m.ChartDelimiter, m.CustomDelimiter = "自定义", "|"
	m.ChartWindow, m.ChannelCustomNames[0] = "500", "Custom"
	tt := ui.NewTester(m.View, 1120, 760)
	tt.Frame()
	m.HandleRX([]byte("left:1|right:2\n"))
	if m.Chart.Samples() != 1 || m.Chart.Channel(1).Name() != "right" {
		t.Fatal("custom separator did not take effect before applying display settings")
	}
	if err := tt.Click("应用显示设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Chart.Window() != 500 || m.Chart.Samples() != 1 || m.Chart.Channel(0).Name() != "left" {
		t.Fatal("display apply lost samples or committed a pending channel name")
	}
	m.ChartWindow = "100"
	tt.Scroll(1010, 550, 0, 1200)
	tt.Frame()
	if err := tt.Click("应用通道设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.Chart.Window() != 500 || m.Chart.Channel(0).Name() != "Custom" {
		t.Fatal("channel apply committed a pending display change or failed to rename")
	}
	m.ChannelCustomNames[0] = ""
	if err := tt.Click("应用通道设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if name := m.Chart.Channel(0).Name(); name != "CH1" {
		t.Fatalf("clearing the custom name left %q, want CH1", name)
	}
	for _, label := range []string{"暂停", "继续"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if m.Chart.Live() != (label == "继续") {
			t.Fatalf("chart live=%t after clicking %q", m.Chart.Live(), label)
		}
	}
}

func TestFileTransferShowsWriteFailureAndProgress(t *testing.T) {
	m, port, queue := connectedTestTerminal(t)
	m.Tab = 3
	m.FilePath = filepath.Join(t.TempDir(), "payload.bin")
	if err := os.WriteFile(m.FilePath, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	port.SetWriteError(errors.New("write buffer full"))
	tt := ui.NewTester(m.View, 1120, 760)
	tt.Frame()
	if err := tt.Click("开始发送文件"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Second); m.IsFileSending() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
		queue.drain()
	}
	tt.Frame()
	if !tt.HasText("发送文件失败：write buffer full") || !tt.HasText("发送进度: 0 / 7 字节 (0.0%)") {
		t.Fatalf("file tab did not show the failure and actual progress: %q", tt.Texts())
	}
}

func TestVirtualSidebarCanScrollToFullResetButton(t *testing.T) {
	m := New(serial.NewAppBackend(serial.NewMockBackend()), nil)
	tt := ui.NewTester(m.View, 1013, 758)
	tt.Frame()
	tt.Scroll(110, 450, 0, 800)
	tt.Frame()
	r, ok := tt.Find("重置统计")
	if !ok || r.H < 30 || r.Y+r.H > 758 {
		t.Fatalf("reset button is clipped after scrolling: %+v", r)
	}
}

func TestOldDisconnectDoesNotCancelNewTimedSend(t *testing.T) {
	m, old, queue := connectedTestTerminal(t)
	if err := old.Receive([]byte("old-connection")); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Second); ; {
		m.rxMu.Lock()
		pending := m.rxPending
		m.rxMu.Unlock()
		if pending > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("old connection did not queue data")
		}
		time.Sleep(time.Millisecond)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Second); m.Session.State() != serial.StateConnected; {
		if time.Now().After(deadline) {
			t.Fatal("mock port did not reconnect")
		}
		time.Sleep(time.Millisecond)
	}
	m.SetTimedSend(true)
	queue.drain()
	if !m.TimedSendEnabled || strings.Contains(m.Term.Text(), "old-connection") {
		t.Fatal("an event from the previous connection affected the new timer or terminal")
	}
}

func TestTerminalUsesReceiveTimeAcrossSplitLines(t *testing.T) {
	m, _ := newTestModel(t)
	at := time.Date(2026, time.November, 10, 14, 4, 46, 237_000_000, time.UTC)
	m.handleRXAt([]byte("hel"), at)
	m.handleRXAt([]byte("lo\nnext\n"), at.Add(time.Second))
	m.HexMode = true
	m.handleRXAt([]byte{0xAB, 0x0A}, at.Add(2*time.Second))
	if got := m.Term.Text(); got != "14:04:46.237 hello\n14:04:47.237 next\n14:04:48.237 AB 0A\n" {
		t.Fatalf("terminal timestamp or framing mismatch: %q", got)
	}
}

func TestPauseResumesTelemetryAtALineBoundary(t *testing.T) {
	m, port, queue := connectedTestTerminal(t)
	m.SetPause(true)
	m.SetPause(false)
	m.handleRXAt([]byte("10\n"), time.Now())
	if m.Chart.Samples() != 1 {
		t.Fatal("a quiet pause dropped the first complete line")
	}
	if err := port.Receive([]byte("11\n")); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Second); ; {
		m.rxMu.Lock()
		pending := m.rxPending
		m.rxMu.Unlock()
		if pending != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no received bytes were queued")
		}
		time.Sleep(time.Millisecond)
	}
	m.SetPause(true)
	if err := port.Receive([]byte("12")); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Second); m.Session.Stats().DroppedBytes < 2; {
		if time.Now().After(deadline) {
			t.Fatal("the paused session did not discard the partial read")
		}
		time.Sleep(time.Millisecond)
	}
	m.SetPause(false)
	if err := port.Receive([]byte("bad:34\ngood:56\n")); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Second); !strings.Contains(m.Term.Text(), "good:56\n") && time.Now().Before(deadline); {
		queue.drain()
		time.Sleep(time.Millisecond)
	}
	if m.Chart.Samples() != 3 || m.Chart.Channel(0).Name() != "good" {
		t.Fatalf("a queued pre-pause read consumed the post-pause boundary: %q", m.Term.Text())
	}
}

func TestConfigButtonsSaveAndImportJSON(t *testing.T) {
	queue := &queuedUpdater{}
	m := New(serial.NewMockBackend(serial.PortInfo{Name: "COM1"}), queue.update)
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("old file"), 0600); err != nil {
		t.Fatal(err)
	}
	m.ConfigFileDialog = func(bool) (string, error) { return path, nil }
	m.Tab = 4
	m.SelectedBaud, m.CustomBaud, m.SendNewline = "自定义", "250000", "LF"
	tt := ui.NewTester(m.View, 1120, 760)
	tt.Frame()
	for _, action := range []string{"导出", "导入"} {
		if err := tt.Click(action + "配置 (JSON)"); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(time.Second); m.configFileBusy && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
			queue.drain()
		}
		tt.Frame()
		if !tt.HasText(action + "配置成功") {
			t.Fatalf("%s did not report success: %s", action, m.StatusMessage)
		}
		if action == "导出" {
			m.SelectedBaud, m.SendNewline = "115200", "CRLF"
			tt.Frame()
		}
	}
	settings, err := m.BuildSettings()
	if err != nil || settings.BaudRate != 250000 || m.SendNewline != "LF" {
		t.Fatalf("imported configuration has baud=%d newline=%q error=%v", settings.BaudRate, m.SendNewline, err)
	}
}

func TestInvalidConfigDoesNotChangeActiveSettings(t *testing.T) {
	m, _ := newTestModel(t)
	m.HandleRX([]byte("1,2\n"))
	for _, config := range []string{
		`null`,
		`{"port":"   "}`,
		`{"port":"COM2","parity":"Bogus"}`,
		`{"port":"COM2","chart_delimiter":"自定义","custom_delimiter":"\n"}`,
	} {
		if err := m.ImportConfig([]byte(config)); err == nil {
			t.Fatalf("invalid config was accepted: %s", config)
		}
		if m.SelectedPort != "COM1" || m.Chart.Samples() != 1 || m.Decoder.Delimiter != "," {
			t.Fatal("rejected configuration modified the port, parser, or chart")
		}
	}
}

func TestTimedSendCanStopWhileDriverIsWriting(t *testing.T) {
	port := &slowWritePort{entered: make(chan struct{}, 1), release: make(chan struct{})}
	defer close(port.release)
	queue := &queuedUpdater{}
	backend := slowWriteBackend{serial.NewMockBackend(serial.PortInfo{Name: "COM1"}), port}
	m := New(backend, queue.update)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	waitForTestConnection(t, m, queue)
	m.SendInput, m.TimedSendIntervalMs = "tick", 5
	m.SetTimedSend(true)
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		queue.drain()
		select {
		case <-port.entered:
			if time.Now().After(deadline) {
				t.Fatal("the driver blocked the UI callback")
			}
			m.SetTimedSend(false)
			if m.TimedSendEnabled || m.StatusMessage != "定时发送已停止" {
				t.Fatal("stop was not available while a worker was writing")
			}
			return
		default:
			time.Sleep(time.Millisecond)
		}
	}
	t.Fatal("timed send did not reach the mock driver")
}

func TestCancelledFileCountsTheInFlightPacket(t *testing.T) {
	t.Run("more packets", func(t *testing.T) { checkCancelledFile(t, "ab") })
	t.Run("last packet", func(t *testing.T) { checkCancelledFile(t, "a") })
}

func checkCancelledFile(t *testing.T, data string) {
	t.Helper()
	port := &slowWritePort{entered: make(chan struct{}, 1), release: make(chan struct{})}
	queue := &queuedUpdater{}
	backend := slowWriteBackend{serial.NewMockBackend(serial.PortInfo{Name: "COM1"}), port}
	m := New(backend, queue.update)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	waitForTestConnection(t, m, queue)
	m.FilePath, m.FileChunkSize = filepath.Join(t.TempDir(), "payload.bin"), 1
	if err := os.WriteFile(m.FilePath, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.StartFileSend(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-port.entered:
	case <-time.After(time.Second):
		t.Fatal("file send did not reach the driver")
	}
	m.CancelFileSend()
	if !m.IsFileSending() || m.StatusMessage != "正在取消文件发送…" {
		t.Fatal("cancel finalized before the driver write ended")
	}
	close(port.release)
	for deadline := time.Now().Add(time.Second); m.IsFileSending() && time.Now().Before(deadline); {
		queue.drain()
		time.Sleep(time.Millisecond)
	}
	if m.IsFileSending() || m.FileSentBytes != 1 || m.StatusMessage != "文件发送已取消" {
		t.Fatalf("file sent %d bytes, status %q", m.FileSentBytes, m.StatusMessage)
	}
}

type slowWriteBackend struct {
	*serial.MockBackend
	port *slowWritePort
}

func (backend slowWriteBackend) Open(settings serial.Settings) (serial.Port, error) {
	port, err := backend.MockBackend.Open(settings)
	if err != nil {
		return nil, err
	}
	backend.port.Port = port
	return backend.port, nil
}

type slowWritePort struct {
	serial.Port
	entered chan struct{}
	release chan struct{}
}

func (port *slowWritePort) Write(data []byte) (int, error) {
	port.entered <- struct{}{}
	select {
	case <-port.release:
		return port.Port.Write(data)
	case <-time.After(2 * time.Second):
		return 0, errors.New("test driver was not released")
	}
}

func connectedTestTerminal(t *testing.T) (*Model, *serial.MockPort, *queuedUpdater) {
	t.Helper()
	backend := serial.NewMockBackend(serial.PortInfo{Name: "COM1"})
	queue := &queuedUpdater{}
	m := New(backend, queue.update)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	waitForTestConnection(t, m, queue)
	return m, backend.LastPort(), queue
}

func waitForTestConnection(t *testing.T, m *Model, queue *queuedUpdater) {
	t.Helper()
	for deadline := time.Now().Add(time.Second); m.State != serial.StateConnected && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
		queue.drain()
	}
	if m.State != serial.StateConnected {
		t.Fatal("mock port did not connect")
	}
}

func TestRecordingStartDiscardsPreStartPartialLine(t *testing.T) {
	m, updates := recordingTestModel()
	m.HandleRX([]byte("pre:1,"))
	path := filepath.Join(t.TempDir(), "capture")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	m.HandleRX([]byte("tail\npost:2\n"))
	waitRecording(t, updates, func() bool { return m.recording.Message == "录制中" })
	m.RecordingStop()
	waitRecording(t, updates, func() bool { return m.recording.closing == nil })
	r, err := recording.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s, err := r.Next()
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Metadata.Channels) != 1 || r.Metadata.Channels[0].Name != "post" {
		t.Fatalf("pre-start bytes leaked into channels: %+v", r.Metadata.Channels)
	}
	if len(s.Values) != 1 || s.Values[0] == nil || *s.Values[0] != 2 {
		t.Fatalf("first sample = %+v", s)
	}
}
