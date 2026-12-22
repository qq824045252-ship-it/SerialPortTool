# SerialPortTool — Agent Work Plan (MyGo native UI rewrite)

> 2026-12-22 release: Phases 0–3 are complete (v0.1.0–v0.4.2), with v0.4.1
> review fixes and the v0.4.2 sidebar-label / idle-framing runtime fixes. The module is
> `github.com/qq824045252-ship-it/SerialPortTool`; the Linux build is verified
> on this host with 418 top-level tests. Phase 0 split `internal/telemetry` /
> `internal/spectrum`; Phase 1 added StableID, StateReconnecting auto-reconnect,
> DTR/RTS initial levels, baud 50..12M, ghost ttyS filter, permission/busy
> hints, port watcher and CLI flags; Phase 2 added `internal/framing`,
> `internal/commands` presets/checksums, terminal search/filter/highlight,
> GBK/Latin-1, export/copy, shortcuts and config_version 1 with atomic write;
> Phase 3 added JustFloat/Modbus RTU/binary template decoders, `VIRTUAL_IOT_BIN`,
> the full JustFloat→chart/FFT→SQLite→Parquet chain test and
> `docs/DATA_FORMAT.md`. The S0–S7 plan below is historical.

Toolchain on this Linux host: `go` on PATH (go1.27.x), MyGo via `go tool mygo`
(pinned v0.5.5 in `go.mod`). Historical Windows paths are kept only for old
logs.

## Build / verify commands
- go build ./...
- go vet ./...
- go test ./...
- go test -race ./...            (for shared state)
- CGO_ENABLED=0 go test ./...    (matches MyGo native, no cgo)
- go tool mygo vet .             (works: go.mod has the tool directive)
- mygo dev / mygo build          (dev/build; needs PATH with go)

## Shared contract (ALREADY WRITTEN — do not edit without reporting)
internal/serial/port.go   — Settings, Validate, PortInfo, Port/Backend interfaces,
                            FlowControl/Parity/DataBits/StopBits, State constants
internal/serial/mock.go   — MockBackend/MockPort for hardware-free tests

## Verified MyGo API facts (from v0.5.5 source; do not re-derive)
- View: func(c *ui.Context); window Content: ui.View(app.view)
- Window: mygo.NewWindow(mygo.WindowOptions{Title,Width,Height,MinWidth,MinHeight,StateKey,Content}); win.Update(func(){}) is async to main thread; win.Invalidate() redraws only
- Threading: slow I/O off UI thread; publish via win.Update; c.Invalidate()/c.After(d)/c.AnimationFrame() for frames
- Elements are single-build-pass values — NEVER store ui.Element; store ui.Handle + model fields
- Test headless: ui.NewTester(view, w, h); tt.Click("text"), tt.Type, tt.HasText, tt.Texts, tt.Find, tt.Advance(d), tt.Frame, tt.FramePending()
- Lists: ui.ListState + virtualized builder (builds only visible rows)
- Terminal text: ui.NewTextBuffer(s) -> *ui.TextBuffer (rope, Snapshot(), LineCount(), Replace(start,end,s), Set); ui.TextAreaBuffer(c, buf) renders it
- Chart: ui/chart.Plot, chart.NewLinear, chart.MinMax (downsample per pixel col), chart.LineInto, chart.CurveLinear/Monotone, chart.Select; Painter.StrokePolyline(pts, width, color) for per-frame lines
- Text styling: ui.Text(c, s).FontSize(n).Bold().TextColor(col).NoWrap(); Font("monospace")
- Layout: ui.Column/ui.Row(...).Fill().Gap(n).Padding(n).Children(func(){...}); .Width()/.Height()/.Grow()
- Controls: ui.Button/PrimaryButton(c,label).Clicked()/OnClick(fn); ui.TextInput(c,&s); ui.Checkbox(c,&b,label); ui.Select; ui.NumberInput; ui.Toggle; ui.Switch
- Toast: ui.Toast; Dialog: ui.Dialog / ui.AlertDialog; overlays take focus + Escape
- Theme: c.Theme() -> t with t.Accent, t.TextMuted, t.Border, t.Surface, etc.
- Identity: c.Key(k) before construction for stable state; .Bind(&handle) for persistent identity

## Plan reference
docs/mygo-native-ui-assessment.md (S0-S7). Delivered:
- S0: Contract & Interfaces (internal/serial/port.go, mock.go)
- S1: Serial Backend & Session (internal/serial/backend.go, session.go, codec.go, virtual.go)
- S2: Flow control refusal & documented shim specification
- S3: UI Shell & Window (internal/app/view.go, main.go)
- S4: Native Terminal (internal/uikit/terminal.go)
- S5: Realtime Waveform Chart (internal/uikit/chart.go, app/telemetry.go)
- S6: Full interactions (Timed send, File transfer, Config import/export, Stats)
- S7: Build & Packaging (historical Windows exe/NSIS; current Linux release uses `go tool mygo build`)
