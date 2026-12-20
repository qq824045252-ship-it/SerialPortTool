// Package recording stores bounded, versioned streams of raw telemetry samples
// in a SQLite database (one database per recording).
//
// The database is the single source of truth: there is no sidecar log. WAL is
// used with synchronous=FULL and rows are committed in small batches (100 rows
// or 100 ms, whichever comes first). A committed batch survives a process crash
// or a power loss; at most the current uncommitted batch is lost. Close writes
// the session summary, checkpoints the WAL and leaves one self-contained file.
package recording

import (
	"context"
	"database/sql"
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

	"github.com/liustack/sqlite"
)

// Version is the on-disk schema version of a recording database.
const Version = 2

const (
	ModeTelemetry = "telemetry"
	ModeRaw       = "raw"
)

const (
	// MaxChannels is the largest number of telemetry channels a recording can
	// hold, including channels discovered after the first sample.
	MaxChannels = 1024
	maxChannels = MaxChannels

	// defaultBatchRows and defaultBatchInterval bound how many samples are left
	// uncommitted before a commit. At 1 kHz the 100 ms timer wins and a crash
	// loses at most 100 ms of samples; above 1 kHz the row count bounds the
	// batch instead. Options can override both.
	defaultBatchRows     = 100
	defaultBatchInterval = 100 * time.Millisecond

	// batchRows and batchInterval are the package defaults kept under their
	// historical names for tests and documentation.
	batchRows     = defaultBatchRows
	batchInterval = defaultBatchInterval
)

var ErrIncomplete = errors.New("recording is incomplete")
var ErrOverflow = errors.New("recording queue is full; recording stopped")
var ErrSizeLimit = errors.New("recording size limit reached")
var ErrCorrupt = errors.New("corrupt recording")

// LimitBehavior decides what a recording's status is when MaxBytes is reached.
// LimitTruncate marks the session truncated (the default); LimitComplete closes
// it as a clean complete recording so a caller can rotate to a new segment.
type LimitBehavior int

const (
	LimitTruncate LimitBehavior = iota
	LimitComplete
)

// Options configures a Recorder or RawRecorder. QueueSize is required; zero
// BatchRows/BatchInterval use the package defaults; MaxBytes <= 0 means no
// size limit. Synchronous selects the SQLite synchronous pragma ("", FULL,
// NORMAL or OFF). The size limit is checked after each commit, so a recording
// may overshoot MaxBytes by at most the batch that crossed it.
type Options struct {
	QueueSize     int
	MaxBytes      int64
	BatchRows     int
	BatchInterval time.Duration
	Synchronous   string
	LimitBehavior LimitBehavior
}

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

// queuedSample is the copy handed to the writer goroutine. Values are flat with
// NaN marking a missing channel, so one sample is one allocation instead of one
// per channel.
type queuedSample struct {
	time   time.Time
	values []float64
	gap    string
	device []byte
}

// queuedItem is one entry in the writer queue: either a sample or a schema
// extension. Both share one queue so a schema change is applied before the
// samples that reference the new channels.
type queuedItem struct {
	sample   queuedSample
	channels []Channel // non-nil means append these channels to the schema
}

// Recorder writes on a worker. Append never blocks on disk; queue overflow is
// fatal and leaves a recognizable incomplete database. Close waits for the
// writer, commits the last batch, checkpoints the WAL and reports every
// asynchronous write error.
type Recorder struct {
	mu               sync.Mutex
	queue            chan queuedItem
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

// recordingBytes is the on-disk footprint of a recording database, including
// the WAL and shared-memory sidecars while it is open.
func recordingBytes(path string) int64 {
	var total int64
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if info, err := os.Stat(p); err == nil {
			total += info.Size()
		}
	}
	return total
}

// recordingDSN builds a SQLite file URI for path with the driver pragmas query.
// Characters that would change the URI meaning are escaped; spaces and path
// separators are accepted as-is by SQLite's URI parser.
func recordingDSN(path, query string) string {
	p := filepath.ToSlash(path)
	p = strings.ReplaceAll(p, "%", "%25")
	p = strings.ReplaceAll(p, "?", "%3F")
	p = strings.ReplaceAll(p, "#", "%23")
	return "file:" + p + "?" + query
}

