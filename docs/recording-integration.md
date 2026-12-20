# Recording storage (SQLite)

`internal/recording` stores recordings directly in a SQLite database. There are
two modes: decoded telemetry samples (`samples` table) and raw serial byte
chunks (`raw_chunks` table, when 录制原始字节 is selected). There is no JSONL
sidecar and no optional mirror; the database is the single source of truth and
replay reads it directly. The driver is `github.com/liustack/sqlite` v0.11.0
(SQLite compiled to Go assembly, `CGO_ENABLED=0`, no native DLL).

## Schema

```sql
CREATE TABLE sessions (
  session_id INTEGER PRIMARY KEY CHECK (session_id = 1),
  format_version INTEGER NOT NULL,          -- 2
  started_at INTEGER NOT NULL,              -- UnixNano
  finished_at INTEGER,
  time_base TEXT NOT NULL,
  channel_count INTEGER NOT NULL,           -- 0 for raw mode
  sample_count INTEGER NOT NULL DEFAULT 0,  -- committed rows (telemetry)
  status TEXT NOT NULL DEFAULT 'recording', -- recording/complete/truncated/aborted/incomplete
  truncated INTEGER NOT NULL DEFAULT 0,
  truncation_reason TEXT,
  device TEXT,                              -- JSON
  settings TEXT,                            -- JSON
  mode TEXT NOT NULL DEFAULT 'telemetry',   -- telemetry | raw
  chunk_count INTEGER NOT NULL DEFAULT 0    -- committed chunks (raw)
);
CREATE TABLE channels (
  channel_index INTEGER PRIMARY KEY,        -- 0-based, same order as the UI
  name TEXT NOT NULL,
  unit TEXT NOT NULL
);
CREATE TABLE samples (
  sample_index INTEGER PRIMARY KEY,         -- 0-based, contiguous
  sample_time INTEGER NOT NULL,             -- UnixNano UTC
  gap TEXT,                                 -- NULL when continuous
  device TEXT,                              -- JSON, NULL when absent
  ch1 REAL, ch2 REAL, ... chN REAL          -- missing channel value is NULL
);
CREATE TABLE raw_chunks (                   -- raw mode only
  chunk_index INTEGER PRIMARY KEY,          -- 0-based, contiguous
  received_ns INTEGER NOT NULL,             -- host receive time, UnixNano UTC
  gap INTEGER NOT NULL DEFAULT 0,           -- bytes skipped before this chunk
  last_byte INTEGER,                        -- last byte before the gap
  data BLOB NOT NULL                        -- exact bytes from one read
);
PRAGMA user_version = 2;
```

## Write path

- `Start` / `StartWithOptions` create the file exclusively (`O_EXCL`), open it
  in WAL mode, write the session and channel metadata, and start one writer
  goroutine. `Append` copies the sample and enqueues it without blocking on
  disk; a full queue is a fatal `ErrOverflow` (never a silent drop). The app
  queues 8192 samples and gives the recorder the same `QueueSize` (about 8 s at
  1 kHz); raw capture keeps a 1024-chunk queue.
- The schema starts from the first decoded packet and can grow later. When a
  packet names a channel that has not been seen, the app calls
  `Recorder.AddChannels`; the writer commits pending rows, runs
  `ALTER TABLE samples ADD COLUMN chN REAL`, inserts the new `channels` rows and
  updates `sessions.channel_count` in one transaction. Earlier rows read back
  with NULL for the new channels. Duplicate names in one packet keep the last
  value, and missing channels are NULL; neither fails the recording.
- Decoder discards (an invalid nonempty line or a buffer overflow over 32 KiB)
  do not fail the recording. The loss is attached as a `gap` to the next
  sample; if the recording stops before another sample arrives it becomes the
  session's `truncation_reason` and the session closes as `truncated`.
- `Options{QueueSize, MaxBytes, BatchRows, BatchInterval, Synchronous,
  LimitBehavior}` configures a recorder. Zero batch values use the defaults
  **100 rows or 100 ms, whichever comes first**; `Synchronous` accepts `FULL`
  (default), `NORMAL` or `OFF` and sets SQLite's `synchronous` pragma. At
  1 kHz with the default batch, the 100 ms timer wins, so a process crash
  (`kill -9`, OOM, panic) or power loss loses at most the current uncommitted
  batch. Committed transactions are fsynced and survive.
