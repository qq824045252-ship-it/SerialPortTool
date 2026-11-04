package app

import (
	"strconv"
)

// ExportConfig exports current settings as JSON.
func (m *Model) ExportConfig() ([]byte, error) {
	cfg := AppConfig{
		Port:              m.SelectedPort,
		BaudRate:          m.SelectedBaud,
		DataBits:          m.SelectedDataBits,
		Parity:            m.SelectedParity,
		StopBits:          m.SelectedStopBits,
		FlowControl:       m.SelectedFlow,
		HexMode:           m.HexMode,
		ShowTimestamp:     m.ShowTimestamp,
		Autoscroll:        m.Autoscroll,
		SendFormat:        m.SendFormat,
		SendNewline:       m.SendNewline,
		SendInput:         m.SendInput,
		TimedIntervalMs:   m.TimedSendIntervalMs,
		SendHistory:       m.SendHistory,
		ChartDelimiter:    m.ChartDelimiter,
		ChartWindow:       m.ChartWindow,
		TelemetryMetadata: m.Decoder.metadata,
	}
	return SerializeConfig(cfg)
}

// ImportConfig applies configuration from JSON data.
func (m *Model) ImportConfig(data []byte) error {
	cfg, err := DeserializeConfig(data)
	if err != nil {
		return err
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
