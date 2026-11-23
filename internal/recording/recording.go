// Package recording stores bounded, versioned streams of raw telemetry samples.
package recording

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"os"
	"sync"
	"time"
)

const Version = 2
const maxLine = 1024 * 1024

var ErrIncomplete = errors.New("recording is incomplete")
var ErrOverflow = errors.New("recording queue is full; recording stopped")
var ErrCorrupt = errors.New("corrupt recording")

type Channel struct {
	Name string `json:"name"`
	Unit string `json:"unit"`
}
type Metadata struct {
	Channels []Channel       `json:"channels"`
	TimeBase string          `json:"time_base"`
	Device   json.RawMessage `json:"device,omitempty"`
	Settings json.RawMessage `json:"settings,omitempty"`
}

// Sample preserves missing channel values as nil and explicit discontinuities in Gap.
type Sample struct {
	Time   time.Time       `json:"time"`
	Values []*float64      `json:"values"`
	Gap    string          `json:"gap,omitempty"`
	Device json.RawMessage `json:"device,omitempty"`
}
type entry struct {
	Type             string    `json:"type"`
	Version          int       `json:"version,omitempty"`
	Metadata         *Metadata `json:"metadata,omitempty"`
	Sample           *Sample   `json:"sample,omitempty"`
	Count            uint64    `json:"count,omitempty"`
	Checksum         uint32    `json:"checksum,omitempty"`
	Truncated        bool      `json:"truncated,omitempty"`
	TruncationReason string    `json:"truncation_reason,omitempty"`
}

// Recorder writes on a worker. Append never blocks on disk; queue overflow is
// fatal and deliberately leaves a recognizable incomplete file. Close waits for
// the writer, flushes and syncs, and reports every asynchronous write error.
type Recorder struct {
	mu               sync.Mutex
	queue            chan []byte
	done             chan struct{}
	err              error
	closed           bool
	truncated        bool
	truncationReason string
}

func Start(path string, meta Metadata, queueSize int) (*Recorder, error) {
	if queueSize < 1 || queueSize > 65536 || len(meta.Channels) == 0 || len(meta.Channels) > 1024 || meta.TimeBase == "" {
		return nil, errors.New("invalid recording metadata or queue size")
	}
	header, err := json.Marshal(entry{Type: "header", Version: Version, Metadata: &meta})
	if err != nil {
		return nil, err
	}
	if len(header) >= maxLine {
		return nil, errors.New("recording header too large")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	r := &Recorder{queue: make(chan []byte, queueSize), done: make(chan struct{})}
	go r.write(f, header)
	return r, nil
}
func (r *Recorder) fail(err error) {
	r.mu.Lock()
	if r.err == nil {
		r.err = err
	}
	r.mu.Unlock()
}
func (r *Recorder) write(f *os.File, header []byte) {
	defer close(r.done)
	w := bufio.NewWriterSize(f, 64*1024)
	write := func(b []byte) error {
		if _, err := w.Write(b); err != nil {
			return err
		}
		return w.WriteByte('\n')
	}
	err := write(header)
	var count uint64
	checksum := crc32.Update(0, crc32.IEEETable, header)
	for b := range r.queue {
		if err == nil {
			err = write(b)
			if err == nil {
				checksum = crc32.Update(checksum, crc32.IEEETable, b)
				count++
			}
		}
		if err != nil {
			r.fail(err)
		}
	}
	r.mu.Lock()
	failed := r.err != nil
	truncated, reason := r.truncated, r.truncationReason
	r.mu.Unlock()
	if err == nil && !failed {
		var b []byte
		b, err = json.Marshal(entry{Type: "end", Count: count, Checksum: checksum, Truncated: truncated, TruncationReason: reason})
		if err == nil {
			err = write(b)
		}
	}
	if e := w.Flush(); err == nil {
		err = e
	}
	if e := f.Sync(); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		r.fail(err)
	}
}
func (r *Recorder) Append(s Sample) error {
	if s.Time.IsZero() || len(s.Values) > 1024 {
		return errors.New("invalid sample")
	}
	for _, v := range s.Values {
		if v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0)) {
			return errors.New("non-finite sample value; use nil for a gap")
		}
	}
	b, err := json.Marshal(entry{Type: "sample", Sample: &s})
	if err != nil {
		return err
	}
	if len(b) >= maxLine {
		return errors.New("sample too large")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	if r.closed {
		return errors.New("recording closed")
	}
	select {
	case r.queue <- b:
		return nil
	default:
		r.err = ErrOverflow
		close(r.queue)
		r.closed = true
		return r.err
	}
}

// MarkTruncated records that the stream ended at a partial record; the footer
// still verifies, but readers can tell the tail was intentionally discarded.
func (r *Recorder) MarkTruncated(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.err != nil {
		return
	}
	if reason == "" {
		reason = "partial telemetry discarded at stop"
	}
	r.truncated, r.truncationReason = true, reason
}

// Abort marks the recording incomplete and waits for the writer to flush.
func (r *Recorder) Abort(err error) error {
	if err == nil {
		err = ErrIncomplete
	}
	r.fail(err)
	return r.Close()
}

