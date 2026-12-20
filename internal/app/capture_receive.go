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
func (m *Model) receiveTelemetryPacket(pkt TelemetryPacket, received time.Time) {
	if m.spectrum.analyzer == nil {
		// Before the analyzer exists the ring is stamped with arrival times, so
		// a zero or backwards reception cannot be placed. Rejecting it before
		// continuity tracking keeps a dropped line from looking like a gap the
		// device never sent.
		if received.IsZero() {
			return
		}
		if last, ok := m.selection.Last(); ok && received.Before(last.Time) {
			return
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
	values := m.captureValues[:]
	for i := range values {
		values[i] = math.NaN()
	}
	for i, value := range pkt.Values {
		if i >= len(pkt.Names) {
			break
		}
		name := pkt.Names[i]
		index, ok := m.captureNames[name]
		if !ok {
			if len(m.captureNames) >= len(values) {
				continue
			}
			index = len(m.captureNames)
			m.captureNames[name] = index
		}
		if !math.IsInf(value, 0) {
			values[index] = value
		}
	}
	m.spectrumReceive(values, received, pkt.Metadata)
	if m.spectrum.analyzer == nil && m.spectrum.channel < len(values) {
		// Before the analyzer exists there is no grid to stamp samples on, so the
		// retained samples use the packet's own arrival time. Starting the
		// analyzer clears the ring and switches it to the analyzer's grid.
		m.selection.Push(received, values[m.spectrum.channel])
	}
}

// resetCapture starts a new capture at a connection boundary: continuity
// tracking, the retained selection samples, the analyzer window and the channel
// mapping all belong to the previous session.
func (m *Model) resetCapture() {
	m.capture.metadata.reset()
	m.spectrumClear()
	m.selection.Clear()
	clear(m.captureNames)
	m.selectionMsg = ""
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
	return m.virtualDeviceLive() && s.virtualRate && s.interval > 0
}
