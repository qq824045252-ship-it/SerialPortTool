# Wrap-up acceptance report — MyGo v0.4.0 (Linux-first)

**Repo:** `github.com/qq824045252-ship-it/SerialPortTool`
**Date:** 2026-12-20
**Host:** Linux amd64 (Intel Ultra 9 285H), Go 1.27.5, MyGo v0.5.5, `CGO_ENABLED=0`
**Scope:** Roadmap Phases 0–3 (`v0.1.0` → `v0.4.0`) from
`Serialporttool Mygo Wrapup Roadmap.md`.

## 1. Delivered by phase

| Phase | Tag | Commit summary | Key deliverables |
| :--- | :--- | :--- | :--- |
| 0 | `v0.1.0` | `refactor: Phase 0 Linux-first wrap-up` | module path `github.com/qq824045252-ship-it/SerialPortTool`, `mygo.json` identifier, README `FlowNone`/Linux notice, `internal/telemetry` + `internal/spectrum` split (zero UI imports), `.github/workflows/ci.yml` (gofmt/vet/mygo vet/CGO=0/race + tag release artifacts & `SHA256SUMS`) |
| 1 | `v0.2.0` | `feat(serial): Phase 1 connection reliability` | `PortInfo.StableID` (Linux by-id → sysfs), `StateReconnecting` auto-reconnect (500 ms → 1 s → 2 s, StableID match, no name fallback, cancellable), `Settings.InitialDTR/InitialRTS` Keep/Low/High, baud 50..12,000,000, ghost `ttyS*` filter + show-all, `dialout`/`uucp` and busy hints, 1 s port watcher, CLI `--port/--baud/--config/--connect` |
| 2 | `v0.3.0` | `feat(app): Phase 2 debugging workflow` | `internal/framing` (RawChunk / IdleTimeout 5–200 ms / Delimiter with escapes or `hex:`), `internal/commands` presets + CRC-16/Modbus, CRC-8/SMBUS, XOR, Sum8 + checked delayed queue, terminal search/regex/filter/4 highlight groups + next/prev, UTF-8/GBK/Latin-1 stream-safe decode, terminal text/hex export + clipboard copy, shortcuts (`Ctrl/Cmd+O/L/P/Enter/F/R//`) + help panel, `config_version: 1` + fsync/rename atomic write |
| 3 | `v0.4.0` | `feat(telemetry): Phase 3 binary protocols` | JustFloat (VOFA+), Modbus RTU 03/04 register extraction (u16/i16/u32/i32/f32 + scale/offset), declarative binary frame template (header, length field, trailing checksum, typed/scaled channels), `VIRTUAL_IOT_BIN` JustFloat simulator, full chain test (simulator → decode → chart/FFT → SQLite → Parquet), disk-full UI failure test, [`DATA_FORMAT.md`](DATA_FORMAT.md) contract |

## 2. Automated verification (final tree)

```text
gofmt -l .                                   -> empty
go vet ./...                                 -> exit 0
go tool mygo vet .                           -> exit 0
CGO_ENABLED=0 go test -count=1 ./...         -> all packages ok (418 top-level tests)
go test -race -count=1 ./...                 -> all packages ok, 0 races
go tool mygo build                           -> build/linux-amd64/{serialassistant, .deb, .tar.gz}
```

Phase-specific coverage highlights:

- `internal/serial`: StableID resolution (temp by-id/sysfs trees), reconnect
  after `ttyUSB0 → ttyUSB1` rename, no name fallback, reconnect cancel and
  concurrent close (`-race`), failed-open retry, initial DTR/RTS levels and
  failure cleanup, PTY signal lines / invalid baud / driver rejection, ghost
  port filtering, CLI parsing/apply, `VIRTUAL_IOT_BIN` frame emission.
- `internal/framing`: raw chunks, idle-timeout split/timestamp/flush,
  sticky/split delimiter frames, include-delimiter, hex/escape delimiters,
  max-frame bound, validation.
- `internal/commands`: standard CRC check values (`123456789` → CRC16 0x4B37,
  CRC8 0xF4), XOR/Sum8, HEX/ASCII encoding with newline/checksum, validation.
- `internal/uikit`: search next/prev wrapping, regex error recovery, highlight
  ranges, filtered view without mutating main rope, scroll jump, throttled
  rescan.
- `internal/telemetry`: JustFloat split/garbage/multi-frame, Modbus u16/i16/f32
  + scale + bad-CRC recovery + wrong-slave reject, template length/checksum
  (CRC16/XOR)/fixed-size resync/channel bounds.
