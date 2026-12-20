package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

func newTestModel(t *testing.T) (*Model, *serial.MockBackend) {
	mb := serial.NewMockBackend(
		serial.PortInfo{Name: "COM1", Description: "Test Port 1", IsUSB: true},
		serial.PortInfo{Name: "COM2", Description: "Test Port 2"},
	)
	m := New(mb, func(fn func()) { fn() })
	return m, mb
}

func TestModelInitialization(t *testing.T) {
	m, _ := newTestModel(t)
	if len(m.Ports) != 2 {
		t.Fatalf("expected 2 ports, got %d", len(m.Ports))
	}
	if m.SelectedPort != "COM1" {
		t.Errorf("SelectedPort = %q, want COM1", m.SelectedPort)
	}
	if m.State != serial.StateDisconnected {
		t.Errorf("initial State = %v, want Disconnected", m.State)
	}
}

func TestModelOpenAndClose(t *testing.T) {
	m, mb := newTestModel(t)
	m.SelectedBaud = "115200"

	err := m.Open()
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	// Wait for background open goroutine to land in StateConnected
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && m.CurrentState() != serial.StateConnected {
		time.Sleep(5 * time.Millisecond)
	}
	if m.CurrentState() != serial.StateConnected {
		t.Fatalf("expected StateConnected, got %v", m.CurrentState())
	}

	// Verify mock port exists
	mp := mb.LastPort()
	if mp == nil {
		t.Fatal("mock port COM1 was not opened")
	}

	// Toggle DTR and RTS
	m.SetDTR(true)
	if !m.DTR {
		t.Error("DTR flag not set")
	}
	m.SetRTS(true)
	if !m.RTS {
		t.Error("RTS flag not set")
	}

	// Close
	err = m.Close()
	if err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if m.State != serial.StateDisconnected {
		t.Errorf("expected StateDisconnected, got %v", m.State)
	}
}

func TestModelSendASCIIAndHex(t *testing.T) {
	m, mb := newTestModel(t)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)

	mp := mb.LastPort()
	if mp == nil {
		t.Fatal("mock port nil")
	}

	// ASCII Send with CRLF
	m.SendFormat = "ASCII"
	m.SendNewline = "CRLF"
	m.SendInput = "PING"
	if err := m.Send(); err != nil {
		t.Fatalf("Send failed: %v", err)
	}

	written := mp.Written()
	if len(written) != 1 || string(written[0]) != "PING\r\n" {
		t.Errorf("written = %q, want PING\\r\\n", written)
	}
	if len(m.SendHistory) == 0 || m.SendHistory[0] != "PING" {
		t.Errorf("history[0] = %q, want PING", m.SendHistory[0])
	}

	// HEX Send uses the same newline option as ASCII.
	m.SendFormat = "HEX"
	m.SendInput = "01 02 03 0A"
	if err := m.Send(); err != nil {
		t.Fatalf("Send HEX failed: %v", err)
	}
	written = mp.Written()
	if len(written) != 2 || string(written[1]) != "\x01\x02\x03\x0a\r\n" {
		t.Fatalf("writes = %q, want PING with CRLF and HEX with CRLF", written)
	}
	m.SendInput, m.SendNewline = "", "LF"
	if err := m.Send(); err != nil {
		t.Fatal(err)
	}
	if got := mp.Written(); len(got) != 3 || string(got[2]) != "\n" {
		t.Fatalf("writes = %q, want a final LF-only write", got)
	}
}

func TestModelHandleRXFeedsTerminalAndChart(t *testing.T) {
	m, _ := newTestModel(t)

	telemetry := "温度:25.5, 湿度:60.2\r\n"
	m.HandleRX([]byte(telemetry))

	// Terminal should contain the text
	termText := m.Term.Text()
	if !strings.Contains(termText, "温度:25.5") {
		t.Errorf("terminal does not contain telemetry: %q", termText)
	}

	// Chart should have received 1 sample
	if m.Chart.Samples() != 1 {
		t.Errorf("chart samples = %d, want 1", m.Chart.Samples())
	}
	if m.Chart.Channel(0).Name() != "温度" {
		t.Errorf("channel 0 name = %q, want 温度", m.Chart.Channel(0).Name())
	}
}