const readerPragmas = "_pragma=journal_mode&_pragma=busy_timeout(5000)"

// canonicalSynchronous validates the SQLite synchronous pragma value.
func canonicalSynchronous(s string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "", "FULL":
		return "FULL", true
	case "NORMAL":
		return "NORMAL", true
	case "OFF":
		return "OFF", true
	default:
		return "", false
	}
}

func writerPragmas(synchronous string) string {
	sync, ok := canonicalSynchronous(synchronous)
	if !ok {
		sync = "FULL"
	}
	return "_pragma=journal_mode(WAL)&_pragma=synchronous(" + sync + ")&_pragma=busy_timeout(5000)"
}

func removeDatabase(path string) {
	_ = os.Remove(path)
	_ = os.Remove(path + "-wal")
	_ = os.Remove(path + "-shm")
}

func validChannels(channels []Channel) bool {
	if len(channels) == 0 || len(channels) > maxChannels {
		return false
	}
	for _, channel := range channels {
		if channel.Name == "" || strings.ContainsRune(channel.Name, 0) || strings.ContainsRune(channel.Unit, 0) {
			return false
		}
	}
	return true
}

func validJSON(raw json.RawMessage) bool {
	return len(raw) == 0 || json.Valid(raw)
}

func nullableText(raw json.RawMessage) any {
	if len(raw) == 0 || !json.Valid(raw) {
		return nil
	}
	return string(raw)
}

func schemaStatements(channels int) []string {
	var b strings.Builder
	b.WriteString(`CREATE TABLE sessions (
	session_id INTEGER PRIMARY KEY CHECK (session_id = 1),
	format_version INTEGER NOT NULL,
	started_at INTEGER NOT NULL,
	finished_at INTEGER,
	time_base TEXT NOT NULL,
	channel_count INTEGER NOT NULL,
	sample_count INTEGER NOT NULL DEFAULT 0,
	status TEXT NOT NULL DEFAULT 'recording',
	truncated INTEGER NOT NULL DEFAULT 0,
	truncation_reason TEXT,
	device TEXT,
	settings TEXT,
	mode TEXT NOT NULL DEFAULT 'telemetry',
	chunk_count INTEGER NOT NULL DEFAULT 0
)`)
	var samples strings.Builder
	samples.WriteString(`CREATE TABLE samples (
	sample_index INTEGER PRIMARY KEY,
	sample_time INTEGER NOT NULL,
	gap TEXT,
	device TEXT`)
	for i := 1; i <= channels; i++ {
		fmt.Fprintf(&samples, ",\n\tch%d REAL", i)
	}
	samples.WriteString("\n)")
	return []string{
		b.String(),
		`CREATE TABLE channels (
	channel_index INTEGER PRIMARY KEY,
	name TEXT NOT NULL,
	unit TEXT NOT NULL
)`,
		samples.String(),
		"PRAGMA user_version = 2",
	}
}

// Start creates a new recording database exclusively and starts its writer.
// One database holds one session; the file must not already exist.
func Start(path string, meta Metadata, queueSize int) (*Recorder, error) {
	return StartWithOptions(path, meta, Options{QueueSize: queueSize})
}

// StartWithOptions is Start with explicit batch and size-limit options.
func StartWithOptions(path string, meta Metadata, opts Options) (*Recorder, error) {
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
		return nil, errors.New("invalid recording metadata or options")
	}
	if opts.QueueSize < 1 || opts.QueueSize > 65536 || batchRows < 0 || batchInterval < 0 || opts.MaxBytes < 0 || !validChannels(meta.Channels) || meta.TimeBase == "" || !validJSON(meta.Device) || !validJSON(meta.Settings) {
		return nil, errors.New("invalid recording metadata or options")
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
	if err := initDatabase(db, meta); err != nil {
		_ = db.Close()
		removeDatabase(path)
		return nil, err
	}
	r := &Recorder{
		queue:         make(chan queuedItem, opts.QueueSize),
		done:          make(chan struct{}),
		path:          path,
		maxBytes:      opts.MaxBytes,
		batchRows:     batchRows,
		batchInterval: batchInterval,
		limitBehavior: opts.LimitBehavior,
		limit:         make(chan struct{}),
	}
	go r.write(db, meta.Channels)
	return r, nil
}

