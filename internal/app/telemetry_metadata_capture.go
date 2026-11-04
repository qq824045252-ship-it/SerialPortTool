package app

import (
	"errors"
	"fmt"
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
	m.cursor.metadata.reset()
	m.scopeMetadataBoundary()
}

// ConfigureTelemetryMetadata is the capture-safe entry point for native settings.
// Failed validation leaves the active mapping and capture unchanged.
func (m *Model) ConfigureTelemetryMetadata(config *TelemetryMetadataConfig) error {
	if m.recording.active != nil || m.recording.closing != nil {
		return errors.New("录制或保存期间无法更改遥测元数据")
	}
	if err := m.Decoder.ConfigureMetadata(config); err != nil {
		return err
	}
	// A changed mapping shifts channel positions; old samples and labels must
	// not be interpreted under the new mapping.
	m.Chart.Clear()
	for i := 0; i < m.Chart.ChannelCount(); i++ {
		name := fmt.Sprintf("CH%d", i+1)
		if i < len(m.ChannelCustomNames) && m.ChannelCustomNames[i] != "" {
			name = m.ChannelCustomNames[i]
		}
		m.Chart.Channel(i).SetName(name)
	}
	clear(m.scopeNames)
	for i := 0; i < m.ScopePlot.ChannelCount(); i++ {
		m.ScopePlot.Channel(i).SetName(fmt.Sprintf("CH%d", i+1))
	}
	m.Decoder.Reset()
	m.ResetTelemetryContinuity()
	return nil
}

func (m *Model) observeTelemetryMetadata(meta TelemetryMetadata) bool {
	s := &m.cursor.metadata
	config := m.Decoder.metadata
	boundary := false
	if config != s.config {
		boundary = true
		s.reset()
		s.config = config
		if config != nil && config.SequenceField != "" {
			s.tracker, _ = NewSequenceTracker(config.SequenceBits)
		}
	}
	if config == nil {
		return boundary
	}
	if meta.Invalid || (config.SequenceField != "" && !meta.HasSequence) || (config.TimestampField != "" && !meta.HasTimestamp) {
		s.uncertain = true
		s.hasTimestamp = false
		if s.tracker != nil {
			s.tracker.Reset()
		}
		return true
	}
	if s.tracker == nil {
		// A timestamp alone cannot prove that frames have not been lost.
		s.uncertain = true
		boundary = true
	} else {
		event, err := s.tracker.Observe(meta.Sequence, false, false)
		if err != nil {
			s.tracker.Reset()
			s.uncertain = true
			boundary = true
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
			boundary = boundary || event.Discontinuity || (event.First && m.Scope != nil && m.Scope.count > 0)
		}
	}
	if meta.HasTimestamp {
		if math.IsNaN(meta.TimestampSeconds) || math.IsInf(meta.TimestampSeconds, 0) {
			s.uncertain = true
			s.hasTimestamp = false
			return true
		}
		if s.hasTimestamp && meta.TimestampSeconds <= s.lastTimestamp {
			s.uncertain = true
			boundary = true
		}
		s.lastTimestamp, s.hasTimestamp = meta.TimestampSeconds, true
	}
	return boundary
}

func (s *telemetryCaptureMetadata) qualityText(scope *Oscilloscope) string {
	timing := "主机接收时间（同批相同）"
	if scope == nil {
		timing = "时间基准未知"
	} else if scope.interval > 0 {
		timing = fmt.Sprintf("假设采样率 %.6g Hz", 1/scope.interval.Seconds())
	}
	missing := fmt.Sprintf("序号间缺失至少 %d 帧", s.missing)
	if s.tracker == nil || s.uncertain {
		missing += " · 连续性部分未知"
	}
	if s.config.TimestampField != "" {
		timing += " · 设备相对时间仅用于回退检测"
	}
	return "采样质量：" + timing + " · " + missing + " · 缺失来源未知"
}

// Discard retained frames as well as spectrum state: selection analysis can
// otherwise cross a gap even after the live FFT history has been reset.
func (m *Model) scopeMetadataBoundary() {
	if m.Scope == nil {
		return
	}
	armed, mode := m.Scope.armed, m.Scope.mode
	m.Scope.Clear()
	m.Scope.armed, m.Scope.mode = armed, mode
	if m.ScopePlot != nil {
		m.ScopePlot.Clear()
	}
	if m.spectrum.plot != nil && m.spectrum.waveform != nil {
		m.spectrumClear()
	}
	m.scopeInvalidateCursor()
}
