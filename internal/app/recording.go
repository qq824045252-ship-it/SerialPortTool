package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/recording"
)

// recordingState is owned by the UI thread. Workers publish completion through Updater.
type recordingState struct {
	Path, Message                           string
	currentPath, basePath                   string
	active                                  *recordingRun
	closing                                 *recordingRun
	rawActive                               *rawRun
	rawClosing                              *rawRun
	replay                                  *replayRun
	replayDisplay                           bool
	seekIndex, selectionStart, selectionEnd string
	replayPaused                            bool
	replayPaced                             bool
	replayGeneration                        uint64
	exportBusy                              bool
	failure                                 error
	spaceWarning                            string
}

// maxReplayPacingDelay caps the wait between raw chunks when recorded-time
// replay is enabled, so a long recorded pause does not look like a frozen UI.
const maxReplayPacingDelay = 2 * time.Second

// freeBytes is a seam for tests that need to simulate a nearly full disk.
var freeBytes = recording.FreeBytes

// minFreeRecordingBytes is the free-space warning threshold: below this a
// long recording can fill the disk (20 channels at 1 kHz is ~640 MB/hour).
const minFreeRecordingBytes = 256 << 20

// recordingQueueSize buffers several seconds of telemetry (about 8 s at
// 1 kHz) so a short disk stall does not overflow the in-memory queue.
const recordingQueueSize = 8192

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
	options         recording.Options
	retention       int
	sequence        *SequenceTracker
	lastTimestamp   float64
	hasTimestamp    bool
	// pendingGap carries decoder loss to the next recorded sample, or becomes
	// the truncation reason if the recording stops before another sample.
	pendingGap string
	// schemaMu guards schema, the latest channel list the writer may read
	// while the UI thread extends the schema.
	schemaMu sync.Mutex
	schema   []recording.Channel
}

func (r *recordingRun) setSchema(channels []recording.Channel) {
	r.schemaMu.Lock()
	r.schema = append([]recording.Channel(nil), channels...)
	r.schemaMu.Unlock()
}

func (r *recordingRun) schemaSnapshot() []recording.Channel {
	r.schemaMu.Lock()
	defer r.schemaMu.Unlock()
	return append([]recording.Channel(nil), r.schema...)
}

func (r *recordingRun) currentMetadata() recording.Metadata {
	meta := r.metadata
	meta.Channels = r.schemaSnapshot()
	return meta
}

type rawChunk struct {
	data []byte
	at   time.Time
	gap  bool
	last byte
}

// rawRun is the raw-byte counterpart of recordingRun. The reader goroutine
// enqueues chunks directly, so its queue and closed flag are protected by mu.
type rawRun struct {
	mu        sync.Mutex
	queue     chan rawChunk
	path      string
	done      chan struct{}
	result    error
	closed    bool
	failure   error
	options   recording.Options
	retention int
}

func (r *rawRun) enqueue(data []byte, at time.Time, gap bool, last byte) {
	chunk := rawChunk{data: append([]byte(nil), data...), at: at, gap: gap, last: last}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.failure != nil {
		return
	}
	select {
	case r.queue <- chunk:
	default:
		r.failure = recording.ErrOverflow
		r.closed = true
		close(r.queue)
	}
}