func initDatabase(db *sql.DB, meta Metadata) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	rollback := func(err error) error {
		_ = tx.Rollback()
		return err
	}
	for _, statement := range schemaStatements(len(meta.Channels)) {
		if _, err := tx.Exec(statement); err != nil {
			return rollback(err)
		}
	}
	if _, err := tx.Exec(`INSERT INTO sessions
		(session_id, format_version, started_at, time_base, channel_count, sample_count, status, truncated, device, settings, mode, chunk_count)
		VALUES (1, ?, ?, ?, ?, 0, 'recording', 0, ?, ?, 'telemetry', 0)`,
		Version, time.Now().UTC().UnixNano(), meta.TimeBase, len(meta.Channels), nullableText(meta.Device), nullableText(meta.Settings)); err != nil {
		return rollback(err)
	}
	for i, channel := range meta.Channels {
		if _, err := tx.Exec(`INSERT INTO channels (channel_index, name, unit) VALUES (?, ?, ?)`, i, channel.Name, channel.Unit); err != nil {
			return rollback(err)
		}
	}
	return tx.Commit()
}

func (r *Recorder) fail(err error) {
	r.mu.Lock()
	if r.err == nil {
		r.err = err
	}
	r.mu.Unlock()
}

// Append queues one sample. It copies the values and device metadata before
// returning, so the caller may reuse its slices immediately.
func (r *Recorder) Append(s Sample) error {
	if s.Time.IsZero() || len(s.Values) > maxChannels {
		return errors.New("invalid sample")
	}
	values := make([]float64, len(s.Values))
	for i, v := range s.Values {
		if v == nil {
			values[i] = math.NaN()
			continue
		}
		if math.IsNaN(*v) || math.IsInf(*v, 0) {
			return errors.New("non-finite sample value; use nil for a gap")
		}
		values[i] = *v
	}
	var device []byte
	if len(s.Device) > 0 {
		if !json.Valid(s.Device) {
			return errors.New("invalid sample device metadata")
		}
		device = append([]byte(nil), s.Device...)
	}
	item := queuedSample{time: s.Time, values: values, gap: s.Gap, device: device}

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
	case r.queue <- queuedItem{sample: item}:
		return nil
	default:
		r.err = ErrOverflow
		close(r.queue)
		r.closed = true
		return r.err
	}
}

