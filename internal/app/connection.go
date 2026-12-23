package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

// RefreshPorts enumerates available serial devices.
func (m *Model) RefreshPorts() {
	ports, err := m.Backend.Ports()
	m.applyPorts(ports, err, false)
}

func (m *Model) refreshPortsFromUI() {
	m.refreshingPorts = true
	selected := m.SelectedPort
	m.StatusMessage, m.StatusIsError = "", false
	go func() {
		ports, err := m.Backend.Ports()
		m.Updater(func() {
			m.refreshingPorts = false
			m.applyPorts(ports, err, m.SelectedPort != selected)
		})
	}()
}

func (m *Model) applyPorts(ports []serial.PortInfo, err error, preserveSelection bool) {
	if err != nil {
		m.setActionResult("刷新串口列表", err)
		if ports == nil {
			return
		}
	}
	if !m.ShowAllPorts {
		filtered := make([]serial.PortInfo, 0, len(ports))
		for _, port := range ports {
			if port.StableID == "" && strings.HasPrefix(filepath.Base(port.Name), "ttyS") {
				continue
			}
			filtered = append(filtered, port)
		}
		ports = filtered
	}
	m.Ports = ports
	m.PortNames = make([]string, 0, len(ports))
	for _, port := range ports {
		m.PortNames = append(m.PortNames, port.Name)
	}
	if m.connectionFormLocked() {
		m.SelectedPort = m.Session.Settings().Port
	}
	for _, name := range m.PortNames {
		if name == m.SelectedPort {
			return
		}
	}
	if (preserveSelection || m.connectionFormLocked()) && m.SelectedPort != "" {
		m.PortNames = append(m.PortNames, m.SelectedPort)
		return
	}
	if len(m.PortNames) == 0 {
		m.PortNames = []string{serial.VirtualIOTPortName}
	}
	m.SelectedPort = m.PortNames[0]
}

