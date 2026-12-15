package recording

import (
	"errors"
	"io/fs"
	"os"

	"github.com/servi/SerialPortTool/internal/duckdb"
)

// DuckDBStats summarizes the mirror beside one recording. It answers the
// practical question "did anything actually reach DuckDB?", which file size and
// the existence of the .duckdb file cannot: an empty schema is created before
// the first sample is appended.
type DuckDBStats struct {
	Path     string
	Exists   bool
	Sessions int64 // rows in sessions
	Samples  int64 // rows actually present in samples
	Declared int64 // sum of sessions.sample_count
	Status   string
}

// InspectDuckDB opens path and counts its rows. A missing file is not an error:
// Exists stays false so the UI can explain that the JSONL recording is still
// intact and only the optional mirror is absent. Any other failure (missing
// native library, locked file, foreign schema) is returned.
func InspectDuckDB(path string) (DuckDBStats, error) {
	stats := DuckDBStats{Path: path}
	if path == "" {
		return stats, errors.New("duckdb path is empty")
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return stats, nil
		}
		return stats, err
	}
	stats.Exists = true
	lib, err := loadDuckDBLibrary()
	if err != nil {
		return stats, err
	}
	db, err := duckdb.OpenDatabaseWithLibrary(lib, path)
	if err != nil {
		return stats, err
	}
	defer db.Close()

	if stats.Sessions, err = db.QueryInt64("SELECT count(*) FROM sessions"); err != nil {
		return stats, err
	}
	if stats.Samples, err = db.QueryInt64("SELECT count(*) FROM samples"); err != nil {
		return stats, err
	}
	// sum() over BIGINT is HUGEINT in DuckDB, so cast before the int64 reader.
	if stats.Declared, err = db.QueryInt64("SELECT CAST(coalesce(sum(sample_count), 0) AS BIGINT) FROM sessions"); err != nil {
		return stats, err
	}
	res, err := db.Query("SELECT status FROM sessions ORDER BY started_at DESC LIMIT 1")
	if err != nil {
		return stats, err
	}
	defer res.Close()
	if res.RowCount() > 0 {
		stats.Status = res.String(0, 0)
	}
	return stats, nil
}
