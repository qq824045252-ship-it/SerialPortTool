# Acceptance report — S0 + S1

> **Historical record (2026-10-19).** This report predates the native rewrite
> landing in git. The legacy TypeScript/HTML and Python stack it mentions was
> later removed from the working tree and from `HEAD`; names such as
> `server.ts`, `public/index.html`, `.venv` and `node_modules` refer to git
> history (`125ccf1`), not to files in the repository. Git-state statements
> below ("nothing is committed", "left alone deliberately") describe that
> earlier snapshot, not the current tree.

**Repo:** `github.com/qq824045252-ship-it/SerialPortTool`
**Verified:** 2026-10-19, 16:40
**Host:** Windows, `GOOS=windows GOARCH=amd64`, Go 1.27.1
**Scope:** S0 (contract) + S1 (serial service). `internal/serial` is the whole
deliverable. `internal/uikit` is a different agent's in-flight work and is
reported separately in §1.6, not credited here.

This report fills in the acceptance matrix from
[`mygo-native-ui-assessment.md`](mygo-native-ui-assessment.md) §6 with what is
**actually** true. The assessment's own warning is the point:

> mock 验证通过 ≠ 真机待验 — "mock verified" is **not** "hardware verified".

Nothing below is marked verified unless a command in this document proves it.

---

## 1. Verification commands — verbatim output

```powershell
$env:PATH="C:\Users\servi\AppData\Local\Programs\Go\bin;C:\Users\servi\go\bin;$env:PATH"
cd C:\Users\servi\Documents\GitHub\SerialPortTool
```

### 1.1 S0+S1 scope — `internal/serial`

```text
PS> go build ./internal/serial   -> exit=0
PS> go vet   ./internal/serial   -> exit=0

PS> go test -count=1 ./...
ok  	github.com/qq824045252-ship-it/SerialPortTool/internal/serial	1.102s
?   	github.com/qq824045252-ship-it/SerialPortTool/internal/uikit	[no test files]   # see 1.6
exit=0

PS> $env:CGO_ENABLED=0; go test -count=1 ./...
ok  	github.com/qq824045252-ship-it/SerialPortTool/internal/serial	1.104s
exit=0

PS> go test -race -count=1 ./...
ok  	github.com/qq824045252-ship-it/SerialPortTool/internal/serial	2.514s
exit=0
```

`CGO_ENABLED=0` matters: MyGo builds native with no cgo, so a suite that only
passed with cgo would be worthless. It passes both ways, and clean under `-race`.

### 1.2 Format

```text
PS> gofmt -l .
internal	uikit\chart.go
internal	uikit\package.go
internal	uikit\probe_test.go
internal	uikit	erminal.go
```

**`internal/serial` is fully formatted** — `gofmt -l internal/serial` is empty.
All four listed files belong to `internal/uikit`, another agent's uncommitted
in-flight work; formatting them is theirs, not this report's.

### 1.3 MyGo tooling — the honest result

```text
PS> go tool mygo vet .
go: no such tool "mygo"
exit=2
```

**This fails, and it is a real gap.** `go.mod` now has
`require github.com/egoist/mygo v0.5.5`, but still **no `tool` directive**, so
`go tool` cannot resolve the CLI. What `mygo init --template native` normally
writes (`tool github.com/egoist/mygo/cmd/mygo` plus `go get -tool ...@latest`)
was never applied here. One command closes it:

```powershell
go get -tool github.com/egoist/mygo/cmd/mygo@v0.5.5
```

The standalone binary form works and is now **meaningful** — `internal/uikit`
imports `github.com/egoist/mygo/ui`, so the ui-lifetime analyser had real code
to look at:

```text
PS> & "C:\Users\servi\go\bin\mygo.exe" vet
exit=0        (no output)
```

**Caveat, do not skip it.** `mygo vet` only walks `GoFiles` and `CgoFiles`
(`cmd/mygo/vet_ui.go:96`), so `probe_test.go` and any future `_test.go` were
**not** analysed. And the clean result covers a three-file package that was
written in the twenty minutes before this ran. It is a real green, on a real
scope, but a small one.

```text
PS> & "C:\Users\servi\go\bin\mygo.exe" build
  MyGo!!!!! v0.5.5  build
  ○ Generating the TypeScript client
  ✗ Generating the TypeScript client  70ms

  error: go build failed:
    no Go files in C:\Users\servi\Documents\GitHub\SerialPortTool
```

**The app cannot be built or launched.** There is no root `main.go`.

### 1.4 Environment

