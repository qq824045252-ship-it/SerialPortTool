# SerialPortTool — Agent Work Plan (MyGo native UI rewrite)

> 2026-12-20 update: recording is now SQLite-only (`internal/recording`, one
> `.db` per segment, WAL + configurable FULL/NORMAL/OFF, configurable batch
> rows/ms); JSONL and the DuckDB mirror were removed. Recording exports CSV /
> Parquet / raw `.bin`, rotates segments at an optional size cap with
> current-session retention, and both telemetry and raw replay can follow the
> recorded timestamps (2 s cap). The terminal bounds a single newline-free line
> at 2048 runes by default (configurable in the UI/config; MyGo caret layout is
> quadratic in line length). Current tree has 366 top-level tests; see
> `README.md` and `docs/recording-integration.md`. The S0–S7 plan below is
> historical.

Toolchain (NOT on PATH — use absolute paths):
- go:      C:\Users\servi\AppData\Local\Programs\Go\bin\go.exe
- mygo:    C:\Users\servi\go\bin\mygo.exe
- PATH fix: $env:PATH="C:\Users\servi\AppData\Local\Programs\Go\bin;C:\Users\servi\go\bin;$env:PATH"

Module: github.com/qq824045252-ship-it/SerialPortTool  (Go 1.27.1, no cgo)
MyGo:   github.com/egoist/mygo v0.5.5  (source: C:\Users\servi\go\pkg\mod\github.com\egoist\mygo@v0.5.5)
Serial: go.bug.st/serial v1.8.0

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
- S7: Build & Packaging (mygo build -> SerialAssistant.exe + Setup NSIS installer)
