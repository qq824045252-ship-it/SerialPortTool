# AGENTS.md

Operating manual for an AI coding agent on **SerialPortTool**.
Read `AGENT-BRIEF.md` for the live wave plan and `docs/` for the plan and the
acceptance evidence. This file is the contract: what the project *is*, how to
build it, and which mistakes are already known to be real.

## What this project is

A **Go + MyGo native-UI serial assistant** (route B). MyGo draws the whole
interface itself with the `github.com/egoist/mygo/ui` package — there is no
WebView2, no browser runtime, no HTML.

The legacy stack has been **removed from the working tree and from `HEAD`**: the
TypeScript/HTML simulator (`server.ts`, `server.js`, `public/index.html`,
`package.json`, `tsconfig.json`) and the older Python/FastAPI service (`.venv`,
`src/serial_assistant/`, PyInstaller `dist/`). Nothing here builds, installs or
runs them; they remain only in git history (`125ccf1` and earlier), which is
where to look when a behaviour has to be compared with the old implementation.

## Toolchain

`go` and `mygo` are **not on PATH** on this machine. Prefix every shell command:

```powershell
$env:PATH="C:\Users\servi\AppData\Local\Programs\Go\bin;C:\Users\servi\go\bin;$env:PATH"
```

| Tool | Absolute path | Version |
|---|---|---|
| go | `C:\Users\servi\AppData\Local\Programs\Go\bin\go.exe` | go1.27.1 windows/amd64 |
| mygo | `C:\Users\servi\go\bin\mygo.exe` | mygo 0.5.5 |

Module: `github.com/qq824045252-ship-it/SerialPortTool`, `go 1.27.1`.
Dependencies (`go list -m all`, verified): `github.com/egoist/mygo v0.5.5`,
`github.com/oneo-me/onevra/source v0.2026.13` (UI components and palette),
`go.bug.st/serial v1.8.0`, plus transitive `purego`, `typesetting`, `x/image`,
`x/text`, `x/sys`, and four audio-codec modules pulled in by MyGo.

## Commands

```powershell
go build ./...                          # build every package
go vet ./...                            # static analysis
gofmt -l .                              # list unformatted files (empty == good)
go test -count=1 ./...                  # the test suite
$env:CGO_ENABLED=0; go test -count=1 ./...   # matches MyGo native, no cgo
go test -race -count=1 ./...            # shared state; must be clean
go test -list '.*' ./...                # enumerate test functions
```

All of the above are green as of 2026-12-14 (330 top-level test functions); `gofmt -l .` is empty.

### `go tool mygo` works now

`go.mod` carries `tool github.com/egoist/mygo/cmd/mygo`. If a fresh checkout
reports `go: no such tool "mygo"`, restore it with:

```powershell
go get -tool github.com/egoist/mygo/cmd/mygo@v0.5.5
```

Standalone commands, which always work:

```powershell
& "C:\Users\servi\go\bin\mygo.exe" vet       # go vet ./... + MyGo ui-lifetime checks
& "C:\Users\servi\go\bin\mygo.exe" dev       # dev build with live reload
& "C:\Users\servi\go\bin\mygo.exe" build     # production app + NSIS installer
& "C:\Users\servi\go\bin\mygo.exe" doctor    # environment check (6/6 here)
```

`mygo build` produces `build/windows-amd64/SerialAssistant.exe` plus the NSIS
installer; both are git-ignored. `mygo vet` is meaningful — it walks the whole
`internal/` tree. Caveat: it only walks `GoFiles`/`CgoFiles`, so `_test.go`
files are never analysed.

## Architecture

```text
main.go                     MyGo window; installs app.Model as the view
internal/serial/            the serial layer, hardware-independent contract
  port.go      Settings, Settings.Validate, PortInfo, Port/Enumerator/Opener/Backend
  backend.go   RealBackend (go.bug.st/serial v1.8.0) + realPort wrapper
  mock.go      MockBackend/MockPort — a hardware-free backend for tests
  session.go   Session: the state machine, the reader goroutine, the counters and rates
  codec.go     ParseHex/FormatHex, SplitPackets/ChunkPacket, the RXBuffer ring
  virtual.go   VIRTUAL_IOT 20-channel simulator + AppBackend (virtual + real)
internal/uikit/             reusable native UI components
  terminal.go  virtualized rope terminal: autoscroll, pause, hex, timestamp
  chart.go     20-channel GPU chart: MinMax downsampling, axes, legend toggles
  package.go   package docs and the component contract
internal/app/               the application shell and its state
  app.go       Model, connection lifecycle, send/file/config actions, rate wiring
  view.go      header, sidebar, Terminal/Chart/File/Config tabs
  telemetry.go line-oriented telemetry decoder (CSV, key:value, JSON)
  config.go    JSON configuration import/export
  theme.go     editorial card/stat/traffic chrome
  *_test.go    model, layout and headless-UI tests
docs/                       assessment, acceptance evidence, screenshots
diagrams/                   self-contained SVG architecture/UI diagrams
```