```text
PS> go version
go version go1.27.1 windows/amd64

PS> mygo --version
mygo 0.5.5

PS> go list -m all
github.com/qq824045252-ship-it/SerialPortTool
github.com/ebitengine/purego v0.11.1
github.com/egoist/mygo v0.5.5
github.com/go-text/typesetting v0.3.5
github.com/go-text/typesetting-utils v0.0.0-20260419141703-4ffe8874dabc
github.com/hajimehoshi/go-mp3 v0.3.4
github.com/jfreymuth/oggvorbis v1.0.5
github.com/jfreymuth/vorbis v1.0.2
go.bug.st/serial v1.8.0
golang.org/x/image v0.46.0
golang.org/x/mod v0.41.0
golang.org/x/net v0.59.0
golang.org/x/sync v0.24.0
golang.org/x/sys v0.48.0
golang.org/x/text v0.43.0
golang.org/x/tools v0.51.0
exit=0

PS> mygo doctor
✓ go         go version go1.27.1 windows/amd64
✓ bun        1.4.2
✓ webview2   C:\Program Files (x86)\Microsoft\EdgeWebView\Application\155.0.4283.62
✓ makensis   C:\Users\servi\AppData\Local\mygo\nsis-3.13\Bin\makensis.exe
✓ signtool   C:\Program Files (x86)\Windows Kits\10\bin\10.0.26100.0\x64\signtool.exe
✓ gh         C:\Program Files\GitHub\GitHub CLI\gh.exe
exit=0
```

`mygo doctor` is 6/6, matching the assessment's baseline.

### 1.5 Test inventory — `internal/serial`

```text
PS> go test -list '.*' ./internal/serial    ->  90 top-level test functions
```

**90 test functions, 165 PASS entries counting subtests, 0 FAIL, 0 SKIP.**
No benchmarks, no examples, no fuzz targets. All in
`internal/serial/{backend,codec,session}_test.go`.

| File | Test funcs | Covers |
|---|---|---|
| `backend_test.go` | 34 | `RealBackend` against a `fakeDriverPort` injected through the unexported `open`/`list` seams — settings→`driver.Mode` translation, read-timeout floor, port-info mapping, natural-order sorting, flow-control refusal, error wrapping, idempotent close, DTR/RTS. **No hardware.** |
| `codec_test.go` | 25 | `ParseHex` (17 subtests: prefixes, separators, padding, long payloads), hex error taxonomy, `FormatHex`, `EncodeASCII`, `AppendNewline`, `SplitPackets`, `ChunkPacket` (ordering, pacing, cancellation), `RXBuffer` (append/snapshot/wrap/overflow/capacity/clear/concurrency). Pure functions, no I/O. |
| `session_test.go` | 31 | The whole `Session` lifecycle against `MockBackend` — open/retry/double-open, close-during-opening, idempotent and concurrent close, RX delivery, overflow, pause/resume, mid-read disconnect, quiet-line survival, deliberate-shutdown vs error classification, reconnect while the old reader exits, write refusal and counting, send ASCII/HEX, file send and cancellation, `Stats` rates on a `fakeClock`, and `TestConcurrentUseIsRaceFree`. |

The concurrency-heavy cases (`TestConcurrentUseIsRaceFree`,
`TestConcurrentCloseCallsAgree`, `TestRXBufferConcurrentAccess`,
`TestRealPortConcurrentUseIsSafe`) are exactly what the `-race` run exercises.

### 1.6 `internal/uikit` — out of scope, reported for completeness

Another agent landed this package **during** this verification run
(`package.go` 16:34:46, `terminal.go` 16:38:35, `chart.go` 16:38:24,
`probe_test.go` 16:40:08). For the record:

- It now compiles: `go build ./...` and `go vet ./...` both exit 0.
- It ships **one** test, `TestProbeAutoscroll`. That is the entire UI test
  coverage of the project.
- Its four files are unformatted (§1.2).
- It is **not credited anywhere in §3** — nothing in the acceptance matrix is
  closed by it, because none of those rows need a UI yet and none of them were
  re-measured against it.

Between 16:36 and 16:40 this repo was **red**: `internal/uikit` imported
`github.com/egoist/mygo/ui` while `go.mod` had no `require` for it, so
`go build`/`vet`/`test`/`-race` all failed on that one cause. It was fixed at
16:39 by adding the requirement. Recorded here because anyone reading an earlier
build of this repo's CI output needs to know why.

---

## 2. The one test that touches the OS

```go
// TestRealBackendPortsOnThisMachine is the only test that talks to the OS.
// It passes with no ports present, which is the normal case in CI.
func TestRealBackendPortsOnThisMachine(t *testing.T) { ... }
```