func TestChartPauseKeepsTerminalReceiving(t *testing.T) {
	m, _ := newTestModel(t)
	m.HandleRX([]byte("1,2\n"))
	m.ChartPaused = true
	m.Chart.SetLive(false)
	m.HandleRX([]byte("3,4\n"))
	m.HandleRX([]byte("5,"))
	if got := m.Chart.Samples(); got != 1 {
		t.Fatalf("paused chart received %d samples, want 1", got)
	}
	if !strings.Contains(m.Term.Text(), "3,4") {
		t.Fatal("terminal stopped receiving while chart was paused")
	}
	m.ChartPaused = false
	m.HandleRX([]byte("6\n7,8\n"))
	if got := m.Chart.Samples(); got != 3 {
		t.Fatalf("resumed chart has %d samples, want 3", got)
	}
}

func TestModelTimedSend(t *testing.T) {
	m, mb := newTestModel(t)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)

	mp := mb.LastPort()
	m.SendInput = "TICK"
	m.SendFormat = "ASCII"
	m.SendNewline = "None"
	m.TimedSendIntervalMs = 20

	m.SetTimedSend(true)
	if !m.TimedSendEnabled {
		t.Fatal("TimedSendEnabled should be true")
	}

	// Wait for at least 2 ticks
	time.Sleep(70 * time.Millisecond)
	m.SetTimedSend(false)

	written := mp.Written()
	if len(written) < 2 {
		t.Errorf("expected at least 2 timed writes, got %d", len(written))
	}
}

func TestModelFileSend(t *testing.T) {
	m, mb := newTestModel(t)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)

	mp := mb.LastPort()

	// Create temp file
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "test.bin")
	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	if err := os.WriteFile(filePath, payload, 0644); err != nil {
		t.Fatal(err)
	}

	m.FilePath = filePath
	m.FileChunkSize = 10
	m.FileIntervalMs = 5

	if err := m.StartFileSend(); err != nil {
		t.Fatalf("StartFileSend failed: %v", err)
	}

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && m.IsFileSending() {
		time.Sleep(10 * time.Millisecond)
	}

	if m.IsFileSending() {
		t.Error("file sending did not finish in time")
	}

	var allWritten []byte
	for _, chunk := range mp.Written() {
		allWritten = append(allWritten, chunk...)
	}
	if string(allWritten) != string(payload) {
		t.Errorf("sent = %q, want %q", allWritten, payload)
	}
}

func TestModelConfigExportImport(t *testing.T) {
	m, _ := newTestModel(t)
	m.SelectedBaud, m.CustomBaud = "自定义", "250000"
	m.SelectedDataBits = "7"
	m.SelectedParity = "Odd"
	m.SelectedStopBits = "2"
	m.SelectedFlow = "RTS/CTS"
	m.HexMode = true
	m.ChartDelimiter, m.CustomDelimiter = "自定义", "|"
	m.ChartWindow = "1000"
	m.ApplyChartSettings()
	m.SendNewline, m.SendHistory = "LF", nil

	exported, err := m.ExportConfig()
	if err != nil {
		t.Fatalf("ExportConfig failed: %v", err)
	}

	m2, _ := newTestModel(t)
	if err := m2.ImportConfig(exported); err != nil {
		t.Fatalf("ImportConfig failed: %v", err)
	}

	if settings, err := m2.BuildSettings(); err != nil || settings.BaudRate != 250000 {
		t.Errorf("restored effective baud = %d, error %v, want 250000", settings.BaudRate, err)
	}
	if m2.SendNewline != "LF" || len(m2.SendHistory) != 0 {
		t.Errorf("restored newline=%q history=%v, want LF and empty history", m2.SendNewline, m2.SendHistory)
	}
	if m2.SelectedDataBits != "7" {
		t.Errorf("DataBits = %s, want 7", m2.SelectedDataBits)
	}
	if m2.SelectedParity != "Odd" {
		t.Errorf("Parity = %s, want Odd", m2.SelectedParity)
	}
	if m2.SelectedStopBits != "2" {
		t.Errorf("StopBits = %s, want 2", m2.SelectedStopBits)
	}
	if m2.SelectedFlow != "RTS/CTS" {
		t.Errorf("Flow = %s, want RTS/CTS", m2.SelectedFlow)
	}
	if !m2.HexMode {
		t.Error("HexMode should be true")
	}
	m2.HandleRX([]byte("a:1|b:2\n"))
	if m2.Chart.Samples() != 1 || m2.Chart.Channel(1).Name() != "b" {
		t.Fatal("the restored separator did not split two channels")
	}
	if m2.ChartWindow != "1000" {
		t.Errorf("ChartWindow = %s, want 1000", m2.ChartWindow)
	}
}

