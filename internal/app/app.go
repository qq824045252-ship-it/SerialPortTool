package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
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
	TabLabels          = []string{"终端 (Terminal)", "实时曲线 (Chart)", "文件传输 (File)", "配置 (Config)", "示波器 (Scope)", "频谱仪 (Spectrum)"}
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
	scopeSettingsScroll                                                                    ui.ScrollState
	ScopeLevel, ScopeChannel, ScopeEdge, ScopeTiming, ScopeRate, ScopeWindow, ScopeMessage string
	scopeNames                                                                             map[string]int
	scopeLast                                                                              ScopeFrame
	cursor                                                                                 scopeCursorState
	arrival                                                                                cadence
	rxLast                                                                                 time.Time
	spectrum                                                                               spectrumState
	recording                                                                              recordingState
	ScopePre, ScopePost, ScopeHysteresis, ScopeMode                                        string
	Updater                                                                                func(func())

	// Port form selections
	Ports               []serial.PortInfo
	PortNames           []string
	refreshingPorts     bool
	SelectedPort        string
	SelectedBaud        string
	CustomBaud          string
	SelectedRate        string
	CustomStreamingRate string
	SelectedDataBits    string
	SelectedParity      string
	SelectedStopBits    string
	SelectedFlow        string

	// Model mutex
	mu        sync.RWMutex
	rxMu      sync.Mutex
	rxPending int

	// Connection & Modem state
	State           serial.State
	Stats           serial.Stats
	modemGeneration uint64
	DTR             bool
	RTS             bool
	Paused          bool

	// Terminal options
	HexMode          bool
	ShowTimestamp    bool
	Autoscroll       bool
	terminalLineOpen bool

	// Send options
	SendInput           string
	SendFormat          string
	SendNewline         string
	SendHistory         []string
	manualSendCancel    context.CancelFunc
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
	fileRun        uint64
	fileCancelling bool
	fileMu         sync.Mutex

	// Chart options & panel states
	ChartDelimiter      string
	CustomDelimiter     string
	ChartWindow         string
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
	chartCustomNames    [20]string
	ChartSettingsOpen   bool
	chartSettingsScroll ui.ScrollState
	ChartPaused         bool

	// UI Navigation
	Tab              int
	StatusMessage    string
	StatusIsError    bool
	ConfigFileDialog func(export bool) (string, error)
	configFileBusy   bool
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
	scope, _ := NewMultiChannelOscilloscope(scopeFrameCapacity, uikit.DefaultChannels)

	m := &Model{
		Backend:             backend,
		Session:             session,
		Term:                term,
		Chart:               chart,
		Decoder:             decoder,
		Scope:               scope,
		ScopePlot:           uikit.NewScope(uikit.DefaultChannels, 10*time.Second, scopeFrameCapacity),
		ScopeLevel:          "0",
		ScopeHysteresis:     "0",
		ScopeChannel:        "1",
		ScopeEdge:           "上升沿",
		ScopeMode:           "单次",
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

	m.spectrumInit()
	for i := 1; i < uikit.DefaultChannels; i++ {
		m.ScopePlot.SetVisible(i, false)
	}

	session.OnStateChangeWithGeneration(func(st serial.State, generation uint64) {
		m.Updater(func() {
			if generation != session.Generation() {
				return
			}
			m.mu.Lock()
			changed := m.State != st
			m.State = st
			if st == serial.StateConnected {
				m.StatusMessage, m.StatusIsError = "", false
				m.initModemLines(generation)
			}
			m.mu.Unlock()
			if st == serial.StateDisconnected || st == serial.StateError {
				m.cancelSends()
				m.Chart.SetLive(false)
			}
			if changed {
				m.endTerminalLine()
				m.ReplayStop()
				if m.recording.active != nil && len(m.Decoder.buf) > 0 {
					m.recordingFail(m.recording.active, fmt.Errorf("connection changed with partial telemetry"))
				}
				if st == serial.StateDisconnected || st == serial.StateError {
					m.RecordingStop()
				}
				m.ScopeReset()
				m.Decoder.Reset()
				m.arrival.reset()
				m.rxLast = time.Time{}
			}
			if st == serial.StateConnected && m.Session.Settings().Port == serial.VirtualIOTPortName {
				// Open returns before the driver has handed out a port, so
				// the virtual device's sampling rate has to be applied here,
				// once the port exists. A real serial line has no sampling
				// rate to set: its throughput follows the baud rate and the
				// traffic, so the control is not even listed for it.
				m.applyStreamingRate(m.SelectedRate)
				// A fresh virtual connection starts on the configured grid; the
				// scope's time-base selector can switch it to real arrivals.
				m.ScopeTiming = "固定采样率"
				m.spectrumVirtualRate()
			} else if st == serial.StateConnected {
				if m.Scope.virtualTiming {
					_ = m.Scope.SetTiming(time.Time{}, 0)
					m.ScopeTiming = "接收时间"
					m.ScopeRate = ""
				}
				if m.spectrum.virtualRate {
					m.spectrum.analyzer = nil
					m.spectrum.virtualRate = false
					m.spectrum.Rate = ""
					m.spectrum.Message = "请输入真实设备采样率并应用频谱设置"
				}
			}
		})
	})

	session.OnRXWithGap(func(data []byte, gap bool, last byte, generation uint64) {
		received := time.Now()
		m.rxMu.Lock()
		m.rxPending++
		m.rxMu.Unlock()
		m.Updater(func() {
			defer func() { m.rxMu.Lock(); m.rxPending--; m.rxMu.Unlock() }()
			if generation != session.Generation() {
				return
			}
			if gap {
				m.endTerminalLine()
				m.Decoder.Reset()
				m.Decoder.skipUntilNewline = last != '\n'
				if !m.recording.replayDisplay {
					m.ResetTelemetryContinuity()
					m.arrival.reset()
					m.rxLast = time.Time{}
				}
			}
			m.handleRXAt(data, received)
		})
	})

	m.RefreshPorts()
	return m
}

func (m *Model) setActionResult(action string, err error) {
	m.StatusIsError = err != nil
	if err != nil {
		m.StatusMessage = action + "失败：" + err.Error()
	} else {
		m.StatusMessage = action + "成功"
	}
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
