package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/servi/SerialPortTool/internal/serial"
	"github.com/servi/SerialPortTool/internal/uikit"
)

// Standard options for serial connection dropdowns.
var (
	BaudRateOptions = []string{
		"9600", "19200", "38400", "57600", "115200",
		"230400", "460800", "921600", "1000000",
		"1500000", "2000000", "3000000", "自定义",
	}
	StreamingRateOptions = []string{
		"50 Hz (20 ms - 标准)",
		"100 Hz (10 ms - 快速)",
		"200 Hz (5 ms - 极速)",
		"500 Hz (2 ms - 超高速)",
		"20 Hz (50 ms)",
		"10 Hz (100 ms)",
	}
	DataBitsOptions = []string{"8", "7", "6", "5"}
	ParityOptions   = []string{"None", "Odd", "Even"}
	StopBitsOptions = []string{"1", "2"}
	FlowOptions     = []string{"None", "RTS/CTS", "XON/XOFF"}

	SendFormatOptions  = []string{"ASCII", "HEX"}
	SendNewlineOptions = []string{"CRLF", "LF", "CR", "None"}
	DelimiterOptions   = []string{",", " ", "\\t", ";", "自定义"}
	ChartWindowOptions = []string{"100", "200", "500", "1000", "2000", "5000"}
	TabLabels          = []string{"终端 (Terminal)", "实时曲线 (Chart)", "文件传输 (File)", "配置 (Config)", "示波器 (Scope)"}
)

// Model holds the state and controllers for the native UI serial assistant.
type Model struct {
	Backend                                                                                serial.Backend
	Session                                                                                *serial.Session
	Term                                                                                   *uikit.Terminal
	Chart                                                                                  *uikit.Chart
	Decoder                                                                                *TelemetryDecoder
	Scope                                                                                  *Oscilloscope
	ScopePlot                                                                              *uikit.Scope
	ScopePaused                                                                            bool
	ScopeSettingsOpen                                                                      bool
	ScopeLevel, ScopeChannel, ScopeEdge, ScopeTiming, ScopeRate, ScopeWindow, ScopeMessage string
	scopeNames                                                                             map[string]int
	scopeLast                                                                              ScopeFrame
	cursor                                                                                 scopeCursorState
	ScopePre, ScopePost                                                                    string
	Updater                                                                                func(func())

	// Port form selections
	Ports            []serial.PortInfo
	PortNames        []string
	SelectedPort     string
	SelectedBaud     string
	CustomBaud       string
	SelectedRate     string
	SelectedDataBits string
	SelectedParity   string
	SelectedStopBits string
	SelectedFlow     string

	// Model mutex
	mu sync.RWMutex

	// Connection & Modem state
	State     serial.State
	LastError string
	Stats     serial.Stats
	DTR       bool
	RTS       bool
	Paused    bool

	// Terminal options
	HexMode       bool
	ShowTimestamp bool
	Autoscroll    bool

	// Send options
	SendInput           string
	SendFormat          string
	SendNewline         string
	SendHistory         []string
	TimedSendEnabled    bool
	TimedSendIntervalMs float64
	timedSendCancel     context.CancelFunc
	timedSendMu         sync.Mutex

	// File send options
	FilePath       string
	FileChunkSize  float64
	FileIntervalMs float64
	FileSending    bool
	FileSentBytes  int
	FileTotalBytes int
	fileCancel     context.CancelFunc
	fileMu         sync.Mutex

	// Chart options & panel states
	ChartDelimiter      string
	CustomDelimiter     string
	ChartWindow         string
	ChartFormat         string
	ChartYAxisMode      string // "自动缩放", "固定范围"
	ChartYMin           string // default "0"
	ChartYMax           string // default "100"
	ChartLineWidth      string // "1px", "2px", "3px", "4px", "5px"
	ChartShowGrid       bool   // default true
	ChartShowPoints     bool   // default false
	ChartFPSLimit       bool   // default false
	ChartShowAxisValues bool   // default true
	ChartSmooth         bool   // default false
	ChartSmoothWindow   string // default "10"
	ChannelCustomNames  [20]string
	ChartSettingsOpen   bool
	ChartSeriesOpen     bool
	ChartPaused         bool

	// UI Navigation
	Tab           int
	StatusMessage string
	StatusIsError bool
}