- `internal/app`: framing in HEX view, GBK split-rune decoding and GBK channel
  names, Latin-1, command preset send/queue/cancel, config round-trip/version/
  atomic write, terminal export/clipboard, rail search/filter/highlight UI,
  keyboard shortcuts, Modbus/JustFloat/template integration, `VIRTUAL_IOT_BIN`
  full chain (JustFloat → chart + FFT → SQLite 20 channels → Parquet `PAR1`),
  disk-full failure shown in UI while serial send still works.

### Receive hot-path benchmark

`go test -run '^$' -bench BenchmarkHandleRXAt -benchtime=1000x ./internal/app`:

```text
BenchmarkHandleRXAt-16                       1000  42333 ns/op  1520 B/op  4 allocs/op
BenchmarkHandleRXAtFilteredHighlighted-16    1000  42124 ns/op  1513 B/op  4 allocs/op
```

Search/filter/highlight active costs no additional per-read allocations
(scans are throttled and the rope is not copied).

## 3. Real program run (Linux, Xvfb + llvmpipe)

Built with `go tool mygo build` (`build/linux-amd64/serialassistant`, 20.7 MB,
plus `.deb` and `.tar.gz`). Launched the actual binary under
`xvfb-run -a -s "-screen 0 1280x800x24"` with `MYGO_FRAME_STATS=1`:

1. Text virtual device:
   `serialassistant --port VIRTUAL_IOT --connect`
   — window created, VIRTUAL_IOT connected, frames rendered (frame 1 412 ms
   first paint, later frames ~8–10 ms with ~3.4k GPU instances), no panic.
2. Binary JustFloat device:
   `serialassistant --config <justfloat.json> --port VIRTUAL_IOT_BIN --connect`
   — config imported (`binary_protocol: justfloat`), window created, frames
   advanced past frame 116 while the 20-channel binary stream filled the chart
   (instance count grew from 583 to 1111), no panic or fatal log.

Both runs were terminated by the harness timeout (`exit=124`), which is the
expected result of a smoke run that keeps the window open.

## 4. v0.4.1 follow-up fixes (final seal)

Post-review fixes applied after v0.4.0:

- HEX mode always displays raw wire bytes, even when the terminal encoding is
  GBK or Latin-1; binary protocols bypass the text decoder entirely.
- Raw-byte replay now applies the terminal encoding and routes through the
  active binary decoder (JustFloat / Modbus RTU / template), so raw recordings
  of binary streams restore chart and spectrum.
- `main.go` starts the port watcher only after the window is created (no
  pre-window race / off-UI-thread updater), and `-h` / `--help` exits 0.
- Modbus RTU `count` is validated as `count * width` registers for 32-bit data
  types; exception-response CRC failures resynchronise one byte instead of
  swallowing five.
- Initial DTR/RTS (`initial_dtr`, `initial_rts`) persisted in `AppConfig` and
  documented in `docs/DATA_FORMAT.md` (optional fields, no version bump).
- README cleaned of personal Windows paths / old NSIS instructions; CI top-level
  permission narrowed to `contents: read`, with `contents: write` only on the
  release job.

## 5. v0.4.2 runtime fixes

Released 2026-12-22 with two fixes found during a real desktop run:

- Sidebar select labels (`None`, `保持`, sampling rate) no longer truncate to
  `N...` / `保...`: restored the two-column 96 px frame layout and moved the
  virtual-device sampling rate to a caption plus full-width select; the
  `VIRTUAL_IOT_BIN` active-state check was corrected at the same time.
- IdleTimeout framing: the asynchronous timer callback and explicit
  `FlushFraming` could access `framer` concurrently. Added `framerMu`, stopped
  the pending timer once pending is cleared, and switched the test to a queue
  updater; `go test -race` is clean.

Verification: `gofmt -l .`, `go vet ./...`, `go tool mygo vet .`,
`CGO_ENABLED=0 go test -count=1 ./...`, `go test -race -count=1 ./...` and
`go tool mygo build` all pass; the tag-triggered CI workflow publishes the
0.4.2 Linux artifacts.

## 6. Boundary statement

No physical serial hardware was attached to this host. Enumeration returned an
empty list and all real-driver coverage uses Linux `/dev/ptmx` pseudo-terminals
plus the virtual devices. Flow control remains deliberately limited to
`FlowNone`; hardware/software handshake is still refused before touching the
driver. These boundaries are documented in `README.md` and
`docs/hardware-verification-checklist.md`.
