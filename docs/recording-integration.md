# Recording integration notes

> **Update:** recording is now wired into `internal/app`, and each recording
> also writes a derived DuckDB mirror when the native library is available.
> See [`duckdb-storage.md`](duckdb-storage.md). The notes below describe the
> JSONL contract and were the integration plan.

`internal/recording` is wired into the native application through the 录制 / 回放 panel; the package still has no UI dependency of its own. Its v2 format is newline-delimited JSON: a versioned header with channels, units, time base, device metadata and analysis settings; sample records with timestamps, nullable channel values, optional gap and device metadata; and an end record with sample count and CRC-32 over the exact header and sample records. Version 1 is rejected because its checksum did not cover the header. A missing footer, invalid records, checksum mismatch or unsupported version is reported. Files are created exclusively and synced at close. The writer has a bounded queue and stops with `ErrOverflow` if it fills; it never silently drops a sample and claim a complete file.

Integration requires coordination with the owner of the shared application files:

1. Add recording state to `Model` and a native controls view in a separate file. Start using a new filename with `recording.Start`; snapshot channel names/units, explicit time base and actual scope/spectrum settings in its metadata. Report start, write, queue overflow and close errors in the UI; close asynchronously so disk flush and sync cannot block the UI thread.
2. Hook decoded telemetry at `handleRXAt` in `internal/app/receive.go`, before `scopeReceive`: this captures samples even when the scope is paused or triggered. Establish stable channel mapping and timestamp policy independent of the bounded scope ring, convert missing/nonfinite values to nil, and emit explicit gap events whenever loss is detected. Copy per-sample device metadata if a protocol supplies it; do not invent sequence or device timing. `Append` serializes the sample before returning and never waits for disk.
3. Use `recording.Open` on a background worker. Replay `Next` into a bounded queue and dispatch batches via the injected UI updater; use generation tokens so seek, pause, disconnect and close cannot publish stale batches. Restore the recorded analysis settings before replay, and route samples through an explicit replay ingestion method that preserves recorded times and gaps; the current `scopeReceive` and fixed-rate `Scope.AddFrame` regenerate timing and cannot be used unchanged. Disable live input while replay is active or maintain a separate replay model. Implement user-facing pacing, selection and seek; `Replay.Select` and `Seek` operate in sample indices. Avoid reading an entire file into memory.
4. A selected replay range returns `ErrSelectionEnd` at its boundary without checking the remainder of the file. Only `io.EOF` after reading the actual footer establishes whole-file integrity. To assert whole-file integrity for a selection, independently scan to the footer, preferably in the background, and show whether verification completed. Unknown versions are rejected.

The package is not a device-verification claim. Its tests use synthetic samples; native interaction, large-file responsiveness, disk-full behavior and real hardware remain to be verified after integration.
