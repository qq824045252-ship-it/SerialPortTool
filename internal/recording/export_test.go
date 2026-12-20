package recording

import (
	"bytes"
	"encoding/csv"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExportTelemetryCSV(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.db")
	w, err := Start(path, Metadata{Channels: []Channel{{Name: "a"}, {Name: "b"}}, TimeBase: "host"}, 16)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	one, two := 1.5, -2.0
	samples := []Sample{
		{Time: at, Values: []*float64{&one, nil}},
		{Time: at.Add(time.Second), Values: []*float64{nil, &two}, Gap: "loss", Device: []byte(`{"seq":2}`)},
	}
	for _, s := range samples {
		if err := w.Append(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := ExportCSV(path, &buf); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&buf).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want header + 2 samples: %v", len(rows), rows)
	}
	wantHeader := []string{"sample_index", "sample_time_ns", "sample_time_utc", "gap", "device", "a", "b"}
	if strings.Join(rows[0], ",") != strings.Join(wantHeader, ",") {
		t.Fatalf("header = %v, want %v", rows[0], wantHeader)
	}
	if rows[1][0] != "0" || rows[1][1] != "1767323045123456789" || rows[1][2] != "2026-01-02T03:04:05.123456789Z" || rows[1][3] != "" || rows[1][4] != "" || rows[1][5] != "1.5" || rows[1][6] != "" {
		t.Fatalf("first row = %v", rows[1])
	}
	if rows[2][0] != "1" || rows[2][3] != "loss" || rows[2][4] != `{"seq":2}` || rows[2][5] != "" || rows[2][6] != "-2" {
		t.Fatalf("second row = %v", rows[2])
	}
}

func TestExportRawBin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raw.db")
	w, err := StartRaw(path, 8)
	if err != nil {
		t.Fatal(err)
	}
	chunks := [][]byte{{0x01, 0x02}, {0xff}, []byte("tail")}
	at := time.Unix(100, 0)
	for i, c := range chunks {
		if err := w.AppendRaw(c, at.Add(time.Duration(i)*time.Millisecond), i == 1, 'x'); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := ExportRaw(path, &buf); err != nil {
		t.Fatal(err)
	}
	want := []byte{0x01, 0x02, 0xff, 't', 'a', 'i', 'l'}
	if !bytes.Equal(buf.Bytes(), want) {
		t.Fatalf("raw export = % x, want % x", buf.Bytes(), want)
	}
}

func TestExportRejectsWrongModeAndReportsIncomplete(t *testing.T) {
	dir := t.TempDir()
	rawPath := filepath.Join(dir, "raw.db")
	w, err := StartRaw(rawPath, 4)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.AppendRaw([]byte("abc"), time.Unix(1, 0), false, 0); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := ExportCSV(rawPath, &buf); !errors.Is(err, ErrRawRecording) || buf.Len() != 0 {
		t.Fatalf("CSV on raw recording: err=%v bytes=%d", err, buf.Len())
	}

	telemetryPath := filepath.Join(dir, "telemetry.db")
	tw, err := Start(telemetryPath, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"}, 4)
	if err != nil {
		t.Fatal(err)
	}
	v := 1.0
	if err := tw.Append(Sample{Time: time.Unix(1, 0), Values: []*float64{&v}}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	if err := ExportRaw(telemetryPath, &buf); !errors.Is(err, ErrTelemetryRecording) || buf.Len() != 0 {
		t.Fatalf("raw export on telemetry recording: err=%v bytes=%d", err, buf.Len())
	}

	incompletePath := filepath.Join(dir, "incomplete.db")
	iw, err := Start(incompletePath, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"}, 4)
	if err != nil {
		t.Fatal(err)
	}
	if err := iw.Append(Sample{Time: time.Unix(1, 0), Values: []*float64{&v}}); err != nil {
		t.Fatal(err)
	}
	if err := iw.Abort(errors.New("test abort")); err == nil {
		t.Fatal("abort returned nil")
	}
	buf.Reset()
	if err := ExportCSV(incompletePath, &buf); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("incomplete export err = %v, want ErrIncomplete", err)
	}
	if !strings.Contains(buf.String(), "sample_index") || !strings.Contains(buf.String(), "\n0,") {
		t.Fatalf("committed row missing from incomplete export: %q", buf.String())
	}
}
