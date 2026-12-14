package recording

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/servi/SerialPortTool/internal/duckdb"
)

// DuckDB is an optional mirror of a JSONL recording. JSONL stays the source
// of truth (it carries the checksum and the replay path); DuckDB is a derived,
// query-friendly copy. Any DuckDB failure disables only the mirror.
const (
	duckDBQueueSize  = 4096
	duckDBFlushRows  = 4096
	duckDBMaxColumns = 1024
)

// ErrDuckDBOverflow means the mirror could not keep up. Recording continues in
// JSONL and no further samples are mirrored for this session.
var ErrDuckDBOverflow = errors.New("duckdb mirror queue is full; mirror stopped, JSONL continues")

// loadDuckDBLibrary is a variable so tests can force the unavailable path.
var loadDuckDBLibrary = duckdb.Load

// DuckDBPath derives the default database file for a recording path:
// "capture.jsonl" -> "capture.duckdb", "capture" -> "capture.duckdb".
func DuckDBPath(path string) string {
	ext := filepath.Ext(path)
	base := strings.TrimSuffix(path, ext)
	if base == "" {
		base = path
	}
	return base + ".duckdb"
}

// DuckDBSummary describes how the JSONL stream ended so the mirror can store
// the same integrity state.
type DuckDBSummary struct {
	Truncated        bool
	TruncationReason string
	Aborted          bool
}

// DuckDBSink writes samples on its own goroutine. Append never touches DuckDB
// and never blocks the UI thread or the JSONL writer; if it cannot enqueue, it
// disables the mirror and returns ErrDuckDBOverflow so the caller can warn.
type DuckDBSink struct {
	db        *duckdb.DB
	app       *duckdb.Appender
	path      string
	sessionID string
	channels  int

	queue chan duckDBItem
	done  chan struct{}

	mu      sync.Mutex
	err     error
	closed  bool
	written uint64
	dropped uint64
	summary DuckDBSummary

	closeOnce sync.Once
	closeErr  error
}

type duckDBItem struct {
	index  uint64
	sample Sample
}

// StartDuckDB creates the database, writes the schema and session metadata,
// then starts the writer goroutine. A nil error means the mirror is active.
func StartDuckDB(path string, meta Metadata) (*DuckDBSink, error) {
	if path == "" {
		return nil, errors.New("duckdb path is empty")
	}
	if len(meta.Channels) == 0 || len(meta.Channels) > duckDBMaxColumns || meta.TimeBase == "" {
		return nil, errors.New("invalid metadata for duckdb mirror")
	}
	for _, channel := range meta.Channels {
		if strings.ContainsRune(channel.Name, 0) || strings.ContainsRune(channel.Unit, 0) {
			return nil, errors.New("channel metadata contains NUL")
		}
	}
	existed := true
	if _, err := os.Stat(path); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		existed = false
	}
	lib, err := loadDuckDBLibrary()
	if err != nil {
		return nil, err
	}
	db, err := duckdb.OpenDatabaseWithLibrary(lib, path)
	if err != nil {
		if !existed {
			removeDuckDBFiles(path)
		}
		return nil, err
	}
	sink := &DuckDBSink{
		db:        db,
		path:      path,
		sessionID: newSessionID(),
		channels:  len(meta.Channels),
		queue:     make(chan duckDBItem, duckDBQueueSize),
		done:      make(chan struct{}),
	}
	cleanup := func(err error) (*DuckDBSink, error) {
		_ = db.Close()
		if !existed {
			removeDuckDBFiles(path)
		}
		return nil, err
	}
	for _, statement := range duckDBSchema(len(meta.Channels)) {
		if err := db.Exec(statement); err != nil {
			return cleanup(err)
		}
	}
	if err := db.Exec(insertSessionSQL(sink.sessionID, path, meta, time.Now().UTC())); err != nil {
		return cleanup(err)
	}
	if err := sink.insertChannels(meta.Channels); err != nil {
		return cleanup(err)
	}
	app, err := db.NewAppender("samples")
	if err != nil {
		return cleanup(err)
	}
	sink.app = app
	go sink.run()
	return sink, nil
}

