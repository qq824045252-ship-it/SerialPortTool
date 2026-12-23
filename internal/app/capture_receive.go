package app

import (
	"math"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

// captureState is UI-thread owned. It holds the telemetry continuity tracker
// and the pending mapping form; the retained samples themselves live in the
// model's selectionCapture ring.
type captureState struct {
	metadata         telemetryCaptureMetadata
	metadataSettings telemetryMetadataSettings
}

// receiveTelemetryPacket maps one decoded packet onto the instrument channel
// space, tracks telemetry continuity, and hands the vector to the spectrum.
// Selection samples are appended by the spectrum's own grid in
// spectrumPushSample, so both instruments always share one time base.
func (m *Model) receiveTelemetryPacket(pkt TelemetryPacket, received time.Time) []float64 {
	if !m.recording.replayDisplay && len(pkt.Values) > 0 {
		m.liveTelemetry = true
	}
	if m.spectrum.analyzer == nil {
		// Before the analyzer exists the ring is stamped with arrival times, so
		// a zero or backwards reception cannot be placed. Rejecting it before
		// continuity tracking keeps a dropped line from looking like a gap the
		// device never sent.
		if received.IsZero() {
			return nil
		}
		if last, ok := m.selection.Last(); ok && received.Before(last.Time) {
			return nil
		}
	}
	hadDeviceTime := m.spectrum.source == spectrumSourceDevice
	switch m.observeTelemetryMetadataKind(pkt.Metadata) {
	case telemetryTimestampOnlyBoundary:
		// Timestamps are a usable spectrum time base, but they cannot prove
		// that no frames were lost. Restart the retained selection samples
		// without discarding the independently timed spectrum window.
		m.selection.Clear()
	case telemetryContinuityBoundary:
		m.selectionMetadataBoundary()
		if hadDeviceTime {
			m.spectrum.Message = spectrumDeviceFallbackMessage
		}
	}
	for i := range pkt.Values {
		if i >= len(pkt.Names) {
			break
		}
		m.captureIndex(pkt.Names[i])
	}
	m.growCaptureValues(len(m.captureOrder))
	values := m.captureValues
	for i := range values {
		values[i] = math.NaN()
	}
	for i, value := range pkt.Values {
		if i >= len(pkt.Names) {
			break
		}
		index := m.captureNames[pkt.Names[i]]
		if !math.IsInf(value, 0) {
			values[index] = value
		}
	}
	mapped := values
	m.spectrumReceive(mapped, received, pkt.Metadata)
	if m.spectrum.analyzer == nil && m.spectrum.channel < len(mapped) {
		// Before the analyzer exists there is no grid to stamp samples on, so the
		// retained samples use the packet's own arrival time. Starting the
		// analyzer clears the ring and switches it to the analyzer's grid.
		m.selection.Push(received, mapped[m.spectrum.channel])
	}
	return mapped
}

// resetCaptureNames clears the stable name-to-channel mapping shared by the
// chart, spectrum and recorder, and drops the chart back to one placeholder
// channel until the next device names its channels.
func (m *Model) resetCaptureNames() {
	clear(m.captureNames)
	m.captureOrder = m.captureOrder[:0]
	m.captureValues = m.captureValues[:0]
	m.Chart.SetChannelCount(1)
	m.resetChartChannelNames()
	m.spectrum.channelRings = nil
	m.spectrum.OverlayChannels = nil
	m.spectrum.overlays = nil
	m.resetMergeState()
}

// growCaptureValues resizes the reused mapped-values scratch buffer.
func (m *Model) growCaptureValues(n int) {
	if n <= 0 {
		m.captureValues = m.captureValues[:0]
		return
	}
	if cap(m.captureValues) < n {
		m.captureValues = make([]float64, n)
		return
	}
	m.captureValues = m.captureValues[:n]
}

// captureIndex returns the stable slot for a parsed channel name, assigning the
// next free slot on first sight and growing the chart to match.
func (m *Model) captureIndex(name string) int {
	if index, ok := m.captureNames[name]; ok {
		return index
	}
	index := len(m.captureOrder)
	m.captureNames[name] = index
	m.captureOrder = append(m.captureOrder, name)
	m.ensureChannelCustomNames(len(m.captureOrder))
	m.Chart.SetChannelCount(len(m.captureOrder))
	return index
}

// resetCapture starts a new capture at a connection boundary: continuity
// tracking, the retained selection samples, the analyzer window, the channel
// mapping and the chart all belong to the previous session.
func (m *Model) resetCapture() {
	m.capture.metadata.reset()
	m.spectrumClear()
	m.selection.Clear()
	m.resetCaptureNames()
	m.resetChartChannelNames()
	m.Chart.Clear()
	m.selectionMsg = ""
	m.liveTelemetry = false
	m.spectrum.paused = false
}

// selectionMetadataBoundary drops the retained samples as well as the spectrum
// state: selection analysis must not cross a gap even after the live FFT
// history has been reset.
func (m *Model) selectionMetadataBoundary() {
	m.selection.Clear()
	m.spectrumContinuityBoundary()
}

// virtualDeviceLive reports whether the live link is the built-in simulator.
func (m *Model) virtualDeviceLive() bool {
	port := m.Session.Settings().Port
	return !m.recording.replayDisplay && m.Session.State() == serial.StateConnected &&
		(port == serial.VirtualIOTPortName || port == serial.VirtualIOTBinPortName)
}

// virtualDeviceConfigured reports whether the simulator owns the sampling rate,
// whether it is connected or merely selected in the port form.
func (m *Model) virtualDeviceConfigured() bool {
	if m.recording.replayDisplay {
		return false
	}
	if m.Session.State() == serial.StateConnected {
		return m.virtualDeviceLive()
	}
	return m.SelectedPort == serial.VirtualIOTPortName || m.SelectedPort == serial.VirtualIOTBinPortName
}

// virtualGridSampling reports whether samples follow the simulator's configured
// grid. The simulator emits on an exact cadence and batches several lines per
// read, so host read times say nothing about sample spacing.
func (m *Model) virtualGridSampling() bool {
	s := &m.spectrum
	return m.virtualDeviceLive() && s.virtualRate && s.inputInterval > 0
}
