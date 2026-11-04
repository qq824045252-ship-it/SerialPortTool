package app

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/servi/SerialPortTool/internal/serial"
)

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
	if fields := strings.Fields(rateStr); len(fields) > 0 {
		if rate, err := strconv.ParseFloat(fields[0], 64); err == nil && rate >= 1 && rate <= 1000 {
			return time.Duration(float64(time.Second) / rate)
		}
	}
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

// streamingRateOptions includes a manually entered virtual-device rate.
func (m *Model) streamingRateOptions() []string {
	for _, option := range StreamingRateOptions {
		if option == m.SelectedRate {
			return StreamingRateOptions
		}
	}
	return append(append([]string(nil), StreamingRateOptions...), m.SelectedRate)
}

// SetStreamingRate records the selected sampling rate and applies it to the
// live connection, if the port supports one.
func (m *Model) SetStreamingRate(rateStr string) {
	m.SelectedRate = rateStr
	m.applyStreamingRate(rateStr)
	if m.Session.State() == serial.StateConnected && m.Session.Settings().Port == serial.VirtualIOTPortName && !m.recording.replayDisplay {
		m.spectrumVirtualRate()
	}
}

// spectrumVirtualRate starts a fresh capture at the virtual device's rate. The
// chosen time base survives a rate change: reception timestamps keep the real
// arrivals, the fixed grid follows the new configured cadence.
func (m *Model) spectrumVirtualRate() {
	interval := streamingInterval(m.SelectedRate)
	m.ScopeReset()
	m.arrival.reset()
	m.rxLast = time.Time{}
	if m.ScopeTiming == "接收时间" {
		if err := m.Scope.SetTiming(time.Time{}, 0); err != nil {
			m.spectrum.Message = err.Error()
			return
		}
		m.ScopeRate = ""
	} else {
		// Virtual intervals are positive and time.Now supplies a valid epoch.
		if err := m.Scope.SetTiming(time.Now(), interval); err != nil {
			m.spectrum.Message = err.Error()
			return
		}
		m.ScopeTiming = "固定采样率"
		m.ScopeRate = strconv.FormatFloat(1/interval.Seconds(), 'f', -1, 64)
	}
	m.Scope.virtualTiming = true
	if m.scopeLimitWindow(interval) {
		m.ScopeMessage = fmt.Sprintf("采样率变化：窗口已缩至 %s（最多 %d 帧）", m.ScopePlot.Window(), scopeFrameCapacity)
	}
	if m.recording.active != nil && len(m.Decoder.buf) > 0 {
		m.recordingFail(m.recording.active, fmt.Errorf("sampling rate changed with partial telemetry"))
	}
	m.Decoder.Reset()
	m.spectrumReconfigureVirtualRate(interval)
}

// spectrumReconfigureVirtualRate uses only settings from the last successful
// apply. Pending form edits must never become active as a side effect.
func (m *Model) spectrumReconfigureVirtualRate(interval time.Duration) {
	s := &m.spectrum
	m.spectrumClear()
	if s.size == 0 {
		s.Message = "请先应用频谱设置"
		return
	}
	rate := 1 / interval.Seconds()
	s.analyzer = nil
	s.virtualRate = true
	if windows := rate / float64(s.size-s.overlap); windows > maxLiveSpectrumWindowsPerSecond || windows*float64(s.size) > maxLiveSpectrumSamplesPerSecond {
		s.Message = "已应用的频谱设置在当前采样率下超过实时处理上限；请调整并应用频谱设置"
		return
	}
	if s.activeFreqHigh > rate/2 {
		s.Message = "已应用的频谱频率上限超过当前奈奎斯特频率；请调整并应用频谱设置"
		return
	}
	analyzer, err := NewSpectrumAnalyzerWithOptions(s.size, rate, SpectrumOptions{Window: spectrumWindow(s.activeWindow), RemoveDC: s.activeRemoveDC})
	if err != nil {
		s.Message = "分析设置无效：" + err.Error()
		return
	}
	s.interval, s.analyzer = interval, analyzer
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