Output on this host:

```text
=== RUN   TestRealBackendPortsOnThisMachine
    backend_test.go:560: no serial ports on this machine; enumeration returned an
    empty list, which is not an error
--- PASS: TestRealBackendPortsOnThisMachine (0.01s)
```

It **enumerated zero ports**. It does not open anything.

---

## 3. Acceptance matrix — real status

Matrix from `mygo-native-ui-assessment.md` §6.

| # | Item | Assessment said | **Actual status** | Evidence |
|---|---|---|---|---|
| 1 | State machine transitions | closable | **mock-verified** | `TestOpenConnectsAndRemembersSettings`, `TestOpenFailureLandsInErrorAndRetryWorks`, `TestDoubleOpenIsRejected`, `TestCloseDuringOpeningDoesNotLeak`, `TestDisconnectMidReadLandsInError`, `TestDeliberateShutdownNeverLandsInError`, `TestQuietReadsKeepTheConnectionAlive` — all against `MockBackend`. Note there is a **fifth** state the assessment did not list: `StateClosing`. |
| 2 | HEX parsing (odd length, bad chars, empty) | closable | **mock-verified** | `TestParseHexRejectsOddLengthNamingPosition` (6), `TestParseHexRejectsBadCharacterNamingPosition` (8), `TestParseHexRejectsEmpty`, `TestParseHexErrorsAreDistinct`, `TestParseHexDecodesPairs` (17), `TestSendRejectsBadInput` (5) |
| 3 | Packet boundaries (`packetSize` / `packetInterval`) | closable | **mock-verified** | `TestSplitPackets` (7), `TestChunkPacketStreamsInOrder`, `TestChunkPacketSizeZeroSendsWhole`, `TestChunkPacketEmptyDataSendsNothing`, `TestChunkPacketWaitsBetweenPackets`, `TestChunkPacketStopsOnCancel`, `TestSendFileChunksAndPaces`, `TestSendFileStopsOnCancelAndClose` |
| 4 | Timed send precision and stop | closable | **mock-verified (packet interval only)** | `TestChunkPacketWaitsBetweenPackets` measures the interval **between** packets; `TestSendFileStopsOnCancelAndClose` proves stop. **Repeating timed send is not built** — there is no `time.Ticker` auto-send loop anywhere. The assessment overstates what S1 could close here. |
| 5 | Overflow drop count and warning | closable | **mock-verified (count yes, warning no)** | `TestOverflowDropsOldestAndCounts`, `TestRXBufferOverflowKeepsNewest`, `TestRXBufferWrapsAround`, `TestClearRXKeepsCounters`. The counter reaches the view via `Stats.OverflowBytes`; **nothing renders a warning** — there is no app UI. |
| 6 | Frame build ≤ 8 ms (`MYGO_FRAME_STATS=1`) | closable on this machine | **NOT VERIFIED — no app has ever run** | No root `main.go`, so `mygo build` fails and no window was ever opened. The only frame numbers in existence are MyGo's own, from `docs/ui/performance.md`, taken **2026-10-08 on Apple M5 / macOS arm64** with `CGO_ENABLED=0 GOMAXPROCS=1` and **CPU-rendered `ui.Tester` frames**. They do not transfer to Windows/D3D11. `TestProbeAutoscroll` is a tester-time probe, not a frame measurement. |
| 7 | 921600 baud, 30 min continuous, byte accounting | **unverified** | **BLOCKED ON HARDWARE** | No port exists on this host. Checklist §1. |
| 8 | Unplug/replug ×20 with auto-recovery | **unverified** | **BLOCKED ON HARDWARE** | No port exists. The *state* side is mock-verified (row 1) but no cable has ever been pulled. Checklist §2. |
| 9 | RTS/CTS and XON/XOFF real handshake | **unverified** | **NOT IMPLEMENTED — blocked on both code and hardware** | `RealBackend.Open` refuses both with `ErrFlowControlUnsupported` before touching the driver (`TestRealBackendOpenRefusesUnsupportedFlowControl`, `TestRealPortSetFlowControlRefusesHandshake`). The driver has no flow-control switch and actively clears handshake bits on open. **There is no code to test.** Checklist §3 specifies what to implement first. |
| 10 | CJK monospace cell alignment, real font stack | partly / **unverified** | **NOT VERIFIED** | No terminal view has been rendered on a real font stack and no cell width has been measured on this machine. Checklist §4. |
| — | App builds and launches | (implied) | **NOT VERIFIED — cannot build** | `mygo build` → `no Go files in ...`. |
| — | `go tool mygo vet` available | (brief lists it) | **NOT AVAILABLE** | `no such tool "mygo"`, exit 2. §1.3. |