// AddChannels extends the recording schema with channels discovered after the
// first sample. It queues the change ahead of later samples; existing rows read
// back with NULL for the new channels. It never blocks on disk.
func (r *Recorder) AddChannels(channels []Channel) error {
	if len(channels) == 0 {
		return nil
	}
	if len(channels) > maxChannels {
		return errors.New("invalid channel schema")
	}
	for _, channel := range channels {
		if channel.Name == "" || strings.ContainsRune(channel.Name, 0) || strings.ContainsRune(channel.Unit, 0) {
			return errors.New("invalid channel schema")
		}
	}
	item := queuedItem{channels: append([]Channel(nil), channels...)}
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

// markLimitReached records that the recording crossed MaxBytes. The writer
// stops inserting rows but keeps draining until Close, so the session closes
// as a clean truncated recording whose committed rows are still readable.
func (r *Recorder) markLimitReached() {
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

// LimitReached is closed when the recording crosses MaxBytes, even if no
// further Append arrives. It stays open forever when no limit is configured.
func (r *Recorder) LimitReached() <-chan struct{} { return r.limit }

// MarkTruncated records that the stream ended at a partial packet; the session
// still closes cleanly, but readers can tell the tail was intentionally discarded.
func (r *Recorder) MarkTruncated(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.err != nil || r.limitReached.Load() {
		return
	}
	if reason == "" {
		reason = "partial telemetry discarded at stop"
	}
	r.truncated, r.truncationReason = true, reason
}

// Abort marks the recording incomplete and waits for the writer to finish.
// Samples already handed to Append are flushed and remain readable; replay
// reports the tail as incomplete. A write error rolls back its failed batch.
func (r *Recorder) Abort(err error) error {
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

func (r *Recorder) write(db *sql.DB, channels []Channel) {
	defer close(r.done)
	defer func() { _ = db.Close() }()
	batchRows, batchInterval := r.batchRows, r.batchInterval

	channelList := append([]Channel(nil), channels...)
	channelNames := make(map[string]bool, len(channelList))
	for _, ch := range channelList {
		channelNames[ch.Name] = true
	}
	insertSQL := insertStatement(len(channelList))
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

	addChannels := func(newChannels []Channel) error {
		if len(channelList)+len(newChannels) > maxChannels {
			return errors.New("invalid channel schema: too many channels")
		}
		added := make(map[string]bool, len(newChannels))
		for _, ch := range newChannels {
			if ch.Name == "" || strings.ContainsRune(ch.Name, 0) || strings.ContainsRune(ch.Unit, 0) {
				return errors.New("invalid channel schema")
			}
			if channelNames[ch.Name] || added[ch.Name] {
				return errors.New("invalid channel schema: duplicate channel " + ch.Name)
			}
			added[ch.Name] = true
		}
		if tx != nil {
			if err := commit(); err != nil {
				return err
			}
		}
		base := len(channelList)
		t, err := db.Begin()
		if err != nil {
			return err
		}
		for i, ch := range newChannels {
			if _, err := t.Exec(fmt.Sprintf("ALTER TABLE samples ADD COLUMN ch%d REAL", base+i+1)); err != nil {
				_ = t.Rollback()
				return err
			}
			if _, err := t.Exec(`INSERT INTO channels (channel_index, name, unit) VALUES (?, ?, ?)`, base+i, ch.Name, ch.Unit); err != nil {
				_ = t.Rollback()
				return err
			}
		}
		if _, err := t.Exec(`UPDATE sessions SET channel_count = ? WHERE session_id = 1`, base+len(newChannels)); err != nil {
			_ = t.Rollback()
			return err
		}
		if err := t.Commit(); err != nil {
			return err
		}
		for _, ch := range newChannels {
			channelNames[ch.Name] = true
		}
		channelList = append(channelList, newChannels...)
		insertSQL = insertStatement(len(channelList))
		return nil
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
			if item.channels != nil {
				if err := addChannels(item.channels); err != nil {
					failErr = err
					r.fail(err)
				}
				continue
			}
			if tx == nil {
				if err := begin(); err != nil {
					failErr = err
					r.fail(err)
					continue
				}
			}
			if _, err := stmt.Exec(insertArgs(index, item.sample, len(channelList))...); err != nil {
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
	if _, err := db.Exec(`UPDATE sessions SET finished_at = ?, sample_count = ?, channel_count = ?, status = ?, truncated = ?, truncation_reason = ? WHERE session_id = 1`,
		time.Now().UTC().UnixNano(), committed, len(channelList), status, truncatedArg, reasonArg); err != nil {
		r.fail(err)
	}
	if _, err := db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		r.fail(err)
	}
}

func insertStatement(channels int) string {
	var b strings.Builder
	b.WriteString("INSERT INTO samples (sample_index, sample_time, gap, device")
	for i := 1; i <= channels; i++ {
		fmt.Fprintf(&b, ", ch%d", i)
	}
	b.WriteString(") VALUES (?, ?, ?, ?")
	for i := 0; i < channels; i++ {
		b.WriteString(", ?")
	}
	b.WriteString(")")
	return b.String()
}

func insertArgs(index int64, item queuedSample, channels int) []any {
	args := make([]any, 0, 4+channels)
	args = append(args, index, item.time.UTC().UnixNano())
	if item.gap == "" {
		args = append(args, nil)
	} else {
		args = append(args, item.gap)
	}
	if len(item.device) == 0 {
		args = append(args, nil)
	} else {
		args = append(args, string(item.device))
	}
	for i := 0; i < channels; i++ {
		if i < len(item.values) && !math.IsNaN(item.values[i]) {
			args = append(args, item.values[i])
		} else {
			args = append(args, nil)
		}
	}
	return args
}

// Replay reads a recording database incrementally. Seek and Select reposition
// the cursor with an indexed query; they never load the whole recording.
// io.EOF means every committed row was read and the session summary agreed with
// the rows. A bounded selection instead ends with ErrSelectionEnd and makes no
// whole-file integrity claim.
type Replay struct {
	db   *sql.DB
	rows *sql.Rows

	Metadata         Metadata
	Truncated        bool
	TruncationReason string

	status   string
	expected int64 // session sample_count
	rowCount int64 // rows actually present when opened
	total    uint64
	index    uint64
	start    uint64
	end      uint64
	paused   bool

	channelCount int
	raw          bool
	selectSQL    string
	scanVals     []sql.NullFloat64
	scanArgs     []any
	terminal     error
}

// Open reads a recording database. The file is normally opened read-write so
// SQLite can recover a WAL left behind by a crash before the first query. A
// cleanly closed recording has no WAL; if the file itself is not writable it
// is retried as an immutable read-only database.
func Open(path string) (*Replay, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sqlite.Open(recordingDSN(path, readerPragmas))
	if err != nil && !walNeedsRecovery(path) {
		if ro, roErr := sqlite.Open(recordingDSN(path, readerPragmas+"&mode=ro&immutable=1")); roErr == nil {
			db, err = ro, nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	r := &Replay{db: db}
	if err := r.load(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := r.resetRows(0); err != nil {
		_ = db.Close()
		return nil, err
	}
	return r, nil
}

// walNeedsRecovery reports whether a non-empty -wal file must be replayed by
// a writable connection before the database can be read consistently.
func walNeedsRecovery(path string) bool {
	info, err := os.Stat(path + "-wal")
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	return info.Size() > 0
}

func (r *Replay) load() error {
	var formatVersion int
	var timeBase string
	var channelCount int
	var sampleCount int64
	var status string
	var truncated int
	var reason, device, settings sql.NullString
	var mode string
	var chunkCount int64
	err := r.db.QueryRow(`SELECT format_version, time_base, channel_count, sample_count, status, truncated, truncation_reason, device, settings, mode, chunk_count
		FROM sessions WHERE session_id = 1`).Scan(&formatVersion, &timeBase, &channelCount, &sampleCount, &status, &truncated, &reason, &device, &settings, &mode, &chunkCount)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrCorrupt
		}
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if formatVersion != Version {
		return fmt.Errorf("unsupported recording version %d", formatVersion)
	}
	if timeBase == "" {
		return ErrCorrupt
	}
	r.Metadata = Metadata{TimeBase: timeBase}
	if device.Valid {
		r.Metadata.Device = json.RawMessage(device.String)
	}
	if settings.Valid {
		r.Metadata.Settings = json.RawMessage(settings.String)
	}
	r.Truncated = truncated != 0
	if reason.Valid {
		r.TruncationReason = reason.String
	}
	r.status = status
	if mode == ModeRaw {
		if channelCount != 0 {
			return ErrCorrupt
		}
		r.raw = true
		r.expected = chunkCount
		var maxIndex int64
		if err := r.db.QueryRow(`SELECT COALESCE(MAX(chunk_index), -1) FROM raw_chunks`).Scan(&maxIndex); err != nil {
			return fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		if err := r.db.QueryRow(`SELECT COUNT(*) FROM raw_chunks`).Scan(&r.rowCount); err != nil {
			return fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		r.total = uint64(maxIndex + 1)
		r.selectSQL = `SELECT chunk_index, received_ns, gap, last_byte, data FROM raw_chunks WHERE chunk_index >= ? ORDER BY chunk_index`
		return nil
	}
	if mode != ModeTelemetry || channelCount < 1 || channelCount > maxChannels {
		return ErrCorrupt
	}
	rows, err := r.db.Query(`SELECT name, unit FROM channels ORDER BY channel_index`)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	channels := make([]Channel, 0, channelCount)
	for rows.Next() {
		var name, unit string
		if err := rows.Scan(&name, &unit); err != nil {
			_ = rows.Close()
			return fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		channels = append(channels, Channel{Name: name, Unit: unit})
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if len(channels) != channelCount {
		return ErrCorrupt
	}
	var maxIndex int64
	if err := r.db.QueryRow(`SELECT COALESCE(MAX(sample_index), -1) FROM samples`).Scan(&maxIndex); err != nil {
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM samples`).Scan(&r.rowCount); err != nil {
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	r.Metadata.Channels = channels
	r.expected = sampleCount
	r.channelCount = channelCount
	r.total = uint64(maxIndex + 1)
	r.selectSQL = selectStatement(channelCount)
	r.scanVals = make([]sql.NullFloat64, channelCount)
	r.scanArgs = make([]any, 0, 4+channelCount)
	return nil
}

func selectStatement(channels int) string {
	var b strings.Builder
	b.WriteString("SELECT sample_index, sample_time, gap, device")
	for i := 1; i <= channels; i++ {
		fmt.Fprintf(&b, ", ch%d", i)
	}
	b.WriteString(" FROM samples WHERE sample_index >= ? ORDER BY sample_index")
	return b.String()
}

func (r *Replay) resetRows(at uint64) error {
	if r.rows != nil {
		_ = r.rows.Close()
		r.rows = nil
	}
	rows, err := r.db.Query(r.selectSQL, int64(at))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	r.rows = rows
	r.index = at
	r.terminal = nil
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
	r.start, r.end = start, end
	if err := r.resetRows(start); err != nil {
		return err
	}
	return nil
}

// Seek positions by sample index; the integrity check still applies when the
// end of the recording is reached.
func (r *Replay) Seek(index uint64) error { return r.SeekContext(context.Background(), index) }

// SeekContext checks cancellation before repositioning.
func (r *Replay) SeekContext(ctx context.Context, index uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if index > r.total {
		return ErrSeekOutOfRange
	}
	if err := r.resetRows(index); err != nil {
		return err
	}
	return ctx.Err()
}

func (r *Replay) Next() (Sample, error) { return r.NextContext(context.Background()) }

// NextContext checks cancellation between decoded samples.
func (r *Replay) NextContext(ctx context.Context) (Sample, error) {
	if r.raw {
		return Sample{}, ErrRawRecording
	}
	if err := ctx.Err(); err != nil {
		return Sample{}, err
	}
	if r.paused {
		return Sample{}, ErrPaused
	}
	if r.terminal != nil {
		return Sample{}, r.terminal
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
	if r.index > r.total {
		return Sample{}, ErrSeekOutOfRange
	}
	sample, err := r.nextRaw()
	if errors.Is(err, io.EOF) {
		return Sample{}, r.finish()
	}
	return sample, err
}

// finish decides what the end of the stream means. A clean recording verifies
// its declared row count; an aborted, incomplete or crashed one reports
// ErrIncomplete; a truncated one ends with io.EOF and Truncated set.
func (r *Replay) finish() error {
	switch r.status {
	case "complete", "truncated":
		if r.rowCount != r.expected {
			r.terminal = fmt.Errorf("%w: count %d, expected %d", ErrCorrupt, r.rowCount, r.expected)
			return r.terminal
		}
		r.terminal = io.EOF
		return io.EOF
	default:
		r.terminal = ErrIncomplete
		return r.terminal
	}
}

func (r *Replay) nextRaw() (Sample, error) {
	if r.rows == nil {
		return Sample{}, io.EOF
	}
	if !r.rows.Next() {
		err := r.rows.Err()
		_ = r.rows.Close()
		r.rows = nil
		if err != nil {
			return Sample{}, fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		return Sample{}, io.EOF
	}
	var index, sampleTime int64
	var gap, device sql.NullString
	r.scanArgs = r.scanArgs[:0]
	r.scanArgs = append(r.scanArgs, &index, &sampleTime, &gap, &device)
	for i := range r.scanVals {
		r.scanVals[i] = sql.NullFloat64{}
		r.scanArgs = append(r.scanArgs, &r.scanVals[i])
	}
	if err := r.rows.Scan(r.scanArgs...); err != nil {
		return Sample{}, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if index != int64(r.index) {
		if r.status == "complete" || r.status == "truncated" {
			return Sample{}, fmt.Errorf("%w: missing sample %d (found %d)", ErrCorrupt, r.index, index)
		}
		return Sample{}, ErrIncomplete
	}
	backing := make([]float64, r.channelCount)
	values := make([]*float64, r.channelCount)
	for i, v := range r.scanVals {
		if v.Valid {
			backing[i] = v.Float64
			values[i] = &backing[i]
		}
	}
	sample := Sample{Time: time.Unix(0, sampleTime).UTC(), Values: values}
	if gap.Valid {
		sample.Gap = gap.String
	}
	if device.Valid {
		sample.Device = json.RawMessage(device.String)
	}
	r.index++
	return sample, nil
}

func (r *Replay) IsRaw() bool { return r.raw }

var ErrRawRecording = errors.New("recording stores raw bytes; use NextRaw")
var ErrTelemetryRecording = errors.New("recording stores telemetry samples; use Next")

// NextRaw returns the next raw byte chunk. It is only valid when IsRaw is true.
func (r *Replay) NextRaw() (RawChunk, error) {
	return r.NextRawContext(context.Background())
}

// NextRawContext checks cancellation between raw chunks.
func (r *Replay) NextRawContext(ctx context.Context) (RawChunk, error) {
	if !r.raw {
		return RawChunk{}, ErrTelemetryRecording
	}
	if err := ctx.Err(); err != nil {
		return RawChunk{}, err
	}
	if r.paused {
		return RawChunk{}, ErrPaused
	}
	if r.terminal != nil {
		return RawChunk{}, r.terminal
	}
	for r.index < r.start {
		if err := ctx.Err(); err != nil {
			return RawChunk{}, err
		}
		if _, err := r.nextRawChunk(); err != nil {
			if errors.Is(err, io.EOF) {
				return RawChunk{}, ErrSeekOutOfRange
			}
			return RawChunk{}, err
		}
	}
	if r.end != 0 && r.index >= r.end {
		return RawChunk{}, ErrSelectionEnd
	}
	if r.index > r.total {
		return RawChunk{}, ErrSeekOutOfRange
	}
	chunk, err := r.nextRawChunk()
	if errors.Is(err, io.EOF) {
		return RawChunk{}, r.finish()
	}
	return chunk, err
}

func (r *Replay) nextRawChunk() (RawChunk, error) {
	if r.rows == nil {
		return RawChunk{}, io.EOF
	}
	if !r.rows.Next() {
		err := r.rows.Err()
		_ = r.rows.Close()
		r.rows = nil
		if err != nil {
			return RawChunk{}, fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		return RawChunk{}, io.EOF
	}
	var index, received, gap int64
	var last sql.NullInt64
	var data []byte
	if err := r.rows.Scan(&index, &received, &gap, &last, &data); err != nil {
		return RawChunk{}, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if index != int64(r.index) {
		if r.status == "complete" || r.status == "truncated" {
			return RawChunk{}, fmt.Errorf("%w: missing chunk %d (found %d)", ErrCorrupt, r.index, index)
		}
		return RawChunk{}, ErrIncomplete
	}
	chunk := RawChunk{Index: uint64(index), Time: time.Unix(0, received).UTC(), Gap: gap != 0, Data: data}
	if last.Valid {
		chunk.Last = byte(last.Int64)
	}
	r.index++
	return chunk, nil
}

func (r *Replay) Close() error {
	if r.rows != nil {
		_ = r.rows.Close()
		r.rows = nil
	}
	if r.db != nil {
		err := r.db.Close()
		r.db = nil
		return err
	}
	return nil
}
