package recording

import (
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/liustack/sqlite"
)

func openTestDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sqlite.Open(recordingDSN(path, readerPragmas))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestReadOnlyReplayFallsBackWithoutWAL(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX file permissions are required for this test")
	}
	path := filepath.Join(t.TempDir(), "capture.db")
	w, err := Start(path, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"}, 8)
	if err != nil {
		t.Fatal(err)
	}
	v := 7.0
	if err := w.Append(Sample{Time: time.Unix(1, 0), Values: []*float64{&v}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if walNeedsRecovery(path) {
		t.Fatal("clean close left a WAL that needs recovery")
	}
	if err := os.Chmod(path, 0444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0600) })
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s, err := r.Next()
	if err != nil || s.Values[0] == nil || *s.Values[0] != v {
		t.Fatalf("sample=%+v err=%v", s, err)
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("end: %v", err)
	}
}

func TestRoundTripReplayAndSelection(t *testing.T) {
	p := filepath.Join(t.TempDir(), "capture.db")
	m := Metadata{Channels: []Channel{{Name: "voltage", Unit: "V"}}, TimeBase: "host", Settings: []byte(`{"rate":100}`), Device: []byte(`{"serial":"abc"}`)}
	w, err := Start(p, m, 64)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 20; i++ {
		v := float64(i)
		s := Sample{Time: at.Add(time.Duration(i) * time.Millisecond), Values: []*float64{&v}}
		if i == 7 {
			s.Gap = "unknown loss"
			s.Values[0] = nil
		}
		if err = w.Append(s); err != nil {
			t.Fatal(err)
		}
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.Metadata.Channels[0] != m.Channels[0] || string(r.Metadata.Settings) != string(m.Settings) || string(r.Metadata.Device) != string(m.Device) {
		t.Fatal(r.Metadata)
	}
	for i := 0; i < 20; i++ {
		s, e := r.Next()
		if e != nil {
			t.Fatal(e)
		}
		if !s.Time.Equal(at.Add(time.Duration(i) * time.Millisecond)) {
			t.Fatal(s)
		}
		if i == 7 {
			if s.Gap == "" || s.Values[0] != nil {
				t.Fatal(s)
			}
		} else if *s.Values[0] != float64(i) {
			t.Fatal(s)
		}
	}
	if _, err = r.Next(); err != io.EOF {
		t.Fatal(err)
	}
	if r.Truncated || r.TruncationReason != "" {
		t.Fatalf("unexpected truncation: Truncated = %t, TruncationReason = %q", r.Truncated, r.TruncationReason)
	}
	if err = r.Select(7, 9); err != nil {
		t.Fatal(err)
	}
	r.Pause(true)
	if _, err = r.Next(); err != ErrPaused {
		t.Fatal(err)
	}
	r.Pause(false)
	s, err := r.Next()
	if err != nil || s.Gap == "" {
		t.Fatal(s, err)
	}
	if _, err = r.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Next(); err != ErrSelectionEnd {
		t.Fatal(err)
	}
	if err = r.Seek(8); err != nil {
		t.Fatal(err)
	}
	s, err = r.Next()
	if err != nil || *s.Values[0] != 8 {
		t.Fatal(s, err)
	}
}

func TestRecorderAddChannelsExtendsSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "growth.db")
	w, err := Start(path, Metadata{Channels: []Channel{{Name: "a"}}, TimeBase: "host"}, 16)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(100, 0)
	one := 1.0
	if err := w.Append(Sample{Time: at, Values: []*float64{&one}}); err != nil {
		t.Fatal(err)
	}
	if err := w.AddChannels([]Channel{{Name: "b", Unit: "V"}}); err != nil {
		t.Fatal(err)
	}
	two, three := 2.0, 3.0
	if err := w.Append(Sample{Time: at.Add(time.Second), Values: []*float64{&two, &three}}); err != nil {
		t.Fatal(err)
	}
	if err := w.AddChannels([]Channel{{Name: "c"}}); err != nil {
		t.Fatal(err)
	}
	four := 4.0
	if err := w.Append(Sample{Time: at.Add(2 * time.Second), Values: []*float64{&four, nil, nil}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	wantChannels := []Channel{{Name: "a"}, {Name: "b", Unit: "V"}, {Name: "c"}}
	if len(r.Metadata.Channels) != len(wantChannels) {
		t.Fatalf("channels: %+v", r.Metadata.Channels)
	}
	for i, want := range wantChannels {
		if r.Metadata.Channels[i] != want {
			t.Fatalf("channel %d = %+v, want %+v", i, r.Metadata.Channels[i], want)
		}
	}
	want := [][]*float64{
		{&one, nil, nil},
		{&two, &three, nil},
		{&four, nil, nil},
	}
	for i, row := range want {
		s, err := r.Next()
		if err != nil {
			t.Fatalf("sample %d: %v", i, err)
		}
		if len(s.Values) != len(row) {
			t.Fatalf("sample %d values: %+v", i, s.Values)
		}
		for ch, expected := range row {
			got := s.Values[ch]
			if expected == nil {
				if got != nil {
					t.Fatalf("sample %d channel %d = %v, want nil", i, ch, *got)
				}
			} else if got == nil || *got != *expected {
				t.Fatalf("sample %d channel %d = %v, want %v", i, ch, got, *expected)
			}
		}
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("end: %v", err)
	}
	if r.Truncated {
		t.Fatalf("unexpected truncation: %q", r.TruncationReason)
	}
}

func TestRecorderAddChannelsValidates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad-schema.db")
	w, err := Start(path, Metadata{Channels: []Channel{{Name: "a"}}, TimeBase: "host"}, 4)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.AddChannels([]Channel{{Name: ""}}); err == nil {
		t.Fatal("empty channel accepted")
	}
	tooMany := make([]Channel, MaxChannels+1)
	for i := range tooMany {
		tooMany[i].Name = "x"
	}
	if err := w.AddChannels(tooMany); err == nil {
		t.Fatal("too many channels accepted")
	}
	if err := w.AddChannels([]Channel{{Name: "a"}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err == nil || !strings.Contains(err.Error(), "duplicate channel") {
		t.Fatalf("duplicate channel error: %v", err)
	}
}

func TestRoundTripTruncatedRecording(t *testing.T) {
	p := filepath.Join(t.TempDir(), "capture.db")
	w, err := Start(p, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	v := 1.0
	if err = w.Append(Sample{Time: at, Values: []*float64{&v}}); err != nil {
		t.Fatal(err)
	}
	w.MarkTruncated("partial line discarded")
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}

	r, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s, err := r.Next()
	if err != nil {
		t.Fatal(err)
	}
	if !s.Time.Equal(at) || len(s.Values) != 1 || s.Values[0] == nil || *s.Values[0] != v {
		t.Fatalf("unexpected sample: %+v", s)
	}
	if _, err = r.Next(); err != io.EOF {
		t.Fatalf("Next() error = %v, want io.EOF", err)
	}
	if !r.Truncated || r.TruncationReason != "partial line discarded" {
		t.Fatalf("unexpected truncation: Truncated = %t, TruncationReason = %q", r.Truncated, r.TruncationReason)
	}
}

func TestIncompleteCorruptAndVersion(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "capture.db")
	w, err := Start(p, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	v := 1.0
	if err = w.Append(Sample{Time: time.Now(), Values: []*float64{&v}}); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}

	t.Run("crashed status is incomplete", func(t *testing.T) {
		q := filepath.Join(dir, "crashed.db")
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(q, data, 0600); err != nil {
			t.Fatal(err)
		}
		db := openTestDB(t, q)
		if _, err := db.Exec(`UPDATE sessions SET status = 'recording', finished_at = NULL WHERE session_id = 1`); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()
		r, err := Open(q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		if _, err := r.Next(); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Next(); !errors.Is(err, ErrIncomplete) || errors.Is(err, io.EOF) {
			t.Fatalf("expected ErrIncomplete, got %v", err)
		}
	})

	t.Run("declared count mismatch is corrupt", func(t *testing.T) {
		q := filepath.Join(dir, "count.db")
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(q, data, 0600); err != nil {
			t.Fatal(err)
		}
		db := openTestDB(t, q)
		if _, err := db.Exec(`UPDATE sessions SET sample_count = 2 WHERE session_id = 1`); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()
		r, err := Open(q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		if _, err := r.Next(); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Next(); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("expected ErrCorrupt, got %v", err)
		}
	})

	t.Run("unknown version", func(t *testing.T) {
		q := filepath.Join(dir, "version.db")
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(q, data, 0600); err != nil {
			t.Fatal(err)
		}
		db := openTestDB(t, q)
		if _, err := db.Exec(`UPDATE sessions SET format_version = 99 WHERE session_id = 1`); err != nil {
			t.Fatal(err)
		}
		_ = db.Close()
		if _, err := Open(q); err == nil || !strings.Contains(err.Error(), "unsupported recording version") {
			t.Fatalf("unknown version accepted: %v", err)
		}
	})

	t.Run("not a database", func(t *testing.T) {
		q := filepath.Join(dir, "garbage.db")
		if err := os.WriteFile(q, []byte("not a sqlite database"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(q); err == nil {
			t.Fatal("garbage file accepted")
		}
	})

	t.Run("missing file", func(t *testing.T) {
		if _, err := Open(filepath.Join(dir, "missing.db")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("missing file error = %v", err)
		}
	})
}
