package recording

import (
	"database/sql"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/liustack/sqlite"
)

// RawChunk is one read batch captured from the serial line. Chunks preserve
// the bytes exactly; Time is the host receive time and Gap reports that bytes
// were skipped before this chunk (for example while reception was paused).
type RawChunk struct {
	Index uint64
	Time  time.Time
	Gap   bool
	Last  byte
	Data  []byte
}

type rawItem struct {
	time time.Time
	gap  bool
	last byte
	data []byte
}

// RawRecorder writes raw serial read chunks into a SQLite recording database.
// It is the raw-byte counterpart of Recorder: one writer goroutine, a bounded
// queue, WAL with synchronous=FULL and 100-chunk/100 ms batch commits.
type RawRecorder struct {
	mu               sync.Mutex
	queue            chan rawItem
	done             chan struct{}
	err              error
	abortErr         error
	closed           bool
	truncated        bool
	truncationReason string
	path             string
	maxBytes         int64
	batchRows        int
	batchInterval    time.Duration
	limitBehavior    LimitBehavior
	limitReached     atomic.Bool
	limit            chan struct{}
}

// StartRaw creates a new raw-byte recording database exclusively and starts
// its writer. The file must not already exist.
func StartRaw(path string, queueSize int) (*RawRecorder, error) {
	return StartRawWithOptions(path, Options{QueueSize: queueSize})
}

// StartRawWithOptions is StartRaw with explicit batch and size-limit options.
func StartRawWithOptions(path string, opts Options) (*RawRecorder, error) {
	if path == "" {
		return nil, errors.New("recording path is empty")
	}
	batchRows, batchInterval := opts.BatchRows, opts.BatchInterval
	if batchRows == 0 {
		batchRows = defaultBatchRows
	}
	if batchInterval == 0 {
		batchInterval = defaultBatchInterval
	}
	syncMode, ok := canonicalSynchronous(opts.Synchronous)
	if !ok || (opts.LimitBehavior != LimitTruncate && opts.LimitBehavior != LimitComplete) {
		return nil, errors.New("invalid recording options")
	}
	if opts.QueueSize < 1 || opts.QueueSize > 65536 || batchRows < 0 || batchInterval < 0 || opts.MaxBytes < 0 {
		return nil, errors.New("invalid recording options")
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		removeDatabase(path)
		return nil, err
	}
	db, err := sqlite.Open(recordingDSN(path, writerPragmas(syncMode)))
	if err != nil {
		removeDatabase(path)
		return nil, err
	}
	if err := initRawDatabase(db); err != nil {
		_ = db.Close()
		removeDatabase(path)
		return nil, err
	}
	r := &RawRecorder{
		queue:         make(chan rawItem, opts.QueueSize),
		done:          make(chan struct{}),
		path:          path,
		maxBytes:      opts.MaxBytes,
		batchRows:     batchRows,
		batchInterval: batchInterval,
		limitBehavior: opts.LimitBehavior,
		limit:         make(chan struct{}),
	}
	go r.write(db)
	return r, nil
}

func initRawDatabase(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	rollback := func(err error) error {
		_ = tx.Rollback()
		return err
	}
	for _, statement := range append(schemaStatements(0),
		`CREATE TABLE raw_chunks (
	chunk_index INTEGER PRIMARY KEY,
	received_ns INTEGER NOT NULL,
	gap INTEGER NOT NULL DEFAULT 0,
	last_byte INTEGER,
	data BLOB NOT NULL
)`) {
		if _, err := tx.Exec(statement); err != nil {
			return rollback(err)
		}
	}
	if _, err := tx.Exec(`INSERT INTO sessions
		(session_id, format_version, started_at, time_base, channel_count, sample_count, status, truncated, mode, chunk_count)
		VALUES (1, ?, ?, 'host receive time', 0, 0, 'recording', 0, 'raw', 0)`,
		Version, time.Now().UTC().UnixNano()); err != nil {
		return rollback(err)
	}
	return tx.Commit()
}

func (r *RawRecorder) fail(err error) {
	r.mu.Lock()
	if r.err == nil {
		r.err = err
	}
	r.mu.Unlock()
}

// AppendRaw queues one chunk. The data is copied before returning.
func (r *RawRecorder) AppendRaw(data []byte, at time.Time, gap bool, last byte) error {
	if at.IsZero() {
		return errors.New("invalid raw chunk")
	}
	item := rawItem{time: at, gap: gap, last: last, data: append([]byte(nil), data...)}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	if r.closed {
		return errors.New("recording closed")
	}
	if r.limitReached.Load() {
		return ErrSizeLimit
	}
	select {
	case r.queue <- item:
		return nil
	default:
		r.err = ErrOverflow
		close(r.queue)
		r.closed = true
		return r.err
	}
}

