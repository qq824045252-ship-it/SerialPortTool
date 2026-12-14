package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"time"

	"github.com/servi/SerialPortTool/internal/recording"
)

// recordingState is owned by the UI thread. Workers publish completion through Updater.
type recordingState struct {
	Path, Message                           string
	active                                  *recordingRun
	closing                                 *recordingRun
	replay                                  *replayRun
	replayDisplay                           bool
	liveScopeTiming, liveScopeRate          string
	liveScopeInterval                       time.Duration
	liveScopeVirtual                        bool
	seekIndex, selectionStart, selectionEnd string
	replayPaused                            bool
	replayGeneration                        uint64
	failure                                 error
	duckdbWarning                           string
}
type recordingRun struct {
	queue           chan recording.Sample
	path            string
	done            chan struct{}
	result          error
	names           map[string]int
	channels        []recording.Channel
	metadata        recording.Metadata
	closed          bool
	failure         error
	truncatedReason string
	sequence        *SequenceTracker
	lastTimestamp   float64
	hasTimestamp    bool
}
type replayCommand struct {
	kind       string
	start, end uint64
	paused     bool
	generation uint64
}
type replayRun struct {
	cancel     chan struct{}
	commands   chan replayCommand
	once       sync.Once
	mu         sync.Mutex
	finished   bool
	delivered  bool // UI thread only
	ctx        context.Context
	cancelScan context.CancelFunc
}

func (r *replayRun) stop() { r.once.Do(func() { close(r.cancel); r.cancelScan() }) }

// RecordingStart arms capture; the first decoded packet establishes its schema.
// Call on the UI thread. The file is created on a worker, exclusively.
func (m *Model) RecordingStart(path string) error {
	if path == "" {
		return errors.New("recording path is empty")
	}
	if m.recording.active != nil || m.recording.closing != nil {
		return errors.New("recording already active or saving")
	}
	if m.recording.replayDisplay {
		return errors.New("stop replay before recording")
	}
	if !m.Session.BlockPause() {
		return errors.New("请先继续接收，再开始录制")
	}
	settings, _ := json.Marshal(struct{ ScopeTiming, ScopeRate, ScopeWindow, ScopeMode, SpectrumRate string }{m.ScopeTiming, m.ScopeRate, m.ScopeWindow, m.ScopeMode, m.spectrum.Rate})
	device, _ := json.Marshal(struct {
		Port string `json:"port"`
	}{m.SelectedPort})
	r := &recordingRun{path: path, done: make(chan struct{}), queue: make(chan recording.Sample, 1024), names: map[string]int{}, metadata: recording.Metadata{TimeBase: "host receive time; batched packet times are estimated between reads when available", Settings: settings, Device: device}}
	if config := m.Decoder.metadata; config != nil && config.SequenceField != "" {
		r.sequence, _ = NewSequenceTracker(config.SequenceBits)
	}
	m.recording.Path = path
	m.recording.failure = nil
	m.recording.duckdbWarning = ""
	if len(m.Decoder.buf) > 0 {
		m.Decoder.discardPartialLine()
	}
	m.recording.active = r
	m.recording.Message = "等待第一个已解码样本"
	return nil
}

