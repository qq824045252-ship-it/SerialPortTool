package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/commands"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestFramingIdleTimeoutSplitsHexLines(t *testing.T) {
	m, _ := queuedModel(serial.NewMockBackend(serial.PortInfo{Name: "COM1"}))
	defer m.stopFramingTimer()
	m.HexMode = true
	m.ShowTimestamp = false
	m.FramingMode = "idle"
	m.FramingIdleMs = 20
	if err := m.ApplyFramingSettings(); err != nil {
		t.Fatal(err)
	}
	t0 := time.Unix(100, 0)
	m.handleRXAt([]byte{0x01, 0x02}, t0)
	if got := strings.TrimSpace(m.Term.Text()); got != "" {
		t.Fatalf("idle framer displayed bytes before the frame completed: %q", got)
	}
	m.handleRXAt([]byte{0xAA}, t0.Add(5*time.Millisecond))
	if got := strings.TrimSpace(m.Term.Text()); got != "" {
		t.Fatalf("short gap split the frame: %q", got)
	}
	// A gap over the idle timeout completes the previous frame and starts a new one.
	m.handleRXAt([]byte{0xBB}, t0.Add(30*time.Millisecond))
	if got := strings.TrimSpace(m.Term.Text()); got != "01 02 AA" {
		t.Fatalf("completed frame = %q, want 01 02 AA", got)
	}
	m.FlushFraming(t0.Add(60 * time.Millisecond))
	if got := strings.TrimSpace(m.Term.Text()); !strings.Contains(got, "BB") {
		t.Fatalf("flushed tail missing: %q", got)
	}
}

func TestFramingDelimiterSplitsStickyFrames(t *testing.T) {
	m, _ := newTestModel(t)
	m.HexMode = true
	m.ShowTimestamp = false
	m.FramingMode = "delimiter"
	m.FramingDelimiter = "\\n"
	if err := m.ApplyFramingSettings(); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(200, 0)
	m.handleRXAt([]byte{0xAA, '\n', 0xBB, 0xCC}, at)
	if got := strings.TrimSpace(m.Term.Text()); got != "AA" {
		t.Fatalf("first delimiter frame = %q, want AA", got)
	}
	m.handleRXAt([]byte{'\n'}, at.Add(time.Millisecond))
	if got := strings.TrimSpace(m.Term.Text()); got != "AA\nBB CC" && got != "AA\r\nBB CC" {
		// Terminal text lines: AA then BB CC.
		if !strings.Contains(got, "BB CC") {
			t.Fatalf("split frame = %q, want BB CC on the next line", got)
		}
	}
}

func TestFramingValidation(t *testing.T) {
	m, _ := newTestModel(t)
	m.FramingMode = "idle"
	m.FramingIdleMs = 1
	if err := m.ApplyFramingSettings(); err == nil {
		t.Fatal("idle timeout 1 ms accepted")
	}
	m.FramingMode = "delimiter"
	m.FramingDelimiter = ""
	if err := m.ApplyFramingSettings(); err == nil {
		t.Fatal("empty delimiter accepted")
	}
	m.FramingDelimiter = "hex:AA55"
	if err := m.ApplyFramingSettings(); err != nil {
		t.Fatalf("hex delimiter rejected: %v", err)
	}
}

func TestHexModeShowsRawBytesUnderNonUTF8Encoding(t *testing.T) {
	for _, enc := range []string{"GBK", "Latin-1"} {
		m, _ := newTestModel(t)
		m.HexMode = true
		m.ShowTimestamp = false
		if err := m.SetTerminalEncoding(enc); err != nil {
			t.Fatal(err)
		}
		// 0xCE 0xC2 is GBK for 温; in HEX mode the raw wire bytes must show,
		// never the UTF-8 transcoding (E6 B8 A9).
		m.handleRXAt([]byte{0xCE, 0xC2}, time.Unix(1, 0))
		if got := strings.TrimSpace(m.Term.Text()); got != "CE C2" {
			t.Fatalf("%s HEX mode displayed %q, want raw CE C2", enc, got)
		}
	}
}

