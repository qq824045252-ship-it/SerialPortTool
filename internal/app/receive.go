package app

import (
	"bytes"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/framing"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

// HandleRX processes an incoming byte slice: updating terminal and chart.
func (m *Model) HandleRX(data []byte) {
	m.handleRXAt(data, time.Now())
}

func (m *Model) handleRXAt(data []byte, received time.Time) {
	m.Stats = m.Session.Stats()

	// The terminal and the chart consume this callback's bytes directly, so
	// nothing reads the session's polling ring. Left alone it fills up
	// behind the view — 1 MiB goes by in about eight seconds at 500 Hz —
	// and the statistics card then reports an "溢出" warning for bytes that
	// were in fact displayed. Emptying it here keeps the counters and the
	// rates untouched and the warning honest.
	m.Session.ClearRX()

	if len(data) == 0 {
		return
	}
	// RawChunk is the default and the hot path: skip the framer entirely so
	// no per-read frame slice or byte copy is allocated.
	if m.framer == nil || m.framer.Mode() == framing.RawChunk {
		m.handleFrame(data, received)
		return
	}
	for _, frame := range m.framingFeed(data, received) {
		m.handleFrame(frame.Data, frame.At)
	}
}

// handleFrame displays and decodes one framed chunk. With RawChunk framing
// this is exactly one read, preserving the original behaviour; IdleTimeout and
// Delimiter framing make the HEX view show one frame per line instead of one
// line per 4096-byte read.
func (m *Model) handleFrame(data []byte, received time.Time) {
	if len(data) == 0 {
		return
	}
	display := data
	// HEX mode always shows the raw wire bytes, and binary protocols are not
	// text: neither may go through the GBK/Latin-1 text decoder.
	if !m.HexMode && !m.binaryActive() && m.TerminalEncoding != "" && m.TerminalEncoding != "UTF-8" {
		display = m.textDecoder.Decode(data)
	}
	if len(display) > 0 {
		m.appendTerminalRX(display, received)
	}

	// Replay owns the displayed telemetry until stopped.
	if m.recording.replayDisplay {
		if len(display) > 0 {
			m.Decoder.SetSkipUntilNewline(display[len(display)-1] != '\n')
		}
		return
	}
	if m.binaryActive() {
		m.decodeBinary(data, received)
		return
	}
	if len(display) > 0 {
		m.decodeAndPlot(display, received)
	}
}

// decodeAndPlot feeds received bytes through the telemetry decoder, chart and
// spectrum. Shared by the live receive path and raw-byte replay.
func (m *Model) decodeAndPlot(data []byte, received time.Time) {
	packets, discarded := m.Decoder.FeedChecked(string(data))
	if discarded && m.recording.active != nil {
		m.recordingDiscard(m.recording.active, "telemetry line discarded or decoder buffer overflow")
	}
	// In grouped-line mode the logical sample is the whole cycle, so the raw
	// line spacing must not drive the arrival cadence.
	if m.mergeMode {
		for _, pkt := range packets {
			m.accumulateMergedPacket(pkt, received)
		}
		m.lockCadence()
		return
	}
	// One read can carry many telemetry lines. Giving them all the same
	// timestamp makes a burst look like a single instant: the instruments stack the
	// samples and the spectrum cannot measure anything. Split the interval since
	// the previous read instead, and measure the cadence from the result.
	times := m.packetTimes(len(packets), received)
	for i, pkt := range packets {
		if m.mergeMode {
			m.accumulateMergedPacket(pkt, times[i])
			continue
		}
		m.emitTelemetryPacket(pkt, times[i])
		m.observePacketSchema(pkt, times[i])
	}
	m.lockCadence()
}

// handleReplayRawChunk replays one captured raw chunk on the UI thread. It
// follows the same terminal-encoding and binary-protocol rules as live
// receive, so a raw recording of JustFloat/Modbus/Template data replays into
// the chart and spectrum.
func (m *Model) handleReplayRawChunk(data []byte, received time.Time) {
	if len(data) == 0 {
		return
	}
	display := data
	if !m.HexMode && !m.binaryActive() && m.TerminalEncoding != "" && m.TerminalEncoding != "UTF-8" {
		display = m.textDecoder.Decode(data)
	}
	if len(display) > 0 {
		m.appendTerminalRX(display, received)
	}
	if m.binaryActive() {
		m.decodeBinary(data, received)
		return
	}
	if len(display) > 0 {
		m.decodeAndPlot(display, received)
	}
}

func (m *Model) appendTerminalRX(data []byte, received time.Time) {
	if len(data) == 0 {
		return
	}
	if m.HexMode {
		text := m.terminalText[:0]
		if m.terminalLineOpen {
			text = append(text, '\n')
		}
		if m.ShowTimestamp {
			text = received.AppendFormat(text, "15:04:05.000 ")
		}
		text = append(text, serial.FormatHex(data)...)
		text = append(text, '\n')
		m.terminalText = text
		m.Term.Append(text)
		m.terminalLineOpen = false
		return
	}
	if !m.ShowTimestamp {
		m.Term.Append(data)
		m.terminalLineOpen = data[len(data)-1] != '\n'
		return
	}
	text := m.terminalText[:0]
	for len(data) > 0 {
		if !m.terminalLineOpen {
			text = received.AppendFormat(text, "15:04:05.000 ")
		}
		end := bytes.IndexByte(data, '\n') + 1
		m.terminalLineOpen = end == 0
		if m.terminalLineOpen {
			end = len(data)
		}
		text = append(text, data[:end]...)
		data = data[end:]
	}
	m.terminalText = text
	m.Term.Append(text)
}

// packetTimes assigns each packet in one read its own arrival time. The lines of
// a batch cannot be ordered internally, so the time since the previous read is
// divided evenly between them and the last line keeps the read's own timestamp.
// A burst that follows a long pause is compressed to the observed cadence, so a
// five-second stall is not spread into five seconds of invented samples.
//
// The result is the model's own buffer, reused by the next call: handleRXAt
// consumes every element before the next read, and reusing it keeps one
// allocation per read off the receive path.
func (m *Model) packetTimes(count int, received time.Time) []time.Time {
	if count <= 0 {
		return nil
	}
	if cap(m.rxTimes) < count {
		m.rxTimes = make([]time.Time, count)
	}
	times := m.rxTimes[:count]
	if received.IsZero() {
		// The buffer is reused, so entries above the previous call's length
		// can still hold times from an older read. A zero timestamp means
		// "unknown", which is a zero time.Time, as it was when this allocated
		// a fresh slice.
		clear(times)
		return times
	}
	if m.virtualGridSampling() {
		// The virtual device emits on its configured grid and the driver
		// batches several due lines into one read. Splitting the read span
		// would invent jitter between the lines of a batch and a gap between
		// batches; advance the configured grid instead.
		last := m.rxLast
		if last.IsZero() {
			last = received.Add(-time.Duration(count) * m.spectrum.inputInterval)
		}
		for i := range times {
			last = last.Add(m.spectrum.inputInterval)
			times[i] = last
		}
		m.rxLast = times[count-1]
		return times
	}
	previous := m.rxLast
	span := received.Sub(previous)
	if median := m.arrival.median(); median > 0 && span > 0 {
		if limit := time.Duration(count) * median * 2; span > limit {
			span = limit
		}
	}
	if previous.IsZero() || span <= 0 {
		for i := range times {
			times[i] = received
		}
	} else {
		for i := range times {
			offset := time.Duration(int64(span) * int64(i+1) / int64(count))
			times[i] = received.Add(-span + offset)
		}
	}
	last := previous
	for _, at := range times {
		if !last.IsZero() {
			m.arrival.observe(at.Sub(last))
		}
		last = at
	}
	m.rxLast = times[count-1]
	return times
}

// lockCadence replaces an assumed sample rate with the measured one once enough
// frames have arrived. Without this the time and frequency axes keep the number
// typed into the form, and every Hz reading is off by assumed/actual.
func (m *Model) lockCadence() {
	if !m.arrival.locked() {
		return
	}
	measured := m.arrival.median()
	// Device timestamps define their own clock, and a virtual device's configured
	// rate is authoritative: a host arrival estimate must not relabel either grid.
	if s := &m.spectrum; s.analyzer != nil && s.source != spectrumSourceDevice && !s.virtualRate {
		if m.arrival.worthLocking(s.inputInterval) {
			m.spectrumLockRate(measured)
			s.pendingRateAlign = false
		} else if s.pendingRateAlign && m.arrival.locked() {
			// The analyzer was started on a fallback rate before the arrival
			// cadence settled. Once it is locked, align to the measured rate
			// even when the disagreement is small; keep the configured Span.
			m.spectrumLockRate(measured)
			s.pendingRateAlign = false
		}
	}
}

func (m *Model) initModemLines(generation uint64) {
	if m.modemGeneration == generation {
		return
	}
	m.modemGeneration = generation
	m.DTR, m.RTS = false, false
	if port, ok := m.Session.Port().(interface{ InitialModemLines() (bool, bool) }); ok {
		m.DTR, m.RTS = port.InitialModemLines()
	}
}

// SetDTR toggles the DTR modem line.
func (m *Model) SetDTR(on bool) {
	m.initModemLines(m.Session.Generation())
	if ok, err := m.Session.SetDTR(on); err != nil {
		m.setActionResult("设置 DTR", err)
	} else if ok {
		m.DTR = on
	}
}

// SetRTS toggles the RTS modem line.
func (m *Model) SetRTS(on bool) {
	m.initModemLines(m.Session.Generation())
	if ok, err := m.Session.SetRTS(on); err != nil {
		m.setActionResult("设置 RTS", err)
	} else if ok {
		m.RTS = on
	}
}

// SetPause toggles reception pause.
func (m *Model) SetPause(paused bool) {
	if !m.Session.SetPause(paused) {
		m.Paused = m.Session.Paused()
		m.recording.Message = "录制期间无法暂停接收"
		m.StatusMessage = m.recording.Message
		m.StatusIsError = true
		return
	}
	m.Paused = paused
}

func (m *Model) endTerminalLine() {
	if m.terminalLineOpen {
		m.Term.Append([]byte{'\n'})
		m.terminalLineOpen = false
	}
}

// ClearTerminal clears the text buffer in Terminal.
func (m *Model) ClearTerminal() {
	m.Term.Clear()
	m.terminalLineOpen = false
}

// ClearChart clears all waveforms in Chart.
func (m *Model) ClearChart() {
	m.Chart.Clear()
}

// ClearCounters resets session RX/TX stats.
func (m *Model) ClearCounters() {
	m.Session.ClearCounters()
	m.Stats = m.Session.Stats()
}