type replayCommand struct {
	kind       string
	start, end uint64
	paused     bool
	paced      bool
	generation uint64
}
type replayRun struct {
	cancel     chan struct{}
	commands   chan replayCommand
	once       sync.Once
	mu         sync.Mutex
	finished   bool
	delivered  bool // UI thread only
	raw        atomic.Bool
	paced      bool // captured on the UI thread before the worker starts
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
	if m.recording.active != nil || m.recording.closing != nil || m.recording.rawActive != nil || m.recording.rawClosing != nil {
		return errors.New("recording already active or saving")
	}
	if m.recording.replayDisplay {
		return errors.New("stop replay before recording")
	}
	if !m.Session.BlockPause() {
		return errors.New("请先继续接收，再开始录制")
	}
	m.recording.spaceWarning = ""
	if dir := filepath.Dir(path); dir != "" {
		if free, err := freeBytes(dir); err == nil && free > 0 && free < minFreeRecordingBytes {
			m.recording.spaceWarning = fmt.Sprintf("磁盘剩余空间不足 256 MB（约 %.0f MB），长时间录制可能写满", float64(free)/(1<<20))
		}
	}
	syncMode := strings.ToUpper(strings.TrimSpace(m.RecordingSync))
	if syncMode == "" {
		syncMode = "FULL"
	}
	if syncMode != "FULL" && syncMode != "NORMAL" && syncMode != "OFF" {
		m.Session.UnblockPause()
		return errors.New("无效的同步模式（FULL/NORMAL/OFF）")
	}
	opts := recording.Options{
		QueueSize:     recordingQueueSize,
		MaxBytes:      m.recordingMaxBytes(),
		BatchRows:     m.recordingBatchRows(),
		BatchInterval: m.recordingBatchInterval(),
		Synchronous:   syncMode,
		LimitBehavior: recording.LimitComplete,
	}
	retention := m.recordingRetention()
	m.recording.Path = path
	m.recording.basePath = path
	m.recording.currentPath = path
	m.recording.failure = nil
	if m.RecordingRaw {
		rawOpts := opts
		rawOpts.QueueSize = 1024
		r := &rawRun{path: path, queue: make(chan rawChunk, 1024), done: make(chan struct{}), options: rawOpts, retention: retention}
		m.recording.rawActive = r
		m.rawRecording.Store(r)
		m.recording.Message = "录制原始字节中"
		go m.rawWriter(r)
		return nil
	}
	settings, _ := json.Marshal(struct{ SpectrumRate string }{m.spectrum.Rate})
	device, _ := json.Marshal(struct {
		Port string `json:"port"`
	}{m.SelectedPort})
	r := &recordingRun{path: path, done: make(chan struct{}), queue: make(chan recording.Sample, recordingQueueSize), names: map[string]int{}, options: opts, retention: retention, metadata: recording.Metadata{TimeBase: "host receive time; batched packet times are estimated between reads when available", Settings: settings, Device: device}}
	if config := m.Decoder.Metadata; config != nil && config.SequenceField != "" {
		r.sequence, _ = NewSequenceTracker(config.SequenceBits)
	}
	if m.Decoder.Buffered() > 0 {
		m.Decoder.DiscardPartialLine()
	}
	m.recording.active = r
	m.recording.Message = "等待第一个已解码样本"
	return nil
}

func (m *Model) recordingMaxBytes() int64 {
	mb := m.RecordingMaxMB
	if mb <= 0 || math.IsNaN(mb) || math.IsInf(mb, 0) {
		return 0
	}
	return int64(mb * 1024 * 1024)
}

func (m *Model) recordingRetention() int {
	v := m.RecordingRetention
	if v < 1 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v > 100000 {
		v = 100000
	}
	return int(v)
}

func (m *Model) recordingBatchRows() int {
	v := m.RecordingBatchRows
	if v < 1 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 100
	}
	if v > 10000 {
		v = 10000
	}
	return int(v)
}

func (m *Model) recordingBatchInterval() time.Duration {
	v := m.RecordingBatchMs
	if v < 1 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 100 * time.Millisecond
	}
	if v > 60000 {
		v = 60000
	}
	return time.Duration(v * float64(time.Millisecond))
}

// segmentPath returns the path of segment index (1 = the user's path,
// 2 = stem-002.ext, ...).
func segmentPath(base string, index int) string {
	if index <= 1 {
		return base
	}
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	return fmt.Sprintf("%s-%03d%s", stem, index, ext)
}

func removeSegment(path string) {
	_ = os.Remove(path)
	_ = os.Remove(path + "-wal")
	_ = os.Remove(path + "-shm")
}