func TestGBKAndLatin1Decoding(t *testing.T) {
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("温度:24.5\n"))
	if err != nil {
		t.Fatal(err)
	}
	m, _ := newTestModel(t)
	m.ShowTimestamp = false
	if err := m.SetTerminalEncoding("GBK"); err != nil {
		t.Fatal(err)
	}
	// Split a multi-byte GBK character across reads.
	split := 1
	m.handleRXAt(gbk[:split], time.Unix(1, 0))
	m.handleRXAt(gbk[split:], time.Unix(1, 1))
	text := m.Term.Text()
	if !strings.Contains(text, "温度") {
		t.Fatalf("GBK terminal text = %q, want 温度", text)
	}
	if m.Chart.Samples() != 1 || m.Chart.Channel(0).Name() != "温度" {
		t.Fatalf("GBK telemetry: samples=%d name=%q", m.Chart.Samples(), m.Chart.Channel(0).Name())
	}

	m2, _ := newTestModel(t)
	m2.ShowTimestamp = false
	if err := m2.SetTerminalEncoding("Latin-1"); err != nil {
		t.Fatal(err)
	}
	m2.handleRXAt([]byte{0x63, 0x61, 0x66, 0xE9, '\n'}, time.Unix(2, 0))
	if got := m2.Term.Text(); !strings.Contains(got, "café") {
		t.Fatalf("Latin-1 text = %q, want café", got)
	}
	if err := m2.SetTerminalEncoding("UTF-16"); err == nil {
		t.Fatal("unknown encoding accepted")
	}
}

func TestCommandPresetSendAndQueue(t *testing.T) {
	m, mb := newTestModel(t)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for m.CurrentState() != serial.StateConnected && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	port := mb.LastPort()
	if port == nil {
		t.Fatal("no port opened")
	}
	m.CommandPresets = []commands.Preset{
		{Name: "crc", Payload: "01 03 00 00", Format: "HEX", Checksum: commands.ChecksumCRC16Modbus},
		{Name: "at", Payload: "AT", Format: "ASCII", Newline: "CRLF"},
	}
	m.ensurePresetSelection()

	if err := m.SendCommandPreset(0); err != nil {
		t.Fatalf("SendCommandPreset: %v", err)
	}
	want, _ := m.CommandPresets[0].Encode()
	if got := port.Written(); len(got) != 1 || !bytes.Equal(got[0], want) {
		t.Fatalf("writes = %x, want %x", got, want)
	}

	// No selection is an error, not a silent no-op.
	m.SetPresetQueue(true)
	if m.PresetQueueRunning || !m.StatusIsError {
		t.Fatalf("empty queue: running=%v status=%q", m.PresetQueueRunning, m.StatusMessage)
	}

	m.PresetSelected = []bool{true, true}
	m.PresetQueueIntervalMs = 5
	m.SetPresetQueue(true)
	if !m.PresetQueueRunning {
		t.Fatalf("queue did not start: %s", m.StatusMessage)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(port.Written()) < 4 {
		time.Sleep(2 * time.Millisecond)
	}
	m.SetPresetQueue(false)
	if m.PresetQueueRunning {
		t.Fatal("queue still running after stop")
	}
	writes := port.Written()
	if len(writes) < 4 {
		t.Fatalf("queue wrote %d times, want >= 4", len(writes))
	}
	want0, _ := m.CommandPresets[0].Encode()
	want1, _ := m.CommandPresets[1].Encode()
	if !bytes.Equal(writes[1], want0) || !bytes.Equal(writes[2], want1) {
		t.Fatalf("queue order = %x, want alternating presets", writes[1:3])
	}
	_ = m.Close()
}

func TestCommandPresetConfigRoundTripAndVersion(t *testing.T) {
	m, _ := newTestModel(t)
	m.FramingMode = "idle"
	m.FramingModeLabel = framingModeLabel("idle")
	m.FramingIdleMs = 35
	m.FramingDelimiter = "\\r\\n"
	m.TerminalEncoding = "GBK"
	m.CommandPresets = []commands.Preset{{Group: "g", Name: "cmd", Payload: "01 02", Format: "HEX", Newline: "LF", Checksum: "XOR"}}
	m.PresetQueueIntervalMs = 250

	data, err := m.ExportConfig()
	if err != nil {
		t.Fatalf("ExportConfig: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if raw["config_version"] != float64(ConfigVersion) {
		t.Fatalf("config_version = %v, want %d", raw["config_version"], ConfigVersion)
	}
	if raw["framing_mode"] != "idle" || raw["terminal_encoding"] != "GBK" {
		t.Fatalf("exported framing/encoding = %v/%v", raw["framing_mode"], raw["terminal_encoding"])
	}

	m2, _ := newTestModel(t)
	if err := m2.ImportConfig(data); err != nil {
		t.Fatalf("ImportConfig: %v", err)
	}
	if m2.FramingMode != "idle" || m2.FramingIdleMs != 35 || m2.FramingDelimiter != "\\r\\n" {
		t.Fatalf("restored framing = %q %v %q", m2.FramingMode, m2.FramingIdleMs, m2.FramingDelimiter)
	}
	if m2.TerminalEncoding != "GBK" {
		t.Fatalf("restored encoding = %q", m2.TerminalEncoding)
	}
	if len(m2.CommandPresets) != 1 || m2.CommandPresets[0].Name != "cmd" {
		t.Fatalf("restored presets = %+v", m2.CommandPresets)
	}
	if m2.PresetQueueIntervalMs != 250 {
		t.Fatalf("restored queue interval = %v", m2.PresetQueueIntervalMs)
	}

	if err := m2.ImportConfig([]byte(`{"config_version":99}`)); err == nil {
		t.Fatal("future config version accepted")
	}
	if err := m2.ImportConfig([]byte(`{"framing_mode":"bogus"}`)); err == nil {
		t.Fatal("unknown framing mode accepted")
	}
	if err := m2.ImportConfig([]byte(`{"framing_mode":"idle","framing_idle_ms":1000}`)); err == nil {
		t.Fatal("out-of-range idle timeout accepted")
	}
	if err := m2.ImportConfig([]byte(`{"command_presets":[{"name":"","payload":"AT"}]}`)); err == nil {
		t.Fatal("empty preset name accepted")
	}
}

func TestTerminalExportAndCopy(t *testing.T) {
	mb := serial.NewMockBackend(serial.PortInfo{Name: "COM1", Description: "Test"})
	m, updates := queuedModel(mb)
	m.Term.Append([]byte("hello\n世界\n"))

	text, err := m.TerminalExportText("text")
	if err != nil {
		t.Fatal(err)
	}
	if string(text) != m.Term.Text() {
		t.Fatalf("text export = %q, want %q", text, m.Term.Text())
	}
	hexData, err := m.TerminalExportText("hex")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(hexData), "00000000") || !strings.Contains(string(hexData), "68 65 6c 6c 6f") {
		t.Fatalf("hex dump = %q", hexData)
	}
	if _, err := m.TerminalExportText("bogus"); err == nil {
		t.Fatal("unknown export kind accepted")
	}

	dest := filepath.Join(t.TempDir(), "terminal.log")
	m.TerminalExportDialog = func(kind string) (string, error) { return dest, nil }
	m.ChooseTerminalExport("text")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		drainUpdates(updates)
		if _, err := os.Stat(dest); err == nil {
			break
		}
		time.Sleep(time.Millisecond)
	}
	drainUpdates(updates)
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("export file: %v", err)
	}
	if string(got) != m.Term.Text() {
		t.Fatalf("export file = %q", got)
	}

	// The toolbar copy button writes the terminal text to the clipboard.
	tt := ui.NewTester(m.View, 1120, 760)
	tt.Frame()
	if err := tt.Click("复制终端"); err != nil {
		t.Fatalf("click 复制终端: %v", err)
	}
	tt.Frame()
	if tt.Clipboard() != m.Term.Text() {
		t.Fatalf("clipboard = %q, want terminal text", tt.Clipboard())
	}
}