func TestModelApplyChartSettings(t *testing.T) {
	m, _ := newTestModel(t)

	m.ChartDelimiter = "自定义"
	m.CustomDelimiter = "#"
	m.ChartWindow = "500"
	m.ChartYAxisMode = "固定范围"
	m.ChartYMin = "10"
	m.ChartYMax = "80"
	m.ChartLineWidth = "4px"
	m.ChartShowGrid = false
	m.ChartShowPoints = true
	m.ChartFPSLimit = true
	m.ChartShowAxisValues = false
	m.ChartSmooth = true
	m.ChartSmoothWindow = "15"
	m.ChannelCustomNames[0] = "电压传感器"

	m.ApplyChartSettings()

	if m.Decoder.Delimiter != "#" {
		t.Errorf("expected delimiter '#', got %q", m.Decoder.Delimiter)
	}
	if m.Chart.AutoScale() {
		t.Error("expected autoscale == false")
	}
	lo, hi := m.Chart.FixedRange()
	if lo != 10 || hi != 80 {
		t.Errorf("expected fixed range (10, 80), got (%v, %v)", lo, hi)
	}
	if m.Chart.LineWidth() != 4.0 {
		t.Errorf("expected line width 4.0, got %v", m.Chart.LineWidth())
	}
	if m.Chart.ShowGrid() {
		t.Error("expected showGrid == false")
	}
	if !m.Chart.ShowPoints() {
		t.Error("expected showPoints == true")
	}
	if m.Chart.ShowAxisValues() {
		t.Error("expected showAxisValues == false")
	}
	if !m.Chart.Smooth() {
		t.Error("expected smooth == true")
	}
	if m.Chart.SmoothWindow() != 15 {
		t.Errorf("expected smooth window 15, got %d", m.Chart.SmoothWindow())
	}
	if m.Chart.Channel(0).Name() != "电压传感器" {
		t.Errorf("expected channel 0 name '电压传感器', got %q", m.Chart.Channel(0).Name())
	}
}

// queuedUpdater stands in for win.Update: callbacks arrive from the reader
// goroutine, are queued, and the test runs them on its own goroutine — the
// one that would build the view. Draining is therefore serialised with the
// assertions, which is what the production model relies on.
type queuedUpdater struct {
	mu    sync.Mutex
	queue []func()
}

func (q *queuedUpdater) update(fn func()) {
	q.mu.Lock()
	q.queue = append(q.queue, fn)
	q.mu.Unlock()
}

// drain runs every queued callback, including the ones they queue.
func (q *queuedUpdater) drain() {
	for {
		q.mu.Lock()
		batch := q.queue
		q.queue = nil
		q.mu.Unlock()
		if len(batch) == 0 {
			return
		}
		for _, fn := range batch {
			fn()
		}
	}
}

