package app

import "time"

// rxUIBatchInterval bounds how often received data triggers a full window
// rebuild. A virtual device at 500 Hz delivers a read every couple of
// milliseconds; a rebuild per read kept the CPU busy for no visible benefit.
// Text streaming is fine at ~12 fps, while the two instrument tabs get a
// smoother cadence (columns, charts and spectrum windows). Reads are still
// consumed in order and every sample reaches the parser, chart and spectrum;
// only the redraw is batched.
func rxUIBatchInterval(tab int32) time.Duration {
	switch tab {
	case 1: // 实时曲线
		return 33 * time.Millisecond
	case 2: // 频谱
		return 50 * time.Millisecond
	default: // 终端 / 文件 / 配置
		return 80 * time.Millisecond
	}
}

type rxChunk struct {
	data       []byte
	received   time.Time
	gap        bool
	last       byte
	generation uint64
}

// enqueueRX runs on the reader goroutine. It copies the chunk reference (the
// session already hands over an owned slice), counts it as pending and arms a
// single batch flush. Normal RX accounting stays honest: rxPending is non-zero
// from arrival until the UI thread has processed the batch.
func (m *Model) enqueueRX(chunk rxChunk) {
	m.rxMu.Lock()
	m.rxPending++
	m.rxQueue = append(m.rxQueue, chunk)
	if !m.rxScheduled {
		m.rxScheduled = true
		interval := rxUIBatchInterval(m.rxViewTab.Load())
		if m.rxTimer == nil {
			m.rxTimer = time.AfterFunc(interval, m.flushRXAsync)
		} else {
			m.rxTimer.Reset(interval)
		}
	}
	m.rxMu.Unlock()
}

// flushRXAsync posts the batch flush to the UI thread. It is the timer
// callback, so it must not touch model state that the UI thread owns.
func (m *Model) flushRXAsync() {
	m.Updater(m.flushRX)
}

// flushRX runs on the UI thread. It consumes every queued read in arrival
// order, then publishes one frame and decrements the pending count by exactly
// the number of processed chunks.
func (m *Model) flushRX() {
	m.rxMu.Lock()
	batch := m.rxQueue
	m.rxQueue = nil
	m.rxScheduled = false
	m.rxMu.Unlock()
	if len(batch) == 0 {
		return
	}
	for _, chunk := range batch {
		m.processRXChunk(chunk)
	}
	m.rxMu.Lock()
	m.rxPending -= len(batch)
	if m.rxPending < 0 {
		m.rxPending = 0
	}
	m.rxMu.Unlock()
}

func (m *Model) processRXChunk(chunk rxChunk) {
	if chunk.generation != m.Session.Generation() {
		return
	}
	if chunk.gap {
		m.endTerminalLine()
		m.Decoder.Reset()
		m.Decoder.SetSkipUntilNewline(chunk.last != '\n')
		if !m.recording.replayDisplay {
			m.ResetTelemetryContinuity()
			m.arrival.reset()
			m.rxLast = time.Time{}
		}
	}
	m.handleRXAt(chunk.data, chunk.received)
}
