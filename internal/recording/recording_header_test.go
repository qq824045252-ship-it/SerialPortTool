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

func TestHeaderIntegrityAndSelectedReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "recording")
	w, err := Start(path, Metadata{Channels: []Channel{{Name: "voltage", Unit: "V"}}, TimeBase: "host"}, 8)
	if err != nil {
		t.Fatal(err)
	}
	v := 3.0
	if err := w.Append(Sample{Time: time.Now(), Values: []*float64{&v}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(data, []byte(`"voltage"`), []byte(`"current"`), 1)
	if bytes.Equal(data, changed) {
		t.Fatal("header not changed")
	}
	if err := os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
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
	if _, err := r.Next(); !errors.Is(err, ErrSelectionEnd) || errors.Is(err, io.EOF) {
		t.Fatalf("selection returned %v", err)
	}
	if err := r.Select(0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Next(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("modified header accepted: %v", err)
	}
}
