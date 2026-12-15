package app

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestTelemetryMetadataSettingsConfigRoundTrip(t *testing.T) {
	m := New(nil, nil)
	m.syncTelemetryMetadataSettings()
	s := &m.capture.metadataSettings
	s.sequence, s.bits, s.timestamp, s.unit = "seq", "16", "clock", "0.001"
	if err := m.applyTelemetryMetadataSettings(); err != nil {
		t.Fatal(err)
	}
	data, err := m.ExportConfig()
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["telemetry_metadata"]; !ok {
		t.Fatal("missing metadata")
	}
	other := New(nil, nil)
	if err := other.ImportConfig(data); err != nil {
		t.Fatal(err)
	}
	if got := other.Decoder.metadata; got == nil || *got != *m.Decoder.metadata {
		t.Fatalf("mapping: %+v", got)
	}
	if other.capture.metadataSettings.unit != "0.001" {
		t.Fatal(other.capture.metadataSettings)
	}
	if err := other.ImportConfig([]byte(`{"port":"VIRTUAL_IOT"}`)); err != nil {
		t.Fatal(err)
	}
	if other.Decoder.metadata != nil {
		t.Fatal("old config must disable metadata")
	}
	packets := other.Decoder.Feed("seq:1,value:2\n")
	if len(packets) != 1 || len(packets[0].Values) != 2 {
		t.Fatalf("legacy channels: %+v", packets)
	}
}

func TestTelemetryMetadataInvalidSettingsPreserveMapping(t *testing.T) {
	m := New(nil, nil)
	if err := m.ConfigureTelemetryMetadata(&TelemetryMetadataConfig{SequenceField: "seq", SequenceBits: 8}); err != nil {
		t.Fatal(err)
	}
	m.syncTelemetryMetadataSettings()
	m.capture.metadataSettings.bits = "0"
	if err := m.applyTelemetryMetadataSettings(); err == nil {
		t.Fatal("invalid bits accepted")
	}
	if m.Decoder.metadata.SequenceBits != 8 {
		t.Fatal("active mapping changed")
	}
	if err := m.ImportConfig([]byte(`{"port":"changed","telemetry_metadata":{"sequence_field":"x","sequence_bits":0}}`)); err == nil {
		t.Fatal("invalid import accepted")
	}
	if m.SelectedPort == "changed" || m.Decoder.metadata.SequenceBits != 8 {
		t.Fatal("invalid import changed model")
	}
}

func TestTelemetryMetadataSettingsNativeView(t *testing.T) {
	m := New(nil, nil)
	tt := ui.NewTester(func(c *ui.Context) { m.renderTelemetryMetadataSettings(c) }, 800, 300)
	if !tt.HasText("遥测元数据（可选）") || !tt.HasText("应用元数据") {
		t.Fatalf("settings missing: %v", tt.Texts())
	}
}
