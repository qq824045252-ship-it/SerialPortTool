# DuckDB recording mirror (purego, no cgo)

Recordings are still JSONL first: the `.jsonl` file is the integrity record
(header, checksum, footer) and the only replay source. Alongside it the app
writes a derived DuckDB database so the same samples can be queried with SQL.

```
capture.jsonl          source of truth: replay, checksum, truncation flags
capture.duckdb         mirror: sessions / channels / samples (wide, ch1..chN)
```

Both files are produced per recording, with no CLI step and no import queue.

## Why this shape

| Decision | Reason |
|---|---|
| `purego` + OS loader, not cgo | the project builds with `CGO_ENABLED=0` and has no C compiler. `go-duckdb` was rejected: it needs cgo. |
| DuckDB **1.4.5** C API | the binding is written against the pinned 1.4.5 header/DLL. Other versions may work; they are not tested. |
| JSONL remains the WAL and fallback | DuckDB is allowed to fail (missing DLL, locked file, disk error) without losing samples. |
| Same base name, `.duckdb` | `capture.jsonl` -> `capture.duckdb`, so the two files travel together. |
| Wide `samples` table | columns `ch1..chN` match the appender model and avoid a per-value row explosion. |
| Dedicated writer goroutine | appender work never runs on the UI thread and never blocks the JSONL queue. |

## Loading the native library

The C API is resolved with `purego` when recording starts. Search order:

1. `SERIALPORTTOOL_DUCKDB_DLL` — exact path; when set, nothing else is tried.
2. `duckdb.dll` next to the executable (`libduckdb.dylib` / `libduckdb.so`).
3. `duckdb.dll` in the working directory.
4. The OS loader search path (`PATH` on Windows).

On Linux/macOS the library is opened with `purego.Dlopen`; on Windows with
`syscall.LoadLibrary` and `GetProcAddress`. No process start-up work, no panic
when the file is absent.

### Download the pinned DLL

```powershell
# puts build/windows-<arch>/duckdb.dll next to the packaged exe
powershell -ExecutionPolicy Bypass -File scripts/fetch-duckdb.ps1
```

The script downloads `libduckdb-windows-amd64.zip` for **v1.4.5** from the
official DuckDB GitHub release. Restart the app after dropping the DLL in place.

For a source build or test run, point at the extracted file directly:

```powershell
$env:SERIALPORTTOOL_DUCKDB_DLL="C:\tools\duckdb\duckdb.dll"
go test -count=1 ./internal/duckdb ./internal/recording ./internal/app
```

Tests skip the native integration cases when no library is available; the
binding and schema tests always run.

### Packaging

`mygo build` emits `build/windows-amd64/SerialAssistant.exe` and the NSIS
installer. Copy `duckdb.dll` beside `SerialAssistant.exe` (the fetch script's
default destination) and include it in the installer payload. The executable
still starts and records JSONL when the DLL is missing; the recording panel
shows a warning instead.

The DLL is ~34 MB. It is intentionally **not** committed to this repository.

## Schema

```sql
CREATE TABLE sessions (
  session_id VARCHAR PRIMARY KEY,
  source_path VARCHAR NOT NULL,
  format_version INTEGER NOT NULL,
  started_at TIMESTAMP NOT NULL,
  finished_at TIMESTAMP,
  time_base VARCHAR NOT NULL,
  channel_count INTEGER NOT NULL,
  sample_count BIGINT NOT NULL DEFAULT 0,
  status VARCHAR NOT NULL DEFAULT 'recording',
  truncated BOOLEAN NOT NULL DEFAULT FALSE,
  truncation_reason VARCHAR,
  mirror_error VARCHAR,
  device JSON,
  settings JSON
);

CREATE TABLE channels (
  session_id VARCHAR NOT NULL,
  channel_index INTEGER NOT NULL,   -- 0-based, same order as the JSONL header
  name VARCHAR NOT NULL,
  unit VARCHAR NOT NULL,
  PRIMARY KEY (session_id, channel_index)
);

CREATE TABLE samples (
  session_id VARCHAR NOT NULL,
  sample_index BIGINT NOT NULL,      -- 0-based, identical to the JSONL index
  sample_time TIMESTAMP NOT NULL,    -- UTC, microsecond precision
  gap VARCHAR,                       -- NULL when the sample is continuous
  device JSON,                       -- packet metadata, NULL when absent
  ch1 DOUBLE, ch2 DOUBLE, ... chN DOUBLE
);
```

Missing channel values are SQL `NULL`, matching the JSONL `null` semantics. A
`gap` row records a discontinuity; readers should not interpolate across it.