func (m *Model) recordingReceive(pkt TelemetryPacket, at time.Time) {
	r := m.recording.active
	if r == nil {
		return
	}
	if r.channels == nil {
		if len(pkt.Names) == 0 || len(pkt.Names) != len(pkt.Values) {
			m.recordingFail(r, errors.New("invalid channel schema"))
			return
		}
		for _, name := range pkt.Names {
			if name == "" {
				m.recordingFail(r, errors.New("empty channel name"))
				return
			}
			if _, ok := r.names[name]; ok {
				m.recordingFail(r, errors.New("duplicate channel name"))
				return
			}
			r.names[name] = len(r.channels)
			r.channels = append(r.channels, recording.Channel{Name: name})
		}
		r.metadata.Channels = append([]recording.Channel(nil), r.channels...)
		go m.recordingWriter(r)
		m.recording.Message = "录制中"
	}
	values := make([]*float64, len(r.channels))
	seen := make(map[string]bool, len(pkt.Names))
	for i, name := range pkt.Names {
		index, ok := r.names[name]
		if !ok || seen[name] || i >= len(pkt.Values) {
			m.recordingFail(r, fmt.Errorf("channel schema changed: %s", name))
			return
		}
		seen[name] = true
		v := pkt.Values[i]
		if !math.IsNaN(v) && !math.IsInf(v, 0) {
			value := v
			values[index] = &value
		}
	}
	var device json.RawMessage
	if pkt.Metadata.HasSequence || pkt.Metadata.HasTimestamp || pkt.Metadata.Invalid {
		device, _ = json.Marshal(pkt.Metadata)
	}
	sample := recording.Sample{Time: at, Values: values, Device: device}
	config := m.Decoder.metadata
	invalid := pkt.Metadata.Invalid || (config != nil && ((config.SequenceField != "" && !pkt.Metadata.HasSequence) || (config.TimestampField != "" && !pkt.Metadata.HasTimestamp))) || (pkt.Metadata.HasTimestamp && (math.IsNaN(pkt.Metadata.TimestampSeconds) || math.IsInf(pkt.Metadata.TimestampSeconds, 0)))
	if invalid {
		sample.Gap = "invalid or missing device metadata"
		r.hasTimestamp = false
		if r.sequence != nil {
			r.sequence.Reset()
		}
	} else {
		if r.sequence != nil && pkt.Metadata.HasSequence {
			event, err := r.sequence.Observe(pkt.Metadata.Sequence, false, false)
			if err != nil || event.Discontinuity {
				sample.Gap = fmt.Sprintf("device sequence discontinuity; missing=%d", event.Missing)
			}
			if err != nil || event.Duplicate || event.OutOfOrder {
				r.sequence.Reset()
			}
		}
		if pkt.Metadata.HasTimestamp {
			if r.hasTimestamp && pkt.Metadata.TimestampSeconds <= r.lastTimestamp {
				if sample.Gap != "" {
					sample.Gap += "; "
				}
				sample.Gap += "device timestamp rollback"
			}
			r.lastTimestamp, r.hasTimestamp = pkt.Metadata.TimestampSeconds, true
		}
	}
	select {
	case r.queue <- sample:
	default:
		m.recordingFail(r, recording.ErrOverflow)
	}
}
func (m *Model) recordingFail(r *recordingRun, err error) {
	if m.recording.active != r {
		return
	}
	m.recording.Message = "录制错误: " + err.Error()
	m.recording.failure = err
	m.recording.active = nil
	m.Session.UnblockPause()
	if r.channels != nil && r.metadata.Channels != nil {
		m.recording.closing = r
	}
	r.failure = err
	if !r.closed {
		r.closed = true
		close(r.queue)
	}
}

// RecordingStop closes asynchronously; completion and flush errors appear in RecordingMessage.
func (m *Model) RecordingStop() {
	r := m.recording.active
	if r == nil {
		return
	}
	m.rxMu.Lock()
	pending := m.rxPending
	m.rxMu.Unlock()
	partial := len(m.Decoder.buf)
	if pending > 0 || partial > 0 {
		r.truncatedReason = fmt.Sprintf("%d queued RX callbacks and %d partial telemetry bytes discarded at stop", pending, partial)
		if partial > 0 {
			m.Decoder.discardPartialLine()
		}
	}
	m.recording.active = nil
	m.Session.UnblockPause()
	if r.channels == nil {
		m.recording.Message = "未收到样本，未创建文件"
		return
	}
	m.recording.closing = r
	r.closed = true
	close(r.queue)
	m.recording.Message = "正在保存录制"
}
func (m *Model) RecordingMessage() string { return m.recording.Message }
func (m *Model) RecordingActive() bool    { return m.recording.active != nil }
func (m *Model) recordingWriter(r *recordingRun) {
	w, err := recording.Start(r.path, r.metadata, 1024)
	created := err == nil
	var sink *recording.DuckDBSink
	mirrorOK := false
	if created {
		var mirrorErr error
		sink, mirrorErr = recording.StartDuckDB(recording.DuckDBPath(r.path), r.metadata)
		if mirrorErr != nil {
			sink = nil
			m.recordingWarning("DuckDB 镜像未启用，仅写入 JSONL: " + mirrorErr.Error())
		} else {
			mirrorOK = true
		}
	}
	var mirrorIndex uint64
	if err == nil {
		for s := range r.queue {
			if err = w.Append(s); err != nil {
				break
			}
			if mirrorOK {
				if mirrorErr := sink.Append(mirrorIndex, s); mirrorErr != nil {
					mirrorOK = false
					m.recordingWarning("DuckDB 镜像已停止，JSONL 继续: " + mirrorErr.Error())
				}
			}
			mirrorIndex++
		}
		// failure is published before queue closure. On an append error the
		// queue may still be open, so do not read it without that handoff.
		if err == nil && r.failure != nil {
			err = r.failure
		}
		if sink != nil {
			summary := recording.DuckDBSummary{Truncated: r.truncatedReason != "", TruncationReason: r.truncatedReason, Aborted: err != nil}
			if mirrorErr := sink.Close(summary); mirrorErr != nil && mirrorOK {
				m.recordingWarning("DuckDB 镜像不完整: " + mirrorErr.Error())
			}
		}
		if err != nil {
			err = w.Abort(err)
		} else {
			if r.truncatedReason != "" {
				w.MarkTruncated(r.truncatedReason)
			}
			err = w.Close()
		}
	}
	if created && err != nil {
		err = fmt.Errorf("%w; incomplete recording preserved at %s", err, r.path)
	}
	r.result = err
	close(r.done)
	m.Updater(func() {
		if m.recording.closing == r {
			m.recording.closing = nil
		}
		if m.recording.active == r {
			m.recording.active = nil
			m.Session.UnblockPause()
			if !r.closed {
				r.closed = true
				close(r.queue)
			}
		}
		if err != nil {
			m.recording.Message = "录制错误: " + err.Error()
		} else if m.recording.Message == "正在保存录制" {
			if r.truncatedReason != "" {
				m.recording.Message = "录制已保存（末尾数据已截断）"
			} else {
				m.recording.Message = "录制已保存"
			}
		}
	})
}

