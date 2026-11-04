package recording

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestChecksumDetectsChangedSample(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture")
	w, err := Start(path, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"}, 4)
	if err != nil {
		t.Fatal(err)
	}
	value := 123.0
	if err = w.Append(Sample{Time: time.Now(), Values: []*float64{&value}}); err != nil {
		t.Fatal(err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(data, []byte(`123`), []byte(`124`), 1)
	if bytes.Equal(data, changed) {
		t.Fatal("sample value not found")
	}
	if err = os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err = r.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Next(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("expected corruption, got %v", err)
	}
}

func TestLargeStream(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture")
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
