package recording

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestWALStaysBoundedAndCheckpointsOnClose writes 8 MiB of raw chunks and
// checks two operational guarantees: SQLite's auto-checkpoint keeps the WAL
// well below the total data size while recording, and Close checkpoints and
// removes the WAL so the recording is one self-contained file.
func TestWALStaysBoundedAndCheckpointsOnClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.db")
	w, err := StartRawWithOptions(path, Options{QueueSize: 2048})
	if err != nil {
		t.Fatal(err)
	}
	const chunks = 1024
	const chunkBytes = 8192 // 8 MiB total
	chunk := make([]byte, chunkBytes)
	at := time.Unix(1700000000, 0)
	for i := 0; i < chunks; i++ {
		if err := w.AppendRaw(chunk, at.Add(time.Duration(i)*time.Millisecond), false, 0); err != nil {
			t.Fatal(err)
		}
	}
	// Wait for the writer to drain and commit without opening a concurrent
	// read connection: a polling reader can hold a read mark while a commit's
	// PASSIVE auto-checkpoint runs, preventing the WAL reset this test checks.
	// The WAL changing size is the only activity signal needed here; the full
	// replay below verifies every chunk was committed.
	deadline := time.Now().Add(30 * time.Second)
	lastSize := int64(-1)
	stableSince := time.Now()
	for {
		walSize := int64(0)
		if info, err := os.Stat(path + "-wal"); err == nil {
			walSize = info.Size()
		}
		now := time.Now()
		if walSize != lastSize {
			lastSize = walSize
			stableSince = now
		}
		if len(w.queue) == 0 && walSize > 0 && now.Sub(stableSince) >= time.Second {
			break
		}
		if now.After(deadline) {
			t.Fatalf("recording writer did not settle (queue=%d wal=%d)", len(w.queue), walSize)
		}
		time.Sleep(20 * time.Millisecond)
	}
	walSize := lastSize
	if walSize >= chunks*chunkBytes {
		t.Fatalf("WAL grew to %d bytes for %d bytes of data; auto-checkpoint did not run", walSize, chunks*chunkBytes)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path + "-wal"); err == nil && info.Size() != 0 {
		t.Fatalf("WAL left %d bytes after Close", info.Size())
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	gotChunks, gotBytes := 0, 0
	for {
		chunk, err := r.NextRaw()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("after %d chunks: %v", gotChunks, err)
		}
		gotChunks++
		gotBytes += len(chunk.Data)
	}
	if gotChunks != chunks || gotBytes != chunks*chunkBytes {
		t.Fatalf("replayed %d chunks / %d bytes, want %d / %d", gotChunks, gotBytes, chunks, chunks*chunkBytes)
	}
}
