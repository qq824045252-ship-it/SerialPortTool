package recording

import (
	"path/filepath"
	"testing"
	"time"
)

func TestInspectDuckDBMissingFileIsNotAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture.duckdb")
	stats, err := InspectDuckDB(path)
	if err != nil {
		t.Fatalf("missing file: %v", err)
	}
	if stats.Exists || stats.Samples != 0 || stats.Sessions != 0 {
		t.Fatalf("unexpected stats for missing file: %+v", stats)
	}
}

func TestInspectDuckDBReportsSampleRows(t *testing.T) {
	requireDuckDB(t)
	path := filepath.Join(t.TempDir(), "capture.duckdb")
	meta := Metadata{
		Channels: []Channel{{Name: "a"}, {Name: "b"}},
		TimeBase: "host receive time",
	}
	sink := startDuckDBForTest(t, path, meta)
	for i := 0; i < 2; i++ {
		value := float64(i) + 0.5
		sample := Sample{Time: time.Unix(100+int64(i), 0).UTC(), Values: []*float64{&value, nil}}
		if err := sink.Append(uint64(i), sample); err != nil {
			t.Fatal(err)
		}
	}
	if err := sink.Close(DuckDBSummary{}); err != nil {
		t.Fatal(err)
	}

	stats, err := InspectDuckDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if !stats.Exists || stats.Sessions != 1 || stats.Samples != 2 || stats.Declared != 2 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if stats.Status != "complete" {
		t.Fatalf("status = %q, want complete", stats.Status)
	}
}

// An empty mirror is still a valid file: the schema and session row exist, but
// no sample row was ever appended. The UI must not call that "有数据".
func TestInspectDuckDBDistinguishesEmptyMirror(t *testing.T) {
	requireDuckDB(t)
	path := filepath.Join(t.TempDir(), "capture.duckdb")
	meta := Metadata{Channels: []Channel{{Name: "a"}}, TimeBase: "host receive time"}
	sink := startDuckDBForTest(t, path, meta)
	if err := sink.Close(DuckDBSummary{}); err != nil {
		t.Fatal(err)
	}
	stats, err := InspectDuckDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if !stats.Exists || stats.Sessions != 1 || stats.Samples != 0 || stats.Declared != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}
