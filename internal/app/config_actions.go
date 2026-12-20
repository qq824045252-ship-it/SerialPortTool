package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/commands"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/framing"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/telemetry"
)

// ExportConfig exports current settings as JSON.
func (m *Model) ExportConfig() ([]byte, error) {
	cfg := AppConfig{
		ConfigVersion:           ConfigVersion,
		Port:                    m.SelectedPort,
		BaudRate:                m.SelectedBaud,
		CustomBaud:              m.CustomBaud,
		DataBits:                m.SelectedDataBits,
		Parity:                  m.SelectedParity,
		StopBits:                m.SelectedStopBits,
		FlowControl:             m.SelectedFlow,
		InitialDTR:              m.SelectedInitialDTR,
		InitialRTS:              m.SelectedInitialRTS,
		HexMode:                 m.HexMode,
		ShowTimestamp:           m.ShowTimestamp,
		Autoscroll:              m.Autoscroll,
		SendFormat:              m.SendFormat,
		SendNewline:             m.SendNewline,
		SendInput:               m.SendInput,
		TimedIntervalMs:         m.TimedSendIntervalMs,
		SendHistory:             append([]string{}, m.SendHistory...),
		ChartDelimiter:          m.Decoder.Delimiter,
		ChartWindow:             strconv.Itoa(m.Chart.Window()),
		RecordingMaxMB:          m.RecordingMaxMB,
		RecordingRetention:      m.RecordingRetention,
		RecordingBatchRows:      m.RecordingBatchRows,
		RecordingBatchMs:        m.RecordingBatchMs,
		RecordingSync:           m.RecordingSync,
		TerminalLineRunes:       m.TerminalLineRunes,
		TerminalEncoding:        m.TerminalEncoding,
		FramingMode:             m.FramingMode,
		FramingIdleMs:           m.FramingIdleMs,
		FramingDelimiter:        m.FramingDelimiter,
		FramingIncludeDelimiter: m.FramingIncludeDelimiter,
		CommandPresets:          append([]commands.Preset(nil), m.CommandPresets...),
		PresetQueueIntervalMs:   m.PresetQueueIntervalMs,
		BinaryProtocol:          m.BinaryProtocol,
		TelemetryMetadata:       m.Decoder.Metadata,
	}
	if m.binaryActive() {
		cfg.BinaryConfig = &m.BinaryConfig
	}
	switch {
	case cfg.ChartDelimiter == "\t":
		cfg.ChartDelimiter = "\\t"
	case cfg.ChartDelimiter == "\\t", cfg.ChartDelimiter == "自定义", !slices.Contains(DelimiterOptions, cfg.ChartDelimiter):
		cfg.ChartDelimiter, cfg.CustomDelimiter = "自定义", cfg.ChartDelimiter
	}
	if err := cfg.validateOptions(); err != nil {
		return nil, err
	}
	if err := commands.ValidateAll(cfg.CommandPresets); err != nil {
		return nil, err
	}
	if !m.supportsFlowControl(cfg.Port, cfg.FlowControl) {
		return nil, serial.ErrFlowControlUnsupported
	}
	return SerializeConfig(cfg)
}

