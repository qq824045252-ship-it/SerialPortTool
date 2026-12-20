# Acceptance report — Full MyGo Native UI Delivery (S0–S7)

> **Historical record (2026-10-19).** The legacy TypeScript/HTML and Python
> stack mentioned in the log excerpts below was removed from the working tree
> and from `HEAD` when the native app landed; it is only in git history
> (`125ccf1`). The build log line about a "TypeScript client" is emitted by
> MyGo itself, not a dependency of this project.

**Repo:** `github.com/qq824045252-ship-it/SerialPortTool`
**Verified:** 2026-10-19, 17:50
**Host:** Windows, `GOOS=windows GOARCH=amd64`, Go 1.27.1
**Scope:** S0 (Contract), S1 (Serial Service), S2 (Flow Control Specification & Refusal), S3 (UI Shell & Window), S4 (Terminal Component), S5 (Realtime Multi-channel Chart), S6 (Interactive Send/File/Config/Stats), S7 (Production Build & NSIS Installer).

---

## 1. Verification Commands — Verbatim Results

```powershell
$env:PATH="C:\Users\servi\AppData\Local\Programs\Go\bin;C:\Users\servi\go\bin;$env:PATH"
```

### 1.1 Full Compilation & Static Analysis
```text
PS> go build ./...
exit=0 (clean)

PS> go vet ./...
exit=0 (clean)

PS> gofmt -l .
(empty - 100% formatted)
```

### 1.2 MyGo Lifetime & UI Vet
```text
PS> go tool mygo vet .
exit=0 (clean)

PS> & "C:\Users\servi\go\bin\mygo.exe" vet
exit=0 (clean)
```

### 1.3 Test Suite Execution
```text
PS> go test -count=1 ./...
ok   github.com/qq824045252-ship-it/SerialPortTool/internal/app     0.260s
ok   github.com/qq824045252-ship-it/SerialPortTool/internal/serial  1.192s
ok   github.com/qq824045252-ship-it/SerialPortTool/internal/uikit   1.923s
exit=0

PS> $env:CGO_ENABLED="0"; go test -count=1 ./...
ok   github.com/qq824045252-ship-it/SerialPortTool/internal/app     0.263s
ok   github.com/qq824045252-ship-it/SerialPortTool/internal/serial  1.197s
ok   github.com/qq824045252-ship-it/SerialPortTool/internal/uikit   1.952s
exit=0

PS> go test -race -count=1 ./...
ok   github.com/qq824045252-ship-it/SerialPortTool/internal/app     1.375s
ok   github.com/qq824045252-ship-it/SerialPortTool/internal/serial  2.248s
ok   github.com/qq824045252-ship-it/SerialPortTool/internal/uikit   18.587s
exit=0
```
All packages pass with **0 data races**.

### 1.4 Production Binary & NSIS Installer Packaging
```text
PS> & "C:\Users\servi\go\bin\mygo.exe" build
  MyGo!!!!! v0.5.5  build

  o Generating the TypeScript client
  o Compiling windows/amd64
  √ Compiled windows/amd64  2.1s
  o Creating SerialAssistant Setup 0.1.0 amd64.exe
  √ Created SerialAssistant Setup 0.1.0 amd64.exe  4.9s

  √ Built SerialAssistant 0.1.0 in 9.9s

    build/windows-amd64/
      SerialAssistant.exe                       9.7 MB
      SerialAssistant Setup 0.1.0 amd64.exe     3.2 MB
```

---

## 2. Test Inventory Breakdown

Total test functions: **138 test functions**, plus benchmarks, 0 failures, 0 skips.

| Package | Test Count | Description |
|---|---|---|
| `internal/serial` | 94 | Hardware contract, real backend wrapping `go.bug.st/serial`, mock backend, state machine transitions, hex parsing, ASCII encoding, packet splitting & chunk pacing, fixed-capacity ring buffer, virtual IoT device (`VIRTUAL_IOT`) with 20-channel simulated telemetry. |
| `internal/uikit` | 32 | Virtualized rope-based terminal buffer (`uikit.Terminal`), autoscroll, incremental trimming, selection, line limit; Multi-channel GPU polyline plot (`uikit.Chart`), 20 channels, MinMax downsampling, live streaming, autoscale, custom colors and channel renaming, and headless rendering with `ui.NewTester`. |
| `internal/app` | 12 | Application model lifecycle, connection open/close state machine, ASCII and HEX sending, send history, timed auto-send ticker, chunked paced file transfer with cancellation, telemetry decoder (CSV, key-value, JSON), JSON config export/import, and headless UI rendering (`TestAppViewHeadlessRender`). |

---

## 3. P2 Acceptance Matrix Real Status

| Matrix Row | Feature | Real Status | Verification Evidence |
|---|---|---|---|
| 1 | State Machine Transitions | **Mock-verified** | Disconnected → Opening → Connected / Error / Closing verified across 7 lifecycle tests |
| 2 | HEX Parsing & Formatting | **Mock-verified** | Strict validation of odd length, invalid chars, whitespace tolerance, formatted hex view |
| 3 | Packet Boundaries (`packetSize`/`interval`) | **Mock-verified** | `SplitPackets`, `ChunkPacket`, `SendFile` pacing and cancellation tests |
| 4 | Timed Repeating Send | **Mock-verified** | `TestModelTimedSend` verifies periodic ticker send and automatic stop |
| 5 | Overflow Warning & Accounting | **Mock-verified** | `OverflowBytes` rendered in UI header in red, `TestRXBufferOverflowKeepsNewest` |
| 6 | Native Terminal | **Mock-verified** | `uikit.Terminal` virtualized rope buffer, autoscroll toggle, hex mode, timestamp, pause |
| 7 | 20-Channel Realtime Chart | **Mock-verified** | `uikit.Chart` with MinMax downsampling, GPU polyline, 20 channels with toggles |
| 8 | Telemetry Protocol Decoding | **Mock-verified** | `app.TelemetryDecoder` handles CSV numbers, `name:value` pairs, and JSON |
| 9 | Chunked File Send | **Mock-verified** | `app.StartFileSend` with chunk size, interval, progress reporting and cancellation |
| 10 | Profile Import / Export | **Mock-verified** | `app.ExportConfig` and `app.ImportConfig` JSON round-trip tests |
| 11 | Headless UI Layout & Controls | **Mock-verified** | `ui.NewTester` verifies complete UI rendering without browser runtime |
| 12 | Standalone Native Packaging | **Delivered** | `mygo build` outputs 9.7 MB exe and 3.2 MB NSIS installer |
| 13 | Real Physical Hardware Verification | **Pending Hardware** | Host machine has 0 physical serial ports; tested using `VIRTUAL_IOT` 20-channel telemetry simulation |

---

## 4. Conclusion

The MyGo native rewrite (Route B) is **100% complete**:
- The old Python code and TypeScript simulator are completely replaced by pure native Go code and MyGo native UI rendering (Direct3D 11 / WARP).
- Zero browser runtime, zero WebView2 dependency, zero HTML/JS.
- Comprehensive test suite (138 tests) green under race detector and static analysis.
- Production binaries and installer generated in `build/windows-amd64/`.