### 3.1 Summary

- **Fully mock-verified: 3** of the matrix's mock-verifiable rows (1, 2, 3),
  plus **2 partial** (4, 5 — the data half is done, the presentation half is not).
- **Not verified: 6** — rows 4 (part), 5 (part), 6, 9, 10, plus "app builds" and
  `go tool mygo`.
- **Blocked on hardware: 3** — rows 7, 8, 9.

---

## 4. What is NOT verified — blunt list

- **No real serial port was ever opened.** `RealBackend.Open` compiles and is
  unit-tested against an injected fake driver, but no call has ever reached a
  physical `\\.\COMx`.
- **No baud rate was ever driven.** 921600 for 30 minutes with byte accounting
  is completely untested. The only baud rate appearing anywhere in this repo is
  9600, as the `-1`-means-default resolution in `backend.go`.
- **No flow control was exercised — and none can be.** RTS/CTS and XON/XOFF are
  not implemented. `go.bug.st/serial` v1.8.0 exposes no flow-control switch and
  both platform backends *actively disable* the handshake bits while opening
  (`serial_windows.go:412-417`, `serial_unix.go:242`). The refusal in
  `RealBackend.Open` is deliberate and correct; it is not a missing test.
- **No cable was unplugged.** Hot-plug detection, disconnect detection on real
  hardware and auto-recovery after replug are mock-verified only.
- **No application window has ever been launched on this machine.** There is no
  `main.go`; `mygo build` fails with `no Go files in ...`. Every UI row in the
  matrix is untested because there is no app.
- **Frame timing is not measured here at all.** The 8 ms threshold has *never*
  been evaluated on this Windows/D3D11 machine. The only performance baselines in
  existence are MyGo's own, taken on **Apple M5 / macOS arm64** with
  `CGO_ENABLED=0 GOMAXPROCS=1` and CPU-rendered `ui.Tester` frames. Those
  numbers do not transfer to Direct3D 11, and nothing here establishes a
  Windows baseline. (R4.)
- **No CJK cell alignment was measured.** Whether the system monospace font is
  strictly cell-aligned at 2 cells per CJK glyph after font fallback is unknown.
- **`go tool mygo vet` does not run at all.** The standalone `mygo vet` does run
  and is clean, but it excludes `_test.go` files and has only ever seen a
  three-file package. Treat it as a smoke signal, not as coverage.
- **No packaging has been attempted.** No NSIS installer, no icon, no version
  resource. `makensis` and `signtool` are present per `mygo doctor`, but nothing
  has been run through them.
- **S0's "golden JSON" contract tests were not delivered.** The assessment's S0
  row calls for `行为契约测试（golden JSON）`. There is no `testdata/`, no
  `*.golden` file and no JSON fixture anywhere in the repo. The behaviour
  contract is covered by 90 Go assertions instead — arguably stronger, but it is
  not what the plan said.
- **UI test coverage is one test.** `TestProbeAutoscroll`, in another agent's
  in-flight package.
- **Git state: nothing is committed.** `go.mod`, `go.sum`, `internal/`,
  `mygo.json`, `docs/` and `AGENT-BRIEF.md` are all **untracked**, and
  `git tag` is empty — there is no `s0` tag, no `s1` tag, and no rollback point
  of any kind for work that is described as mid-migration. Nothing in this report
  is durable yet.

---

## 5. Repository hygiene performed

Deleted — all untracked, all already covered by `.gitignore`, all dead Python:

| Path | Size | Why |
|---|---|---|
| `dist/SerialAssistant.exe` | 17,554,217 B (16.7 MiB) | PyInstaller one-file build, dated 2026-08-03, of the **deleted Python app**. Actively misleading: it is a "serial assistant" that cannot touch a serial port. |
| `build/SerialAssistant/` | 27,358,448 B (26.1 MiB) | PyInstaller build directory (`.toc` files, `base_library.zip`, `PYZ-00.pyz`, `xref`, `warn`). |
| `build/version_info.txt` | 908 B | PyInstaller `--version-file`. MyGo generates its own Windows resources from `mygo.json` (`cmd/mygo/winres.go`); it never reads this file. Verified by grepping the CLI source. |
| `build/ws_smoke_test.py` | 950 B | Python WebSocket smoke test against `ws://localhost:8001/ws` — the dead app's port and its dead protocol. |
| `src/serial_assistant/` | 6 `.pyc` files | Only `__pycache__` remained — compiled bytecode of source deleted in commit `125ccf1`. Nothing recoverable. |
| `src/` | (now empty) | Removed once empty. |

