package recording

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRoundTripReplayAndSelection(t *testing.T) {
	p := filepath.Join(t.TempDir(), "capture.sptrec")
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
	if r.Metadata.Channels[0] != m.Channels[0] || string(r.Metadata.Settings) != string(m.Settings) {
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
func TestIncompleteCorruptAndVersion(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "capture")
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
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{{"truncated", data[:len(data)-1], nil}, {"missing-footer", data[:len(data)/2], ErrIncomplete}} {
		t.Run(tc.name, func(t *testing.T) {
			q := filepath.Join(dir, tc.name)
			os.WriteFile(q, tc.data, 0600)
			r, e := Open(q)
			if e != nil {
				return
			}
			defer r.Close()
			for e == nil {
				_, e = r.Next()
			}
			if tc.want != nil && !errors.Is(e, tc.want) && !errors.Is(e, ErrCorrupt) {
				t.Fatal(e)
			}
			if e == io.EOF {
				t.Fatal("incomplete accepted")
			}
		})
	}
	q := filepath.Join(dir, "version")
	os.WriteFile(q, []byte("{\"type\":\"header\",\"version\":99,\"metadata\":{}}\n"), 0600)
	if _, err = Open(q); err == nil {
		t.Fatal("unknown version accepted")
	}
}
