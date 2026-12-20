package app

import "github.com/qq824045252-ship-it/SerialPortTool/internal/telemetry"

// Aliases keep the app's glue code on the telemetry package's types while the
// decoding and metadata logic lives in internal/telemetry (zero UI imports).
type TelemetryDecoder = telemetry.Decoder
type TelemetryPacket = telemetry.Packet
type TelemetryMetadataConfig = telemetry.MetadataConfig
type TelemetryMetadata = telemetry.Metadata
type SequenceTracker = telemetry.SequenceTracker
type SequenceEvent = telemetry.SequenceEvent

func NewTelemetryDecoder(delimiter string) *TelemetryDecoder {
	return telemetry.NewDecoder(delimiter)
}

func NewSequenceTracker(bits uint) (*SequenceTracker, error) {
	return telemetry.NewSequenceTracker(bits)
}
