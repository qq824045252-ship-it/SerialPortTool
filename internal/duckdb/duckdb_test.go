package duckdb

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenMissingLibraryIsUnavailable(t *testing.T) {
	_, err := Open(filepath.Join(t.TempDir(), "definitely-not-duckdb.dll"))
	if err == nil || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Open(missing) = %v, want ErrUnavailable", err)
	}
}

func TestCandidatesPreferExplicitLibrary(t *testing.T) {
	explicit := filepath.Join(t.TempDir(), "custom-duckdb.dll")
	t.Setenv(EnvLibrary, explicit)
	got := Candidates()
	if len(got) != 1 || got[0] != explicit {
		t.Fatalf("Candidates() = %q, want [%q]", got, explicit)
	}
}

// testLibrary loads the native library from EnvLibrary or the default search
// path, skipping when this machine has no DuckDB build.
func testLibrary(t *testing.T) *Library {
	t.Helper()
	lib, err := Load()
	if err != nil {
		t.Skipf("DuckDB native library not available: %v", err)
	}
	t.Cleanup(func() { _ = lib.Close() })
	return lib
}

func TestDatabaseAppenderAndQuery(t *testing.T) {
	lib := testLibrary(t)
	path := filepath.Join(t.TempDir(), "binding.duckdb")
	db, err := OpenDatabaseWithLibrary(lib, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if err = db.Exec(`CREATE TABLE samples (
		id BIGINT,
		sample_time TIMESTAMP,
		name VARCHAR,
		value DOUBLE,
		doc JSON
	)`); err != nil {
		t.Fatal(err)
	}
	app, err := db.NewAppender("samples")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 2, 3, 4, 5, 6, 7000, time.UTC)
	if err = app.AppendInt64(7); err != nil {
		t.Fatal(err)
	}
	if err = app.AppendTimestamp(at); err != nil {
		t.Fatal(err)
	}
	if err = app.AppendVarchar("温度"); err != nil {
		t.Fatal(err)
	}
	if err = app.AppendDouble(1.5); err != nil {
		t.Fatal(err)
	}
	if err = app.AppendVarchar(`{"sequence":7}`); err != nil {
		t.Fatal(err)
	}
	if err = app.EndRow(); err != nil {
		t.Fatal(err)
	}
	_ = app.AppendInt64(8)
	_ = app.AppendNull()
	_ = app.AppendNull()
	_ = app.AppendNull()
	_ = app.AppendNull()
	if err = app.EndRow(); err != nil {
		t.Fatal(err)
	}
	if app.Rows() != 2 {
		t.Fatalf("appender rows = %d, want 2", app.Rows())
	}
	if err = app.Close(); err != nil {
		t.Fatal(err)
	}

	count, err := db.QueryInt64(`SELECT count(*) FROM samples`)
	if err != nil || count != 2 {
		t.Fatalf("count = %d, %v", count, err)
	}
	res, err := db.Query(`SELECT id, sample_time, name, value, doc FROM samples ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	if res.RowCount() != 2 || res.ColumnCount() != 5 {
		t.Fatalf("shape = %dx%d", res.RowCount(), res.ColumnCount())
	}
	if res.Int64(0, 0) != 7 || res.String(2, 0) != "温度" || res.Double(3, 0) != 1.5 {
		t.Fatalf("first row = %d %q %f", res.Int64(0, 0), res.String(2, 0), res.Double(3, 0))
	}
	if res.String(4, 0) != `{"sequence":7}` {
		t.Fatalf("json value = %q", res.String(4, 0))
	}
	if res.IsNull(1, 0) || !res.IsNull(1, 1) || !res.IsNull(3, 1) {
		t.Fatal("NULL handling mismatch")
	}
	epoch, err := db.QueryInt64(`SELECT epoch_us(sample_time) FROM samples WHERE id = 7`)
	if err != nil || epoch != at.UnixMicro() {
		t.Fatalf("timestamp = %d, %v; want %d", epoch, err, at.UnixMicro())
	}
}

func TestQueryErrorKeepsDatabaseUsable(t *testing.T) {
	lib := testLibrary(t)
	db, err := OpenDatabaseWithLibrary(lib, filepath.Join(t.TempDir(), "errors.duckdb"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Exec(`SELECT * FROM does_not_exist`); err == nil {
		t.Fatal("expected query error")
	}
	var one int64
	if one, err = db.QueryInt64(`SELECT 1`); err != nil || one != 1 {
		t.Fatalf("database unusable after error: %d, %v", one, err)
	}
}

func TestEnvOverrideIsDocumented(t *testing.T) {
	if EnvLibrary != "SERIALPORTTOOL_DUCKDB_DLL" {
		t.Fatalf("EnvLibrary = %q", EnvLibrary)
	}
	if LibraryName() == "" {
		t.Fatal("empty library name")
	}
	if _, err := os.Stat(LibraryName()); err != nil {
		// No assertion: the message documents the default search.
		t.Logf("library not in working directory: %v", err)
	}
}
