package app

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/servi/SerialPortTool/internal/serial"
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

	if !m.Paused {
		if m.HexMode {
			hexStr := serial.FormatHex(data) + "\n"
			m.Term.Append([]byte(hexStr))
		} else {
			if m.ShowTimestamp {
				ts := time.Now().Format("15:04:05.000 ")
				var buf []byte
				buf = append(buf, ts...)
				buf = append(buf, data...)
				m.Term.Append(buf)
			} else {
				m.Term.Append(data)
			}
		}
	}

	// Replay owns the displayed telemetry until stopped.
	if m.recording.replayDisplay {
		return
	}
	// Feed telemetry into chart
	m.Decoder.Delimiter = m.ChartDelimiter
	packets, discarded := m.Decoder.feedChecked(string(data))
	if discarded && m.recording.active != nil {
		m.recordingFail(m.recording.active, errors.New("telemetry line discarded or decoder buffer overflow"))
	}
	// One read can carry many telemetry lines. Giving them all the same
	// timestamp makes a burst look like a single instant: the scope stacks the
	// samples and the spectrum cannot measure anything. Split the interval since
	// the previous read instead, and measure the cadence from the result.
	times := m.packetTimes(len(packets), received)
	for i, pkt := range packets {
		m.recordingReceive(pkt, times[i])
		m.scopeReceive(pkt, times[i])
		if m.ChartPaused {
			continue
		}
		// Update channel names if newly discovered
		for i, name := range pkt.Names {
			if i < m.Chart.ChannelCount() && name != "" {
				ch := m.Chart.Channel(i)
				if ch.Name() == "CH"+strconv.Itoa(i+1) || ch.Name() == "" {
					ch.SetName(name)
				}
			}
		}
		m.Chart.Push(pkt.Values...)
	}
	m.lockCadence()
}

// packetTimes assigns each packet in one read its own arrival time. The lines of
// a batch cannot be ordered internally, so the time since the previous read is
// divided evenly between them and the last line keeps the read's own timestamp.
// A burst that follows a long pause is compressed to the observed cadence, so a
// five-second stall is not spread into five seconds of invented samples.
func (m *Model) packetTimes(count int, received time.Time) []time.Time {
	if count <= 0 {
		return nil
	}
	times := make([]time.Time, count)
	if received.IsZero() {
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
	if m.Scope != nil && m.arrival.worthLocking(m.Scope.interval) && m.Scope.RescaleSampleInterval(measured) {
		// The capture restarted on the measured time base; the plotted copy of the
		// old grid has to go with it.
		m.ScopePlot.Clear()
		m.scopeInvalidateCursor()
		m.ScopeMessage = fmt.Sprintf("采样率已按实测 %.6g Hz 锁定，采集按新时间基准重新开始", 1/measured.Seconds())
	}
	if m.spectrum.analyzer != nil && m.arrival.worthLocking(m.spectrum.interval) {
		m.spectrumLockRate(measured)
	}
}

// cadenceText quotes the measured cadence for the instrument headers.
func (m *Model) cadenceText() string {
	median := m.arrival.median()
	if median <= 0 || m.arrival.samples() < 2 {
		return "实测节奏未知（样本不足）"
	}
	state := "实测"
	if !m.arrival.steady() {
		state = "实测（节奏不稳）"
	}
	return fmt.Sprintf("%s %.6g Hz · 中位间隔 %.6g ms · 抖动 %.4g%%", state, m.arrival.rate(), float64(median)/float64(time.Millisecond), 100*m.arrival.jitter())
}

// SetDTR toggles the DTR modem line.
func (m *Model) SetDTR(on bool) {
	m.DTR = on
	m.Session.SetDTR(on)
}

// SetRTS toggles the RTS modem line.
func (m *Model) SetRTS(on bool) {
	m.RTS = on
	m.Session.SetRTS(on)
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

// ClearTerminal clears the text buffer in Terminal.
func (m *Model) ClearTerminal() {
	m.Term.Clear()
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
