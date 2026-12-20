package recording

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"
)

func TestReplayControlBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.db")
	w, err := Start(path, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"}, 8)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		v := float64(i)
		if err := w.Append(Sample{Time: time.Unix(int64(i+1), 0), Values: []*float64{&v}}); err != nil {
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
	if err := r.Select(1, 3); err != nil {
		t.Fatal(err)
	}
	r.Pause(true)
	for i := 0; i < 2; i++ {
		if _, err := r.Next(); !errors.Is(err, ErrPaused) {
			t.Fatalf("paused: %v", err)
		}
	}
	if err := r.Seek(0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); !errors.Is(err, ErrPaused) {
		t.Fatalf("seek changed pause: %v", err)
	}
	r.Pause(false)
	for _, want := range []float64{1, 2} {
		s, err := r.Next()
		if err != nil || len(s.Values) != 1 || s.Values[0] == nil || *s.Values[0] != want {
			t.Fatalf("want %v: sample=%+v err=%v", want, s, err)
		}
	}
	if _, err := r.Next(); !errors.Is(err, ErrSelectionEnd) {
		t.Fatalf("selection end: %v", err)
	}
	if err := r.Select(2, 1); err == nil {
		t.Fatal("invalid selection accepted")
	}
	if err := r.Select(2, 0); err != nil {
		t.Fatal(err)
	}
	if err := r.Seek(3); err != nil {
		t.Fatal(err)
	}
	s, err := r.Next()
	if err != nil || *s.Values[0] != 3 {
		t.Fatalf("seek: sample=%+v err=%v", s, err)
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("verified end: %v", err)
	}
	if err := r.Seek(5); !errors.Is(err, ErrSeekOutOfRange) {
		t.Fatalf("seek past end: %v", err)
	}
	if err := r.Seek(4); err != nil {
		t.Fatalf("seek to end: %v", err)
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("seek to verified end: %v", err)
	}
	if err := r.Select(5, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); !errors.Is(err, ErrSeekOutOfRange) {
		t.Fatalf("selection past end: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.SeekContext(ctx, 3); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled seek: %v", err)
	}
	if _, err := r.NextContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled selection: %v", err)
	}
}

func TestReplaySelectionDoesNotVerifyUnreadTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.db")
	w, err := Start(path, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"}, 4)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []float64{111, 222} {
		v := value
		if err := w.Append(Sample{Time: time.Unix(1, 0), Values: []*float64{&v}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	// The declared sample count no longer matches the rows: a bounded selection
	// must end at its own boundary without checking the tail; only a full read
	// reaches the summary check.
	db := openTestDB(t, path)
	if _, err := db.Exec(`UPDATE sessions SET sample_count = 99 WHERE session_id = 1`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Select(0, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); !errors.Is(err, ErrSelectionEnd) {
		t.Fatalf("selection falsely verified: %v", err)
	}
	if err := r.Select(0, 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := r.Next(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Next(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("expected corrupt summary: %v", err)
	}
}