// markLimitReached records that the raw recording crossed MaxBytes. The writer
// stops inserting chunks but keeps draining until Close, so the session closes
// as a clean truncated recording whose committed chunks are still readable.
func (r *RawRecorder) markLimitReached() {
	if !r.limitReached.CompareAndSwap(false, true) {
		return
	}
	r.mu.Lock()
	if !r.truncated && r.limitBehavior != LimitComplete {
		r.truncated = true
		r.truncationReason = "recording size limit reached"
	}
	r.mu.Unlock()
	close(r.limit)
}

// LimitReached is closed when the raw recording crosses MaxBytes, even if no
// further AppendRaw arrives. It stays open forever when no limit is configured.
func (r *RawRecorder) LimitReached() <-chan struct{} { return r.limit }

// MarkTruncated records that the raw stream ended at a discarded tail.
func (r *RawRecorder) MarkTruncated(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.err != nil || r.limitReached.Load() {
		return
	}
	if reason == "" {
		reason = "raw capture discarded at stop"
	}
	r.truncated, r.truncationReason = true, reason
}

// Abort marks the raw recording incomplete and waits for the writer.
func (r *RawRecorder) Abort(err error) error {
	if err == nil {
		err = ErrIncomplete
	}
	r.mu.Lock()
	if r.err == nil {
		r.err = err
	}
	if r.abortErr == nil {
		r.abortErr = err
	}
	r.mu.Unlock()
	return r.Close()
}

func (r *RawRecorder) Close() error {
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

func (r *RawRecorder) write(db *sql.DB) {
	defer close(r.done)
	defer func() { _ = db.Close() }()
	batchRows, batchInterval := r.batchRows, r.batchInterval

	const insertSQL = `INSERT INTO raw_chunks (chunk_index, received_ns, gap, last_byte, data) VALUES (?, ?, ?, ?, ?)`
	var tx *sql.Tx
	var stmt *sql.Stmt
	var pending, committed int64
	var index int64
	var failErr error

	rollback := func() {
		if stmt != nil {
			_ = stmt.Close()
			stmt = nil
		}
		if tx != nil {
			_ = tx.Rollback()
			tx = nil
		}
		pending = 0
	}
	begin := func() error {
		t, err := db.Begin()
		if err != nil {
			return err
		}
		s, err := t.Prepare(insertSQL)
		if err != nil {
			_ = t.Rollback()
			return err
		}
		tx, stmt = t, s
		return nil
	}
	commit := func() error {
		if tx == nil {
			return nil
		}
		if err := stmt.Close(); err != nil {
			_ = tx.Rollback()
			tx, stmt, pending = nil, nil, 0
			return err
		}
		err := tx.Commit()
		stmt, tx = nil, nil
		if err == nil {
			committed += pending
			if r.maxBytes > 0 && !r.limitReached.Load() && recordingBytes(r.path) >= r.maxBytes {
				r.markLimitReached()
			}
		}
		pending = 0
		return err
	}

	ticker := time.NewTicker(batchInterval)
	defer ticker.Stop()

loop:
	for {
		select {
		case item, ok := <-r.queue:
			if !ok {
				break loop
			}
			if failErr != nil || r.limitReached.Load() {
				continue
			}
			if tx == nil {
				if err := begin(); err != nil {
					failErr = err
					r.fail(err)
					continue
				}
			}
			var lastArg any
			gapArg := 0
			if item.gap {
				gapArg = 1
				lastArg = int64(item.last)
			}
			if _, err := stmt.Exec(index, item.time.UTC().UnixNano(), gapArg, lastArg, item.data); err != nil {
				failErr = err
				r.fail(err)
				rollback()
				continue
			}
			index++
			pending++
			if pending >= int64(batchRows) {
				if err := commit(); err != nil {
					failErr = err
					r.fail(err)
				}
			}
		case <-ticker.C:
			if failErr == nil && pending > 0 {
				if err := commit(); err != nil {
					failErr = err
					r.fail(err)
				}
			}
		}
	}
	if failErr == nil && pending > 0 {
		if err := commit(); err != nil {
			failErr = err
			r.fail(err)
		}
	}
	if failErr != nil {
		rollback()
	}

	r.mu.Lock()
	recordErr := r.err
	abortErr := r.abortErr
	truncated := r.truncated
	reason := r.truncationReason
	r.mu.Unlock()

	status := "complete"
	switch {
	case abortErr != nil:
		status = "aborted"
	case recordErr != nil:
		status = "incomplete"
	case truncated:
		status = "truncated"
	}
	var reasonArg any
	if truncated && reason != "" {
		reasonArg = reason
	}
	truncatedArg := 0
	if truncated {
		truncatedArg = 1
	}
	if _, err := db.Exec(`UPDATE sessions SET finished_at = ?, chunk_count = ?, status = ?, truncated = ?, truncation_reason = ? WHERE session_id = 1`,
		time.Now().UTC().UnixNano(), committed, status, truncatedArg, reasonArg); err != nil {
		r.fail(err)
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		r.fail(err)
	}
}
