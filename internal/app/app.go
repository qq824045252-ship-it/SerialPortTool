package app

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/commands"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/framing"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/telemetry"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/uikit"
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
	DataBitsOptions    = []string{"8", "7", "6", "5"}
	ParityOptions      = []string{"None", "Odd", "Even"}
	StopBitsOptions    = []string{"1", "2"}
	FlowOptions        = []string{"None", "RTS/CTS", "XON/XOFF"}
	InitialLineOptions = []string{"保持", "低", "高"}

	SendFormatOptions  = []string{"ASCII", "HEX"}
	SendNewlineOptions = []string{"CRLF", "LF", "CR", "None"}
	DelimiterOptions   = []string{",", " ", "\\t", ";", "自定义"}
	ChartWindowOptions = []string{"100", "200", "500", "1000", "2000", "5000"}
	TabLabels          = []string{"终端 (Terminal)", "实时曲线 (Chart)", "频谱 (Spectrum)", "文件传输 (File)", "配置 (Config)"}

	RecordingSyncOptions = []string{"FULL", "NORMAL", "OFF"}
)

// Model holds the state and controllers for the native UI serial assistant.
type Model struct {
	Backend serial.Backend
	Session *serial.Session
	Term    *uikit.Terminal
	Chart   *uikit.Chart
	Decoder *TelemetryDecoder

	// Selection capture. The spectrum's 选区 analysis reads this ring; its
	// samples are appended on the analyzer's own grid so a selection is
	// uniformly spaced by construction.
	selection    *selectionCapture
	selectionMsg string
	capture      captureState
	captureNames map[string]int
	captureOrder []string

	// Line-format grouping (see line_merge.go): devices that print one
	// measurement cycle across several complementary log lines.
	mergeMode         bool
	mergePending      TelemetryPacket
	mergePendingAt    time.Time
	mergePendingSet   bool
	mergeLastNames    []string
	mergeLastAt       time.Time
	mergeLastMergedAt time.Time

	arrival      cadence
	rxLast       time.Time
	spectrum     spectrumState
	recording    recordingState
	rawRecording atomic.Pointer[rawRun]
	Updater      func(func())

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
	SelectedInitialDTR  string
	SelectedInitialRTS  string
	// ShowAllPorts reveals onboard ttyS* ports that are not bound to a driver.
	ShowAllPorts bool

	// Model mutex
	mu           sync.RWMutex
	stateApplyMu sync.Mutex
	rxMu         sync.Mutex
	rxPending    int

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

	// Phase 2: receive framing, text encoding, terminal search/filter/highlight
	FramingMode             string
	FramingModeLabel        string
	FramingIdleMs           float64
	FramingDelimiter        string
	FramingIncludeDelimiter bool
	framer                  *framing.Framer
	framerMu                sync.Mutex
	framingTimer            *time.Timer
	framingSeq              uint64
	framingMu               sync.Mutex
	TerminalEncoding        string
	textDecoder             textDecoder
	TerminalSettingsOpen    bool
	terminalSettingsScroll  ui.ScrollState
	TerminalSearch          string
	TerminalSearchRegex     bool
	TerminalFilter          bool
	TerminalSearchError     string
	TerminalSearchFocus     bool
	TerminalHighlights      [4]string
	ShortcutsOpen           bool

	// Phase 3: binary protocol decoding
	BinaryProtocol string
	BinaryConfig   telemetry.BinaryConfig
	binaryDecoder  *telemetry.BinaryDecoder

	// Phase 2: quick command presets and their delayed queue
	CommandPresets        []commands.Preset
	PresetSelected        []bool
	PresetQueueIntervalMs float64
	PresetQueueRunning    bool
	presetQueueCancel     context.CancelFunc
	presetQueueMu         sync.Mutex

	// Receive-path scratch buffers. handleRXAt runs on the UI thread and
	// consumes each of these before the next read, so reusing them removes an
	// allocation per read (the timestamped terminal text and the per-packet
	// arrival times) and one per packet (the captured channel values).
	terminalText  []byte
	rxTimes       []time.Time
	captureValues []float64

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
	ChartXAxisMode      string // "自动滚动", "固定范围"
	ChartXMin           string // default "-2000"
	ChartXMax           string // default "0"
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
	ChannelCustomNames  []string
	chartCustomNames    []string
	ChartSettingsOpen   bool
	chartSettingsScroll ui.ScrollState
	chartChannelMenu    multiSelectState
	ChartPaused         bool

	// RecordingRaw selects raw-byte capture instead of decoded telemetry.
	RecordingRaw bool
	// RecordingMaxMB caps each segment's on-disk size; zero disables rotation.
	RecordingMaxMB float64
	// RecordingRetention keeps the newest N segments; zero keeps all.
	RecordingRetention float64
	// RecordingBatchRows/RecordingBatchMs configure the commit batch.
	RecordingBatchRows float64
	RecordingBatchMs   float64
	// RecordingSync selects the SQLite synchronous pragma (FULL/NORMAL/OFF).
	RecordingSync string
	// TerminalLineRunes bounds a single terminal line (MyGo caret layout is
	// quadratic in line length); zero disables the bound.
	TerminalLineRunes float64

	// UI Navigation
	Tab              int
	StatusMessage    string
	StatusIsError    bool
	ConfigFileDialog func(export bool) (string, error)
	configFileBusy   bool
	// RecordingFileDialog asks for a recording path; save=true picks a new
	// .db path, save=false picks an existing recording to replay.
	RecordingFileDialog func(save bool) (string, error)
	// RecordingExportDialog asks for an export destination; kind is "csv" or
	// "bin".
	RecordingExportDialog func(kind string) (string, error)
	// TerminalExportDialog asks where to save the terminal log; kind is "text"
	// or "hex".
	TerminalExportDialog func(kind string) (string, error)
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
	// One placeholder channel until the stream names its channels; the chart
	// grows and shrinks to the channels actually parsed from the data.
	chart := uikit.NewChart(1, uikit.DefaultPointsPerChannel)
	decoder := NewTelemetryDecoder(",")

	m := &Model{
		Backend:               backend,
		Session:               session,
		Updater:               updater,
		Term:                  term,
		Chart:                 chart,
		Decoder:               decoder,
		ChannelCustomNames:    make([]string, 1),
		chartCustomNames:      make([]string, 1),
		selection:             newSelectionCapture(selectionCaptureCapacity),
		captureNames:          make(map[string]int),
		SelectedBaud:          "115200",
		CustomBaud:            "115200",
		SelectedRate:          "50 Hz (20 ms - 标准)",
		SelectedDataBits:      "8",
		SelectedParity:        "None",
		SelectedStopBits:      "1",
		SelectedFlow:          "None",
		SelectedInitialDTR:    "保持",
		SelectedInitialRTS:    "保持",
		HexMode:               false,
		ShowTimestamp:         true,
		Autoscroll:            true,
		FramingMode:           string(framing.RawChunk),
		FramingModeLabel:      framingModeLabel(string(framing.RawChunk)),
		FramingIdleMs:         20,
		FramingDelimiter:      "\\n",
		TerminalEncoding:      "UTF-8",
		CommandPresets:        DefaultCommandPresets(),
		PresetQueueIntervalMs: 1000,
		BinaryProtocol:        "text",
		SendFormat:            "ASCII",
		SendNewline:           "CRLF",
		SendHistory:           []string{"AT", "AT+VERSION", "HELLO"},
		TimedSendIntervalMs:   1000,
		FileChunkSize:         256,
		FileIntervalMs:        50,
		ChartDelimiter:        ",",
		CustomDelimiter:       "",
		ChartWindow:           "2000",
		ChartXAxisMode:        "自动滚动",
		ChartXMin:             "-2000",
		ChartXMax:             "0",
		ChartYAxisMode:        "自动缩放",
		ChartYMin:             "0",
		ChartYMax:             "100",
		ChartLineWidth:        "2px",
		ChartShowGrid:         true,
		ChartShowPoints:       false,
		ChartFPSLimit:         false,
		ChartShowAxisValues:   true,
		ChartSmooth:           false,
		ChartSmoothWindow:     "10",
		RecordingBatchRows:    100,
		RecordingBatchMs:      100,
		RecordingSync:         "FULL",
		TerminalLineRunes:     2048,
		Tab:                   0,
	}

	m.spectrumInit()
	m.textDecoder.SetEncoding(m.TerminalEncoding)
	m.rebuildFramer()
	m.ensurePresetSelection()

	session.OnStateChangeWithGeneration(func(st serial.State, generation uint64) {
		m.Updater(func() {
			// Production serializes updaters on the UI thread; tests with a
			// direct updater can deliver an open and close state concurrently.
			m.stateApplyMu.Lock()
			defer m.stateApplyMu.Unlock()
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
			if st == serial.StateDisconnected || st == serial.StateError || st == serial.StateReconnecting {
				m.cancelSends()
				m.Chart.SetLive(false)
			}
			if st == serial.StateError {
				if err := m.Session.LastError(); err != nil {
					m.StatusMessage = friendlySerialError(err).Error()
					m.StatusIsError = true
				}
			}
			if st == serial.StateReconnecting {
				m.StatusMessage = "连接中断，正在重连..."
				m.StatusIsError = true
			}
			if changed {
				m.FlushFraming(time.Now())
				m.endTerminalLine()
				m.ReplayStop()
				if m.recording.active != nil && m.Decoder.Buffered() > 0 {
					m.recordingFail(m.recording.active, fmt.Errorf("connection changed with partial telemetry"))
				}
				if st == serial.StateDisconnected || st == serial.StateError || st == serial.StateReconnecting {
					m.RecordingStop()
				}
				m.resetCapture()
				m.Decoder.Reset()
				m.resetFraming()
				m.textDecoder.Reset()
				if m.binaryDecoder != nil {
					m.binaryDecoder.Reset()
				}
				m.arrival.reset()
				m.rxLast = time.Time{}
			}
			if st == serial.StateConnected && (m.Session.Settings().Port == serial.VirtualIOTPortName || m.Session.Settings().Port == serial.VirtualIOTBinPortName) {
				// Open returns before the driver has handed out a port, so
				// the virtual device's sampling rate has to be applied here,
				// once the port exists. A real serial line has no sampling
				// rate to set: its throughput follows the baud rate and the
				// traffic, so the control is not even listed for it.
				m.applyStreamingRate(m.SelectedRate)
				m.spectrumVirtualRate()
			} else if st == serial.StateConnected {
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
		if raw := m.rawRecording.Load(); raw != nil {
			raw.enqueue(data, received, gap, last)
		}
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
				m.Decoder.SetSkipUntilNewline(last != '\n')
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