### The `internal/serial` contract

- **`Settings`** — `Port, BaudRate, DataBits, Parity, StopBits, FlowControl,
  ReadTimeout`. The zero value is *not* valid; `Settings.Validate()` is the one
  rule both the UI form and a backend consult, so a form that accepts settings
  can always open them. `BaudRate == -1` means "ask the driver"; it is resolved
  to 9600 on the wire, because passing `-1` through becomes `uint32(0xFFFFFFFF)`
  in the Windows DCB.
- **`Port`** — one open connection: `Settings/Read/Write/SetDTR/SetRTS/Close`.
  `Read` returns `(0, nil)` on a quiet line, an error only when the connection
  is gone. `Close` is idempotent. One reader, any number of writers.
- **`Backend`** — `Enumerator` + `Opener`. Enumerating zero ports is a fact,
  not an error (`Ports()` returns an empty slice and `nil`).
- **`Session`** — owns the lifecycle. States are `Disconnected → Opening →
  Connected`, with `Error` on failure and `Closing` as a real, observable state
  so a `Close` during `Opening` joins the attempt instead of leaking a port.
  `Open` returns immediately and does the driver work on a goroutine. The UI only
  ever *reads* (`State()`, `Stats()`, `RXBuffer()`); every mutation goes through
  a `Session` method, so the state machine here is the single source of truth.
- **Rates are windowed, not per-call.** `Stats.TXRate/RXRate` are measured over
  at least `RateWindow` (250 ms) and held between measurements. The app polls
  `Stats` from several places per frame (sidebar counters and traffic meter), so
  going back to "bytes since the previous call" instantly reports 0 B/s.
- **The RX callback owns its bytes.** `onData` hands `OnRX` an independent copy:
  the reader reuses one buffer, while the app queues the bytes to `win.Update`.
  Passing the reader's slice is a real data race and garbles the terminal/chart.
- **Mock-first testing** — `MockBackend` is a real `Backend`, not a test double
  bolted on afterwards. Every `Session` behaviour — disconnect mid-read, overflow,
  pause, reconnect, close races — is proven with it, with no device. That is what
  "mock verified" means in `docs/acceptance-s0-s1.md`, and it is **not** the
  same as hardware verified.

### `internal/uikit` (delivered)

`terminal.go`, `chart.go` and `package.go`, with headless tests for both
components. They compile, `mygo vet` passes, and the chart's legend behaviour is
covered by `TestChartLegendTogglesAChannel`.

The rules that keep them working:

- Each component is a plain model struct with a `View(*ui.Context)` method —
  **not** a stored widget value.
- The chart keeps a fixed-size ring per channel, downsamples with
  `chart.MinMax`, and reuses its point buckets; do not allocate per frame.
- The legend lists **every** channel. A hidden channel keeps its row with a gray
  swatch and gray name; clicking toggles it. Hiding must not remove the row, or
  the legend has no way back.
- Headless tests use `ui.NewTester` and its clock (`tt.Advance`), never
  `time.Sleep`.
- `internal/uikit` must not import `internal/serial`'s concrete backends; it
  takes models/values so a mock can drive it.

### `internal/app`

- `Model` owns the view state. Slow work happens off the UI thread and publishes
  through the injected `Updater` (production: `win.Update`).
- **The sampling-rate control is virtual-only.** The sidebar builds it only when
  `SelectedPort == serial.VirtualIOTPortName`, and the Connected callback applies
  it only if the opened port is `VIRTUAL_IOT`. A real line's throughput follows
  its baud rate and traffic; offering the control there was a dead setting.
- The traffic meter reads `Session.Stats` (already windowed) and the sidebar asks
  for a frame every `serial.RateWindow`, so a silent line decays to 0 instead of
  freezing at its last reading.
- **Layout budget: 1120×760.** The sidebar must fit without clipping and the
  terminal send bar keeps at least 24 px to the window bottom/right. Tests:
  `TestSidebarFitsAtDefaultWindowSize`, `TestSamplingRateControlIsVirtualOnly`,
  `TestTerminalTabKeepsBottomMargin`.