// ImportConfig applies configuration from JSON data.
func (m *Model) ImportConfig(data []byte) error {
	cfg, err := DeserializeConfig(data)
	if err != nil {
		return err
	}
	if m.connectionFormLocked() {
		return errors.New("请先断开串口连接")
	}
	if err := cfg.validateOptions(); err != nil {
		return err
	}
	port, flow := cfg.Port, cfg.FlowControl
	if port == "" {
		port = m.SelectedPort
	}
	if flow == "" {
		flow = m.SelectedFlow
	}
	if !m.supportsFlowControl(port, flow) {
		return serial.ErrFlowControlUnsupported
	}
	var window int
	if cfg.ChartWindow != "" {
		window, err = chartWindowSize(cfg.ChartWindow)
		if err != nil {
			return err
		}
	}
	if err := m.ConfigureTelemetryMetadata(cfg.TelemetryMetadata); err != nil {
		return err
	}
	m.syncTelemetryMetadataSettings()
	if cfg.Port != "" {
		m.SelectedPort = cfg.Port
	}
	if cfg.BaudRate != "" {
		m.SelectedBaud = cfg.BaudRate
		m.CustomBaud = cfg.CustomBaud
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
	if cfg.InitialDTR != "" {
		m.SelectedInitialDTR = cfg.InitialDTR
	}
	if cfg.InitialRTS != "" {
		m.SelectedInitialRTS = cfg.InitialRTS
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
	m.SendInput = cfg.SendInput
	if cfg.TimedIntervalMs > 0 {
		m.TimedSendIntervalMs = cfg.TimedIntervalMs
	}
	if cfg.SendHistory != nil {
		m.SendHistory = cfg.SendHistory
	}
	if cfg.ChartDelimiter != "" {
		m.ChartDelimiter, m.CustomDelimiter = cfg.ChartDelimiter, cfg.CustomDelimiter
		m.applyChartParser()
	}
	if window > 0 {
		m.ChartWindow = cfg.ChartWindow
		m.Chart.SetWindow(window)
	}
	m.RecordingMaxMB = cfg.RecordingMaxMB
	m.RecordingRetention = cfg.RecordingRetention
	if cfg.RecordingBatchRows > 0 {
		m.RecordingBatchRows = cfg.RecordingBatchRows
	}
	if cfg.RecordingBatchMs > 0 {
		m.RecordingBatchMs = cfg.RecordingBatchMs
	}
	if cfg.RecordingSync != "" {
		m.RecordingSync = cfg.RecordingSync
	}
	if cfg.TerminalLineRunes > 0 {
		m.TerminalLineRunes = cfg.TerminalLineRunes
		m.Term.SetLineRuneLimit(int(cfg.TerminalLineRunes))
	}
	if cfg.FramingMode != "" {
		m.FramingMode = cfg.FramingMode
		m.FramingModeLabel = framingModeLabel(cfg.FramingMode)
	}
	if cfg.FramingIdleMs > 0 {
		m.FramingIdleMs = cfg.FramingIdleMs
	}
	if cfg.FramingDelimiter != "" {
		m.FramingDelimiter = cfg.FramingDelimiter
	}
	m.FramingIncludeDelimiter = cfg.FramingIncludeDelimiter
	if cfg.TerminalEncoding != "" {
		m.TerminalEncoding = cfg.TerminalEncoding
		m.textDecoder.SetEncoding(m.TerminalEncoding)
	}
	if cfg.CommandPresets != nil {
		m.CommandPresets = append([]commands.Preset(nil), cfg.CommandPresets...)
	}
	if cfg.PresetQueueIntervalMs > 0 {
		m.PresetQueueIntervalMs = cfg.PresetQueueIntervalMs
	}
	m.ensurePresetSelection()
	m.rebuildFramer()
	if cfg.BinaryProtocol != "" || cfg.BinaryConfig != nil {
		protocol := cfg.BinaryProtocol
		if protocol == "" {
			protocol = m.BinaryProtocol
		}
		var bc telemetry.BinaryConfig
		if cfg.BinaryConfig != nil {
			bc = *cfg.BinaryConfig
		}
		if err := m.SetBinaryProtocol(protocol, bc); err != nil {
			return err
		}
	}
	return nil
}

func (cfg *AppConfig) validateOptions() error {
	if cfg.Port != "" {
		cfg.Port = strings.TrimSpace(cfg.Port)
		if cfg.Port == "" {
			return serial.ErrNoPort
		}
	}
	for _, field := range []struct {
		value, label string
		options      []string
	}{
		{cfg.DataBits, "数据位", DataBitsOptions},
		{cfg.Parity, "校验位", ParityOptions},
		{cfg.StopBits, "停止位", StopBitsOptions},
		{cfg.FlowControl, "流控", FlowOptions},
		{cfg.InitialDTR, "初始 DTR", InitialLineOptions},
		{cfg.InitialRTS, "初始 RTS", InitialLineOptions},
		{cfg.SendFormat, "发送格式", SendFormatOptions},
		{cfg.SendNewline, "发送换行符", SendNewlineOptions},
	} {
		if field.value != "" && !slices.Contains(field.options, field.value) {
			return fmt.Errorf("%s无效：%q", field.label, field.value)
		}
	}
	if cfg.TimedIntervalMs != 0 && !validTimedSendInterval(cfg.TimedIntervalMs) {
		return fmt.Errorf("定时发送间隔必须在 1–%d ms 之间", maxTimedSendIntervalMs)
	}
	if cfg.RecordingMaxMB < 0 || cfg.RecordingRetention < 0 || cfg.RecordingBatchRows < 0 || cfg.RecordingBatchMs < 0 {
		return errors.New("录制设置不能为负数")
	}
	if cfg.RecordingSync != "" && !slices.Contains(RecordingSyncOptions, cfg.RecordingSync) {
		return fmt.Errorf("录制同步模式无效：%q", cfg.RecordingSync)
	}
	if cfg.TerminalLineRunes < 0 {
		return errors.New("终端单行上限不能为负数")
	}
	if cfg.TerminalEncoding != "" && !slices.Contains(TerminalEncodingOptions, cfg.TerminalEncoding) {
		return fmt.Errorf("终端编码无效：%q", cfg.TerminalEncoding)
	}
	switch cfg.FramingMode {
	case "", string(framing.RawChunk), string(framing.IdleTimeout), string(framing.Delimiter):
	default:
		return fmt.Errorf("分帧模式无效：%q", cfg.FramingMode)
	}
	if cfg.FramingIdleMs != 0 && (cfg.FramingIdleMs < 5 || cfg.FramingIdleMs > 200) {
		return errors.New("静默超时须在 5–200 ms 之间")
	}
	if cfg.FramingDelimiter != "" {
		if _, err := framing.ParseDelimiter(cfg.FramingDelimiter); err != nil {
			return err
		}
	}
	if err := commands.ValidateAll(cfg.CommandPresets); err != nil {
		return err
	}
	if cfg.PresetQueueIntervalMs != 0 && !validTimedSendInterval(cfg.PresetQueueIntervalMs) {
		return fmt.Errorf("快捷指令队列间隔必须在 1–%d ms 之间", maxTimedSendIntervalMs)
	}
	if cfg.BinaryProtocol != "" {
		valid := false
		for _, opt := range BinaryProtocolOptions {
			if opt == cfg.BinaryProtocol {
				valid = true
				break
			}
		}
		if !valid {
			return fmt.Errorf("二进制协议无效：%q", cfg.BinaryProtocol)
		}
		if cfg.BinaryProtocol != "text" {
			if cfg.BinaryConfig == nil {
				return fmt.Errorf("二进制协议 %q 缺少 binary_config", cfg.BinaryProtocol)
			}
			bc := *cfg.BinaryConfig
			bc.Protocol = cfg.BinaryProtocol
			if _, err := telemetry.NewBinaryDecoder(bc); err != nil {
				return err
			}
		}
	}
	if cfg.BaudRate != "" && !slices.Contains(BaudRateOptions, cfg.BaudRate) {
		cfg.BaudRate, cfg.CustomBaud = "自定义", cfg.BaudRate
	}
	if cfg.CustomBaud == "" {
		cfg.CustomBaud = DefaultConfig().BaudRate
	}
	if cfg.BaudRate == "自定义" {
		baud, err := strconv.Atoi(strings.TrimSpace(cfg.CustomBaud))
		if err != nil {
			return fmt.Errorf("自定义波特率无效：%q", cfg.CustomBaud)
		}
		if err := (serial.Settings{Port: "配置预设", BaudRate: baud, DataBits: 8, StopBits: 1}).Validate(); err != nil {
			return err
		}
	}
	switch cfg.ChartDelimiter {
	case "\t", "制表符 (\\t)":
		cfg.ChartDelimiter = "\\t"
	case "空格":
		cfg.ChartDelimiter = " "
	case "分号 (;)":
		cfg.ChartDelimiter = ";"
	default:
		if cfg.ChartDelimiter != "" && !slices.Contains(DelimiterOptions, cfg.ChartDelimiter) {
			cfg.ChartDelimiter, cfg.CustomDelimiter = "自定义", cfg.ChartDelimiter
		}
	}
	_, err := chartDelimiterValue(cfg.ChartDelimiter, cfg.CustomDelimiter)
	return err
}

func (m *Model) chooseConfigFile(export bool) {
	action := "导入配置"
	var data []byte
	if export {
		action = "导出配置"
		var err error
		data, err = m.ExportConfig()
		if err != nil {
			m.setActionResult(action, err)
			return
		}
	}
	choosePath := m.ConfigFileDialog
	if choosePath == nil {
		m.setActionResult(action, errors.New("文件选择器不可用"))
		return
	}
	m.configFileBusy = true
	go func() {
		path, err := choosePath(export)
		if err == nil && path != "" {
			if export {
				err = writeConfigFile(path, data)
			} else {
				data, err = os.ReadFile(path)
			}
		}
		m.Updater(func() {
			m.configFileBusy = false
			if path == "" && err == nil {
				return
			}
			if !export && err == nil {
				err = m.ImportConfig(data)
			}
			m.setActionResult(action, err)
		})
	}()
}

func writeConfigFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".serial-config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