func TestHandleRXEmptiesTheSessionRing(t *testing.T) {
	// The app draws from the OnRX callback, not from Session.RXBuffer, so
	// the polling ring would fill behind the view and eventually make the
	// statistics card report an "溢出" for bytes that were displayed. Every
	// handled chunk empties it; the byte counters and rates are untouched.
	mb := serial.NewMockBackend(
		serial.PortInfo{Name: "COM1", Description: "Test Port 1", IsUSB: true},
		serial.PortInfo{Name: "COM2", Description: "Test Port 2"},
	)
	queue := &queuedUpdater{}
	m := New(mb, queue.update)
	if err := m.Open(); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() {
		_ = m.Close()
		queue.drain()
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		queue.drain()
		if m.CurrentState() == serial.StateConnected {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	port := mb.LastPort()
	if port == nil {
		t.Fatal("the mock port was not opened")
	}

	payload := bytes.Repeat([]byte("0123456789"), 64) // 640 bytes
	if err := port.Receive(payload); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	// The counters are updated before the callback runs, so wait for both:
	// the bytes counted and the ring emptied by HandleRX.
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		queue.drain()
		st := m.Session.Stats()
		if st.RXBytes >= uint64(len(payload)) && st.RXBuffered == 0 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}

	st := m.Session.Stats()
	if st.RXBytes != uint64(len(payload)) {
		t.Fatalf("RXBytes = %d, want %d", st.RXBytes, len(payload))
	}
	if st.RXBuffered != 0 {
		t.Errorf("the polling ring still holds %d bytes after HandleRX", st.RXBuffered)
	}
	if st.OverflowBytes != 0 {
		t.Errorf("OverflowBytes = %d, want 0 for a ring the view empties", st.OverflowBytes)
	}
}

func TestVirtualDeviceRunsAtSelectedRateAndReportsTraffic(t *testing.T) {
	// Two rate defects meet on the virtual device: the sampling rate picked
	// in the form never reached it (Open returns before the port exists),
	// and the traffic meter measured "since the previous Stats call", which
	// the view calls every frame. The device must stream at the selected
	// rate, and the meter must show the bytes arriving at that rate.
	q := &queuedUpdater{}
	m := New(serial.NewAppBackend(nil), q.update)
	m.SelectedBaud = "115200"
	m.SelectedRate = "500 Hz (2 ms - 超高速)"

	if err := m.Open(); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer m.Close()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		q.drain()
		if m.CurrentState() == serial.StateConnected {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	q.drain()
	if got := m.CurrentState(); got != serial.StateConnected {
		t.Fatalf("state = %v, want Connected", got)
	}

	// Session.State() flips on the reader goroutine, while the model applies the
	// virtual device's rate from the queued state-change callback — the one the
	// UI thread runs. Seeing Connected is therefore not enough: wait for the
	// setting to land, draining as the view loop would.
	var vp *serial.VirtualPort
	for time.Now().Before(deadline) {
		q.drain()
		if port, ok := m.Session.Port().(*serial.VirtualPort); ok {
			vp = port
			if port.Interval() == 2*time.Millisecond {
				break
			}
		}
		time.Sleep(time.Millisecond)
	}
	if vp == nil {
		t.Fatalf("port is %T, want *serial.VirtualPort", m.Session.Port())
	}
	if got := vp.Interval(); got != 2*time.Millisecond {
		t.Fatalf("emission interval = %v, want the selected 2 ms (500 Hz)", got)
	}

	// Stream for a while, draining on this goroutine as the UI thread
	// would, and count the samples that reach the chart.
	start := time.Now()
	startSamples := m.Chart.Samples()
	for time.Since(start) < 1200*time.Millisecond {
		q.drain()
		time.Sleep(5 * time.Millisecond)
	}
	q.drain()
	elapsed := time.Since(start).Seconds()
	samples := m.Chart.Samples() - startSamples
	if got := float64(samples) / elapsed; got < 400 {
		t.Errorf("chart received %.1f samples/s, so the selected 500 Hz was not applied", got)
	}

	if _, rx := m.TrafficRates(); rx <= 0 {
		t.Errorf("RX traffic rate = %v B/s while the device streams", rx)
	}
}