### Settings live in one rail, in one order

The instrument tabs used to grow three different settings surfaces: a 280 px chart
drawer with its own ✕, and a 330 px spectrum drawer. Same controls, look-alikes.

- **`internal/app/settings_rail.go` is the only rail.** `settingsRail(c, title,
  hint, scroll, body)` fixes the width (`settingsRailWidth = 320`), the title, the
  one-line contract hint and the scroll state; `settingsSection` names a group and
  states when it takes effect (`即时生效` / `应用后生效` / `工具栏按钮布防`).
- **One toggle, spelled the same.** `settingsToggleLabel(open)` returns
  `设置 ▾` / `设置 ▴` on every tab, and the tab's toolbar owns it — a rail never
  draws a second close button. `ChartSeriesOpen` and the second chart drawer are
  gone; channel visibility and renames are a `通道` section of the same rail.
- **Section order is the same everywhere**: 采集 → 触发/选区 → 显示 → 测量 →
  参考与导出. An apply button belongs to the group it applies, not to the bottom
  of a panel that also holds unrelated fields.
- **A captioned control is a column.** `settingsSelect`/`settingsField` put the
  caption above its trigger; dropping a caption and a drop-down into one `ui.Row`
  truncates both to a dash (seen in the 显示 group).

Layout tests: `TestSpectrumFullViewReferenceAndLayout`,
`TestSpectrumAdvancedControlsAndPlotSpace`, `TestApplyButtonsKeepPendingFormValues`.

### The frequency window has one source of truth

The spectrum tab sits immediately after 实时曲线 (终端 / 实时曲线 / 频谱 /
文件传输 / 配置): it is the frequency view of the same samples, so putting the
chart and the spectrum at opposite ends of the tab strip is a product bug, not a
layout preference.

- **Gestures edit the form.** `SpectrumPlot.SetFrequencyRangeHandler` mirrors a
  wheel zoom, a drag pan and a double-click reset into `FreqLow/FreqHigh`; the
  next build feeds the same numbers back through `spectrumDisplay`. Never let
  the drawn axis and the typed range be two competing windows.
- **Automatic stays automatic.** A window as wide as the data, or `0–0`, stores
  the automatic range, so a later FFT-size change still spans the full band.
  Clamp to the data bounds, keep at least full/2048 of span, and keep the
  frequency under the pointer fixed while zooming.
- **Ticks carry units.** `frequencyTicks` labels round values through
  `spectrumFrequencyLabel` (Hz/kHz/MHz), and the dB limits are the drawn
  vertical axis. A bare bin index or an unlabeled decimal is not an instrument
  axis.

Regression tests: `TestSpectrumWheelZoomAnchorsDragPansAndDoubleClickResets`,
`TestSpectrumAxisGesturesWriteDisplayFields`, `TestSpectrumFrequencyTicksUseUnits`,
`TestTabsReachableAtMinimumWindowSize`.

### Time base and frequency axis are measured, never assumed

Every Hz the spectrum reports is derived from the time between
frames, so that interval has to come from the line, not from the form.

- **One read is not one sample.** `Model.packetTimes` divides the interval since
  the previous read across the packets the read contained, last packet at the
  read's own timestamp. A burst that follows a long pause is compressed to the
  observed cadence, so a five-second stall is never spread into five seconds of
  invented samples. Without this, twenty lines in one read share one timestamp
  and the spectrum measures nothing.
- **The cadence is a median, not a mean.** `cadence` keeps the last 128
  inter-frame intervals, reports their median, the median absolute deviation as
  `jitter`, and counts interruptions (an interval over 1.5× the median). One
  stall must not rescale every past sample.
- **A measured cadence replaces the assumed rate.** After 16 frames
  `Model.lockCadence` rebuilds the spectrum analyzer (`spectrumLockRate`) when it
  disagrees with the arrival cadence by more than 1% (5% on a jittery line). The
  capture restarts: samples stamped with the old step must not be mixed into a
  window measured on the new one. This is
  what keeps `1 Hz × (assumed/actual)` from being reported as fact — the failure
  the old code shipped.
- **The virtual device's known grid is the exception.** `VIRTUAL_IOT` emits on
  the interval its sample-rate control selects and delivers several due lines per
  read. `Model.virtualGridSampling` makes `packetTimes` stamp every line from that
  configured step instead of splitting the read span, and `lockCadence` leaves
  both instruments alone; otherwise the batch spacing (5 ms for a 2 ms grid) was
  measured as ~562 Hz with invented jitter and gaps. Headers say
  `虚拟设备固定网格 … 按配置` rather than `已按实测锁定`, and the spectrum reports
  its gap count as unknown because a read says nothing about line spacing.
  Regression test: `TestVirtualFixedGridIgnoresBatchArrivals`.
