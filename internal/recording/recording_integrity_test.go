package recording

import (
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/liustack/sqlite"
)

// The writer commits every batchRows samples without waiting for Close, so a
// reader can already see that batch while the recording is still running.
func TestCommittedBatchIsVisibleBeforeClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.db")
	w, err := Start(path, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"}, 256)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	at := time.Now()
	for i := 0; i < batchRows; i++ {
		v := float64(i)
		if err := w.Append(Sample{Time: at, Values: []*float64{&v}}); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sqlite.Open(recordingDSN(path, readerPragmas))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM samples`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n >= batchRows {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("committed rows = %d, want %d before Close", n, batchRows)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestMissingRowIsCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.db")
	w, err := Start(path, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"}, 4)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		value := float64(i)
		if err = w.Append(Sample{Time: time.Now(), Values: []*float64{&value}}); err != nil {
			t.Fatal(err)
		}
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, path)
	if _, err := db.Exec(`DELETE FROM samples WHERE sample_index = 1`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err = r.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Next(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("expected ErrCorrupt for a missing row, got %v", err)
	}
}

func TestLargeStream(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.db")
	w, err := Start(path, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"}, 65536)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	v := 42.0
	for i := 0; i < 20000; i++ {
		if err = w.Append(Sample{Time: at.Add(time.Duration(i)), Values: []*float64{&v}}); err != nil {
			t.Fatal(err)
		}
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err = r.Seek(19999); err != nil {
		t.Fatal(err)
	}
	s, err := r.Next()
	if err != nil || !s.Time.Equal(at.Add(19999)) {
		t.Fatal(s, err)
	}
	if _, err = r.Next(); err != io.EOF {
		t.Fatal(err)
	}
}
