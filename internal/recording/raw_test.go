package recording

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"
)

func TestRawRoundTripAndReplayControls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raw.db")
	w, err := StartRaw(path, 8)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(100, 123)
	chunks := []struct {
		data []byte
		gap  bool
		last byte
	}{
		{[]byte("abc"), false, 0},
		{[]byte("def"), true, 'x'},
		{[]byte{0x00, 0xff}, false, 0},
	}
	for i, c := range chunks {
		if err := w.AppendRaw(c.data, at.Add(time.Duration(i)*time.Second), c.gap, c.last); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if !r.IsRaw() {
		t.Fatal("raw recording not detected")
	}
	if len(r.Metadata.Channels) != 0 || r.Metadata.TimeBase == "" {
		t.Fatalf("metadata: %+v", r.Metadata)
	}
	if _, err := r.Next(); !errors.Is(err, ErrRawRecording) {
		t.Fatalf("Next on raw recording: %v", err)
	}
	for i, want := range chunks {
		got, err := r.NextRaw()
		if err != nil {
			t.Fatal(err)
		}
		if got.Index != uint64(i) || !got.Time.Equal(at.Add(time.Duration(i)*time.Second)) || got.Gap != want.gap || !bytes.Equal(got.Data, want.data) {
			t.Fatalf("chunk %d = %+v, want %+v", i, got, want)
		}
		if want.gap && got.Last != want.last {
			t.Fatalf("chunk %d last = %q, want %q", i, got.Last, want.last)
		}
	}
	if _, err := r.NextRaw(); err != io.EOF {
		t.Fatalf("end: %v", err)
	}
	if err := r.Select(1, 3); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"def", "\x00\xff"} {
		got, err := r.NextRaw()
		if err != nil || string(got.Data) != want {
			t.Fatalf("selection got %q err=%v, want %q", got.Data, err, want)
		}
	}
	if _, err := r.NextRaw(); !errors.Is(err, ErrSelectionEnd) {
		t.Fatalf("selection end: %v", err)
	}
	if err := r.Select(0, 0); err != nil {
		t.Fatal(err)
	}
	if err := r.Seek(2); err != nil {
		t.Fatal(err)
	}
	if got, err := r.NextRaw(); err != nil || got.Index != 2 {
		t.Fatalf("seek: %+v %v", got, err)
	}
	if _, err := r.NextRaw(); !errors.Is(err, io.EOF) {
		t.Fatalf("seek end: %v", err)
	}
	if err := r.Seek(4); !errors.Is(err, ErrSeekOutOfRange) {
		t.Fatalf("seek past end: %v", err)
	}
}

func TestRawTruncatedIncompleteAndCorrupt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "raw.db")
	w, err := StartRaw(path, 4)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.AppendRaw([]byte("x"), time.Unix(1, 0), false, 0); err != nil {
		t.Fatal(err)
	}
	w.MarkTruncated("tail discarded")
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.NextRaw(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.NextRaw(); !errors.Is(err, io.EOF) {
		t.Fatalf("truncated end: %v", err)
	}
	if !r.Truncated || r.TruncationReason != "tail discarded" {
		t.Fatalf("truncated=%v reason=%q", r.Truncated, r.TruncationReason)
	}
	r.Close()

	abortPath := filepath.Join(dir, "abort.db")
	w, err = StartRaw(abortPath, 4)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.AppendRaw([]byte("y"), time.Unix(1, 0), false, 0); err != nil {
		t.Fatal(err)
	}
	abortErr := errors.New("test abort")
	if err := w.Abort(abortErr); !errors.Is(err, abortErr) {
		t.Fatalf("Abort = %v, want %v", err, abortErr)
	}
	r, err = Open(abortPath)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.NextRaw(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.NextRaw(); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("aborted end: %v", err)
	}

	corruptPath := filepath.Join(dir, "corrupt.db")
	_ = corruptPath
	// Reuse the truncated database and remove its only chunk to simulate a
	// missing row in a session that claims to be complete.
	db := openTestDB(t, path)
	if _, err := db.Exec(`UPDATE sessions SET status = 'complete', truncated = 0 WHERE session_id = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM raw_chunks WHERE chunk_index = 0`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	r2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Close()
	if _, err := r2.NextRaw(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("missing chunk: %v", err)
	}
	_ = corruptPath
}

// TestRawRecorderHighRateRoundTrip models one second of 4 Mbaud traffic: 100
// chunks of 4 KiB (about 400 KB/s), which is the upper bound the raw recorder
// is expected to keep up with.
func TestRawRecorderHighRateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "high-rate.db")
	w, err := StartRaw(path, 1024)
	if err != nil {
		t.Fatal(err)
	}
	const (
		chunks     = 100
		chunkBytes = 4096
	)
	at := time.Unix(100, 0)
	want := make([]byte, 0, chunks*chunkBytes)
	chunk := make([]byte, chunkBytes)
	for i := 0; i < chunks; i++ {
		for j := range chunk {
			chunk[j] = byte(i + j)
		}
		if err := w.AppendRaw(chunk, at.Add(time.Duration(i)*10*time.Millisecond), false, 0); err != nil {
			t.Fatal(err)
		}
		want = append(want, chunk...)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if !r.IsRaw() {
		t.Fatal("high-rate recording is not raw")
	}
	var got []byte
	for i := 0; i < chunks; i++ {
		c, err := r.NextRaw()
		if err != nil {
			t.Fatalf("chunk %d: %v", i, err)
		}
		if c.Index != uint64(i) || len(c.Data) != chunkBytes {
			t.Fatalf("chunk %d: index=%d len=%d", i, c.Index, len(c.Data))
		}
		got = append(got, c.Data...)
	}
	if _, err := r.NextRaw(); !errors.Is(err, io.EOF) {
		t.Fatalf("end: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("high-rate raw round trip changed bytes")
	}
}
