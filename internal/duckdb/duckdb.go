// Package duckdb binds the DuckDB C API at runtime through purego.
//
// Nothing here needs cgo or a C compiler: duckdb.dll (or the platform
// equivalent) is opened with the OS loader when a recording starts. The
// binding only exposes the small surface the recorder needs plus a read-only
// query helper used by tests and diagnostics.
//
// The project pins DuckDB 1.4.5 (see docs/duckdb-storage.md). Symbols are
// resolved lazily at Open time, so a missing or incompatible library is a
// normal error the caller can fall back from, never a panic at process start.
package duckdb

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

// ErrUnavailable reports that the native DuckDB library could not be loaded.
var ErrUnavailable = errors.New("duckdb native library unavailable")

// EnvLibrary overrides the library path. When set, only that path is tried.
const EnvLibrary = "SERIALPORTTOOL_DUCKDB_DLL"

// LibraryName is the file name used next to the executable, in the working
// directory and in the OS loader search path.
func LibraryName() string {
	switch runtime.GOOS {
	case "windows":
		return "duckdb.dll"
	case "darwin":
		return "libduckdb.dylib"
	default:
		return "libduckdb.so"
	}
}

// Candidates lists where Load looks for the library, in order. An explicit
// EnvLibrary path replaces the list entirely.
func Candidates() []string {
	if p := strings.TrimSpace(os.Getenv(EnvLibrary)); p != "" {
		return []string{p}
	}
	var out []string
	if exe, err := os.Executable(); err == nil {
		out = append(out, filepath.Join(filepath.Dir(exe), LibraryName()))
	}
	if wd, err := os.Getwd(); err == nil {
		out = append(out, filepath.Join(wd, LibraryName()))
	}
	// Last resort: let the OS loader search its own path (PATH on Windows).
	out = append(out, LibraryName())
	return out
}

// Library owns one loaded native library and its resolved entry points.
type Library struct {
	handle uintptr
	path   string
	api    api
}

// Load finds and opens the library using Candidates.
func Load() (*Library, error) {
	candidates := Candidates()
	errs := make([]error, 0, len(candidates))
	for _, candidate := range candidates {
		if hasPathSeparator(candidate) {
			if _, err := os.Stat(candidate); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", candidate, err))
				continue
			}
		}
		lib, err := Open(candidate)
		if err == nil {
			return lib, nil
		}
		errs = append(errs, err)
	}
	return nil, fmt.Errorf("%w; tried %s: %w", ErrUnavailable, strings.Join(candidates, ", "), errors.Join(errs...))
}