func (m *Model) connectionFormLocked() bool {
	switch m.Session.State() {
	case serial.StateConnected, serial.StateOpening, serial.StateClosing, serial.StateReconnecting:
		return true
	default:
		return false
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

	if !m.supportsFlowControl(m.SelectedPort, m.SelectedFlow) {
		return serial.Settings{}, serial.ErrFlowControlUnsupported
	}
	s := serial.Settings{
		Port:          m.SelectedPort,
		BaudRate:      baud,
		DataBits:      serial.DataBits(dataBits),
		Parity:        parity,
		StopBits:      serial.StopBits(stopBits),
		FlowControl:   flowControl(m.SelectedFlow),
		InitialDTR:    modemLineInitial(m.SelectedInitialDTR),
		InitialRTS:    modemLineInitial(m.SelectedInitialRTS),
		AutoReconnect: true,
	}

	return s, s.Validate()
}

func modemLineInitial(v string) serial.ModemLineInitial {
	switch v {
	case "低":
		return serial.ModemLow
	case "高":
		return serial.ModemHigh
	default:
		return serial.ModemKeep
	}
}

func flowControl(value string) serial.FlowControl {
	switch value {
	case "RTS/CTS":
		return serial.FlowRTSCTS
	case "XON/XOFF":
		return serial.FlowXonXoff
	default:
		return serial.FlowNone
	}
}

func (m *Model) supportsFlowControl(port, value string) bool {
	if backend, ok := m.Backend.(interface {
		SupportsFlowControl(string, serial.FlowControl) bool
	}); ok {
		return backend.SupportsFlowControl(port, flowControl(value))
	}
	return true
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

func optionsWithCurrent(options []string, current string) []string {
	if current == "" || slices.Contains(options, current) {
		return options
	}
	return append(slices.Clone(options), current)
}

// SetStreamingRate records the selected sampling rate and applies it to the
// live connection, if the port supports one.
func (m *Model) SetStreamingRate(rateStr string) {
	m.SelectedRate = rateStr
	m.applyStreamingRate(rateStr)
	if m.Session.State() == serial.StateConnected && (m.Session.Settings().Port == serial.VirtualIOTPortName || m.Session.Settings().Port == serial.VirtualIOTBinPortName) && !m.recording.replayDisplay {
		m.spectrumVirtualRate()
	}
}

// spectrumVirtualRate starts a fresh capture at the virtual device's rate. The
// simulator is the one source whose cadence is known before a measurement, so
// its configured grid is applied as soon as the port opens.
func (m *Model) spectrumVirtualRate() {
	interval := streamingInterval(m.SelectedRate)
	m.selection.Clear()
	m.arrival.reset()
	m.rxLast = time.Time{}
	if m.recording.active != nil && m.Decoder.Buffered() > 0 {
		m.recordingFail(m.recording.active, fmt.Errorf("sampling rate changed with partial telemetry"))
	}
	m.Decoder.Reset()
	if m.spectrum.size == 0 {
		// No spectrum configuration has ever been applied. The virtual device is
		// the one source whose cadence is known before a measurement, so start
		// from the form the user can already see instead of leaving the tab
		// blank until the apply button is discovered.
		m.spectrumApply()
		if m.spectrum.analyzer != nil {
			m.spectrum.Message = "虚拟设备已自动启动频谱；调整参数后请重新应用 · " + m.spectrum.Message
		}
		return
	}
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
	s.configuredInterval = interval
	factor, bandwidth := spectrumDecimationPlan(rate, s.activeSpan)
	if factor < 1 {
		factor = 1
	}
	if s.activeSpan > 0 && !spanEqual(s.activeSpan, bandwidth) {
		s.activeSpan = bandwidth
	}
	if s.activeSpan > 0 {
		s.Span = spectrumSpanText(s.activeSpan)
	}
	effectiveInterval := interval * time.Duration(factor)
	effectiveRate := 1 / effectiveInterval.Seconds()
	if windows := effectiveRate / float64(s.size-s.overlap); windows > maxLiveSpectrumWindowsPerSecond || windows*float64(s.size) > maxLiveSpectrumSamplesPerSecond {
		s.Message = "已应用的频谱设置在当前采样率下超过实时处理上限；请调整并应用频谱设置"
		return
	}
	analyzer, err := NewSpectrumAnalyzerWithOptions(s.size, effectiveRate, SpectrumOptions{Window: spectrumWindow(s.activeWindow), RemoveDC: s.activeRemoveDC})
	if err != nil {
		s.Message = "分析设置无效：" + err.Error()
		return
	}
	s.decimateFactor = factor
	s.inputInterval = interval
	s.interval, s.analyzer = effectiveInterval, analyzer
	s.source = spectrumSourceVirtual
	m.spectrumDisplay()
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
	if err == nil {
		if !m.connectionFormLocked() {
			m.cancelSends()
			if m.Session.Generation() != 0 {
				m.RecordingStop()
			}
		}
		err = m.Session.Open(s)
	}
	if err != nil {
		m.setActionResult("打开串口", friendlySerialError(err))
	}
	return err
}

// friendlySerialError adds actionable Linux guidance for the two failures users
// hit first: missing group permission and a port held by another program.
func friendlySerialError(err error) error {
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	if errors.Is(err, os.ErrPermission) || strings.Contains(msg, "permission denied") || strings.Contains(msg, "access is denied") {
		return fmt.Errorf("%w — 串口权限不足：请将当前用户加入 dialout（Debian/Ubuntu）或 uucp（Arch/Omarchy）组并重新登录", err)
	}
	if errors.Is(err, syscall.EBUSY) || strings.Contains(msg, "busy") || strings.Contains(msg, "resource temporarily unavailable") {
		return fmt.Errorf("%w — 串口可能已被其他进程占用（如 minicom、screen 或烧录工具）", err)
	}
	return err
}

// StartPortWatcher polls the backend while disconnected so a newly plugged USB
// adapter appears without pressing refresh. Production starts it from main;
// tests drive RefreshPorts directly.
func (m *Model) StartPortWatcher(ctx context.Context) {
	if m.Backend == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if m.Session.State() != serial.StateDisconnected {
					continue
				}
				ports, err := m.Backend.Ports()
				if err != nil {
					continue
				}
				m.Updater(func() {
					if m.Session.State() != serial.StateDisconnected || m.refreshingPorts {
						return
					}
					if samePortList(m.Ports, ports) {
						return
					}
					m.applyPorts(ports, nil, true)
				})
			}
		}
	}()
}

func samePortList(a, b []serial.PortInfo) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Describe() != b[i].Describe() || a[i].StableID != b[i].StableID {
			return false
		}
	}
	return true
}

// Close closes the active serial session and cancels timed tasks.
func (m *Model) Close() error {
	m.cancelSends()
	return m.Session.Close()
}

func (m *Model) cancelSends() {
	m.SetTimedSend(false)
	m.SetPresetQueue(false)
	m.cancelManualSend()
	m.cancelFileSend(true)
}

// ToggleConnection opens or closes the port depending on current state.
func (m *Model) ToggleConnection() {
	st := m.Session.State()
	if st == serial.StateConnected || st == serial.StateOpening || st == serial.StateClosing || st == serial.StateReconnecting {
		if err := m.Close(); err != nil {
			m.setActionResult("断开串口", err)
		}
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
	if m.SelectedPort == serial.VirtualIOTBinPortName {
		return serial.VirtualIOTBinDescription
	}
	return m.SelectedPort
}
