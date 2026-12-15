# SerialPortTool — Serial Assistant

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
go test -count=1 ./...                        # internal/{serial,uikit,app,recording,duckdb}
$env:CGO_ENABLED=0; go test -count=1 ./...   # matches the native, no-cgo build
go test -race -count=1 ./...                  # clean

# MyGo
mygo vet                                      # go vet + MyGo ui-lifetime checks
mygo dev                                      # dev build with live reload
mygo build                                    # production exe + NSIS installer
```

The full suite — serial core, terminal, chart, app shell and model — is green
under `vet`, `gofmt`, `-race` and `CGO_ENABLED=0`.

`mygo build` compiles the production standalone binary and NSIS installer:

```powershell
& "C:\Users\servi\go\bin\mygo.exe" build
```

Output lands in `build/windows-amd64/`:
- `SerialAssistant.exe` (~10.1 MB standalone executable)
- `SerialAssistant Setup 0.1.0 amd64.exe` (~3.4 MB NSIS installer)

### A note on `go tool mygo`

`go.mod` includes the `tool github.com/egoist/mygo/cmd/mygo` directive. Both
`go tool mygo vet .` and standalone `mygo vet` run cleanly.

## DuckDB recording mirror (optional, no cgo)

Starting a recording writes two files with the same base name:

```text
capture.jsonl     source of truth: replay, checksum, truncation state
capture.duckdb    SQL mirror: sessions / channels / samples(ch1..chN)
```

The DuckDB C API is loaded at runtime with `purego`; there is no cgo and no C
compiler in the build. The mirror is deliberately optional: if `duckdb.dll` is
missing or a write fails, JSONL keeps recording and the recording panel shows a
visible warning.

```powershell
# fetch the pinned DuckDB 1.4.5 DLL into build/windows-amd64 (next to the exe)
powershell -ExecutionPolicy Bypass -File scripts/fetch-duckdb.ps1

# or point the app/tests at an existing DLL
$env:SERIALPORTTOOL_DUCKDB_DLL="C:\tools\duckdb\duckdb.dll"
```

Packaging: copy `duckdb.dll` beside `SerialAssistant.exe` and add it to the
installer payload. The ~34 MB DLL is not committed. A recording is mirrored
only when the DLL is present; stop the recording and press **检查 DuckDB** in
the 录制 / 回放 panel to confirm the actual sample row count. Schema, status
values, example queries, failure policy and test matrix are in
[`docs/duckdb-storage.md`](docs/duckdb-storage.md).

## Feature status

### Done, and verified by tests

| Area | State |
|---|---|
| Port contract (`Settings`, `Validate`, `PortInfo`, `Port`, `Backend`) | done, hardware-free tests green |
| Real backend over `go.bug.st/serial` — enumerate, open, read, write, DTR/RTS, close | done, **never run against hardware** |
| Virtual 20-channel IoT simulator (`VIRTUAL_IOT`) for testing without hardware | done |
| Mock backend for hardware-free tests | done |
| Session state machine (Disconnected/Opening/Connected/Error/Closing), close-while-opening, reconnect | done |
| RX ring buffer with overflow counting; pause/resume; TX/RX byte, packet and rate counters | done |
| HEX send parsing (`0x` prefix, `:` `-` space separators, odd-length and bad-digit errors) | done |
| Timed sending (repeating auto-send loop with interval) | done |
| File sending with packet size and interval, cancellable | done |
| Native UI Terminal (`uikit.Terminal`) — virtualized rope buffer, autoscroll, pause, hex mode, timestamp | done |
| Native UI Chart (`uikit.Chart`) — 20-channel GPU polyline, MinMax downsampling, channel toggles | done |
| Native UI Spectrum (`uikit.SpectrumPlot`) — FFT 4–2048, windows, averaging/peak hold, dB/linear, labeled Hz/kHz/MHz axis with wheel zoom, drag pan and double-click reset, spectrogram, selection analysis, CSV export | done |
| Telemetry decoder (`app.TelemetryDecoder`) — CSV numbers, key:value, JSON format parsing | done |
| Recording / replay — v2 NDJSON with header + CRC-32, bounded queue, pause/seek/selection, return to live | done |
| Optional DuckDB mirror — purego runtime DLL load plus **检查 DuckDB** row-count check | done, needs `duckdb.dll` |
| App Shell & Layout (`app.Model`, `view.go`) — header, sidebar, 5 tabs (Terminal, Chart, Spectrum, File, Config); the spectrum follows the chart so both instrument views read as one group | done |
| Headless UI testing with `ui.NewTester` | done |
| Standalone Windows AMD64 build + NSIS installer packaging | done |

### Not implemented, on purpose

**Hardware flow control (RTS/CTS and XON/XOFF) is not implemented.**
`Settings.FlowControl` accepts the values, but `RealBackend.Open` refuses
anything other than `FlowNone` with `serial.ErrFlowControlUnsupported`, *before*
touching the driver. This is deliberate: `go.bug.st/serial` exposes no flow
control switch and actively clears the handshake bits when it opens a port, so
opening "successfully" with handshake requested would hand back a port that
silently disagrees with the settings the user picked — worse than a refusal. The
exact DCB and termios constants needed to implement it are written up in
`internal/serial/backend.go`.

## No hardware has been verified

**Serial port enumeration on the machine this was developed on returns an empty
list.** `internal/serial/Ports()` returns zero ports, and that is not an error —
it is a fact about the machine.

Consequently:

- **No real port was ever opened.**
- **No baud rate was ever driven.** 921600 for 30 minutes with byte accounting
  is unverified.
- **No cable was ever unplugged.** Hot-plug detection and auto-recovery are
  unverified.
- **No flow control was ever exercised**, because it is not implemented.

The native window, terminal, chart, spectrum, file transfer and configuration tabs have
all been launched and exercised against `VIRTUAL_IOT`, including 500 Hz
telemetry; that is UI verification, not hardware verification.

Everything that is green today is green against a mock backend. "Mock verified"
is not "hardware verified". The open hardware items, with the exact procedure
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
  virtual.go            VIRTUAL_IOT 20-channel simulator backend
internal/duckdb/        purego binding for the DuckDB C API
internal/recording/     JSONL recorder/replay + optional DuckDB mirror
internal/uikit/         terminal, 20-channel chart, spectrum plot
internal/app/           model, view (5 tabs), telemetry decoder, spectrum, config
scripts/                developer tooling (DuckDB DLL fetch)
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

MIT