// recordingTargetPath resolves the path buttons act on: the latest segment
// when the path field still holds the base path used to start recording.
func (m *Model) recordingTargetPath() string {
	if m.recording.currentPath != "" && m.recording.Path == m.recording.basePath {
		return m.recording.currentPath
	}
	return m.recording.Path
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
				continue
			}
			if _, ok := r.names[name]; ok {
				continue
			}
			r.names[name] = len(r.channels)
			r.channels = append(r.channels, recording.Channel{Name: name})
		}
		if len(r.channels) == 0 {
			m.recordingFail(r, errors.New("invalid channel schema"))
			return
		}
		r.metadata.Channels = append([]recording.Channel(nil), r.channels...)
		r.setSchema(r.channels)
		go m.recordingWriter(r)
		m.recording.Message = "录制中"
	}
	n := len(pkt.Names)
	if len(pkt.Values) < n {
		n = len(pkt.Values)
	}
	grew := false
	for i := 0; i < n; i++ {
		name := pkt.Names[i]
		if name == "" {
			continue
		}
		if _, ok := r.names[name]; ok {
			continue
		}
		if len(r.channels) >= recording.MaxChannels {
			m.recordingFail(r, errors.New("too many recording channels"))
			return
		}
		r.names[name] = len(r.channels)
		r.channels = append(r.channels, recording.Channel{Name: name})
		grew = true
	}
	if grew {
		r.setSchema(r.channels)
	}
	if len(pkt.Names) != len(pkt.Values) {
		m.recordingDiscard(r, "channel/value count mismatch")
	}
	values := make([]*float64, len(r.channels))
	backing := make([]float64, len(r.channels))
	for i := 0; i < n; i++ {
		name := pkt.Names[i]
		if name == "" {
			continue
		}
		index := r.names[name]
		v := pkt.Values[i]
		if !math.IsNaN(v) && !math.IsInf(v, 0) {
			backing[index] = v
			values[index] = &backing[index]
		} else {
			values[index] = nil
		}
	}
	var device json.RawMessage
	if pkt.Metadata.HasSequence || pkt.Metadata.HasTimestamp || pkt.Metadata.Invalid {
		device, _ = json.Marshal(pkt.Metadata)
	}
	sample := recording.Sample{Time: at, Values: values, Device: device}
	if r.pendingGap != "" {
		sample.Gap = r.pendingGap
		r.pendingGap = ""
	}
	config := m.Decoder.Metadata
	invalid := pkt.Metadata.Invalid || (config != nil && ((config.SequenceField != "" && !pkt.Metadata.HasSequence) || (config.TimestampField != "" && !pkt.Metadata.HasTimestamp))) || (pkt.Metadata.HasTimestamp && (math.IsNaN(pkt.Metadata.TimestampSeconds) || math.IsInf(pkt.Metadata.TimestampSeconds, 0)))
	if invalid {
		if sample.Gap != "" {
			sample.Gap += "; "
		}
		sample.Gap += "invalid or missing device metadata"
		r.hasTimestamp = false
		if r.sequence != nil {
			r.sequence.Reset()
		}
	} else {
		if r.sequence != nil && pkt.Metadata.HasSequence {
			event, err := r.sequence.Observe(pkt.Metadata.Sequence, false, false)
			if err != nil || event.Discontinuity {
				if sample.Gap != "" {
					sample.Gap += "; "
				}
				sample.Gap += fmt.Sprintf("device sequence discontinuity; missing=%d", event.Missing)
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

// recordingDiscard notes that the decoder dropped data (an invalid line or a
// buffer overflow) without failing the recording. The loss is attached as a
// gap to the next sample, or becomes the truncation reason if the recording
// stops first.
func (m *Model) recordingDiscard(r *recordingRun, reason string) {
	if r == nil || m.recording.active != r || reason == "" {
		return
	}
	if r.pendingGap == "" {
		r.pendingGap = reason
	} else if !strings.Contains(r.pendingGap, reason) {
		r.pendingGap += "; " + reason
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
	if r := m.recording.rawActive; r != nil {
		m.rawRecording.Store(nil)
		m.recording.rawActive = nil
		m.Session.UnblockPause()
		r.mu.Lock()
		if !r.closed {
			r.closed = true
			close(r.queue)
		}
		r.mu.Unlock()
		m.recording.rawClosing = r
		m.recording.Message = "正在保存录制"
		return
	}
	r := m.recording.active
	if r == nil {
		return
	}
	m.rxMu.Lock()
	pending := m.rxPending
	m.rxMu.Unlock()
	partial := m.Decoder.Buffered()
	if pending > 0 || partial > 0 {
		r.truncatedReason = fmt.Sprintf("%d queued RX callbacks and %d partial telemetry bytes discarded at stop", pending, partial)
		if partial > 0 {
			m.Decoder.DiscardPartialLine()
		}
	}
	if r.pendingGap != "" {
		if r.truncatedReason != "" {
			r.truncatedReason += "; "
		}
		r.truncatedReason += r.pendingGap
		r.pendingGap = ""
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
func (m *Model) RecordingActive() bool {
	return m.recording.active != nil || m.recording.rawActive != nil
}

// ChooseRecordingFile opens the injected file dialog and writes the chosen
// path into the recording path field. save selects the save dialog for a new
// recording; otherwise the open dialog picks a recording to replay.
func (m *Model) ChooseRecordingFile(save bool) {
	if m.RecordingFileDialog == nil {
		m.recording.Message = "文件选择器不可用"
		return
	}
	go func() {
		path, err := m.RecordingFileDialog(save)
		m.Updater(func() {
			if err != nil {
				m.recording.Message = "选择文件失败: " + err.Error()
				return
			}
			if path != "" {
				m.recording.Path = path
				m.recording.basePath, m.recording.currentPath = "", ""
				m.recording.Message = ""
			}
		})
	}()
}

// ChooseRecordingExport opens the injected save dialog for kind ("csv" for
// decoded telemetry, "bin" for raw byte chunks) and exports the current
// recording path on a worker. Completion and errors appear in RecordingMessage.
func (m *Model) ChooseRecordingExport(kind string) {
	if kind != "csv" && kind != "bin" && kind != "parquet" {
		m.recording.Message = "不支持的导出格式"
		return
	}
	if m.recording.exportBusy {
		return
	}
	if m.recording.active != nil || m.recording.closing != nil || m.recording.rawActive != nil || m.recording.rawClosing != nil {
		m.recording.Message = "录制进行中，无法导出"
		return
	}
	if m.recording.replay != nil {
		m.recording.Message = "回放进行中，无法导出"
		return
	}
	path := m.recordingTargetPath()
	if path == "" {
		m.recording.Message = "未指定录制文件"
		return
	}
	if m.RecordingExportDialog == nil {
		m.recording.Message = "文件选择器不可用"
		return
	}
	m.recording.exportBusy = true
	m.recording.Message = "正在选择导出路径"
	go func() {
		dest, err := m.RecordingExportDialog(kind)
		if err == nil && dest != "" {
			err = m.exportRecordingFile(kind, path, dest)
		}
		m.Updater(func() {
			m.recording.exportBusy = false
			switch {
			case err == nil && dest == "":
				m.recording.Message = ""
			case errors.Is(err, recording.ErrIncomplete):
				m.recording.Message = "导出完成（录制不完整，已导出已提交部分）: " + dest
			case err != nil:
				m.recording.Message = "导出失败: " + err.Error()
			case kind == "csv":
				m.recording.Message = "已导出 CSV: " + dest
			case kind == "parquet":
				m.recording.Message = "已导出 Parquet: " + dest
			default:
				m.recording.Message = "已导出原始字节: " + dest
			}
		})
	}()
}

func (m *Model) exportRecordingFile(kind, src, dest string) error {
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	var exportErr error
	switch kind {
	case "csv":
		exportErr = recording.ExportCSV(src, f)
	case "parquet":
		exportErr = recording.ExportParquet(src, f)
	default:
		exportErr = recording.ExportRaw(src, f)
	}
	closeErr := f.Close()
	if exportErr != nil && !errors.Is(exportErr, recording.ErrIncomplete) && !errors.Is(exportErr, recording.ErrCorrupt) {
		_ = os.Remove(dest)
	}
	return errors.Join(exportErr, closeErr)
}

func (m *Model) recordingWriter(r *recordingRun) {
	meta := r.currentMetadata()
	w, err := recording.StartWithOptions(r.path, meta, r.options)
	created := err == nil
	segments := []string{r.path}
	segment := 1
	currentOpen := created
	startedChannels := len(meta.Channels)
	rotate := func() error {
		if currentOpen {
			if closeErr := w.Close(); closeErr != nil {
				currentOpen = false
				return closeErr
			}
			currentOpen = false
		}
		segment++
		seg := segment
		next := segmentPath(r.path, seg)
		meta := r.currentMetadata()
		nw, startErr := recording.StartWithOptions(next, meta, r.options)
		if startErr != nil {
			return startErr
		}
		w, currentOpen = nw, true
		startedChannels = len(meta.Channels)
		segments = append(segments, next)
		if r.retention > 0 && len(segments) > r.retention {
			drop := segments[0]
			segments = segments[1:]
			removeSegment(drop)
		}
		m.Updater(func() {
			if m.recording.active == r {
				m.recording.currentPath = next
				m.recording.Message = fmt.Sprintf("录制中（第 %d 卷）", seg)
			}
		})
		return nil
	}
	if err == nil {
		limitCh := w.LimitReached()
		atLimit := false
		reading := true
		for reading {
			select {
			case s, ok := <-r.queue:
				if !ok {
					reading = false
					continue
				}
				if atLimit {
					if err = rotate(); err != nil {
						reading = false
						continue
					}
					atLimit = false
					limitCh = w.LimitReached()
				}
				if len(s.Values) > startedChannels {
					snapshot := r.schemaSnapshot()
					if len(snapshot) < len(s.Values) || len(snapshot) <= startedChannels {
						err = errors.New("channel schema snapshot is behind the sample")
						reading = false
						continue
					}
					if addErr := w.AddChannels(snapshot[startedChannels:]); addErr != nil {
						if errors.Is(addErr, recording.ErrSizeLimit) {
							if err = rotate(); err != nil {
								reading = false
								continue
							}
							limitCh = w.LimitReached()
						} else {
							err = addErr
							reading = false
							continue
						}
					} else {
						startedChannels = len(snapshot)
					}
				}
				if err = w.Append(s); err != nil {
					if errors.Is(err, recording.ErrSizeLimit) {
						if err = rotate(); err != nil {
							reading = false
							continue
						}
						limitCh = w.LimitReached()
						err = w.Append(s)
						if errors.Is(err, recording.ErrSizeLimit) {
							err = errors.New("recording segment size limit too small for one batch")
							reading = false
							continue
						}
						if err != nil {
							reading = false
						}
						continue
					}
					reading = false
				}
			case <-limitCh:
				// Rotate lazily on the next sample so a quiet line does not create
				// empty segment files.
				atLimit = true
				limitCh = nil
			}
		}
		// failure is published before queue closure. On an append error the
		// queue may still be open, so do not read it without that handoff.
		if err == nil && r.failure != nil {
			err = r.failure
		}
		if err != nil {
			if currentOpen {
				err = w.Abort(err)
			}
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
		switch {
		case err != nil:
			m.recording.Message = "录制错误: " + err.Error()
		case segment > 1:
			msg := fmt.Sprintf("录制已保存（共 %d 卷", segment)
			if r.retention > 0 && len(segments) < segment {
				msg += fmt.Sprintf("，保留最近 %d 卷", len(segments))
			}
			m.recording.Message = msg + "）"
		case m.recording.Message == "正在保存录制":
			if r.truncatedReason != "" {
				m.recording.Message = "录制已保存（末尾数据已截断）"
			} else {
				m.recording.Message = "录制已保存"
			}
		}
	})
}

func (m *Model) rawWriter(r *rawRun) {
	rec, err := recording.StartRawWithOptions(r.path, r.options)
	created := err == nil
	segments := []string{r.path}
	segment := 1
	currentOpen := created
	rotate := func() error {
		if currentOpen {
			if closeErr := rec.Close(); closeErr != nil {
				currentOpen = false
				return closeErr
			}
			currentOpen = false
		}
		segment++
		seg := segment
		next := segmentPath(r.path, seg)
		nr, startErr := recording.StartRawWithOptions(next, r.options)
		if startErr != nil {
			return startErr
		}
		rec, currentOpen = nr, true
		segments = append(segments, next)
		if r.retention > 0 && len(segments) > r.retention {
			drop := segments[0]
			segments = segments[1:]
			removeSegment(drop)
		}
		m.Updater(func() {
			if m.recording.rawActive == r {
				m.recording.currentPath = next
				m.recording.Message = fmt.Sprintf("录制中（第 %d 卷）", seg)
			}
		})
		return nil
	}
	if err == nil {
		limitCh := rec.LimitReached()
		atLimit := false
		reading := true
		for reading {
			select {
			case chunk, ok := <-r.queue:
				if !ok {
					reading = false
					continue
				}
				if atLimit {
					if err = rotate(); err != nil {
						reading = false
						continue
					}
					atLimit = false
					limitCh = rec.LimitReached()
				}
				if err = rec.AppendRaw(chunk.data, chunk.at, chunk.gap, chunk.last); err != nil {
					if errors.Is(err, recording.ErrSizeLimit) {
						if err = rotate(); err != nil {
							reading = false
							continue
						}
						limitCh = rec.LimitReached()
						err = rec.AppendRaw(chunk.data, chunk.at, chunk.gap, chunk.last)
						if errors.Is(err, recording.ErrSizeLimit) {
							err = errors.New("recording segment size limit too small for one chunk")
							reading = false
							continue
						}
						if err != nil {
							reading = false
						}
						continue
					}
					reading = false
				}
			case <-limitCh:
				atLimit = true
				limitCh = nil
			}
		}
		if err == nil {
			r.mu.Lock()
			failure := r.failure
			r.mu.Unlock()
			if failure != nil {
				err = failure
			}
		}
		if err != nil {
			if currentOpen {
				err = rec.Abort(err)
			}
		} else {
			err = rec.Close()
		}
	}
	if created && err != nil {
		err = fmt.Errorf("%w; incomplete recording preserved at %s", err, r.path)
	}
	r.result = err
	close(r.done)
	m.Updater(func() {
		if m.recording.rawClosing == r {
			m.recording.rawClosing = nil
		}
		if m.recording.rawActive == r {
			m.recording.rawActive = nil
			m.Session.UnblockPause()
			m.rawRecording.CompareAndSwap(r, nil)
			r.mu.Lock()
			if !r.closed {
				r.closed = true
				close(r.queue)
			}
			r.mu.Unlock()
		}
		switch {
		case err != nil:
			m.recording.Message = "录制错误: " + err.Error()
		case segment > 1:
			msg := fmt.Sprintf("录制已保存（共 %d 卷", segment)
			if r.retention > 0 && len(segments) < segment {
				msg += fmt.Sprintf("，保留最近 %d 卷", len(segments))
			}
			m.recording.Message = msg + "）"
		case m.recording.Message == "正在保存录制":
			m.recording.Message = "录制已保存"
		}
	})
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
	if rr := m.recording.rawClosing; rr != nil {
		<-rr.done
		recordingErr = errors.Join(recordingErr, rr.result)
		m.recording.rawClosing = nil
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
	if m.recording.active != nil || m.recording.closing != nil || m.recording.rawActive != nil || m.recording.rawClosing != nil || m.recording.replay != nil {
		return errors.New("recording or replay already active")
	}
	ctx, cancelScan := context.WithCancel(context.Background())
	r := &replayRun{cancel: make(chan struct{}), commands: make(chan replayCommand, 64), ctx: ctx, cancelScan: cancelScan, paced: m.recording.replayPaced}
	m.recording.replayPaused = false
	m.recording.replayGeneration++
	m.recording.replay = r
	m.recording.replayDisplay = true
	m.spectrum.paused = false
	m.selection.Clear()
	m.Chart.Clear()
	m.resetCaptureNames()
	m.textDecoder.Reset()
	if m.binaryDecoder != nil {
		m.binaryDecoder.Reset()
	}
	if m.Decoder.Buffered() > 0 {
		m.Decoder.DiscardPartialLine()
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
	if cmd.kind != "pause" && cmd.kind != "pace" {
		cmd.generation = m.recording.replayGeneration + 1
	}
	select {
	case r.commands <- cmd:
	default:
		return errors.New("replay command queue full")
	}
	switch cmd.kind {
	case "pause":
		m.recording.replayPaused = cmd.paused
	case "pace":
		m.recording.replayPaced = cmd.paced
	default:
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

// ReplaySetPaced turns recorded-time pacing for raw-byte replay on or off.
// It does not invalidate the chunk currently being delivered.
func (m *Model) ReplaySetPaced(paced bool) error {
	return m.replayCommand(replayCommand{kind: "pace", paced: paced})
}

func (m *Model) replayWorker(r *replayRun, path string, generation uint64, consume func(recording.Metadata, recording.Sample)) {
	reader, err := recording.Open(path)
	if err == nil {
		if reader.IsRaw() {
			r.raw.Store(true)
			m.replayRawWorker(r, reader, generation)
			return
		}
		defer reader.Close()
		paused := false
		paced := r.paced
		var pending *recording.Sample
		var haveLast bool
		var lastTime, lastWall time.Time
		apply := func(cmd replayCommand) error {
			switch cmd.kind {
			case "pause":
				paused = cmd.paused
				reader.Pause(paused)
				if paused {
					haveLast = false
				}
			case "pace":
				paced = cmd.paced
			case "seek", "select":
				generation = cmd.generation
				pending = nil
				haveLast = false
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
						m.selection.Clear()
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
			if paced && haveLast {
				delay := sample.Time.Sub(lastTime)
				if delay > maxReplayPacingDelay {
					delay = maxReplayPacingDelay
				}
				if delay > 0 {
					if remaining := delay - time.Since(lastWall); remaining > 0 {
						timer := time.NewTimer(remaining)
						select {
						case <-r.cancel:
							timer.Stop()
							return
						case cmd := <-r.commands:
							timer.Stop()
							if err = apply(cmd); err != nil {
								break loop
							}
							continue loop
						case <-timer.C:
						}
					}
				}
			}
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
						haveLast = true
						lastTime = sample.Time
						lastWall = time.Now()
					}
					waiting = false
				}
			}
		}
	}
	m.finishReplayWorker(r, err)
}

func (m *Model) finishReplayWorker(r *replayRun, err error) {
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

// replayRawWorker streams raw chunks from a raw-byte recording into the
// terminal and decoder on the UI thread. When recorded-time pacing is enabled,
// chunks are delivered according to their recorded receive timestamps.
func (m *Model) replayRawWorker(r *replayRun, reader *recording.Replay, generation uint64) {
	defer reader.Close()
	paused := false
	paced := r.paced
	var pending *recording.RawChunk
	var haveLast bool
	var lastTime, lastWall time.Time
	apply := func(cmd replayCommand) error {
		switch cmd.kind {
		case "pause":
			paused = cmd.paused
			reader.Pause(paused)
			if paused {
				// Resuming must not burst through the pause duration.
				haveLast = false
			}
		case "pace":
			paced = cmd.paced
		case "seek", "select":
			generation = cmd.generation
			pending = nil
			haveLast = false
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
					m.selection.Clear()
					m.Chart.Clear()
				}
			})
		}
		return nil
	}
	var err error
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
			var chunk recording.RawChunk
			chunk, err = reader.NextRawContext(r.ctx)
			if err != nil {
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
			pending = &chunk
		}
		chunk := *pending
		if paced && haveLast {
			delay := chunk.Time.Sub(lastTime)
			if delay > maxReplayPacingDelay {
				delay = maxReplayPacingDelay
			}
			if delay > 0 {
				if remaining := delay - time.Since(lastWall); remaining > 0 {
					timer := time.NewTimer(remaining)
					select {
					case <-r.cancel:
						timer.Stop()
						return
					case cmd := <-r.commands:
						timer.Stop()
						if err = apply(cmd); err != nil {
							break loop
						}
						// A command can pause, seek or change pacing; let the
						// outer loop re-evaluate before delivering.
						continue loop
					case <-timer.C:
					}
				}
			}
		}
		deliveryGeneration := generation
		ack := make(chan bool, 1)
		m.Updater(func() {
			valid := m.recording.replay == r && !m.recording.replayPaused && m.recording.replayGeneration == deliveryGeneration
			if valid {
				m.handleReplayRawChunk(chunk.Data, chunk.Time)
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
					haveLast = true
					lastTime = chunk.Time
					lastWall = time.Now()
				}
				waiting = false
			}
		}
	}
	m.finishReplayWorker(r, err)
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
		m.selection.Clear()
		m.Chart.Clear()
		m.resetChartChannelNames()
		m.resetCaptureNames()
		m.textDecoder.Reset()
		if m.binaryDecoder != nil {
			m.binaryDecoder.Reset()
		}
		partial := m.Decoder.SkipUntilNewline()
		if m.virtualDeviceLive() {
			m.spectrumVirtualRate()
		} else {
			m.arrival.reset()
			m.rxLast = time.Time{}
		}
		if partial || m.Decoder.Buffered() > 0 {
			m.Decoder.DiscardPartialLine()
		}
	}
}