- `MarkTruncated` records that the stream ended at a partial packet; `Close`
  writes `sample_count`/`chunk_count`, `status`, `finished_at`, runs
  `PRAGMA wal_checkpoint(TRUNCATE)` and closes the database, leaving one
  self-contained file.
- `Abort` marks the session `aborted` and flushes samples already queued so
  they remain readable; a write error rolls back only its failed batch. A
  process killed before `Close` leaves `status='recording'`; SQLite recovers
  the WAL on the next open.
- When `MaxBytes > 0`, the writer checks the combined `.db` + `-wal` + `-shm`
  size after each commit and closes `LimitReached()`, stops inserting and
  keeps draining until `Close`. `LimitBehavior` decides the closing status:
  `LimitTruncate` (default) marks the session `truncated` with reason
  `recording size limit reached`; `LimitComplete` closes it as a clean
  `complete` recording so a caller can rotate to a new segment. A batch may
  overshoot the cap by at most one batch.
- `TestCrashRecoveryKeepsCommittedBatches` kills a writer process after a
  batch commits and verifies the recovered database returns the committed
  rows and then `ErrIncomplete`. `TestDiskFullAbortPreservesCommittedRows`
  runs a Linux child with a small `RLIMIT_FSIZE` and verifies the writer
  reports the write failure while committed rows stay readable.
  `TestWALStaysBoundedAndCheckpointsOnClose` verifies SQLite's auto-checkpoint
  bounds the WAL while recording and `Close` checkpoints/truncates it.
- Schema-growth and lenient-recording regressions:
  `TestRecordingSchemaChangeExtendsChannels`,
  `TestRecorderAddChannelsExtendsSchema`, `TestRecorderAddChannelsValidates`,
  `TestRecordingDiscardedTelemetryBecomesGap`,
  `TestRecordingPendingDiscardMarksTruncatedAtStop`.

## Segments, rotation and retention (app layer)

The recording package writes one database per `Recorder`/`RawRecorder`.
`internal/app` implements rotation on top of `LimitComplete`:

- When `MaxBytes > 0` and the current segment crosses the cap, the current
  database is closed as `complete` and the next sample/chunk lazily starts a
  new segment. The first segment is the path the user chose; later segments
  are named `stem-002.ext`, `stem-003.ext`, … (`capture.db` →
  `capture-002.db`). Lazy rotation means a quiet line does not create empty
  segment files.
- `保留卷数` (retention) keeps the newest N segments created by the current
  session (`0` = keep all) and deletes older segments from that session
  (`.db`, `-wal`, `-shm`). Files from earlier sessions are never touched.
- A batch or raw chunk larger than the cap immediately after rotation is a
  fatal error (`recording segment size limit too small for one batch` /
  `… one chunk`), not an infinite rotation loop.
- The recording panel exposes `文件大小上限 (MB)` (0 = 不分卷), `保留卷数`
  (0 = 全部), `批量行数`, `间隔 ms`, and `同步` (FULL/NORMAL/OFF). The same
  values persist in the config JSON as `recording_max_mb`,
  `recording_retention`, `recording_batch_rows`, `recording_batch_ms`, and
  `recording_sync`.

## Raw byte recording

When `RecordingRaw` is enabled in the UI, `RecordingStart` starts a
`RawRecorder` immediately (no decoded telemetry required). The RX callback
enqueues one chunk per read before posting to the UI thread, so the capture is
independent of UI frame timing and works for binary/HEX protocols. Each chunk
stores the host receive time, the gap flag and the exact bytes; `gap`/`last_byte`
come from `Session.OnRXWithGap` when bytes were skipped (reception pause).
Replay streams `raw_chunks` with `Replay.NextRaw`; the app feeds each chunk back
through the terminal and telemetry decoder, and pause/seek/select operate on
chunk indexes. Both modes use the same WAL, batching, rotation and status
semantics.

Raw replay has an optional `按记录时间回放` mode: chunks are delivered according
to their recorded receive timestamps (an interval longer than 2 s waits 2 s).
Pausing, seeking, selecting, turning pacing off or stopping replay interrupts
the wait immediately. Telemetry replay uses the same pacing switch and rules
(see Replay semantics).