// New creates a new application model with initialized controllers.
func New(backend serial.Backend, updater func(func())) *Model {
	if backend == nil {
		backend = serial.NewAppBackend(nil)
	}
	if updater == nil {
		updater = func(fn func()) { fn() }
	}

	session := serial.NewSession(backend)
	term := uikit.NewTerminal(uikit.DefaultTerminalCapacity)
	chart := uikit.NewChart(uikit.DefaultChannels, uikit.DefaultPointsPerChannel)
	decoder := NewTelemetryDecoder(",")
	scope, _ := NewMultiChannelOscilloscope(5000, uikit.DefaultChannels)

	m := &Model{
		Backend:             backend,
		Session:             session,
		Term:                term,
		Chart:               chart,
		Decoder:             decoder,
		Scope:               scope,
		ScopePlot:           uikit.NewScope(uikit.DefaultChannels, 10*time.Second, 5000),
		ScopeLevel:          "0",
		ScopeChannel:        "1",
		ScopeEdge:           "上升沿",
		ScopeTiming:         "接收时间",
		ScopeRate:           "100",
		ScopeWindow:         "10",
		ScopePre:            "100",
		ScopePost:           "100",
		cursor:              scopeCursorState{A: "0", B: "0", Result: "暂停或完成捕获后应用游标"},
		scopeNames:          make(map[string]int),
		Updater:             updater,
		SelectedBaud:        "115200",
		CustomBaud:          "115200",
		SelectedRate:        "50 Hz (20 ms - 标准)",
		SelectedDataBits:    "8",
		SelectedParity:      "None",
		SelectedStopBits:    "1",
		SelectedFlow:        "None",
		HexMode:             false,
		ShowTimestamp:       true,
		Autoscroll:          true,
		SendFormat:          "ASCII",
		SendNewline:         "CRLF",
		SendHistory:         []string{"AT", "AT+VERSION", "HELLO"},
		TimedSendIntervalMs: 1000,
		FileChunkSize:       256,
		FileIntervalMs:      50,
		ChartDelimiter:      ",",
		CustomDelimiter:     "",
		ChartWindow:         "2000",
		ChartFormat:         "CSV",
		ChartYAxisMode:      "自动缩放",
		ChartYMin:           "0",
		ChartYMax:           "100",
		ChartLineWidth:      "2px",
		ChartShowGrid:       true,
		ChartShowPoints:     false,
		ChartFPSLimit:       false,
		ChartShowAxisValues: true,
		ChartSmooth:         false,
		ChartSmoothWindow:   "10",
		Tab:                 0,
	}

	for i := 1; i < uikit.DefaultChannels; i++ {
		m.ScopePlot.SetVisible(i, false)
	}

	session.OnStateChange(func(st serial.State) {
		m.Updater(func() {
			m.mu.Lock()
			m.State = st
			if st == serial.StateConnected {
				m.StatusMessage = fmt.Sprintf("已连接到 %s", m.SelectedPort)
				m.StatusIsError = false
			} else if st == serial.StateError {
				m.StatusMessage = "连接出错"
				m.StatusIsError = true
			} else if st == serial.StateDisconnected {
				m.StatusMessage = "已断开连接"
				m.StatusIsError = false
			}
			m.mu.Unlock()
			if st == serial.StateConnected && m.Session.Settings().Port == serial.VirtualIOTPortName {
				// Open returns before the driver has handed out a port, so
				// the virtual device's sampling rate has to be applied here,
				// once the port exists. A real serial line has no sampling
				// rate to set: its throughput follows the baud rate and the
				// traffic, so the control is not even listed for it.
				m.applyStreamingRate(m.SelectedRate)
			}
		})
	})

	session.OnRX(func(data []byte) {
		received := time.Now()
		m.Updater(func() {
			m.handleRXAt(data, received)
		})
	})

	m.RefreshPorts()
	return m
}