func (m *Model) recordingWarning(text string) {
	m.Updater(func() { m.recording.duckdbWarning = text })
}

// Shutdown stops recording and waits for its writer without requiring UI callbacks.
// Call on the UI thread during window shutdown.
func (m *Model) Shutdown() error {
	m.ReplayStop()
	closeErr := m.Close()
	m.RecordingStop()
	r := m.recording.closing
	var recordingErr error
	if r != nil {
		<-r.done
		recordingErr = r.result
		m.recording.closing = nil
	}
	if recordingErr == nil {
		recordingErr = m.recording.failure
	}
	return errors.Join(recordingErr, closeErr)
}

// ReplayRecording incrementally imports a recording on a worker. consume is called
// on the UI thread with the original sample, including timestamps and gaps. The
// worker waits for each delivery, bounding memory and avoiding stale callbacks.
// A nil result is reported only after the footer has been verified.
func (m *Model) ReplayRecording(path string, consume func(recording.Metadata, recording.Sample)) error {
	if path == "" || consume == nil {
		return errors.New("replay path and consumer are required")
	}
	if m.recording.active != nil || m.recording.closing != nil || m.recording.replay != nil {
		return errors.New("recording or replay already active")
	}
	ctx, cancelScan := context.WithCancel(context.Background())
	r := &replayRun{cancel: make(chan struct{}), commands: make(chan replayCommand, 64), ctx: ctx, cancelScan: cancelScan}
	m.recording.duckdbWarning = ""
	m.recording.replayPaused = false
	m.recording.replayGeneration++
	m.recording.replay = r
	if !m.recording.replayDisplay {
		m.recording.liveScopeTiming, m.recording.liveScopeRate = m.ScopeTiming, m.ScopeRate
		m.recording.liveScopeInterval = m.Scope.Interval()
		m.recording.liveScopeVirtual = m.Scope.virtualTiming
	}
	m.recording.replayDisplay = true
	m.ScopeReset()
	_ = m.Scope.SetTiming(time.Time{}, 0)
	m.ScopeTiming = "接收时间"
	m.Chart.Clear()
	if len(m.Decoder.buf) > 0 {
		m.Decoder.discardPartialLine()
	}
	m.recording.Message = "正在导入录制"
	go m.replayWorker(r, path, m.recording.replayGeneration, consume)
	return nil
}