## Export

- `recording.ExportCSV(path, w)` streams decoded telemetry as CSV with columns
  `sample_index,sample_time_ns,sample_time_utc,gap,device,<channel names...>`.
- `recording.ExportParquet(path, w)` streams decoded telemetry as Parquet:
  `sample_index`/`sample_time_ns` (INT64), `sample_time_utc` (STRING),
  optional `gap`/`device` (STRING), then one optional DOUBLE column per
  channel. Channel names colliding with the fixed columns get a `_` suffix,
  and columns are written sorted by name because `parquet.Group` sorts its
  schema.
- `recording.ExportRaw(path, w)` concatenates every recorded raw chunk's bytes
  in chunk order (gaps are not synthesized).
- All exporters reject the wrong recording mode before writing
  (`ErrRawRecording` / `ErrTelemetryRecording`). A clean recording returns
  nil; an aborted, incomplete or crashed one writes its committed
  rows/chunks and returns `ErrIncomplete`; corruption returns `ErrCorrupt`.
- The recording panel has `导出 CSV`, `导出 Parquet`, and
  `导出原始字节 (.bin)` buttons; `main.go` wires them to native save dialogs.
  Export is refused while recording or replaying. A failed export removes the
  destination file unless the error is `ErrIncomplete`/`ErrCorrupt`, where the
  written prefix is kept.

## High-rate raw capture

`TestRawRecorderHighRateRoundTrip` writes one second of 4 Mbaud equivalent
traffic (100 chunks × 4 KiB = 400 KB) and reads it back byte-for-byte.
`BenchmarkRawRecorder4Mbaud` measures about 2.09 ms per 400 KB (≈195 MB/s)
including database creation, batched commits and close.

## Driver and compatibility

- Pinned to `github.com/liustack/sqlite v0.11.0`; all SQLite calls live in
  `internal/recording`, so swapping in another driver (for example
  `modernc.org/sqlite`) does not touch the app layer. The fallback driver and
  a legacy JSONL import were explicitly left out of scope (B5).
- The driver requires Go 1.27 (Go 1.28 builds need `-tags sqlite_anygo`);
  Linux/amd64 is the tested target, with windows/darwin build tags upstream.
- Recording databases are versioned by `sessions.format_version` and
  `PRAGMA user_version`; both are 2.

## Replay semantics

- `Open` opens the file read-write (WAL recovery needs write access), reads
  `sessions`/`channels`, and streams `samples` ordered by `sample_index`.
  `Seek` and `Select` reposition with an indexed query.
- A clean session (`complete`/`truncated`) ends with `io.EOF` after verifying
  that the row count matches `sessions.sample_count` (or
  `raw_chunks.chunk_count` for raw); a mismatch or a missing row is
  `ErrCorrupt`.
- `aborted`, `incomplete` and crashed (`recording`) sessions return their
  committed rows and then `ErrIncomplete` (not `io.EOF`).
- A bounded selection ends at its own boundary with `ErrSelectionEnd` without
  checking the unread tail; only a full read performs the summary check.
- `按记录时间回放` (recorded-time pacing) works for both telemetry samples and
  raw chunks: the replay worker waits the recorded delta between consecutive
  items, capping any delta over 2 s at 2 s. Pause, seek, selection, turning
  pacing off or stopping replay interrupts the wait immediately. UI labels
  distinguish `样本序号` (telemetry) from `块序号` (raw chunks).
- A read-only file without a non-empty WAL falls back to
  `mode=ro&immutable=1`; if a non-empty WAL needs recovery, write access is
  still required.

## Operational notes

- While recording, `.db-wal` and `.db-shm` live next to the `.db`; copy all
  three together, or stop the recording first (clean close checkpoints the WAL
  into the single `.db`). The recording panel states this and offers save/open
  file pickers.
- Before starting, `FreeBytes` (Linux) checks free space and the panel warns
  when less than 256 MB remains. A size cap rotates to a new segment as
  described above; retention only removes segments created in the current
  session.
- SQLite's row store is not compressed: about 178 B/row for 20 channels
  (roughly the size of the old JSONL, about 6x DuckDB). Use the size cap and
  retention for long high-rate recordings.
- The database file is standard SQLite and can be opened by any SQLite tool.