func TestTerminalRailSearchFilterAndHighlightUI(t *testing.T) {
	m, _ := newTestModel(t)
	m.Term.Append([]byte("ERROR one\nok\nERROR two\n"))
	m.TerminalSettingsOpen = true
	tt := ui.NewTester(m.View, 1120, 760)
	tt.Frame()

	if err := tt.Click("只显示匹配行"); err != nil {
		t.Fatalf("click filter checkbox: %v", err)
	}
	tt.Frame()
	if !m.TerminalFilter {
		t.Fatal("filter checkbox did not update the model")
	}

	// Type into the focused search box (Ctrl+F path also tested below).
	m.TerminalSearchFocus = true
	tt.Frame()
	tt.Type("ERROR")
	tt.Frame()
	if m.TerminalSearch != "ERROR" {
		t.Fatalf("typed search = %q, want ERROR", m.TerminalSearch)
	}
	if m.Term.SearchMatchCount() != 2 || !m.Term.FilterOn() {
		t.Fatalf("matches=%d filter=%v", m.Term.SearchMatchCount(), m.Term.FilterOn())
	}
	if got := m.Term.FilteredText(); got != "ERROR one\nERROR two" {
		t.Fatalf("filtered text = %q", got)
	}
	// Scroll the rail to the search section buttons.
	tt.Scroll(950, 400, 0, 600)
	tt.Frame()
	if err := tt.Click("下一个"); err != nil {
		t.Fatalf("click next: %v", err)
	}
	if m.Term.SearchLine() != 2 {
		t.Fatalf("next match line = %d, want 2", m.Term.SearchLine())
	}
	// Highlight keywords apply from the rail fields.
	m.TerminalHighlights[0] = "ERROR"
	m.applyTerminalHighlights()
	if len(m.Term.Highlights()) != 1 {
		t.Fatalf("highlights = %+v", m.Term.Highlights())
	}
}