// ReplayPause, ReplaySeek and ReplaySelect are called on the UI thread. The
// reader itself belongs exclusively to the replay worker.
func (m *Model) replayCommand(cmd replayCommand) error {
	r := m.recording.replay
	if r == nil {
		return errors.New("no active replay")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished {
		return errors.New("replay already finished")
	}
	if cmd.kind != "pause" {
		cmd.generation = m.recording.replayGeneration + 1
	}
	select {
	case r.commands <- cmd:
	default:
		return errors.New("replay command queue full")
	}
	if cmd.kind == "pause" {
		m.recording.replayPaused = cmd.paused
	} else {
		m.recording.replayGeneration++
	}
	m.recording.Message = "回放命令已提交，文件尚未完全校验"
	return nil
}
func (m *Model) ReplayPause(paused bool) error {
	return m.replayCommand(replayCommand{kind: "pause", paused: paused})
}
func (m *Model) ReplaySeek(index uint64) error {
	return m.replayCommand(replayCommand{kind: "seek", start: index})
}
func (m *Model) ReplaySelect(start, end uint64) error {
	if end != 0 && end < start {
		return errors.New("invalid selection")
	}
	return m.replayCommand(replayCommand{kind: "select", start: start, end: end})
}

func (m *Model) replayWorker(r *replayRun, path string, generation uint64, consume func(recording.Metadata, recording.Sample)) {
	reader, err := recording.Open(path)
	if err == nil {
		defer reader.Close()
		paused := false
		var pending *recording.Sample
		apply := func(cmd replayCommand) error {
			switch cmd.kind {
			case "pause":
				paused = cmd.paused
				reader.Pause(paused)
			case "seek", "select":
				generation = cmd.generation
				pending = nil
				var commandErr error
				if cmd.kind == "seek" {
					commandErr = reader.SeekContext(r.ctx, cmd.start)
				} else {
					commandErr = reader.Select(cmd.start, cmd.end)
				}
				if commandErr != nil {
					return fmt.Errorf("%s command failed: %w", cmd.kind, commandErr)
				}
				m.Updater(func() {
					if m.recording.replay == r && m.recording.replayGeneration == cmd.generation {
						m.ScopeReset()
						m.Chart.Clear()
					}
				})
			}
			return nil
		}
	loop:
		for {
			select {
			case <-r.cancel:
				return
			case cmd := <-r.commands:
				if err = apply(cmd); err != nil {
					break loop
				}
				continue
			default:
			}
			if paused {
				select {
				case <-r.cancel:
					return
				case cmd := <-r.commands:
					if err = apply(cmd); err != nil {
						break loop
					}
				}
				continue
			}
			if pending == nil {
				var sample recording.Sample
				sample, err = reader.NextContext(r.ctx)
				if err != nil {
					// Atomically admit a queued command or close admission before
					// publishing completion to the UI.
					r.mu.Lock()
					select {
					case cmd := <-r.commands:
						r.mu.Unlock()
						if err = apply(cmd); err != nil {
							break loop
						}
						continue
					default:
						r.finished = true
						r.mu.Unlock()
					}
					break
				}
				pending = &sample
			}
			sample := *pending
			metadata, deliveryGeneration := reader.Metadata, generation
			ack := make(chan bool, 1)
			m.Updater(func() {
				valid := m.recording.replay == r && !m.recording.replayPaused && m.recording.replayGeneration == deliveryGeneration
				if valid {
					consume(metadata, sample)
					r.delivered = true
				}
				ack <- valid
			})
			waiting := true
			for waiting {
				select {
				case <-r.cancel:
					return
				case cmd := <-r.commands:
					if err = apply(cmd); err != nil {
						break loop
					}
				case delivered := <-ack:
					if delivered {
						pending = nil
					}
					waiting = false
				}
			}
		}
	}
	r.mu.Lock()
	r.finished = true
	pendingCommands := len(r.commands)
	r.mu.Unlock()
	if pendingCommands > 0 {
		err = fmt.Errorf("%w; %d queued replay command(s) not executed", err, pendingCommands)
	}
	r.cancelScan()
	m.Updater(func() {
		if m.recording.replay != r {
			return
		}
		m.recording.replay = nil
		m.Chart.SetLive(false)
		switch {
		case err != nil && !r.delivered && !errors.Is(err, io.EOF) && !errors.Is(err, recording.ErrSelectionEnd):
			m.leaveReplayDisplay()
			m.recording.Message = "回放错误: " + err.Error()
		case pendingCommands > 0:
			m.recording.Message = "回放错误: " + err.Error()
		case errors.Is(err, io.EOF):
			m.recording.Message = "回放完成，文件校验通过"
		case errors.Is(err, recording.ErrSelectionEnd):
			m.recording.Message = "选区回放完成，文件未完全校验"
		default:
			m.recording.Message = "回放错误: " + err.Error()
		}
	})
}
func (m *Model) ReplayStop() {
	if r := m.recording.replay; r != nil {
		m.recording.replay = nil
		r.stop()
		m.recording.Message = "回放已停止，文件未完全校验"
	}
	m.leaveReplayDisplay()
}

func (m *Model) leaveReplayDisplay() {
	if m.recording.replayDisplay {
		m.recording.replayDisplay = false
		m.ScopeTiming, m.ScopeRate = m.recording.liveScopeTiming, m.recording.liveScopeRate
		m.ScopeReset()
		m.Chart.Clear()
		m.resetChartChannelNames()
		partial := m.Decoder.skipUntilNewline
		if m.scopeVirtualLive() {
			m.spectrumVirtualRate()
		} else {
			_ = m.Scope.SetTiming(time.Time{}, m.recording.liveScopeInterval)
			m.Scope.virtualTiming = m.recording.liveScopeVirtual
			m.arrival.reset()
			m.rxLast = time.Time{}
		}
		if partial {
			m.Decoder.discardPartialLine()
		}
	}
}