func removeDuckDBFiles(path string) {
	_ = os.Remove(path)
	_ = os.Remove(path + ".wal")
	_ = os.Remove(path + ".tmp")
}

func newSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("session-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func (s *DuckDBSink) insertChannels(channels []Channel) error {
	app, err := s.db.NewAppender("channels")
	if err != nil {
		return err
	}
	for i, channel := range channels {
		_ = app.AppendVarchar(s.sessionID)
		_ = app.AppendInt64(int64(i))
		_ = app.AppendVarchar(channel.Name)
		_ = app.AppendVarchar(channel.Unit)
		if app.EndRow() != nil {
			break
		}
	}
	return app.Close()
}

// Path is the database file this sink writes.
func (s *DuckDBSink) Path() string { return s.path }

// SessionID identifies this recording inside the database.
func (s *DuckDBSink) SessionID() string { return s.sessionID }

// Append queues one sample. The sample index must match the JSONL index so the
// two files can be cross-checked.
func (s *DuckDBSink) Append(index uint64, sample Sample) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("duckdb mirror is closed")
	}
	if s.err != nil {
		err := s.err
		s.mu.Unlock()
		return err
	}
	// The send is non-blocking, so holding the lock cannot stall the worker
	// and Close cannot close the queue under a racing producer.
	select {
	case s.queue <- duckDBItem{index: index, sample: sample}:
		s.mu.Unlock()
		return nil
	default:
		if s.err == nil {
			s.err = ErrDuckDBOverflow
		}
		err := s.err
		s.mu.Unlock()
		return err
	}
}

// Err returns the first mirror error, if any.
func (s *DuckDBSink) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// Written is the number of rows committed to DuckDB.
func (s *DuckDBSink) Written() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.written
}

func (s *DuckDBSink) fail(err error) {
	s.mu.Lock()
	if s.err == nil {
		s.err = err
	}
	s.mu.Unlock()
}

func (s *DuckDBSink) failed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err != nil
}

func (s *DuckDBSink) run() {
	defer close(s.done)
	for item := range s.queue {
		if s.failed() {
			s.mu.Lock()
			s.dropped++
			s.mu.Unlock()
			continue
		}
		if err := s.write(item); err != nil {
			s.fail(err)
			s.mu.Lock()
			s.dropped++
			s.mu.Unlock()
			continue
		}
		s.mu.Lock()
		s.written++
		written := s.written
		s.mu.Unlock()
		if written%duckDBFlushRows == 0 {
			if err := s.app.Flush(); err != nil {
				s.fail(err)
			}
		}
	}
	s.finalize()
}

func (s *DuckDBSink) write(item duckDBItem) error {
	app := s.app
	_ = app.AppendVarchar(s.sessionID)
	_ = app.AppendInt64(int64(item.index))
	_ = app.AppendTimestamp(item.sample.Time)
	if item.sample.Gap == "" {
		_ = app.AppendNull()
	} else {
		_ = app.AppendVarchar(item.sample.Gap)
	}
	if len(item.sample.Device) == 0 || !json.Valid(item.sample.Device) {
		_ = app.AppendNull()
	} else {
		_ = app.AppendVarchar(string(item.sample.Device))
	}
	for i := 0; i < s.channels; i++ {
		if i < len(item.sample.Values) && item.sample.Values[i] != nil {
			_ = app.AppendDouble(*item.sample.Values[i])
		} else {
			_ = app.AppendNull()
		}
	}
	return app.EndRow()
}

func (s *DuckDBSink) finalize() {
	if err := s.app.Close(); err != nil {
		s.fail(err)
	}
	s.mu.Lock()
	summary := s.summary
	written := s.written
	dropped := s.dropped
	sinkErr := s.err
	s.mu.Unlock()

	status := "complete"
	switch {
	case summary.Aborted:
		status = "aborted"
	case sinkErr != nil || dropped > 0:
		status = "incomplete"
	case summary.Truncated:
		status = "truncated"
	}
	if err := s.db.Exec(updateSessionSQL(s.sessionID, status, written, summary, sinkErr)); err != nil {
		s.fail(err)
	}
	if err := s.db.Close(); err != nil {
		s.fail(err)
	}
}