// RefreshPorts enumerates available serial devices.
func (m *Model) RefreshPorts() {
	ports, err := m.Backend.Ports()
	if err != nil {
		m.LastError = err.Error()
		return
	}
	m.Ports = ports
	names := make([]string, 0, len(ports))
	for _, p := range ports {
		names = append(names, p.Name)
	}
	m.PortNames = names

	// Ensure selected port is valid
	found := false
	for _, name := range names {
		if name == m.SelectedPort {
			found = true
			break
		}
	}
	if !found {
		if len(names) > 0 {
			m.SelectedPort = names[0]
		} else {
			m.SelectedPort = serial.VirtualIOTPortName
			m.PortNames = []string{serial.VirtualIOTPortName}
		}
	}
}

// BuildSettings compiles current form selections into serial.Settings.
func (m *Model) BuildSettings() (serial.Settings, error) {
	baudStr := m.SelectedBaud
	if baudStr == "自定义" {
		baudStr = strings.TrimSpace(m.CustomBaud)
		if baudStr == "" {
			return serial.Settings{}, fmt.Errorf("请输入自定义波特率")
		}
	}
	baud, err := strconv.Atoi(baudStr)
	if err != nil {
		return serial.Settings{}, fmt.Errorf("波特率无效: %s", baudStr)
	}
	dataBits, err := strconv.Atoi(m.SelectedDataBits)
	if err != nil {
		return serial.Settings{}, fmt.Errorf("数据位无效: %s", m.SelectedDataBits)
	}
	stopBits, err := strconv.Atoi(m.SelectedStopBits)
	if err != nil {
		return serial.Settings{}, fmt.Errorf("停止位无效: %s", m.SelectedStopBits)
	}

	var parity serial.Parity
	switch m.SelectedParity {
	case "Odd":
		parity = serial.ParityOdd
	case "Even":
		parity = serial.ParityEven
	default:
		parity = serial.ParityNone
	}

	var flow serial.FlowControl
	switch m.SelectedFlow {
	case "RTS/CTS":
		flow = serial.FlowRTSCTS
	case "XON/XOFF":
		flow = serial.FlowXonXoff
	default:
		flow = serial.FlowNone
	}

	s := serial.Settings{
		Port:        m.SelectedPort,
		BaudRate:    baud,
		DataBits:    serial.DataBits(dataBits),
		Parity:      parity,
		StopBits:    serial.StopBits(stopBits),
		FlowControl: flow,
	}

	return s, s.Validate()
}

// CurrentState returns the active state of the serial session.
func (m *Model) CurrentState() serial.State {
	return m.Session.State()
}

// streamingInterval maps a sampling-rate option label to the telemetry
// emission interval it names. An unknown label falls back to the standard
// 50 Hz the form starts on.
func streamingInterval(rateStr string) time.Duration {
	switch {
	case strings.Contains(rateStr, "500 Hz") || strings.Contains(rateStr, "2 ms"):
		return 2 * time.Millisecond
	case strings.Contains(rateStr, "200 Hz") || strings.Contains(rateStr, "5 ms"):
		return 5 * time.Millisecond
	case strings.Contains(rateStr, "100 Hz") || strings.Contains(rateStr, "10 ms"):
		return 10 * time.Millisecond
	case strings.Contains(rateStr, "50 Hz") || strings.Contains(rateStr, "20 ms"):
		return 20 * time.Millisecond
	case strings.Contains(rateStr, "20 Hz") || strings.Contains(rateStr, "50 ms"):
		return 50 * time.Millisecond
	case strings.Contains(rateStr, "10 Hz") || strings.Contains(rateStr, "100 ms"):
		return 100 * time.Millisecond
	default:
		return 20 * time.Millisecond
	}
}