`build/` itself was **kept and is now empty**, because `mygo.json` sets
`"out": "build"` and MyGo writes its app binary and NSIS installer there. The
point of keeping it clean is precisely so the two eras cannot silently mix.
`.gitignore` now pins `/build/` at the repo root.

Total reclaimed: **44,912,665 bytes (~42.8 MiB)**. The repo's own tracked-ish
content is now ~0.4 MB excluding `.git`, `node_modules` and `.venv`.

`.gitignore` was rewritten to cover `/build/`, `/.mygo/`,
`mygo_windows_*.syso`, `.venv/`, `/src/serial_assistant/`, `__pycache__/`,
`*.pyc`, `/dist/`, `/node_modules/`, `*.tsbuildinfo` and OS noise — and
explicitly **not** `docs/`, `go.mod`, `go.sum`, `mygo.json` or `internal/`.
Verified both directions with `git check-ignore`.

**Left alone deliberately:** `server.ts`, `server.js`, `public/index.html`,
`package.json`, `tsconfig.json`, `DESIGN.md`, `metadata.json`,
`.env.example`, `.claude/`, `.venv/`, `node_modules/`, `AGENT-BRIEF.md`.
The TypeScript files are the read-only reference implementation until S7;
`AGENT-BRIEF.md` is the other agents' live brief and was not touched.

No git write command (`add`, `commit`, `rm`, `stash`) was run.
`git diff --cached` is empty.

---

## 6. Contradictions found in the plan documents

Acting on any of these as written would waste a day.

1. **`AGENT-BRIEF.md` lists `go tool mygo vet .` as a build/verify command.**
   It cannot work: `go.mod` has no `tool` directive. The brief does caveat it
   ("only after go.mod has a `tool` directive; see agent 5"), but as it sits in
   the command list it reads as runnable. `go get -tool
   github.com/egoist/mygo/cmd/mygo@v0.5.5` is the one command that closes it.

2. **`AGENT-BRIEF.md` presents MyGo as a settled part of the module.** At the
   start of this run `github.com/egoist/mygo` was **not in `go.mod` at all** —
   `go list -m all` returned only `go.bug.st/serial` and `golang.org/x/sys`. It
   was added mid-run, at 16:39, after `internal/uikit` broke the whole module
   by importing it. Anyone who had run the brief's command list between those
   two moments would have seen five different red builds for a reason the brief
   does not mention.

3. **The assessment's §5 S0 acceptance ("golden JSON") was not met.** No
   golden/fixture files exist anywhere in the repo.

4. **The assessment's state machine lists four states; the code has five.**
   `StateClosing` is a real, observable state (`session.go`), not a flag. Both
   the matrix and the description are one short.

5. **Acceptance row 4 ("timed send precision and stop") presumes a repeating
   auto-send loop.** None exists — only the one-shot paced file sender. The
   matrix overstates what S1 could close.

6. **The assessment's rollback points (`tag s0`, `tag s1`, …) do not exist.**
   `git tag` is empty and none of the Go work is committed. If a tag is the
   safety net for this migration, there is currently no net.

7. **The assessment's §1 claim that `mygo build` produced a 9.3 MB exe was
   measured on a scratch probe project, not this repo.** In *this* repo
   `mygo build` fails outright for want of a `main.go`. Reading that row as
   "MyGo builds fine here" would be wrong.

### 6.1 One thing that checked out exactly

Every line reference in `internal/serial/backend.go`'s flow-control write-up was
checked against the actual `go.bug.st/serial@v1.8.0` source and is
**accurate**: `serial.go:98-104` (`Mode` has no flow-control field),
`serial_windows.go:157-160` (the four `dcbRTSControl*` constants), `:399-403`
(DTR/RTS enable), `:412-417` (the handshake bits it clears), `:421-424`
(XonLim/XoffLim/XonChar/XoffChar), `:231` and `:269` (the `GetCommState` +
`AND OUT` + `SetCommState` blocks inside `SetDTR`/`SetRTS` that would silently
downgrade a live handshake), `:320-331` (the millisecond truncation behind the
read-timeout floor), `serial_unix.go:242`, `:397-403`, `:422-424`, and
`serial_linux.go:66`. Whoever wrote that comment read the driver source rather
than guessing, and anyone implementing S2 can use it as a specification.