- **A real gap is a gap.** A sample more than 1.5 steps late restarts the
  spectrum's FFT window at the arrival instead of folding the missing interval
  into a frame that never existed. The old
  "discontinuity" checks compared synthetic timestamps and could never fire.
- **dB limits are the axis.** `SpectrumPlot.lineBounds` returns `dbMin/dbMax`
  when dB is on: a lower/upper limit the user typed must be the axis drawn, in
  the line plot as well as the heatmap. The heatmap labels time with the
  capture's clock (`SetHistoryTiming`), not a relative t=0 that moves.

Regression tests: `TestMeasuredCadenceCorrectsBothAxes`,
`TestBatchReadUsesPerLineCadence`, `TestRealGapStartsANewSegment`,
`TestPacketTimesSplitOneRead`, `TestSpectrumRefusesClockGoingBackwards`.

## MyGo rules that prevent real bugs

- **Elements are single-build-pass values.** Never store an `ui.Element` in a
  struct or field. Store a `ui.Handle` (`.Bind(&handle)`) plus your own model
  fields, and rebuild each frame.
- **Slow I/O never runs on the UI thread.** Enumeration, `Open`, `Read` and file
  sends go on goroutines; publish results with `win.Update(func(){ ... })`, which
  hops to the main thread. `win.Invalidate()` only redraws.
- **Headless UI tests use `ui.NewTester(view, w, h)`** and the tester's own
  clock: `tt.Advance(d)` — never `time.Sleep`. `tt.Click`, `tt.Type`,
  `tt.HasText`, `tt.Texts`, `tt.Find`, `tt.Frame`, `tt.FramePending()`.
- **`mygo vet` catches stored build values** — the class of bug where a value
  built during one frame is reused in the next and goes stale. Run it whenever
  `internal/uikit` exists.
- Virtualise anything long: `ui.ListState` + a builder that constructs only the
  visible rows. `ui/chart.MinMax` downsamples per pixel column;
  `Painter.StrokePolyline` submits the polyline in one call.
- Terminal text goes through `ui.NewTextBuffer` (a rope with `Snapshot()`,
  `LineCount()`, `Replace(start, end, s)`, `Set`) rendered by `ui.TextAreaBuffer`.
- `MYGO_FRAME_STATS=1` logs any frame over 8 ms; `MYGO_FRAME_STATS=4` sets
  another threshold in ms.

## Gotchas found the hard way

- **A port handed out by `MockBackend` starts open.** `Open` returns a live
  `MockPort` with `isOpen: true`. Do not "fix" this by having tests close it
  first — that models nothing.
- **Flow control is deliberately not implemented.** `Settings.FlowControl`
  accepts `FlowRTSCTS` and `FlowXonXoff`, but `RealBackend.Open` refuses both
  with `ErrFlowControlUnsupported`, *before* touching the driver, so a port is
  never briefly opened in the wrong mode. This is gap G2 / risk R2 in
  `docs/mygo-native-ui-assessment.md`, and `internal/serial/backend.go` carries
  the full write-up: the exact DCB and termios constants to program, per
  platform. **Do not remove the refusal** — `go.bug.st/serial` actively disables
  handshake bits on open (`serial_windows.go:412-417`, `serial_unix.go:242`), so
  opening "successfully" with handshake requested would give a port that
  silently disagrees with the form the user filled in.
- **The driver actively disables handshake.** Read the block comment above
  `flowControlApplier` in `backend.go` before touching anything on that path.
  Trap already documented there: once handshake is live, the driver's
  `SetDTR`/`SetRTS` rewrite the DCB control bits and will silently downgrade
  `RTS_CONTROL_HANDSHAKE` back to `RTS_CONTROL_ENABLE`.
- **Driver read timeout floor is 1 ms.** The Windows driver truncates to whole
  milliseconds and a zero `ReadTotalTimeoutConstant` makes `ReadFile` return
  immediately; a sub-millisecond bound would turn the reader into a spin.
- **Enumeration returns nothing on this machine.** `Ports()` is empty here, and
  that is not an error. Nothing about a real port can be proven on this host.
- **The legacy stack is history, not source.** It was removed from the working
  tree and `HEAD`; `git show 125ccf1:server.ts` or
  `git show 17666ed:src/serial_assistant/serial_manager.py` only if a behaviour
  must be compared. Never reintroduce Node, npm or Python into the build.