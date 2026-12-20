package recording

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"
)

type exportParquetRow struct {
	SampleIndex   int64    `parquet:"sample_index"`
	SampleTimeNs  int64    `parquet:"sample_time_ns"`
	SampleTimeUtc string   `parquet:"sample_time_utc"`
	Gap           *string  `parquet:"gap,optional"`
	Device        *string  `parquet:"device,optional"`
	A             *float64 `parquet:"a,optional"`
	B             *float64 `parquet:"b,optional"`
}

func TestExportParquet(t *testing.T) {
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
	outPath := filepath.Join(t.TempDir(), "out.parquet")
	var buf bytes.Buffer
	if err := ExportParquet(path, &buf); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outPath, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := parquet.ReadFile[exportParquetRow](outPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0].SampleIndex != 0 || rows[0].SampleTimeNs != at.UnixNano() || rows[0].SampleTimeUtc != "2026-01-02T03:04:05.123456789Z" || rows[0].Gap != nil || rows[0].Device != nil {
		t.Fatalf("first row = %+v", rows[0])
	}
	if rows[0].A == nil || *rows[0].A != 1.5 || rows[0].B != nil {
		t.Fatalf("first values = %+v", rows[0])
	}
	if rows[1].SampleIndex != 1 || rows[1].Gap == nil || *rows[1].Gap != "loss" || rows[1].Device == nil || *rows[1].Device != `{"seq":2}` {
		t.Fatalf("second row = %+v", rows[1])
	}
	if rows[1].A != nil || rows[1].B == nil || *rows[1].B != -2 {
		t.Fatalf("second values = %+v", rows[1])
	}
}

func TestExportParquetRejectsRawAndReportsIncomplete(t *testing.T) {
	dir := t.TempDir()
	rawPath := filepath.Join(dir, "raw.db")
	rw, err := StartRaw(rawPath, 4)
	if err != nil {
		t.Fatal(err)
	}
	if err := rw.AppendRaw([]byte("x"), time.Unix(1, 0), false, 0); err != nil {
		t.Fatal(err)
	}
	if err := rw.Close(); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := ExportParquet(rawPath, &buf); !errors.Is(err, ErrRawRecording) || buf.Len() != 0 {
		t.Fatalf("parquet export of raw recording: err=%v bytes=%d", err, buf.Len())
	}

	path := filepath.Join(dir, "incomplete.db")
	w, err := Start(path, Metadata{Channels: []Channel{{Name: "a"}}, TimeBase: "host"}, 4)
	if err != nil {
		t.Fatal(err)
	}
	v := 1.0
	if err := w.Append(Sample{Time: time.Unix(1, 0), Values: []*float64{&v}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Abort(errors.New("test abort")); err == nil {
		t.Fatal("abort returned nil")
	}
	buf.Reset()
	if err := ExportParquet(path, &buf); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("incomplete parquet export err = %v, want ErrIncomplete", err)
	}
	if buf.Len() == 0 {
		t.Fatal("incomplete parquet export wrote nothing")
	}
	// The written prefix must still be a valid parquet file with the committed row.
	file, err := parquet.OpenFile(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if file.NumRows() != 1 {
		t.Fatalf("partial parquet rows = %d, want 1", file.NumRows())
	}
}