// Close stops admission, drains the queue, updates the session summary and
// closes the database. It is safe to call once from the JSONL writer.
func (s *DuckDBSink) Close(summary DuckDBSummary) error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.summary = summary
		if !s.closed {
			s.closed = true
			close(s.queue)
		}
		s.mu.Unlock()
		<-s.done
		s.closeErr = s.Err()
	})
	return s.closeErr
}

func duckDBSchema(channels int) []string {
	var samples strings.Builder
	samples.WriteString("CREATE TABLE IF NOT EXISTS samples (\n\tsession_id VARCHAR NOT NULL,\n\tsample_index BIGINT NOT NULL,\n\tsample_time TIMESTAMP NOT NULL,\n\tgap VARCHAR,\n\tdevice JSON")
	for i := 1; i <= channels; i++ {
		fmt.Fprintf(&samples, ",\n\tch%d DOUBLE", i)
	}
	samples.WriteString("\n)")
	return []string{
		`CREATE TABLE IF NOT EXISTS sessions (
	session_id VARCHAR PRIMARY KEY,
	source_path VARCHAR NOT NULL,
	format_version INTEGER NOT NULL,
	started_at TIMESTAMP NOT NULL,
	finished_at TIMESTAMP,
	time_base VARCHAR NOT NULL,
	channel_count INTEGER NOT NULL,
	sample_count BIGINT NOT NULL DEFAULT 0,
	status VARCHAR NOT NULL DEFAULT 'recording',
	truncated BOOLEAN NOT NULL DEFAULT FALSE,
	truncation_reason VARCHAR,
	mirror_error VARCHAR,
	device JSON,
	settings JSON
)`,
		`CREATE TABLE IF NOT EXISTS channels (
	session_id VARCHAR NOT NULL,
	channel_index INTEGER NOT NULL,
	name VARCHAR NOT NULL,
	unit VARCHAR NOT NULL,
	PRIMARY KEY (session_id, channel_index)
)`,
		samples.String(),
	}
}

func insertSessionSQL(id, sourcePath string, meta Metadata, started time.Time) string {
	return fmt.Sprintf(`INSERT INTO sessions
	(session_id, source_path, format_version, started_at, time_base, channel_count, sample_count, status, truncated, device, settings)
	VALUES (%s, %s, %d, %s, %s, %d, 0, 'recording', FALSE, %s, %s)`,
		quoteSQL(id), quoteSQL(sourcePath), Version, quoteTime(started), quoteSQL(meta.TimeBase),
		len(meta.Channels), jsonSQL(meta.Device), jsonSQL(meta.Settings))
}

func updateSessionSQL(id, status string, written uint64, summary DuckDBSummary, sinkErr error) string {
	reason := "NULL"
	if summary.Truncated {
		text := summary.TruncationReason
		if text == "" {
			text = "truncated"
		}
		reason = quoteSQL(text)
	}
	mirrorErr := "NULL"
	if sinkErr != nil {
		mirrorErr = quoteSQL(sinkErr.Error())
	}
	return fmt.Sprintf(`UPDATE sessions SET finished_at = %s, sample_count = %d, status = %s, truncated = %t, truncation_reason = %s, mirror_error = %s WHERE session_id = %s`,
		quoteTime(time.Now().UTC()), written, quoteSQL(status), summary.Truncated, reason, mirrorErr, quoteSQL(id))
}

func quoteSQL(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func quoteTime(t time.Time) string {
	return "'" + t.UTC().Format("2006-01-02 15:04:05.000000") + "'"
}

func jsonSQL(raw json.RawMessage) string {
	if len(raw) == 0 || !json.Valid(raw) {
		return "NULL"
	}
	return "CAST(" + quoteSQL(string(raw)) + " AS JSON)"
}