`status` is one of:

| status | meaning |
|---|---|
| `recording` | row exists but the writer has not finalized (crash or kill) |
| `complete` | every JSONL sample reached DuckDB |
| `truncated` | JSONL ended at a deliberately discarded partial packet |
| `aborted` | JSONL was aborted (write error, overflow, shutdown) |
| `incomplete` | the DuckDB mirror dropped rows or hit an error |

`mirror_error` carries the first DuckDB-side error for diagnostics. The JSONL
checksum remains the authority on sample integrity; a DuckDB file is never
treated as a verified recording on its own.

## Checking whether the mirror has data

An empty `.duckdb` file is still a valid file: the schema and a `sessions` row
are written before the first sample. File size and existence therefore do not
prove that samples were mirrored.

In the app, stop the recording and press **检查 DuckDB** in the
录制 / 回放 panel. The check reports the actual `samples` row count, the number
of sessions and the latest status. "有数据" means `samples > 0`; an empty
mirror is reported separately along with the reason the JSONL file is still
usable. The file is locked while a recording is active, so stop and save first.

From a DuckDB shell, the same question is one query:

```sql
-- actual rows present; this is the authoritative count
SELECT count(*) AS samples FROM samples;

-- declared count and status per session, written when the recording closes
SELECT session_id, sample_count, status, mirror_error
FROM sessions ORDER BY started_at;
```

```powershell
duckdb capture.duckdb "SELECT count(*) AS samples FROM samples;"
```

`sample_count` is updated on close; `count(*)` is what is actually in the file,
so a crash can leave the declaration at 0 while rows exist. JSONL remains the
source of truth either way: a missing or empty mirror never invalidates it.

## Example queries

```sql
-- sessions in one file
SELECT session_id, source_path, started_at, sample_count, status
FROM sessions ORDER BY started_at;

-- long form for plotting, one row per channel value
SELECT sample_index, sample_time, 'ch1' AS channel, ch1 AS value
FROM samples WHERE ch1 IS NOT NULL
UNION ALL
SELECT sample_index, sample_time, 'ch2', ch2
FROM samples WHERE ch2 IS NOT NULL
ORDER BY sample_index, channel;

-- discontinuities only
SELECT sample_index, sample_time, gap, ch1, ch2
FROM samples WHERE gap IS NOT NULL ORDER BY sample_index;

-- per-channel statistics
SELECT 'ch1' AS channel, count(ch1) AS present, avg(ch1), min(ch1), max(ch1) FROM samples
UNION ALL
SELECT 'ch2', count(ch2), avg(ch2), min(ch2), max(ch2) FROM samples;
```

Open the file read-only from another process only after recording stops; DuckDB
takes a file lock while the appender is active.

## Write path and failure policy

1. The first decoded packet fixes the channel schema; the JSONL recorder and
   the DuckDB sink are created on the recording writer goroutine.
2. `sessions` and `channels` are written once; an appender is opened on
   `samples`.
3. Each sample is non-blockingly queued to the sink (4096 slots). The sink
   worker appends a row and flushes every 4096 rows, then once on close.
4. On close the session summary is updated (`sample_count`, `status`,
   `truncated`, `mirror_error`), the appender is destroyed and the database is
   closed.
5. Any sink error disables only the mirror. JSONL continues; the recording
   panel shows a red warning with the reason. If the DLL is missing at start,
   no `.duckdb` file is created.

If an existing `.duckdb` file is present, a new `session_id` is appended rather
than overwriting it. This keeps a shared database usable; JSONL names are
created exclusively, so a normal second recording uses a different base name.

## Limits

- Up to 1024 channels (`ch1..ch1024`), matching the JSONL recorder validation.
- Timestamps are stored as DuckDB `TIMESTAMP` microseconds; years outside
  1678–2262 cannot be represented.
- The mirror is not `fsync`-equivalent to the JSONL checksum; a hard kill can
  leave the last flush window only in JSONL. That is expected: JSONL is the
  source of truth.
- The DuckDB file is typically much smaller than JSONL (about 6x for the
  100k x 20-channel benchmark) but may still be large.

## Tests

| Test | Requires DLL |
|---|---|
| `internal/duckdb` schema/loading/error tests | no |
| `internal/duckdb` appender, timestamp, JSON, query round-trip | yes (skips) |
| `internal/recording` path/DDL/SQL/fallback tests | no |
| `internal/recording` mirror round-trip, status, failure/unlock, shared-file tests | yes (skips) |
| `internal/app` missing-DLL fallback and warning | no |
| `internal/app` full record -> DuckDB -> query flow | yes (skips) |