// SetStreamingRate records the selected sampling rate and applies it to the
// live connection, if the port supports one.
func (m *Model) SetStreamingRate(rateStr string) {
	m.SelectedRate = rateStr
	m.applyStreamingRate(rateStr)
}

// applyStreamingRate hands an interval to the open port. It is separate from
// SetStreamingRate because a connection lands after Open returns: the state
// callback applies the current selection there, without rewriting the model
// field from the driver's goroutine.
func (m *Model) applyStreamingRate(rateStr string) {
	d := streamingInterval(rateStr)
	if p := m.Session.Port(); p != nil {
		if setter, ok := p.(serial.IntervalSetter); ok {
			setter.SetInterval(d)
		}
	}
}

// Open initiates connection to the selected serial port.
func (m *Model) Open() error {
	s, err := m.BuildSettings()
	if err != nil {
		m.LastError = err.Error()
		m.StatusMessage = err.Error()
		m.StatusIsError = true
		return err
	}
	m.LastError = ""
	return m.Session.Open(s)
}

// Close closes the active serial session and cancels timed tasks.
func (m *Model) Close() error {
	m.SetTimedSend(false)
	m.CancelFileSend()
	return m.Session.Close()
}

// ToggleConnection opens or closes the port depending on current state.
func (m *Model) ToggleConnection() {
	st := m.Session.State()
	if st == serial.StateConnected || st == serial.StateOpening {
		_ = m.Close()
	} else {
		_ = m.Open()
	}
}

// Send transmits the current SendInput according to format and newline rules.
func (m *Model) Send() error {
	if m.Session.State() != serial.StateConnected {
		m.LastError = "串口未连接"
		return serial.ErrNotOpen
	}

	input := m.SendInput
	if len(input) == 0 {
		return nil
	}

	// Record history
	m.addHistory(input)

	if m.SendFormat == "HEX" {
		_, err := m.Session.Send(true, input, false)
		if err != nil {
			m.LastError = err.Error()
			return err
		}
		return nil
	}

	// ASCII mode: append chosen newline
	appendNL := false
	payload := input
	switch m.SendNewline {
	case "CRLF":
		appendNL = true
	case "LF":
		payload += "\n"
	case "CR":
		payload += "\r"
	}

	_, err := m.Session.Send(false, payload, appendNL)
	if err != nil {
		m.LastError = err.Error()
		return err
	}
	return nil
}

func (m *Model) addHistory(item string) {
	if len(m.SendHistory) > 0 && m.SendHistory[0] == item {
		return
	}
	m.SendHistory = append([]string{item}, m.SendHistory...)
	if len(m.SendHistory) > 20 {
		m.SendHistory = m.SendHistory[:20]
	}
}

// SetTimedSend starts or stops periodic transmission.
func (m *Model) SetTimedSend(enabled bool) {
	m.timedSendMu.Lock()
	defer m.timedSendMu.Unlock()

	if m.TimedSendEnabled == enabled {
		return
	}
	m.TimedSendEnabled = enabled

	if !enabled {
		if m.timedSendCancel != nil {
			m.timedSendCancel()
			m.timedSendCancel = nil
		}
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.timedSendCancel = cancel

	interval := time.Duration(m.TimedSendIntervalMs) * time.Millisecond
	if interval < 10*time.Millisecond {
		interval = 1000 * time.Millisecond
	}

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.Updater(func() {
					if m.Session.State() == serial.StateConnected {
						_ = m.Send()
					}
				})
			}
		}
	}()
}