func (r *Recorder) Close() error {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		close(r.queue)
	}
	r.mu.Unlock()
	<-r.done
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

// Replay reads incrementally. Seek and Select scan from the beginning without
// retaining samples; they work with arbitrarily large recordings at bounded memory.
// io.EOF means the footer and the entire file have been verified. A bounded
// selection instead ends with ErrSelectionEnd and makes no integrity claim.
type Replay struct {
	f                *os.File
	scan             *bufio.Scanner
	Metadata         Metadata
	Truncated        bool
	TruncationReason string
	count            uint64
	checksum         uint32
	complete         bool
	paused           bool
	start, end       uint64
	index            uint64
}

func Open(path string) (*Replay, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	r := &Replay{f: f}
	if err = r.reset(); err != nil {
		f.Close()
		return nil, err
	}
	return r, nil
}
func (r *Replay) reset() error {
	if _, err := r.f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	r.scan = bufio.NewScanner(r.f)
	r.scan.Buffer(make([]byte, 4096), maxLine)
	r.scan.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		for i, b := range data {
			if b == '\n' {
				return i + 1, data[:i], nil
			}
		}
		if atEOF && len(data) > 0 {
			return 0, nil, ErrIncomplete
		}
		return 0, nil, nil
	})
	if !r.scan.Scan() {
		if err := r.scan.Err(); err != nil {
			return fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		return ErrIncomplete
	}
	var e entry
	if json.Unmarshal(r.scan.Bytes(), &e) != nil || e.Type != "header" || e.Metadata == nil {
		return ErrCorrupt
	}
	if e.Version != Version {
		return fmt.Errorf("unsupported recording version %d", e.Version)
	}
	if len(e.Metadata.Channels) == 0 || len(e.Metadata.Channels) > 1024 || e.Metadata.TimeBase == "" {
		return ErrCorrupt
	}
	r.Metadata = *e.Metadata
	r.count = 0
	r.checksum = crc32.Update(0, crc32.IEEETable, r.scan.Bytes())
	r.complete = false
	r.index = 0
	return nil
}
func (r *Replay) Pause(paused bool) { r.paused = paused }

var ErrPaused = errors.New("replay paused")
var ErrSelectionEnd = errors.New("replay selection ended; whole-file integrity not verified")
var ErrSeekOutOfRange = errors.New("replay seek index out of range")

// Select sets an inclusive start and exclusive end; end zero means no limit.
func (r *Replay) Select(start, end uint64) error {
	if end != 0 && end < start {
		return errors.New("invalid selection")
	}
	r.start = start
	r.end = end
	return r.reset()
}

// Seek positions by sample index; the integrity checksum remains valid.
func (r *Replay) Seek(index uint64) error { return r.SeekContext(context.Background(), index) }

// SeekContext checks cancellation between decoded samples.
func (r *Replay) SeekContext(ctx context.Context, index uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := r.reset(); err != nil {
		return err
	}
	for r.index < index {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := r.nextRaw(); err != nil {
			if errors.Is(err, io.EOF) {
				return ErrSeekOutOfRange
			}
			return err
		}
	}
	return nil
}
func (r *Replay) Next() (Sample, error) { return r.NextContext(context.Background()) }

// NextContext checks cancellation while scanning to the selection start.
func (r *Replay) NextContext(ctx context.Context) (Sample, error) {
	if err := ctx.Err(); err != nil {
		return Sample{}, err
	}
	if r.paused {
		return Sample{}, ErrPaused
	}
	for r.index < r.start {
		if err := ctx.Err(); err != nil {
			return Sample{}, err
		}
		if _, err := r.nextRaw(); err != nil {
			if errors.Is(err, io.EOF) {
				return Sample{}, ErrSeekOutOfRange
			}
			return Sample{}, err
		}
	}
	if r.end != 0 && r.index >= r.end {
		return Sample{}, ErrSelectionEnd
	}
	return r.nextRaw()
}
func (r *Replay) nextRaw() (Sample, error) {
	if r.complete {
		return Sample{}, io.EOF
	}
	if !r.scan.Scan() {
		if err := r.scan.Err(); err != nil {
			return Sample{}, fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		return Sample{}, ErrIncomplete
	}
	b := r.scan.Bytes()
	var e entry
	if json.Unmarshal(b, &e) != nil {
		return Sample{}, ErrCorrupt
	}
	switch e.Type {
	case "sample":
		if e.Sample == nil || e.Sample.Time.IsZero() || len(e.Sample.Values) > 1024 {
			return Sample{}, ErrCorrupt
		}
		r.checksum = crc32.Update(r.checksum, crc32.IEEETable, b)
		r.count++
		r.index++
		return *e.Sample, nil
	case "end":
		if e.Count != r.count || e.Checksum != r.checksum {
			return Sample{}, ErrCorrupt
		}
		if r.scan.Scan() {
			return Sample{}, ErrCorrupt
		}
		if err := r.scan.Err(); err != nil {
			return Sample{}, fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		r.Truncated, r.TruncationReason = e.Truncated, e.TruncationReason
		r.complete = true
		return Sample{}, io.EOF
	default:
		return Sample{}, ErrCorrupt
	}
}
func (r *Replay) Close() error { return r.f.Close() }
