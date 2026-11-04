package app

import (
	"encoding/json"
)

// AppConfig represents persisted application preferences and serial configuration.
type AppConfig struct {
	Port              string                   `json:"port"`
	BaudRate          string                   `json:"baud_rate"`
	DataBits          string                   `json:"data_bits"`
	Parity            string                   `json:"parity"`
	StopBits          string                   `json:"stop_bits"`
	FlowControl       string                   `json:"flow_control"`
	HexMode           bool                     `json:"hex_mode"`
	ShowTimestamp     bool                     `json:"show_timestamp"`
	Autoscroll        bool                     `json:"autoscroll"`
	SendFormat        string                   `json:"send_format"`
	SendNewline       string                   `json:"send_newline"`
	SendInput         string                   `json:"send_input"`
	TimedIntervalMs   float64                  `json:"timed_interval_ms"`
	SendHistory       []string                 `json:"send_history"`
	ChartDelimiter    string                   `json:"chart_delimiter"`
	ChartWindow       string                   `json:"chart_window"`
	TelemetryMetadata *TelemetryMetadataConfig `json:"telemetry_metadata,omitempty"`
}

// DefaultConfig returns reasonable initial settings.
func DefaultConfig() AppConfig {
	return AppConfig{
		Port:            "VIRTUAL_IOT",
		BaudRate:        "115200",
		DataBits:        "8",
		Parity:          "None",
		StopBits:        "1",
		FlowControl:     "None",
		HexMode:         false,
		ShowTimestamp:   true,
		Autoscroll:      true,
		SendFormat:      "ASCII",
		SendNewline:     "CRLF",
		SendInput:       "",
		TimedIntervalMs: 1000,
		SendHistory:     []string{"AT", "AT+VERSION", "HELLO"},
		ChartDelimiter:  ",",
		ChartWindow:     "2000",
	}
}

// SerializeConfig converts config to formatted JSON.
func SerializeConfig(cfg AppConfig) ([]byte, error) {
	return json.MarshalIndent(cfg, "", "  ")
}

// DeserializeConfig parses config from JSON.
func DeserializeConfig(data []byte) (AppConfig, error) {
	var cfg AppConfig
	err := json.Unmarshal(data, &cfg)
	return cfg, err
}