func hasPathSeparator(p string) bool {
	return strings.ContainsAny(p, `/\`) || filepath.IsAbs(p) || strings.Contains(p, ":")
}

// Open loads exactly one library path and resolves all required symbols.
func Open(path string) (*Library, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("%w: empty library path", ErrUnavailable)
	}
	handle, err := openOSLibrary(path)
	if err != nil {
		return nil, fmt.Errorf("%w: load %s: %v", ErrUnavailable, path, err)
	}
	lib := &Library{handle: handle, path: path}
	if err := lib.bind(); err != nil {
		_ = closeOSLibrary(handle)
		return nil, err
	}
	return lib, nil
}

// Path returns the path this library was loaded from.
func (l *Library) Path() string { return l.path }

// Version returns the native library version string.
func (l *Library) Version() string { return l.api.libraryVersion() }

func (l *Library) bind() error {
	symbols := []struct {
		name string
		fn   any
	}{
		{"duckdb_open", &l.api.open},
		{"duckdb_close", &l.api.close},
		{"duckdb_connect", &l.api.connect},
		{"duckdb_disconnect", &l.api.disconnect},
		{"duckdb_query", &l.api.query},
		{"duckdb_destroy_result", &l.api.destroyResult},
		{"duckdb_result_error", &l.api.resultError},
		{"duckdb_appender_create", &l.api.appenderCreate},
		{"duckdb_appender_error", &l.api.appenderError},
		{"duckdb_appender_flush", &l.api.appenderFlush},
		{"duckdb_appender_close", &l.api.appenderClose},
		{"duckdb_appender_destroy", &l.api.appenderDestroy},
		{"duckdb_appender_end_row", &l.api.appenderEndRow},
		{"duckdb_append_double", &l.api.appendDouble},
		{"duckdb_append_int64", &l.api.appendInt64},
		{"duckdb_append_varchar", &l.api.appendVarchar},
		{"duckdb_append_null", &l.api.appendNull},
		{"duckdb_append_timestamp", &l.api.appendTimestamp},
		{"duckdb_library_version", &l.api.libraryVersion},
		{"duckdb_row_count", &l.api.rowCount},
		{"duckdb_column_count", &l.api.columnCount},
		{"duckdb_value_int64", &l.api.valueInt64},
		{"duckdb_value_double", &l.api.valueDouble},
		{"duckdb_value_varchar", &l.api.valueVarchar},
		{"duckdb_value_is_null", &l.api.valueIsNull},
		{"duckdb_free", &l.api.free},
	}
	for _, symbol := range symbols {
		addr, err := librarySymbol(l.handle, symbol.name)
		if err != nil {
			return fmt.Errorf("%w: %s in %s: %v", ErrUnavailable, symbol.name, l.path, err)
		}
		purego.RegisterFunc(symbol.fn, addr)
	}
	return nil
}

// Close unloads the library. It is safe to call more than once.
func (l *Library) Close() error {
	if l.handle == 0 {
		return nil
	}
	handle := l.handle
	l.handle = 0
	return closeOSLibrary(handle)
}

// result mirrors duckdb_result. idx_t is uint64; the deprecated column and
// error pointers are never dereferenced by this package.
type result struct {
	deprecatedColumnCount  uint64
	deprecatedRowCount     uint64
	deprecatedRowsChanged  uint64
	deprecatedColumns      uintptr
	deprecatedErrorMessage uintptr
	internalData           unsafe.Pointer
}

// api holds every resolved C entry point. Opaque DuckDB handles are uintptr:
// the C typedefs are pointers to single-field structs, which is ABI-identical
// to a pointer-sized integer.
type api struct {
	open            func(path string, out *uintptr) uint32
	close           func(db *uintptr)
	connect         func(db uintptr, out *uintptr) uint32
	disconnect      func(conn *uintptr)
	query           func(conn uintptr, sql string, out *result) uint32
	destroyResult   func(res *result)
	resultError     func(res *result) string
	appenderCreate  func(conn uintptr, schema *byte, table string, out *uintptr) uint32
	appenderError   func(app uintptr) string
	appenderFlush   func(app uintptr) uint32
	appenderClose   func(app uintptr) uint32
	appenderDestroy func(app *uintptr) uint32
	appenderEndRow  func(app uintptr) uint32
	appendDouble    func(app uintptr, value float64) uint32
	appendInt64     func(app uintptr, value int64) uint32
	appendVarchar   func(app uintptr, value string) uint32
	appendNull      func(app uintptr) uint32
	// duckdb_timestamp is exactly one int64, so the ABI passes it like int64.
	appendTimestamp func(app uintptr, micros int64) uint32
	libraryVersion  func() string
	rowCount        func(res *result) uint64
	columnCount     func(res *result) uint64
	valueInt64      func(res *result, col, row uint64) int64
	valueDouble     func(res *result, col, row uint64) float64
	valueVarchar    func(res *result, col, row uint64) *byte
	valueIsNull     func(res *result, col, row uint64) bool
	free            func(ptr unsafe.Pointer)
}

// DB is one DuckDB database file with a single connection. DuckDB connections
// are not safe for concurrent use; the recorder keeps one writer goroutine.
type DB struct {
	lib    *Library
	db     uintptr
	conn   uintptr
	closed bool
}

// OpenDatabase loads the library with Load and opens path as a database.
func OpenDatabase(path string) (*DB, error) {
	lib, err := Load()
	if err != nil {
		return nil, err
	}
	return OpenDatabaseWithLibrary(lib, path)
}

// OpenDatabaseWithLibrary opens path using an already loaded library. The DB
// takes ownership of lib and closes it in Close.
func OpenDatabaseWithLibrary(lib *Library, path string) (*DB, error) {
	if lib == nil || lib.handle == 0 {
		return nil, fmt.Errorf("%w: library is closed", ErrUnavailable)
	}
	db := &DB{lib: lib}
	if state := lib.api.open(path, &db.db); state != 0 {
		_ = lib.Close()
		return nil, fmt.Errorf("duckdb: open %s failed (state %d; the file may be locked or unwritable)", path, state)
	}
	if state := lib.api.connect(db.db, &db.conn); state != 0 {
		lib.api.close(&db.db)
		_ = lib.Close()
		return nil, fmt.Errorf("duckdb: connect to %s failed (state %d)", path, state)
	}
	return db, nil
}

// Exec runs a statement and discards any rows it produces.
func (db *DB) Exec(sql string) error {
	if db.closed {
		return errors.New("duckdb: database is closed")
	}
	var res result
	state := db.lib.api.query(db.conn, sql, &res)
	message := db.lib.api.resultError(&res)
	db.lib.api.destroyResult(&res)
	if state != 0 {
		if message == "" {
			message = fmt.Sprintf("state %d", state)
		}
		return fmt.Errorf("duckdb: query failed: %s", message)
	}
	return nil
}

// Query returns a materialized result. Callers must Close it.
func (db *DB) Query(sql string) (*Result, error) {
	if db.closed {
		return nil, errors.New("duckdb: database is closed")
	}
	res := &Result{lib: db.lib}
	state := db.lib.api.query(db.conn, sql, &res.res)
	if state != 0 {
		message := db.lib.api.resultError(&res.res)
		db.lib.api.destroyResult(&res.res)
		if message == "" {
			message = fmt.Sprintf("state %d", state)
		}
		return nil, fmt.Errorf("duckdb: query failed: %s", message)
	}
	return res, nil
}

// QueryInt64 is a convenience for single-value aggregate queries.
func (db *DB) QueryInt64(sql string) (int64, error) {
	res, err := db.Query(sql)
	if err != nil {
		return 0, err
	}
	defer res.Close()
	if res.RowCount() == 0 {
		return 0, errors.New("duckdb: query returned no rows")
	}
	return res.Int64(0, 0), nil
}

// NewAppender opens a bulk appender for table. Empty schema selects the
// default schema.
func (db *DB) NewAppender(table string) (*Appender, error) {
	if db.closed {
		return nil, errors.New("duckdb: database is closed")
	}
	var handle uintptr
	if state := db.lib.api.appenderCreate(db.conn, nil, table, &handle); state != 0 {
		return nil, fmt.Errorf("duckdb: cannot create appender for %s", table)
	}
	return &Appender{lib: db.lib, handle: handle}, nil
}

// Close closes the connection, the database and the native library.
func (db *DB) Close() error {
	if db.closed {
		return nil
	}
	db.closed = true
	if db.conn != 0 {
		db.lib.api.disconnect(&db.conn)
		db.conn = 0
	}
	if db.db != 0 {
		db.lib.api.close(&db.db)
		db.db = 0
	}
	return db.lib.Close()
}

// Result is a materialized DuckDB query result.
type Result struct {
	lib    *Library
	res    result
	closed bool
}

func (r *Result) RowCount() uint64 {
	if r.closed {
		return 0
	}
	return r.lib.api.rowCount(&r.res)
}

func (r *Result) ColumnCount() uint64 {
	if r.closed {
		return 0
	}
	return r.lib.api.columnCount(&r.res)
}

func (r *Result) Int64(col, row uint64) int64 {
	if r.closed {
		return 0
	}
	return r.lib.api.valueInt64(&r.res, col, row)
}

func (r *Result) Double(col, row uint64) float64 {
	if r.closed {
		return 0
	}
	return r.lib.api.valueDouble(&r.res, col, row)
}

func (r *Result) IsNull(col, row uint64) bool {
	if r.closed {
		return true
	}
	return r.lib.api.valueIsNull(&r.res, col, row)
}

// String returns a text value. DuckDB returns an owned C string, which is
// copied and then freed with duckdb_free.
func (r *Result) String(col, row uint64) string {
	if r.closed {
		return ""
	}
	ptr := r.lib.api.valueVarchar(&r.res, col, row)
	if ptr == nil {
		return ""
	}
	defer r.lib.api.free(unsafe.Pointer(ptr))
	return cString(ptr)
}

func (r *Result) Close() {
	if r.closed {
		return
	}
	r.closed = true
	r.lib.api.destroyResult(&r.res)
}

// Appender appends rows without SQL parsing. The first error is sticky: the
// appender is invalidated by DuckDB and every later call returns that error.
type Appender struct {
	lib    *Library
	handle uintptr
	err    error
	rows   uint64
}

// Rows is the number of completed rows.
func (a *Appender) Rows() uint64 { return a.rows }

// Err is the sticky error, if any.
func (a *Appender) Err() error { return a.err }

func (a *Appender) fail(what string, state uint32) error {
	if a.err != nil {
		return a.err
	}
	message := a.lib.api.appenderError(a.handle)
	if message == "" {
		message = fmt.Sprintf("state %d", state)
	}
	a.err = fmt.Errorf("duckdb appender %s: %s", what, message)
	return a.err
}

func (a *Appender) check(what string, state uint32) error {
	if state == 0 {
		return nil
	}
	return a.fail(what, state)
}

func (a *Appender) AppendDouble(value float64) error {
	if a.err != nil {
		return a.err
	}
	return a.check("append double", a.lib.api.appendDouble(a.handle, value))
}

func (a *Appender) AppendInt64(value int64) error {
	if a.err != nil {
		return a.err
	}
	return a.check("append int64", a.lib.api.appendInt64(a.handle, value))
}

func (a *Appender) AppendVarchar(value string) error {
	if a.err != nil {
		return a.err
	}
	return a.check("append varchar", a.lib.api.appendVarchar(a.handle, value))
}

func (a *Appender) AppendNull() error {
	if a.err != nil {
		return a.err
	}
	return a.check("append null", a.lib.api.appendNull(a.handle))
}

func (a *Appender) AppendTimestamp(t time.Time) error {
	if a.err != nil {
		return a.err
	}
	return a.check("append timestamp", a.lib.api.appendTimestamp(a.handle, t.UTC().UnixMicro()))
}

func (a *Appender) EndRow() error {
	if a.err != nil {
		return a.err
	}
	if err := a.check("end row", a.lib.api.appenderEndRow(a.handle)); err != nil {
		return err
	}
	a.rows++
	return nil
}

func (a *Appender) Flush() error {
	if a.err != nil {
		return a.err
	}
	return a.check("flush", a.lib.api.appenderFlush(a.handle))
}

// Close flushes and finalizes the appender, then frees it. It always destroys
// the native appender, even after an append error.
func (a *Appender) Close() error {
	if a.handle == 0 {
		return a.err
	}
	if a.err == nil {
		if state := a.lib.api.appenderFlush(a.handle); state != 0 {
			_ = a.fail("flush", state)
		}
		if state := a.lib.api.appenderClose(a.handle); state != 0 {
			_ = a.fail("close", state)
		}
	}
	if state := a.lib.api.appenderDestroy(&a.handle); state != 0 && a.err == nil {
		_ = a.fail("destroy", state)
	}
	a.handle = 0
	return a.err
}

func cString(ptr *byte) string {
	if ptr == nil {
		return ""
	}
	length := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(ptr), length)) != 0 {
		length++
	}
	return string(unsafe.Slice(ptr, length))
}