// StartFileSend begins chunked file transmission.
func (m *Model) StartFileSend() error {
	m.fileMu.Lock()
	defer m.fileMu.Unlock()

	if m.FileSending {
		return nil
	}
	if m.Session.State() != serial.StateConnected {
		return serial.ErrNotOpen
	}

	data, err := os.ReadFile(m.FilePath)
	if err != nil {
		m.LastError = err.Error()
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.fileCancel = cancel
	m.FileSending = true
	m.FileTotalBytes = len(data)
	m.FileSentBytes = 0

	chunkSize := int(m.FileChunkSize)
	if chunkSize <= 0 {
		chunkSize = 256
	}
	interval := time.Duration(m.FileIntervalMs) * time.Millisecond

	go func() {
		defer func() {
			m.Updater(func() {
				m.fileMu.Lock()
				m.FileSending = false
				m.fileCancel = nil
				m.fileMu.Unlock()
			})
		}()

		chunks := serial.SplitPackets(data, chunkSize)
		for _, chunk := range chunks {
			select {
			case <-ctx.Done():
				return
			default:
			}

			_, err := m.Session.Write(chunk)
			if err != nil {
				return
			}

			m.Updater(func() {
				m.FileSentBytes += len(chunk)
			})

			if interval > 0 {
				time.Sleep(interval)
			}
		}
	}()

	return nil
}

// CancelFileSend stops an in-progress file transmission.
func (m *Model) CancelFileSend() {
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	if m.fileCancel != nil {
		m.fileCancel()
		m.fileCancel = nil
		m.FileSending = false
	}
}

// IsFileSending reports whether a file transfer is currently running.
func (m *Model) IsFileSending() bool {
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	return m.FileSending
}

// HandleRX processes an incoming byte slice: updating terminal and chart.
func (m *Model) HandleRX(data []byte) {
	m.handleRXAt(data, time.Now())
}

func (m *Model) handleRXAt(data []byte, received time.Time) {
	m.Stats = m.Session.Stats()

	// The terminal and the chart consume this callback's bytes directly, so
	// nothing reads the session's polling ring. Left alone it fills up
	// behind the view — 1 MiB goes by in about eight seconds at 500 Hz —
	// and the statistics card then reports an "溢出" warning for bytes that
	// were in fact displayed. Emptying it here keeps the counters and the
	// rates untouched and the warning honest.
	m.Session.ClearRX()

	if !m.Paused {
		if m.HexMode {
			hexStr := serial.FormatHex(data) + "\n"
			m.Term.Append([]byte(hexStr))
		} else {
			if m.ShowTimestamp {
				ts := time.Now().Format("15:04:05.000 ")
				var buf []byte
				buf = append(buf, ts...)
				buf = append(buf, data...)
				m.Term.Append(buf)
			} else {
				m.Term.Append(data)
			}
		}
	}

	// Feed telemetry into chart
	m.Decoder.Delimiter = m.ChartDelimiter
	packets := m.Decoder.Feed(string(data))
	for _, pkt := range packets {
		m.scopeReceive(pkt, received)
		if m.ChartPaused {
			continue
		}
		// Update channel names if newly discovered
		for i, name := range pkt.Names {
			if i < m.Chart.ChannelCount() && name != "" {
				ch := m.Chart.Channel(i)
				if ch.Name() == "CH"+strconv.Itoa(i+1) || ch.Name() == "" {
					ch.SetName(name)
				}
			}
		}
		m.Chart.Push(pkt.Values...)
	}
}

// SetDTR toggles the DTR modem line.
func (m *Model) SetDTR(on bool) {
	m.DTR = on
	m.Session.SetDTR(on)
}

// SetRTS toggles the RTS modem line.
func (m *Model) SetRTS(on bool) {
	m.RTS = on
	m.Session.SetRTS(on)
}

// SetPause toggles reception pause.
func (m *Model) SetPause(paused bool) {
	m.Paused = paused
	m.Session.SetPause(paused)
}

// ClearTerminal clears the text buffer in Terminal.
func (m *Model) ClearTerminal() {
	m.Term.Clear()
}

// ClearChart clears all waveforms in Chart.
func (m *Model) ClearChart() {
	m.Chart.Clear()
	m.Decoder.Reset()
}

// ClearCounters resets session RX/TX stats.
func (m *Model) ClearCounters() {
	m.Session.ClearCounters()
	m.Stats = m.Session.Stats()
}

// ExportConfig exports current settings as JSON.
func (m *Model) ExportConfig() ([]byte, error) {
	cfg := AppConfig{
		Port:            m.SelectedPort,
		BaudRate:        m.SelectedBaud,
		DataBits:        m.SelectedDataBits,
		Parity:          m.SelectedParity,
		StopBits:        m.SelectedStopBits,
		FlowControl:     m.SelectedFlow,
		HexMode:         m.HexMode,
		ShowTimestamp:   m.ShowTimestamp,
		Autoscroll:      m.Autoscroll,
		SendFormat:      m.SendFormat,
		SendNewline:     m.SendNewline,
		SendInput:       m.SendInput,
		TimedIntervalMs: m.TimedSendIntervalMs,
		SendHistory:     m.SendHistory,
		ChartDelimiter:  m.ChartDelimiter,
		ChartWindow:     m.ChartWindow,
	}
	return SerializeConfig(cfg)
}

// ImportConfig applies configuration from JSON data.
func (m *Model) ImportConfig(data []byte) error {
	cfg, err := DeserializeConfig(data)
	if err != nil {
		return err
	}
	if cfg.Port != "" {
		m.SelectedPort = cfg.Port
	}
	if cfg.BaudRate != "" {
		m.SelectedBaud = cfg.BaudRate
	}
	if cfg.DataBits != "" {
		m.SelectedDataBits = cfg.DataBits
	}
	if cfg.Parity != "" {
		m.SelectedParity = cfg.Parity
	}
	if cfg.StopBits != "" {
		m.SelectedStopBits = cfg.StopBits
	}
	if cfg.FlowControl != "" {
		m.SelectedFlow = cfg.FlowControl
	}
	m.HexMode = cfg.HexMode
	m.ShowTimestamp = cfg.ShowTimestamp
	m.Autoscroll = cfg.Autoscroll
	m.Term.SetAutoscroll(m.Autoscroll)
	if cfg.SendFormat != "" {
		m.SendFormat = cfg.SendFormat
	}
	if cfg.SendNewline != "" {
		m.SendNewline = cfg.SendNewline
	}
	if cfg.SendInput != "" {
		m.SendInput = cfg.SendInput
	}
	if cfg.TimedIntervalMs > 0 {
		m.TimedSendIntervalMs = cfg.TimedIntervalMs
	}
	if len(cfg.SendHistory) > 0 {
		m.SendHistory = cfg.SendHistory
	}
	if cfg.ChartDelimiter != "" {
		m.ChartDelimiter = cfg.ChartDelimiter
	}
	if cfg.ChartWindow != "" {
		m.ChartWindow = cfg.ChartWindow
		if win, err := strconv.Atoi(cfg.ChartWindow); err == nil && win > 0 {
			m.Chart.SetWindow(win)
		}
	}
	return nil
}

// SelectAllChannels sets visibility for all chart channels.
func (m *Model) SelectAllChannels(vis bool) {
	for i := 0; i < m.Chart.ChannelCount(); i++ {
		m.Chart.SetVisible(i, vis)
	}
}

// SetFPSLimit toggles the rendering frame limit (30 FPS vs uncapped).
func (m *Model) SetFPSLimit(on bool) {
	m.ChartFPSLimit = on
	if on {
		m.Chart.SetFrameLimit(30)
	} else {
		m.Chart.SetFrameLimit(0)
	}
}

// ApplyChartSettings commits all current settings in the Chart Settings panel to the chart.
func (m *Model) ApplyChartSettings() {
	// Delimiter
	delim := m.ChartDelimiter
	if delim == "自定义" {
		if m.CustomDelimiter != "" {
			delim = m.CustomDelimiter
		} else {
			delim = ","
		}
	} else if delim == "制表符 (\\t)" || delim == "\t" {
		delim = "\t"
	} else if delim == "空格" || delim == " " {
		delim = " "
	} else if delim == "分号 (;)" || delim == ";" {
		delim = ";"
	} else {
		delim = ","
	}
	m.Decoder.Delimiter = delim

	// Window Size
	if w, err := strconv.Atoi(m.ChartWindow); err == nil && w > 0 {
		m.Chart.SetWindow(w)
	}

	// Y-Axis Range
	if m.ChartYAxisMode == "固定范围" {
		yMin, errMin := strconv.ParseFloat(m.ChartYMin, 64)
		yMax, errMax := strconv.ParseFloat(m.ChartYMax, 64)
		if errMin == nil && errMax == nil && yMax > yMin {
			m.Chart.SetFixedRange(yMin, yMax)
		}
		m.Chart.SetAutoScale(false)
	} else {
		m.Chart.SetAutoScale(true)
	}

	// Line Width
	switch m.ChartLineWidth {
	case "1px":
		m.Chart.SetLineWidth(1.0)
	case "3px":
		m.Chart.SetLineWidth(3.0)
	case "4px":
		m.Chart.SetLineWidth(4.0)
	case "5px":
		m.Chart.SetLineWidth(5.0)
	default:
		m.Chart.SetLineWidth(2.0)
	}

	// Grid, Points, Axis values
	m.Chart.SetShowGrid(m.ChartShowGrid)
	m.Chart.SetShowPoints(m.ChartShowPoints)
	m.Chart.SetShowAxisValues(m.ChartShowAxisValues)

	// FPS Limit
	m.SetFPSLimit(m.ChartFPSLimit)

	// Smoothing
	m.Chart.SetSmooth(m.ChartSmooth)
	if sw, err := strconv.Atoi(m.ChartSmoothWindow); err == nil && sw >= 2 {
		m.Chart.SetSmoothWindow(sw)
	}

	// Channel Custom Names
	for i := 0; i < m.Chart.ChannelCount() && i < len(m.ChannelCustomNames); i++ {
		name := strings.TrimSpace(m.ChannelCustomNames[i])
		if name != "" {
			m.Chart.Channel(i).SetName(name)
		}
	}
}

// SelectedPortDetails returns information about the currently selected port.
func (m *Model) SelectedPortDetails() string {
	for _, p := range m.Ports {
		if p.Name == m.SelectedPort {
			var sb strings.Builder
			sb.WriteString(p.Describe())
			if p.IsUSB {
				sb.WriteString(" (USB")
				if p.VID != "" && p.PID != "" {
					sb.WriteString(" " + p.VID + ":" + p.PID)
				}
				sb.WriteString(")")
			}
			return sb.String()
		}
	}
	if m.SelectedPort == serial.VirtualIOTPortName {
		return serial.VirtualIOTDescription
	}
	return m.SelectedPort
}

// TrafficRates returns the live TX and RX byte rates for the traffic meter.
// The session measures them over a fixed window (serial.RateWindow), so any
// caller gets one stable number: polling once per frame, or several widgets
// polling per frame, no longer shrinks the measured span to the gap between
// two draws and reports the busiest line as 0 B/s.
func (m *Model) TrafficRates() (float64, float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Stats = m.Session.Stats()
	return m.Stats.TXRate, m.Stats.RXRate
}

// FormatTrafficRate formats a rate in bytes per second to human-readable string.
func FormatTrafficRate(bps float64) string {
	if bps >= 1024*1024 {
		return fmt.Sprintf("%.1f MB/s", bps/(1024*1024))
	}
	if bps >= 1024 {
		return fmt.Sprintf("%.1f KB/s", bps/1024)
	}
	return fmt.Sprintf("%.0f B/s", bps)
}

// ShortFileName returns the base name of FilePath.
func (m *Model) ShortFileName() string {
	if m.FilePath == "" {
		return "未选择文件"
	}
	return filepath.Base(m.FilePath)
}
