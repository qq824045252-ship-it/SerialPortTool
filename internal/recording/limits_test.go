package recording

import (
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecorderStopsAtSizeLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "limit.db")
	w, err := StartWithOptions(path, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"},
		Options{QueueSize: 8, MaxBytes: 1, BatchRows: 1, BatchInterval: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	v := 1.0
	deadline := time.Now().Add(2 * time.Second)
	for {
		err = w.Append(Sample{Time: time.Unix(1, 0), Values: []*float64{&v}})
		if errors.Is(err, ErrSizeLimit) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("size limit was not reached")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-w.LimitReached():
	case <-time.After(time.Second):
		t.Fatal("LimitReached channel was not closed")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	count := 0
	for {
		_, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("after %d rows: %v", count, err)
		}
		count++
	}
	if count == 0 {
		t.Fatal("no committed rows before the limit")
	}
	if !r.Truncated || r.TruncationReason != "recording size limit reached" {
		t.Fatalf("truncated=%v reason=%q", r.Truncated, r.TruncationReason)
	}
}

func TestRawRecorderStopsAtSizeLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raw-limit.db")
	w, err := StartRawWithOptions(path, Options{QueueSize: 8, MaxBytes: 1, BatchRows: 1, BatchInterval: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		err = w.AppendRaw([]byte("x"), time.Unix(1, 0), false, 0)
		if errors.Is(err, ErrSizeLimit) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("raw size limit was not reached")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case <-w.LimitReached():
	case <-time.After(time.Second):
		t.Fatal("raw LimitReached channel was not closed")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	count := 0
	for {
		_, err := r.NextRaw()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("after %d chunks: %v", count, err)
		}
		count++
	}
	if count == 0 {
		t.Fatal("no committed chunks before the limit")
	}
	if !r.Truncated || r.TruncationReason != "recording size limit reached" {
		t.Fatalf("truncated=%v reason=%q", r.Truncated, r.TruncationReason)
	}
}

func TestRecorderBatchOptionsCommitImmediately(t *testing.T) {
	path := filepath.Join(t.TempDir(), "batch.db")
	w, err := StartWithOptions(path, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"},
		Options{QueueSize: 4, BatchRows: 1, BatchInterval: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	v := 1.0
	if err := w.Append(Sample{Time: time.Unix(1, 0), Values: []*float64{&v}}); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, path)
	deadline := time.Now().Add(2 * time.Second)
	for {
		var n int
		err := db.QueryRow(`SELECT COUNT(*) FROM samples`).Scan(&n)
		if err == nil && n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("row was not committed with BatchRows=1 (err=%v)", err)
		}
		time.Sleep(time.Millisecond)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRecordingOptionsRejectInvalidValues(t *testing.T) {
	dir := t.TempDir()
	meta := Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"}
	for _, opts := range []Options{
		{QueueSize: 0},
		{QueueSize: 4, MaxBytes: -1},
		{QueueSize: 4, BatchRows: -1},
		{QueueSize: 4, BatchInterval: -1},
		{QueueSize: 4, Synchronous: "BOGUS"},
		{QueueSize: 4, LimitBehavior: LimitBehavior(99)},
	} {
		if _, err := StartWithOptions(filepath.Join(dir, "bad.db"), meta, opts); err == nil {
			t.Fatalf("accepted options %+v", opts)
		}
		if _, err := StartRawWithOptions(filepath.Join(dir, "bad-raw.db"), opts); err == nil {
			t.Fatalf("accepted raw options %+v", opts)
		}
	}
}

func TestRecorderLimitCompleteLeavesCleanSegment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "complete.db")
	w, err := StartWithOptions(path, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"},
		Options{QueueSize: 8, MaxBytes: 1, BatchRows: 1, BatchInterval: time.Millisecond, Synchronous: "NORMAL", LimitBehavior: LimitComplete})
	if err != nil {
		t.Fatal(err)
	}
	v := 1.0
	deadline := time.Now().Add(2 * time.Second)
	for {
		err = w.Append(Sample{Time: time.Unix(1, 0), Values: []*float64{&v}})
		if errors.Is(err, ErrSizeLimit) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("limit not reached")
		}
		time.Sleep(time.Millisecond)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	rows := 0
	for {
		_, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("after %d rows: %v", rows, err)
		}
		rows++
	}
	if rows == 0 {
		t.Fatal("no committed rows")
	}
	if r.Truncated {
		t.Fatalf("LimitComplete segment marked truncated: %q", r.TruncationReason)
	}
	if !strings.Contains(writerPragmas("NORMAL"), "synchronous(NORMAL)") || !strings.Contains(writerPragmas(""), "synchronous(FULL)") {
		t.Fatal("writer pragmas did not reflect the synchronous option")
	}
}