func TestKeyboardShortcuts(t *testing.T) {
	mb := serial.NewMockBackend(serial.PortInfo{Name: "COM1", Description: "Test"})
	m, updates := queuedModel(mb)
	tt := ui.NewTester(m.View, 1120, 760)
	tt.Frame()

	// Ctrl+L clears the terminal.
	m.Term.Append([]byte("data\n"))
	tt.Key(ui.Cmd, ui.KeyL)
	tt.Frame()
	if m.Term.Text() != "" {
		t.Fatalf("Ctrl+L did not clear terminal: %q", m.Term.Text())
	}

	// Ctrl+O toggles the connection.
	tt.Key(ui.Cmd, ui.KeyO)
	waitForState(t, m, updates, serial.StateConnected)
	tt.Frame()
	if m.CurrentState() != serial.StateConnected {
		t.Fatalf("Ctrl+O did not open: %v", m.CurrentState())
	}

	// Ctrl+P toggles pause.
	tt.Key(ui.Cmd, ui.KeyP)
	tt.Frame()
	if !m.Paused {
		t.Fatal("Ctrl+P did not pause")
	}
	tt.Key(ui.Cmd, ui.KeyP)
	tt.Frame()
	if m.Paused {
		t.Fatal("Ctrl+P did not resume")
	}

	// Ctrl+F opens the terminal rail with the search box focused.
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if !m.TerminalSettingsOpen {
		t.Fatal("Ctrl+F did not open the terminal rail")
	}
	if !tt.HasText("终端设置") {
		t.Fatalf("terminal rail not rendered: %q", tt.Texts())
	}

	// Ctrl+/ toggles the shortcut panel.
	tt.Key(ui.Cmd, ui.KeySlash)
	tt.Frame()
	if !m.ShortcutsOpen || !tt.HasText("快捷键 (Shortcuts)") {
		t.Fatalf("Ctrl+/ did not show the shortcut panel: open=%v", m.ShortcutsOpen)
	}
	tt.Key(ui.Cmd, ui.KeySlash)
	tt.Frame()
	if m.ShortcutsOpen {
		t.Fatal("Ctrl+/ did not hide the shortcut panel")
	}

	// Ctrl+Enter sends the current input.
	m.SendInput = "PING"
	m.SendNewline = "None"
	tt.Key(ui.Cmd, ui.KeyEnter)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if mp := mb.LastPort(); mp != nil && mp.WrittenString() == "PING" {
			break
		}
		drainUpdates(updates)
		time.Sleep(time.Millisecond)
	}
	if mp := mb.LastPort(); mp == nil || mp.WrittenString() != "PING" {
		t.Fatalf("Ctrl+Enter did not send: %v", mp)
	}

	// Ctrl+R starts and stops recording on the configured path.
	path := filepath.Join(t.TempDir(), "shortcut.db")
	m.recording.Path = path
	tt.Key(ui.Cmd, ui.KeyR)
	tt.Frame()
	if m.recording.active == nil {
		t.Fatalf("Ctrl+R did not start recording: %s", m.StatusMessage)
	}
	tt.Key(ui.Cmd, ui.KeyR)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && (m.recording.active != nil || m.recording.closing != nil) {
		drainUpdates(updates)
		time.Sleep(time.Millisecond)
	}
	if m.recording.active != nil || m.recording.closing != nil {
		t.Fatal("Ctrl+R did not stop recording")
	}
	_ = m.Close()
}

func TestConfigWriteAtomicLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.json")
	if err := writeConfigFile(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := writeConfigFile(path, []byte("second")); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "second" {
		t.Fatalf("config = %q, %v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".serial-config-") {
			t.Fatalf("temporary file left behind: %s", e.Name())
		}
	}
}
