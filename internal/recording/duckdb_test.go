package recording

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/servi/SerialPortTool/internal/duckdb"
)

func TestDuckDBPath(t *testing.T) {
	cases := []struct{ in, want string }{
		{filepath.Join("tmp", "capture.jsonl"), filepath.Join("tmp", "capture.duckdb")},
		{filepath.Join("tmp", "capture"), filepath.Join("tmp", "capture.duckdb")},
		{filepath.Join("tmp", "capture.sptrec"), filepath.Join("tmp", "capture.duckdb")},
		{filepath.Join("tmp", "a.b", "capture"), filepath.Join("tmp", "a.b", "capture.duckdb")},
	}
	for _, c := range cases {
		if got := DuckDBPath(c.in); got != c.want {
			t.Errorf("DuckDBPath(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestDuckDBSchemaUsesWideChannelColumns(t *testing.T) {
	statements := duckDBSchema(3)
	if len(statements) != 3 {
		t.Fatalf("statements = %d, want 3", len(statements))
	}
	samples := statements[2]
	for _, want := range []string{"session_id", "sample_index", "sample_time", "gap", "ch1 DOUBLE", "ch2 DOUBLE", "ch3 DOUBLE"} {
		if !strings.Contains(samples, want) {
			t.Errorf("samples DDL missing %q:\n%s", want, samples)
		}
	}
	if strings.Contains(samples, "ch4") {
		t.Errorf("unexpected extra channel column:\n%s", samples)
	}
	if !strings.Contains(statements[0], "device JSON") || !strings.Contains(statements[0], "mirror_error") {
		t.Errorf("session DDL = %s", statements[0])
	}
}

func TestQuoteSQLAndJSONLiterals(t *testing.T) {
	if got := quoteSQL("it's"); got != "'it''s'" {
		t.Fatalf("quoteSQL = %s", got)
	}
	if got := jsonSQL([]byte(`{"a":1}`)); !strings.Contains(got, "CAST") || !strings.HasSuffix(got, "AS JSON)") {
		t.Fatalf("jsonSQL = %s", got)
	}
	if got := jsonSQL(nil); got != "NULL" {
		t.Fatalf("jsonSQL(nil) = %s", got)
	}
	if got := jsonSQL([]byte(`{broken`)); got != "NULL" {
		t.Fatalf("jsonSQL(invalid) = %s", got)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 6000, time.UTC)
	if got := quoteTime(at); got != "'2026-01-02 03:04:05.000006'" {
		t.Fatalf("quoteTime = %s", got)
	}
}

func TestStartDuckDBUnavailableLeavesNoFile(t *testing.T) {
	old := loadDuckDBLibrary
	loadDuckDBLibrary = func() (*duckdb.Library, error) {
		return nil, duckdb.ErrUnavailable
	}
	defer func() { loadDuckDBLibrary = old }()

	path := filepath.Join(t.TempDir(), "capture.duckdb")
	meta := Metadata{Channels: []Channel{{Name: "a"}}, TimeBase: "host"}
	sink, err := StartDuckDB(path, meta)
	if sink != nil || !errors.Is(err, duckdb.ErrUnavailable) {
		t.Fatalf("StartDuckDB = %v, %v; want ErrUnavailable", sink, err)
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("partial database left behind: %v", statErr)
	}
}

func TestStartDuckDBRejectsInvalidMetadata(t *testing.T) {
	if _, err := StartDuckDB("", Metadata{TimeBase: "host"}); err == nil {
		t.Fatal("empty path accepted")
	}
	if _, err := StartDuckDB("x.duckdb", Metadata{TimeBase: "host"}); err == nil {
		t.Fatal("empty channels accepted")
	}
	bad := Metadata{Channels: []Channel{{Name: "a\x00b"}}, TimeBase: "host"}
	if _, err := StartDuckDB("x.duckdb", bad); err == nil {
		t.Fatal("NUL channel name accepted")
	}
}

func requireDuckDB(t *testing.T) {
	t.Helper()
	lib, err := duckdb.Load()
	if err != nil {
		t.Skipf("DuckDB native library not available: %v", err)
	}
	if err = lib.Close(); err != nil {
		t.Fatalf("close probe library: %v", err)
	}
}

// openDuckDBForTest opens a database after requireDuckDB has established that
// the native library is usable. A failure here is therefore a real error (for
// example a leaked file lock), not a reason to skip.
func openDuckDBForTest(t *testing.T, path string) *duckdb.DB {
	t.Helper()
	db, err := duckdb.OpenDatabase(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// startDuckDBForTest starts a mirror and guarantees that its database is closed
// even when an assertion fails before the explicit sink.Close call. Without the
// cleanup a failed test would keep the DuckDB file locked and t.TempDir would
// fail to remove it.
func startDuckDBForTest(t *testing.T, path string, meta Metadata) *DuckDBSink {
	t.Helper()
	sink, err := StartDuckDB(path, meta)
	if err != nil {
		t.Fatalf("StartDuckDB(%s): %v", path, err)
	}
	t.Cleanup(func() { _ = sink.Close(DuckDBSummary{Aborted: true}) })
	return sink
}

// waitDuckDBDrained applies backpressure only to the test producer. The real
// sink deliberately never blocks: once its bounded queue fills it disables the
// mirror. A tight 5000-append loop would overflow that queue before the writer
// goroutine is scheduled, so the test waits for it between chunks.
func waitDuckDBDrained(t *testing.T, sink *DuckDBSink, maxQueued int) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for len(sink.queue) > maxQueued {
		if err := sink.Err(); err != nil {
			t.Fatalf("duckdb mirror failed while draining: %v", err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("duckdb mirror queue did not drain (len=%d)", len(sink.queue))
		}
		time.Sleep(time.Millisecond)
	}
}

func TestDuckDBMirrorRoundTrip(t *testing.T) {
	requireDuckDB(t)
	path := filepath.Join(t.TempDir(), "capture.duckdb")
	at := time.Date(2026, 3, 4, 5, 6, 7, 8000, time.UTC)
	meta := Metadata{
		Channels: []Channel{{Name: "温度", Unit: "C"}, {Name: "b", Unit: "V"}},
		TimeBase: "host receive time",
		Device:   []byte(`{"port":"COM1"}`),
		Settings: []byte(`{"rate":100}`),
	}
	sink := startDuckDBForTest(t, path, meta)
	var err error
	first := 1.25
	samples := []Sample{
		{Time: at, Values: []*float64{&first, nil}},
		{Time: at.Add(time.Millisecond), Values: []*float64{nil, nil}, Gap: "device sequence discontinuity"},
		{Time: at.Add(2 * time.Millisecond), Values: []*float64{nil, nil}},
	}
	for i, sample := range samples {
		if err = sink.Append(uint64(i), sample); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	if err = sink.Close(DuckDBSummary{}); err != nil {
		t.Fatalf("close: %v", err)
	}
	if sink.Written() != 3 {
		t.Fatalf("written = %d, want 3", sink.Written())
	}
	if sink.SessionID() == "" || sink.Path() != path {
		t.Fatalf("identity: %q %q", sink.SessionID(), sink.Path())
	}
	if err = sink.Close(DuckDBSummary{}); err != nil {
		t.Fatalf("second close: %v", err)
	}

	db := openDuckDBForTest(t, path)
	if got, err := db.QueryInt64(`SELECT count(*) FROM sessions`); err != nil || got != 1 {
		t.Fatalf("sessions = %d, %v", got, err)
	}
	if got, err := db.QueryInt64(`SELECT sample_count FROM sessions`); err != nil || got != 3 {
		t.Fatalf("sample_count = %d, %v", got, err)
	}
	res, err := db.Query(`SELECT status, time_base, channel_count, json_extract_string(device, '$.port'), json_extract_string(settings, '$.rate') FROM sessions`)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	if res.String(0, 0) != "complete" || res.String(1, 0) != meta.TimeBase || res.Int64(2, 0) != 2 ||
		res.String(3, 0) != "COM1" || res.String(4, 0) != "100" {
		t.Fatalf("session row = %q %q %d %q %q", res.String(0, 0), res.String(1, 0), res.Int64(2, 0), res.String(3, 0), res.String(4, 0))
	}
	if got, err := db.QueryInt64(`SELECT count(*) FROM channels`); err != nil || got != 2 {
		t.Fatalf("channels = %d, %v", got, err)
	}
	res, err = db.Query(`SELECT name, unit FROM channels ORDER BY channel_index`)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	if res.String(0, 0) != "温度" || res.String(1, 0) != "C" || res.String(0, 1) != "b" {
		t.Fatalf("channel rows = %q,%q %q", res.String(0, 0), res.String(1, 0), res.String(0, 1))
	}

	res, err = db.Query(`SELECT sample_index, epoch_us(sample_time), gap, ch1, ch2 FROM samples ORDER BY sample_index`)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	if res.RowCount() != 3 {
		t.Fatalf("sample rows = %d", res.RowCount())
	}
	if res.Int64(0, 0) != 0 || res.Int64(1, 0) != at.UnixMicro() || res.Double(3, 0) != 1.25 || !res.IsNull(4, 0) {
		t.Fatalf("first sample row mismatch")
	}
	if res.String(2, 1) != "device sequence discontinuity" || !res.IsNull(3, 1) {
		t.Fatalf("gap sample row mismatch")
	}
	if !res.IsNull(2, 2) {
		t.Fatal("empty gap should be NULL")
	}
}

func TestDuckDBMirrorTruncatedAndAbortedStatus(t *testing.T) {
	requireDuckDB(t)
	path := filepath.Join(t.TempDir(), "truncated.duckdb")
	meta := Metadata{Channels: []Channel{{Name: "a"}}, TimeBase: "host"}
	sink := startDuckDBForTest(t, path, meta)
	var err error
	value := 2.0
	if err = sink.Append(0, Sample{Time: time.Now(), Values: []*float64{&value}}); err != nil {
		t.Fatal(err)
	}
	if err = sink.Close(DuckDBSummary{Truncated: true, TruncationReason: "partial packet at stop"}); err != nil {
		t.Fatal(err)
	}
	db := openDuckDBForTest(t, path)
	res, err := db.Query(`SELECT status, truncated, truncation_reason, sample_count FROM sessions`)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	if res.String(0, 0) != "truncated" || res.String(2, 0) != "partial packet at stop" || res.Int64(3, 0) != 1 {
		t.Fatalf("truncated session = %q %q %d", res.String(0, 0), res.String(2, 0), res.Int64(3, 0))
	}

	abortedPath := filepath.Join(t.TempDir(), "aborted.duckdb")
	sink = startDuckDBForTest(t, abortedPath, meta)
	if err = sink.Close(DuckDBSummary{Aborted: true}); err != nil {
		t.Fatal(err)
	}
	db2 := openDuckDBForTest(t, abortedPath)
	if got, err := db2.QueryInt64(`SELECT count(*) FROM sessions WHERE status = 'aborted'`); err != nil || got != 1 {
		t.Fatalf("aborted session = %d, %v", got, err)
	}
}

func TestDuckDBMirrorErrorClosesAndUnlocksFile(t *testing.T) {
	requireDuckDB(t)
	path := filepath.Join(t.TempDir(), "failed.duckdb")
	meta := Metadata{Channels: []Channel{{Name: "a"}}, TimeBase: "host"}
	sink := startDuckDBForTest(t, path, meta)
	sink.fail(ErrDuckDBOverflow)
	if err := sink.Close(DuckDBSummary{Aborted: true}); !errors.Is(err, ErrDuckDBOverflow) {
		t.Fatalf("Close after error = %v, want ErrDuckDBOverflow", err)
	}

	// Reopening proves the failed sink released the DuckDB file lock.
	db := openDuckDBForTest(t, path)
	res, err := db.Query(`SELECT status, mirror_error FROM sessions`)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	if res.String(0, 0) != "aborted" || !strings.Contains(res.String(1, 0), "queue is full") {
		t.Fatalf("failed session = %q %q", res.String(0, 0), res.String(1, 0))
	}
}

func TestDuckDBMirrorFlushesBatches(t *testing.T) {
	requireDuckDB(t)
	path := filepath.Join(t.TempDir(), "batch.duckdb")
	meta := Metadata{Channels: []Channel{{Name: "a"}, {Name: "b"}}, TimeBase: "host"}
	sink := startDuckDBForTest(t, path, meta)
	at := time.Unix(1000, 0)
	for i := 0; i < 5000; i++ {
		value := float64(i)
		sample := Sample{Time: at.Add(time.Duration(i) * time.Microsecond), Values: []*float64{&value, nil}}
		if err := sink.Append(uint64(i), sample); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
		if i%128 == 127 {
			waitDuckDBDrained(t, sink, duckDBQueueSize/2)
		}
	}
	if err := sink.Close(DuckDBSummary{}); err != nil {
		t.Fatal(err)
	}
	if sink.Written() != 5000 {
		t.Fatalf("written = %d", sink.Written())
	}
	db := openDuckDBForTest(t, path)
	if got, err := db.QueryInt64(`SELECT count(*) FROM samples`); err != nil || got != 5000 {
		t.Fatalf("samples = %d, %v", got, err)
	}
	if got, err := db.QueryInt64(`SELECT max(ch1) FROM samples`); err != nil || got != 4999 {
		t.Fatalf("max ch1 = %d, %v", got, err)
	}
}

func TestDuckDBMirrorQueueOverflowDisablesMirror(t *testing.T) {
	sink := &DuckDBSink{queue: make(chan duckDBItem, 1)}
	sink.queue <- duckDBItem{}
	err := sink.Append(1, Sample{})
	if !errors.Is(err, ErrDuckDBOverflow) {
		t.Fatalf("Append on full queue = %v, want ErrDuckDBOverflow", err)
	}
	if !errors.Is(sink.Err(), ErrDuckDBOverflow) {
		t.Fatalf("Err = %v", sink.Err())
	}
	if got := sink.Written(); got != 0 {
		t.Fatalf("written = %d", got)
	}
}

func TestDuckDBExistingFileGetsANewSession(t *testing.T) {
	requireDuckDB(t)
	path := filepath.Join(t.TempDir(), "shared.duckdb")
	meta := Metadata{Channels: []Channel{{Name: "a"}}, TimeBase: "host"}
	for i := 0; i < 2; i++ {
		sink := startDuckDBForTest(t, path, meta)
		if err := sink.Close(DuckDBSummary{}); err != nil {
			t.Fatalf("session %d: %v", i, err)
		}
	}
	db := openDuckDBForTest(t, path)
	if got, err := db.QueryInt64(`SELECT count(*) FROM sessions`); err != nil || got != 2 {
		t.Fatalf("sessions = %d, %v", got, err)
	}
	if got, err := db.QueryInt64(`SELECT count(DISTINCT session_id) FROM sessions`); err != nil || got != 2 {
		t.Fatalf("distinct sessions = %d, %v", got, err)
	}
}
