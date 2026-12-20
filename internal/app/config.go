package app

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/commands"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/telemetry"
)

// ConfigVersion is the schema version written by ExportConfig. Version 0
// (files without the field) is accepted for backwards compatibility.
const ConfigVersion = 1

// AppConfig represents persisted application preferences and serial configuration.
type AppConfig struct {
	ConfigVersion           int                      `json:"config_version,omitempty"`
	Port                    string                   `json:"port"`
	BaudRate                string                   `json:"baud_rate"`
	CustomBaud              string                   `json:"custom_baud,omitempty"`
	DataBits                string                   `json:"data_bits"`
	Parity                  string                   `json:"parity"`
	StopBits                string                   `json:"stop_bits"`
	FlowControl             string                   `json:"flow_control"`
	InitialDTR              string                   `json:"initial_dtr,omitempty"`
	InitialRTS              string                   `json:"initial_rts,omitempty"`
	HexMode                 bool                     `json:"hex_mode"`
	ShowTimestamp           bool                     `json:"show_timestamp"`
	Autoscroll              bool                     `json:"autoscroll"`
	SendFormat              string                   `json:"send_format"`
	SendNewline             string                   `json:"send_newline"`
	SendInput               string                   `json:"send_input"`
	TimedIntervalMs         float64                  `json:"timed_interval_ms"`
	SendHistory             []string                 `json:"send_history"`
	ChartDelimiter          string                   `json:"chart_delimiter"`
	CustomDelimiter         string                   `json:"custom_delimiter,omitempty"`
	ChartWindow             string                   `json:"chart_window"`
	RecordingMaxMB          float64                  `json:"recording_max_mb,omitempty"`
	RecordingRetention      float64                  `json:"recording_retention,omitempty"`
	RecordingBatchRows      float64                  `json:"recording_batch_rows,omitempty"`
	RecordingBatchMs        float64                  `json:"recording_batch_ms,omitempty"`
	RecordingSync           string                   `json:"recording_sync,omitempty"`
	TerminalLineRunes       float64                  `json:"terminal_line_runes,omitempty"`
	TerminalEncoding        string                   `json:"terminal_encoding,omitempty"`
	FramingMode             string                   `json:"framing_mode,omitempty"`
	FramingIdleMs           float64                  `json:"framing_idle_ms,omitempty"`
	FramingDelimiter        string                   `json:"framing_delimiter,omitempty"`
	FramingIncludeDelimiter bool                     `json:"framing_include_delimiter,omitempty"`
	CommandPresets          []commands.Preset        `json:"command_presets,omitempty"`
	PresetQueueIntervalMs   float64                  `json:"preset_queue_interval_ms,omitempty"`
	BinaryProtocol          string                   `json:"binary_protocol,omitempty"`
	BinaryConfig            *telemetry.BinaryConfig  `json:"binary_config,omitempty"`
	TelemetryMetadata       *TelemetryMetadataConfig `json:"telemetry_metadata,omitempty"`
}

// DefaultConfig returns reasonable initial settings.
func DefaultConfig() AppConfig {
	return AppConfig{
		ConfigVersion:         ConfigVersion,
		Port:                  "VIRTUAL_IOT",
		BaudRate:              "115200",
		DataBits:              "8",
		Parity:                "None",
		StopBits:              "1",
		FlowControl:           "None",
		InitialDTR:            "保持",
		InitialRTS:            "保持",
		HexMode:               false,
		ShowTimestamp:         true,
		Autoscroll:            true,
		SendFormat:            "ASCII",
		SendNewline:           "CRLF",
		SendInput:             "",
		TimedIntervalMs:       1000,
		SendHistory:           []string{"AT", "AT+VERSION", "HELLO"},
		ChartDelimiter:        ",",
		ChartWindow:           "2000",
		RecordingBatchRows:    100,
		RecordingBatchMs:      100,
		RecordingSync:         "FULL",
		TerminalLineRunes:     2048,
		TerminalEncoding:      "UTF-8",
		FramingMode:           "raw",
		FramingIdleMs:         20,
		FramingDelimiter:      "\\n",
		CommandPresets:        DefaultCommandPresets(),
		PresetQueueIntervalMs: 1000,
		BinaryProtocol:        "text",
	}
}

// SerializeConfig converts config to formatted JSON.
func SerializeConfig(cfg AppConfig) ([]byte, error) {
	return json.MarshalIndent(cfg, "", "  ")
}

// DeserializeConfig parses config from JSON.
func DeserializeConfig(data []byte) (AppConfig, error) {
	var cfg *AppConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return AppConfig{}, err
	}
	if cfg == nil {
		return AppConfig{}, errors.New("配置文件必须是 JSON 对象")
	}
	if cfg.ConfigVersion > ConfigVersion {
		return AppConfig{}, fmt.Errorf("配置文件版本 %d 过新，本程序支持到版本 %d", cfg.ConfigVersion, ConfigVersion)
	}
	return *cfg, nil
}
