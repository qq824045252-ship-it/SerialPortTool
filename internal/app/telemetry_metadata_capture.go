package app

import (
	"errors"
	"math"
)

// telemetryCaptureMetadata is UI-thread owned. A mapping pointer changes on
// every successful decoder reconfiguration, including reapplying a mapping.
type telemetryCaptureMetadata struct {
	config        *TelemetryMetadataConfig
	tracker       *SequenceTracker
	lastTimestamp float64
	hasTimestamp  bool
	missing       uint64
	uncertain     bool
}

func (s *telemetryCaptureMetadata) reset() { *s = telemetryCaptureMetadata{} }

// ResetTelemetryContinuity starts a new capture at a connection boundary.
// Call on the UI thread before processing bytes from a new session.
func (m *Model) ResetTelemetryContinuity() {
	m.capture.metadata.reset()
	m.selectionMetadataBoundary()
}

// ConfigureTelemetryMetadata is the capture-safe entry point for native settings.
// Failed validation leaves the active mapping and capture unchanged.
func (m *Model) ConfigureTelemetryMetadata(config *TelemetryMetadataConfig) error {
	if m.telemetrySettingsLocked() {
		return errors.New("录制、保存或查看回放期间无法更改遥测解析设置")
	}
	if err := m.Decoder.ConfigureMetadata(config); err != nil {
		return err
	}
	// A changed mapping shifts channel positions; old samples and labels must
	// not be interpreted under the new mapping.
	m.Chart.Clear()
	m.resetChartChannelNames()
	m.resetCaptureNames()
	if m.Decoder.Buffered() > 0 {
		m.Decoder.DiscardPartialLine()
	}
	m.ResetTelemetryContinuity()
	return nil
}

func (m *Model) telemetrySettingsLocked() bool {
	return m.recording.active != nil || m.recording.closing != nil || m.recording.replayDisplay
}

// telemetryBoundary distinguishes a real capture discontinuity from the
// weaker statement that a timestamp-only mapping cannot prove frame continuity.
// The capture must not bridge the latter, but the spectrum can still use the
// timestamps as a time base and detect gaps from their intervals.
type telemetryBoundary uint8

const (
	telemetryNoBoundary telemetryBoundary = iota
	telemetryContinuityBoundary
	telemetryTimestampOnlyBoundary
)

func (m *Model) observeTelemetryMetadata(meta TelemetryMetadata) bool {
	return m.observeTelemetryMetadataKind(meta) != telemetryNoBoundary
}

func (m *Model) observeTelemetryMetadataKind(meta TelemetryMetadata) telemetryBoundary {
	s := &m.capture.metadata
	config := m.Decoder.Metadata
	result := telemetryNoBoundary
	if config != s.config {
		result = telemetryContinuityBoundary
		s.reset()
		s.config = config
		if config != nil && config.SequenceField != "" {
			s.tracker, _ = NewSequenceTracker(config.SequenceBits)
		}
	}
	if config == nil {
		return result
	}
	if meta.Invalid || (config.SequenceField != "" && !meta.HasSequence) || (config.TimestampField != "" && !meta.HasTimestamp) {
		s.uncertain = true
		s.hasTimestamp = false
		if s.tracker != nil {
			s.tracker.Reset()
		}
		return telemetryContinuityBoundary
	}
	timestampOnly := false
	if s.tracker == nil {
		// A timestamp alone cannot prove that frames have not been lost. The
		// spectrum still uses it as a time base; only the retained selection samples
		// reset here.
		s.uncertain = true
		timestampOnly = true
	} else {
		event, err := s.tracker.Observe(meta.Sequence, false, false)
		if err != nil {
			s.tracker.Reset()
			s.uncertain = true
			result = telemetryContinuityBoundary
		} else {
			if math.MaxUint64-s.missing < event.Missing {
				s.missing = math.MaxUint64
			} else {
				s.missing += event.Missing
			}
			if event.Duplicate || event.OutOfOrder {
				s.uncertain = true
				s.tracker.Reset()
			}
			if event.Discontinuity || (event.First && m.selection.Count() > 0) {
				result = telemetryContinuityBoundary
			}
		}
	}
	if meta.HasTimestamp {
		if math.IsNaN(meta.TimestampSeconds) || math.IsInf(meta.TimestampSeconds, 0) {
			s.uncertain = true
			s.hasTimestamp = false
			return telemetryContinuityBoundary
		}
		if s.hasTimestamp && meta.TimestampSeconds <= s.lastTimestamp {
			s.uncertain = true
			result = telemetryContinuityBoundary
		}
		s.lastTimestamp, s.hasTimestamp = meta.TimestampSeconds, true
	}
	if result == telemetryNoBoundary && timestampOnly {
		result = telemetryTimestampOnlyBoundary
	}
	return result
}

// spectrumContinuityBoundary discards spectrum state after a real capture gap.
// A device-derived interval cannot survive unknown missing frames: when the
// device timestamp time base was active, return to the configured rate so a
// later host-only packet is not analyzed on a stale device grid.
func (m *Model) spectrumContinuityBoundary() {
	if m.spectrum.plot == nil {
		return
	}
	s := &m.spectrum
	device := s.source == spectrumSourceDevice
	configured := s.configuredInterval
	m.spectrumClear()
	if device && configured > 0 && differs(configured, s.inputInterval) {
		m.spectrumLockRateFrom(configured, "")
		s.source = m.spectrumDefaultSource()
		s.Message = spectrumDeviceFallbackMessage
	}
}
