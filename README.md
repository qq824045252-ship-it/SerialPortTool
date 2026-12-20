# SerialPortTool — Serial Assistant

> **使用边界 / Scope of this release**
> - **仅支持无流控（`FlowNone`）**：硬件流控 RTS/CTS 与软件流控 XON/XOFF 尚未实现，打开时会直接返回 `ErrFlowControlUnsupported`，不会静默忽略。
> - **Linux 优先**：本版本只在 Linux 上完成真机运行与打包验证；Windows/macOS 未在当前发布中实测。

A cross-platform serial (COM) debugging tool: enumerate ports, open them at a
chosen baud rate, send ASCII or HEX, watch a scrolling terminal and a live
multi-channel chart.

> **Status: Native rebuild completed.** The tool has been rewritten as a high-performance **native Go desktop
> app** using [MyGo](https://github.com/egoist/mygo). The serial core, UI components (virtualized terminal,
> 20-channel GPU chart, spectrum plot), application shell, and standalone NSIS installer build are all delivered
> and verified against the mock backend and the built-in simulator. See [Feature status](#feature-status) and
> [`docs/acceptance-s0-s1.md`](docs/acceptance-s0-s1.md).

## Why the rebuild

The previous implementation was a Python/FastAPI app plus a single-file
HTML/JS frontend. That whole stack has been **removed from the working tree and
from `HEAD`**: no `server.ts`, no `server.js`, no `public/index.html`, no
`package.json`, no `.venv`, no `node_modules`. It survives only in git history
(before the native-rewrite commit), for reference. Its reason for dying was also
its reason for the rewrite: **it never talked to a serial port.** `server.ts`
hardcoded three ports and its send endpoint only broadcast to browsers. There
was no hardware behind the UI at all.

The replacement uses MyGo, which draws the entire interface itself on the GPU
(Metal / Direct3D 11 / OpenGL, with WARP as a software fallback). No WebView2, no
browser runtime, no bundled HTML, no Node.

The plan and its reasoning are in
[`docs/mygo-native-ui-assessment.md`](docs/mygo-native-ui-assessment.md).

## Requirements

| | |
|---|---|
| Go | 1.27.1 |
| MyGo | 0.5.5 |
| Onevra | 0.2026.13 |
| Serial driver | `go.bug.st/serial` v1.8.0 (pure Go, no cgo) |

On this machine `go` and `mygo` are **not on `PATH`**. Prefix your shell with:

```powershell
$env:PATH="C:\Users\servi\AppData\Local\Programs\Go\bin;C:\Users\servi\go\bin;$env:PATH"
```

or call them by absolute path:

- go — `C:\Users\servi\AppData\Local\Programs\Go\bin\go.exe`
- mygo — `C:\Users\servi\go\bin\mygo.exe`

`mygo doctor` should report 6/6 green before you start.

## Build, test, run

```powershell
# everything that exists and builds — all green
go build ./...
go vet ./...
gofmt -l .                                    # empty == good
go test -count=1 ./...                        # internal/{serial,uikit,app,recording}
$env:CGO_ENABLED=0; go test -count=1 ./...   # matches the native, no-cgo build
go test -race -count=1 ./...                  # clean

# MyGo
mygo vet                                      # go vet + MyGo ui-lifetime checks
mygo dev                                      # dev build with live reload
mygo build                                    # production exe + NSIS installer
```

The full suite — serial core, terminal, chart, app shell and model — is green
under `vet`, `gofmt`, `-race` and `CGO_ENABLED=0`.

On Linux, `go tool mygo build` produces the native app and packages:

```sh
go tool mygo build
```

### Command-line flags

The desktop entry point accepts the same lightweight flags for scripts and
Hyprland/terminal aliases:

```sh
./build/linux-amd64/serialassistant \
  --port /dev/ttyUSB0 --baud 115200 --config profile.json --connect
```

- `--port` selects a port (also accepts `VIRTUAL_IOT` / `VIRTUAL_IOT_BIN`).
- `--baud` accepts 50..12000000; a non-listed rate selects `自定义`.
- `--config` imports a JSON profile first; explicit `--port`/`--baud` win.
- `--connect` opens the selected port once the window is ready.

Output lands in `build/linux-amd64/`:
- `serialassistant` (~16.7 MB standalone executable, SQLite driver included)
- `serialassistant_0.1.0_amd64.deb` (~6.6 MB)
- `serialassistant-0.1.0-linux-amd64.tar.gz` (~6.6 MB)

On Windows, `mygo build` compiles the standalone binary and NSIS installer:

```powershell
& "C:\Users\servi\go\bin\mygo.exe" build
```

Output lands in `build/windows-amd64/`:
- `SerialAssistant.exe` (~10.1 MB standalone executable)
- `SerialAssistant Setup 0.1.0 amd64.exe` (~3.4 MB NSIS installer)

### A note on `go tool mygo`

`go.mod` includes the `tool github.com/egoist/mygo/cmd/mygo` directive. Both
`go tool mygo vet .` and standalone `mygo vet` run cleanly.

## Recording storage (SQLite, no cgo)

Each recording segment is one SQLite database (`capture.db`; rotated segments
are `capture-002.db`, `capture-003.db`, …); there is no sidecar JSONL file and
no external native library. The driver is
[`github.com/liustack/sqlite`](https://github.com/liustack/sqlite) v0.11.0,
which compiles SQLite to Go assembly and builds with `CGO_ENABLED=0`.

- Tables: `sessions`, `channels`, `samples (sample_index, sample_time, gap,
  device, ch1..chN)`; timestamps are Unix nanoseconds, missing values are NULL.
- WAL mode with `synchronous=FULL` by default (configurable FULL/NORMAL/OFF);
  rows are committed in batches (default 100 rows or 100 ms, configurable as
  `recording_batch_rows` / `recording_batch_ms`), so a process crash or power
  loss loses at most the current uncommitted batch.
- `Close` writes the session summary, runs `PRAGMA wal_checkpoint(TRUNCATE)`
  and leaves one self-contained `.db` file. While recording, keep the
  `.db-wal` and `.db-shm` files with it; a crash is recovered automatically on
  the next open (which needs write access). SQLite's auto-checkpoint bounds
  the WAL while recording; a disk-full write failure is surfaced and the
  committed batches stay replayable.
- Replay streams rows ordered by `sample_index`; `Seek`/`Select` use the
  primary key, and a full read verifies the declared sample count.
- Raw-byte mode (`录制原始字节`) stores exact read chunks in `raw_chunks`
  (receive time, gap flag, bytes) and replays them into the terminal and
  decoder; pause/seek/select use chunk indexes.
- Channels may appear, disappear or repeat after the first packet: new names
  extend the SQLite schema (earlier rows read NULL for them), missing channels
  are NULL, and duplicate names in one packet keep the last value. Decoder
  discards (invalid line or overflow) become a `gap` on the next sample (or a
  `truncated` tail if none arrives) instead of failing the recording.
- Both telemetry and raw replay can follow the recorded timestamps
  (`按记录时间回放`; intervals over 2 s are capped at 2 s). Pause, seek,
  selection, turning pacing off or stopping replay interrupts the wait
  immediately.
- Optional per-segment size cap (`文件大小上限 (MB)`, 0 = off) is checked
  after each commit. Reaching it rotates to a new segment: the first segment
  is the chosen path, later ones are `stem-002.db`, `stem-003.db`, …; rotation
  is lazy (the next sample creates the file) and every closed segment is
  `complete`. `保留卷数` keeps the newest N segments created by the current
  session (0 = keep all) and never deletes files from earlier sessions.
- Export writes a telemetry recording as CSV (`导出 CSV`) or Parquet
  (`导出 Parquet`), and a raw recording's bytes as `.bin`
  (`导出原始字节 (.bin)`); incomplete recordings export their committed rows
  and report `ErrIncomplete`. The UI uses native save dialogs.
- Any SQLite tool can open the file. Schema, status values and replay
  semantics are in [`docs/recording-integration.md`](docs/recording-integration.md).

## Feature status

### Done, and verified by tests

| Area | State |
|---|---|
| Port contract (`Settings`, `Validate`, `PortInfo`, `Port`, `Backend`) | done, hardware-free tests green |
| Stable device identity (`PortInfo.StableID` — Linux `/dev/serial/by-id` then `/sys/class/tty/<name>/device`) | done; rename/reconnect tested with `MockBackend` |
| Session auto-reconnect (`StateReconnecting`, 500 ms → 1 s → 2 s backoff, StableID match, cancellable) | done; race-tested, no name fallback when a StableID is known |
| Initial DTR/RTS levels (`Keep` / `Low` / `High`) | done; backend/PTY/mock tests green |
| Non-standard baud rates 50..12,000,000 | done; editable custom baud field; driver rejection names port and baud |
| Linux ghost-port filter + show-all toggle, permission (`dialout`/`uucp`) and busy hints, 1 s port watcher | done |
| CLI flags `--port --baud --config --connect` | done (`app.ParseCLI` / `Model.ApplyCLI`) |
| Real backend over `go.bug.st/serial` — enumerate, open, read, write, DTR/RTS, close | done; Linux PTY loopback exercises the driver/termios path, **never run against physical hardware** |
| Linux PTY loopback (`/dev/ptmx`) through `RealBackend` + `Session` | done (`TestRealBackendLoopbackOverPTY`, `TestSessionWithRealBackendOverPTY`) |
| Virtual 20-channel IoT simulator (`VIRTUAL_IOT`) for testing without hardware | done |
| Mock backend for hardware-free tests | done |
| Session state machine (Disconnected/Opening/Connected/Error/Closing), close-while-opening, reconnect | done |
| RX ring buffer with overflow counting; pause/resume; TX/RX byte, packet and rate counters | done |
| HEX send parsing (`0x` prefix, `:` `-` space separators, odd-length and bad-digit errors) | done |
| Timed sending (repeating auto-send loop with interval) | done |
| File sending with packet size and interval, cancellable | done |
| Native UI Terminal (`uikit.Terminal`) — virtualized rope buffer, autoscroll, pause, hex mode, timestamp, configurable per-line rune bound | done |
| Receive framing (`internal/framing`) — RawChunk, IdleTimeout (5–200 ms), Delimiter (escapes or `hex:AA55`, include/exclude) | done; split/sticky/timeout unit tests |
| Quick command presets + checksums (CRC-16/Modbus, CRC-8/SMBUS, XOR, Sum8) with one-click send and delayed checked queue | done; JSON `command_presets` |
| Terminal search / regex / filtered view / 4 highlight groups / Ctrl+F next-prev | done; main rope is not copied for search or highlight |
| Receive text encoding — UTF-8 / GBK / Latin-1 (stream-safe split multi-byte characters) | done |
| Terminal export (text `.log` / 16-byte hex dump) and one-click clipboard copy | done |
| Keyboard shortcuts + in-app shortcut panel (`Ctrl/Cmd+O/L/P/Enter/F/R//`) | done |
| Config schema version (`config_version: 1`) + atomic temp-file/sync/rename write | done |
| Native UI Chart (`uikit.Chart`) — 20-channel GPU polyline, MinMax downsampling, channel toggles | done |
| Native UI Spectrum (`uikit.SpectrumPlot`) — FFT 4–2048, windows, averaging/peak hold, dB/linear, labeled Hz/kHz/MHz axis with wheel zoom, drag pan and double-click reset, spectrogram, selection analysis, CSV export | done |
| Binary protocols (`internal/telemetry`) — JustFloat (VOFA+), Modbus RTU 03/04 register extraction, declarative JSON frame template with length/checksum/channels | done |
| Binary simulator `VIRTUAL_IOT_BIN` + full chain test (JustFloat → chart/FFT → SQLite → Parquet) | done |
| Data format contract for the next Rust/GPUI generation | [`docs/DATA_FORMAT.md`](docs/DATA_FORMAT.md) |
| Telemetry decoder (`app.TelemetryDecoder`) — CSV numbers, key:value, JSON format parsing | done |
| Recording / replay — SQLite database (WAL, FULL/NORMAL/OFF, configurable batch rows/ms), dynamic channel growth, gap-marked decoder loss, decoded telemetry or raw byte chunks, pause/seek/selection, return to live, CSV / Parquet / raw `.bin` export, size-cap rotation and retention, recorded-time pacing for telemetry and raw replay | done |
| App Shell & Layout (`app.Model`, `view.go`) — header, sidebar, 5 tabs (Terminal, Chart, Spectrum, File, Config); the spectrum follows the chart so both instrument views read as one group | done |
| Headless UI testing with `ui.NewTester` | done |
| Standalone Windows AMD64 build + NSIS installer packaging | done |
| Linux AMD64 build — binary, `.deb`, `.tar.gz` (`go tool mygo build`) | done |

### Not implemented, on purpose

**A newline-free stream is capped per line (default 2048 runes, configurable).**
MyGo v0.5.5 computes caret stops in O(line runes²), so one very long line would
freeze layout (measured: 100K runes ≈ 1 s, 4M would take minutes). The terminal
keeps the newest `terminal_line_runes` runes of a single line (default 2048;
change it in the terminal tab's `单行上限` field or the config; the API treats 0
as disabled) while the 4M-rune total memory bound still applies across many
lines.

**Hardware flow control (RTS/CTS and XON/XOFF) is not implemented.**
`Settings.FlowControl` accepts the values, but `RealBackend.Open` refuses
anything other than `FlowNone` with `serial.ErrFlowControlUnsupported`, *before*
touching the driver. This is deliberate: `go.bug.st/serial` exposes no flow
control switch and actively clears the handshake bits when it opens a port, so
opening "successfully" with handshake requested would hand back a port that
silently disagrees with the settings the user picked — worse than a refusal. The
exact DCB and termios constants needed to implement it are written up in
`internal/serial/backend.go`.

## No physical serial hardware has been verified

**Serial port enumeration on the machine this was developed on returns an empty
list.** `internal/serial/Ports()` returns zero ports, and that is not an error —
it is a fact about the machine.

On Linux, `TestRealBackendLoopbackOverPTY` and
`TestSessionWithRealBackendOverPTY` open a pseudo-terminal (`/dev/ptmx`) through
`RealBackend` and drive a full `Session`. That exercises the real driver and
termios path, but it is **not** a physical UART or USB adapter. Consequently:

- **No physical port was ever opened.**
- **No baud rate was ever driven.** 921600 for 30 minutes with byte accounting
  is unverified.
- **No cable was ever unplugged.** Hot-plug detection and auto-recovery are
  unverified.
- **No flow control was ever exercised**, because it is not implemented.

The native window, terminal, chart, spectrum, file transfer and configuration tabs have
all been launched and exercised against `VIRTUAL_IOT`, including 500 Hz
telemetry; that is UI verification, not hardware verification.

Everything that is green today is green against a mock backend, the virtual
device, or a Linux pseudo-terminal. "Mock verified" is not "hardware verified". The open hardware items, with the exact procedure
for each, are in
[`docs/hardware-verification-checklist.md`](docs/hardware-verification-checklist.md).

## Repository layout

```text
main.go                 MyGo window + glue to internal/app
internal/serial/        the serial core — hardware-independent contract
  port.go               Settings, Validate, PortInfo, Port/Backend interfaces
  backend.go            RealBackend (go.bug.st/serial) + the flow-control gap
  mock.go               MockBackend/MockPort for hardware-free tests
  session.go            the state machine, reader goroutine and counters
  codec.go              HEX codec, packet splitting, the RX ring buffer
  virtual.go            VIRTUAL_IOT 20-channel text + VIRTUAL_IOT_BIN JustFloat simulators
internal/framing/        RawChunk / IdleTimeout / Delimiter framing
internal/commands/       quick command presets and checksums
internal/telemetry/      text decoder, metadata, JustFloat/Modbus/binary template decoders
internal/recording/     SQLite recorder/replay (liustack/sqlite, WAL, batched commits)
internal/uikit/         terminal, 20-channel chart, spectrum plot
internal/app/           model, view (5 tabs), telemetry decoder, spectrum, config
diagrams/               self-contained SVG architecture/UI diagrams
docs/                   assessment, acceptance evidence, hardware checklist,
                        screenshots used by the acceptance notes
AGENT-BRIEF.md          the live agent work plan for the current wave
AGENTS.md               operating manual for AI agents on this repo
mygo.json               MyGo app config (name, identifier, version, out dir)
```

## Legacy stack

The Python/FastAPI service and the TypeScript/HTML simulator are **not part of
this repository any more** — they were deleted from `HEAD` when the native app
landed. They remain reachable in git history (`git show 125ccf1:server.ts`,
`git show 17666ed:src/serial_assistant/serial_manager.py`) if a behaviour has to
be checked against the old implementation, but nothing in this project builds,
installs or runs them.

## License

MIT — see [`LICENSE`](LICENSE).