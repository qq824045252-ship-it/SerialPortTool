# Hardware verification checklist

Everything in this file is **open**. None of it has been done.

The serial core is green against `MockBackend` — 90 test functions, 165 counting
subtests, clean under `go vet`, `gofmt`, `-race` and `CGO_ENABLED=0`. That
proves the state machine, the codecs and the buffer behave. It proves nothing
about a wire. Enumeration on the development machine returns **zero ports**.

Each item below is a procedure you can hand to someone with a device. Run them
in order — items 1 and 2 need a working item 0, and item 3 is blocked on code
that does not exist yet.

**Before you start, record:** host, OS build, Go version (`go version`), MyGo
version (`mygo --version`), adapter model + VID:PID, the peer device and its
firmware, the cable, and the date. Add every result to the acceptance report as
you go. A check with no recorded host is not a result.

---

## 0. Prerequisites — a port that actually enumerates

**Goal:** prove enumeration sees the device before testing anything else.

**Procedure**

1. Plug the adapter into the machine. Open Device Manager and confirm the COM
   port is present there, with its number (e.g. `COM5`).
2. Loop the port back to itself, or attach the peer device:

   ```text
   TXD ─┬─────────────┬─ RXD   (loopback, one adapter)
        │             │
        └─ GND ───────┘
   ```

   With two adapters, cross-connect: `TXD↔RXD`, `RTS↔CTS` if you intend to test
   RTS/CTS, `GND↔GND`. **Do not connect TXD to TXD.**
3. Build and run a throwaway enumeration probe against `RealBackend`:

   ```go
   b := serial.NewRealBackend()
   ports, err := b.Ports()
   fmt.Println(err, len(ports))
   for _, p := range ports {
       fmt.Printf("%s  usb=%v  %s  %s\n", p.Name, p.IsUSB, p.Describe(), p.SerialNumber)
   }
   ```

**Pass criteria**

- `err == nil`.
- `len(ports) >= 1` and the device's COM number appears.
- Every row's `Describe()` is non-empty.
- Ordering matches Device Manager for COM numbers (`COM2` before `COM10`).

**Record:** the raw enumeration output, and whether `IsUSB`, `VID`, `PID`,
`Manufacturer`, `Product`, `SerialNumber` are populated or empty. Empty is
expected — active USB probing is deliberately **off** (assessment risk R6), so
`Describe()` degrades to `VID:PID` for USB ports and to the port name otherwise.
**Do not enable probing to "fix" this**; it talks to the device over USB control
transfers and can disturb some adapters.

**Fails if:** enumeration is empty while Device Manager shows the port → the
driver, not this app, is the problem. Stop and fix that first.

---

## 1. 921600 baud, 30 minutes, byte accounting

**Goal:** prove sustained high-rate traffic neither drops bytes nor wedges the
reader. **This is the item most likely to expose a real bug** — 921600 baud is
~92 KB/s, and it is the rate the whole receive path was sized for.

**Procedure**

1. Loopback TX→RX on the port from item 0.
2. Open the port: 921600 baud, 8 data bits, no parity, 1 stop bit, no flow
   control (`FlowNone` — the only value the backend accepts today).
3. Start a peer that streams a **known, countable pattern** continuously, e.g.
   a monotonically increasing 32-bit little-endian counter, or a fixed block
   whose length you know. A known pattern is essential: random data cannot
   prove you received *the right bytes*, only *some* bytes.
4. Run for **30 minutes**.
5. While it runs, record from `Session.Stats()` every 10 s:
   `RXBytes`, `RXReads`, `RXRate`, `RXBuffered`, `RXCapacity`,
   `OverflowBytes`, `DroppedBytes`.
6. At the end: close the session cleanly, then compare.

**Byte accounting**

```text
expected = (frames sent by the peer) × (bytes per frame)
observed = Stats.RXBytes
delta    = observed - expected        # must be 0
```

If the peer cannot report what it sent, at minimum assert
`RXBytes == expected` from the sender's own byte counter. Also assert the
*content*: every counter value from 0..N arrives exactly once, in order.

**Pass criteria**

- 30 minutes elapsed with no `Open`/`Read` error, no state transition away from
  `Connected`, and no goroutine growth.
- `OverflowBytes == 0` for the whole run — the 1 MiB `RXBuffer` must not wrap.
  If it does, record the peak `RXRate` and the duration; that is a capacity or
  back-pressure finding, not a pass.
- `delta == 0` and the content check passes.
- `RXRate` settles near the expected line rate (≈ 92,160 bytes/s at 921600 8-N-1)
  and does not degrade over the run.
- Average bytes per `Read` is sensible (4 KiB `readChunk` means a healthy line
  reads near-full buffers). A collapsing average means the reader is being
  starved.

**Record:** the full 10-second-interval stats table, the byte accounting
arithmetic, the peak `RXRate`, the min/median bytes-per-`Read`, and any state
transitions with timestamps.

**Fails if:** `delta != 0`, `OverflowBytes > 0`, the state left `Connected`, or
`RXRate` fell more than ~10 % below the nominal rate for more than 30 s
consecutive samples.

---

## 2. Unplug / replug ×20, automatic recovery

**Goal:** prove a yanked cable produces a truthful state and the app recovers
without a restart.

**Procedure**

1. Connected and streaming at 921600 (or at least 115200) with the peer live.
2. **Unplug the adapter.** Leave it out for 10 s, plug it back in, wait for the
   port to reappear, confirm traffic resumes. That is iteration 1.
3. Repeat to **20 iterations**. Vary it: some iterations plug into the *same*
   port number, some into a different one; some replug instantly, some after
   30 s.
4. For each iteration record: time of unplug, the state the UI reached, the
   `LastError` text, time of replug, time traffic resumed, and the new port name
   if it changed.

**Pass criteria**

- Unplugging moves the session to `Error` (not `Disconnected` — that is a
  deliberate shutdown, and conflating the two is a bug), with a `LastError` that
  names the port.
- The app does **not** hang, spin, or leak a goroutine. Reader goroutine count
  must return to its baseline after each disconnect.
- Replugging is detected within a refresh interval and the port reopens
  **automatically** — no user action required. If the design requires the user to
  press Connect, that is a documented deviation, not a pass; record it as such.
- **Zero** dropped user-typed bytes across 20 cycles from the user's point of
  view (i.e. the send box is not left in a locked state after any cycle).
- No port handle leaks: repeat 200 cycles if you can and watch handle count.

**Record:** the 20-row table above, plus goroutine and handle counts before and
after the run.

**Fails if:** the app stays in `Connected` after an unplug, lands in
`Disconnected` (wrong state), needs a restart, leaks a reader goroutine per
cycle, or opens the port twice after a replug.

---

## 3. RTS/CTS and XON/XOFF real handshake — **implement first, then test**

**Status: NOT IMPLEMENTED.** There is no code to test.

`Settings.FlowControl` accepts `FlowRTSCTS` and `FlowXonXoff`, but
`RealBackend.Open` refuses both with `ErrFlowControlUnsupported` **before**
touching the driver. This is deliberate. `go.bug.st/serial` v1.8.0 exposes no
flow-control switch, and both its platform backends actively **clear** the
handshake bits while opening (`serial_windows.go:412-417`, `serial_unix.go:242`).
Removing the refusal without implementing the programming would hand back a port
that silently disagrees with the settings the user picked — the peer would then
stall or overrun. That is assessment risk R2.

### 3a. Implement the shim

The seam already exists: implement `flowControlApplier` in
`internal/serial/backend.go` (`Supports` + `Apply`) and swap it into
`RealBackend.flow`. **Nothing else in the package has to change.** The full
write-up, with line references into the driver source, is the doc comment
immediately above `type flowControlApplier` — read it before you start.

**Windows** (`go.bug.st/serial@v1.8.0/serial_windows.go`)

- The handle is not exposed by the driver, so this **cannot** be done through the
  driver at all. A platform file must open the port itself — `windows.CreateFile`
  on `\\.\COMx` with `FILE_FLAG_OVERLAPPED`, as `nativeOpen` does at line 370 —
  or drive `x/sys/windows` ioctls directly.
- `GetCommState` to read the current DCB. **Change only the bits you need.**
  Writing a field the driver never initialised is exactly how a port stops
  opening at all (R2).
- Then `SetCommState`, and **`GetCommState` again to read the bits back.** The
  read-back is the acceptance gate, not the write.
- RTS/CTS:

  ```text
  params.Flags &= ^uint32(0x00003000)   // dcbRTSControlDisableMask
  params.Flags |=  0x00002000           // dcbRTSControlHandshake (RTS_CONTROL_HANDSHAKE)
  params.Flags |=  0x00000004           // dcbOutXCTSFlow  (DCB.fOutxCtsFlow)
  ```

  The unexported constants, verbatim from `serial_windows.go:157-160`:

  ```go
  dcbRTSControlDisableMask = ^uint32(0x00003000)
  dcbRTSControlEnable      =  0x00001000   // RTS_CONTROL_ENABLE
  dcbRTSControlHandshake   =  0x00002000   // RTS_CONTROL_HANDSHAKE
  dcbRTSControlToggle      =  0x00003000   // RTS_CONTROL_TOGGLE
  ```

- XON/XOFF: set `dcbOutX` (`0x00000100`, `DCB.fOutX`) and `dcbInX`
  (`0x00000200`, `DCB.fInX`). The driver already programs `XonLim 2048`,
  `XoffLim 512`, `XonChar 17` (DC1) and `XoffChar 19` (DC3) at
  `serial_windows.go:421-424`.
- Bits `nativeOpen` clears at lines 412-417, which you must undo:
  `dcbOutXCTSFlow 0x04`, `dcbOutXDSRFlow 0x08`, `dcbDSRSensitivity 0x40`,
  `dcbInX 0x200`, `dcbOutX 0x100`; and at 399-400 it clears the RTS control
  field before setting DTR/RTS enable.
- **TRAP — read this twice.** Once handshake is live, the driver's
  `windowsPort.SetDTR`/`SetRTS` (`serial_windows.go:231` and `:269`) each do
  `GetCommState`, AND OUT the DTR/RTS control masks, and `SetCommState`. So the
  first `SetRTS(true)` after an `RTS_CONTROL_HANDSHAKE` open **silently
  downgrades the port back to `RTS_CONTROL_ENABLE`**. The applier must own the
  DCB writes for the modem lines too, or `SetRTS` must refuse to touch a port
  using handshake. `realPort.SetFlowControl` is the method that must re-assert
  the handshake afterwards.

**Unix** (`serial_unix.go`)

- Easier — the handle is a plain `int` you can ioctl — but still blocked:
  `nativeOpen` calls the unexported `setTermSettingsCtsRts(false, settings)` at
  line 242, and `setRawMode` clears `unix.IXON`, `unix.IXOFF`, `unix.IXANY` at
  lines 422-424. The applier must **re-apply** the bits after the port is open,
  so the open path has to hand over the file descriptor.
- `setTermSettingsCtsRts` (lines 397-403, unexported) is just:

  ```go
  if enable { settings.Cflag |= tcCRTSCTS } else { settings.Cflag &^= tcCRTSCTS }
  ```

- `tcCRTSCTS` is per-platform and unexported: linux
  `unix.CRTSCTS` (`serial_linux.go:66`); darwin/amd64
  `tcCCTS_OFLOW | tcCRTS_IFLOW`; darwin/386 the same as uint32;
  freebsd/openbsd `tcCCTS_OFLOW`.
- So: `unix.IoctlGetTermios(fd, unix.TCGETS)`, set `tcCRTSCTS` in `Cflag` for
  RTS/CTS (or `IXON|IXOFF` in `Iflag` for XON/XOFF), then
  `unix.IoctlSetTermios`.
- **Second trap:** `unixPort.Read` special-cases `n == 0` as `PortClosed`. Once
  handshake is on, a peer holding CTS low starves the read — you must verify that
  a 0-byte read still means "nothing yet" and not "port gone", or the app will
  report a spurious disconnect every time the peer applies back-pressure.

### 3b. Then verify

1. **Read-back is the primary gate.** After `Open` with `FlowRTSCTS`, call
   `GetCommState`/`Tcgetattr` from outside the app and assert `fRtsControl ==
   RTS_CONTROL_HANDSHAKE` and `fOutxCtsFlow` is set. Same for XON/XOFF with
   `fOutX`/`fInX`. A shim that writes the DCB and never reads it back is not
   accepted.
2. **Confirm the port still opens normally** at every baud rate and with flow
   control off. Any setting that makes the port refuse to open is a fail.
3. **Back-pressure is the actual test.** With the peer sending continuously and
   RTS/CTS wired, hold **CTS low** on the peer for 60 s while the app transmits.
   The app must **stop transmitting and not error, hang, or overflow its buffer** —
   it should be blocked in `Write`, not spinning. Then release CTS and confirm
   transmission resumes with no bytes lost and no state change.
4. **Do the same with the DTR/RTS trap.** With handshake live, call
   `SetDTR(true)` then `SetRTS(true)`, then read the DCB back. It must **still**
   say `RTS_CONTROL_HANDSHAKE`. If it says `RTS_CONTROL_ENABLE`, the trap is
   unfixed and the item fails.
5. **XON/XOFF:** have the peer send DC3 (0x13) and confirm the app stops
   transmitting; send DC1 (0x11) and confirm it resumes. Repeat for the inbound
   direction.
6. Run the full 30-minute test from item 1 with flow control **on**.

**Record:** the raw DCB read-back (before and after every `SetDTR`/`SetRTS`),
the back-pressure timeline, and confirmation the port still opens with flow
control off.

---

## 4. CJK monospace cell alignment on the real font stack

**Goal:** prove a CJK glyph occupies exactly two cells in the terminal, so
columns line up. **Status: nothing has been measured** — there is no terminal
view yet.

**Procedure**

1. Build the terminal view and feed it a fixed corpus through a mock backend
   (this part does not need hardware — but it does need the UI to exist, and it
   does not):

   ```text
   ASCII      i I l 1 | O 0 o
   CJK        串口助手调试 | 中文宽度测试
   Mixed      ab串cd口ef | 1串2口3
   Punct      ，。（）【】“”
   Fullwidth  ！＃＄％＆ | ～￥
   Ambiguous  ± × ÷ § ¶ ° ¤
   Control    <TAB> <ESC> <CR> <BS> <DEL>
   Combining  é à ñ  (base + combining mark)
   Emoji      🙂 🔧 (outside the BMP)
   ```

2. Render at the same cell size the app uses. Measure the advance width of each
   cell with `Painter` metrics — do not eyeball it.
3. Draw a full-column ruler behind the text: one pixel tick per cell, for at
   least 200 columns.
4. Do this on **each** font stack you ship: the default, plus every monospace
   font a user can select, at 100 % / 125 % / 150 % DPI scaling.

**Pass criteria**

- Every CJK and fullwidth cell advances **exactly 2 cells**. No drift over 200
  columns.
- Combining marks advance **0** (overlay the previous cell).
- Tabs advance to the next multiple of 8 cells and do not push the cursor past
  the last column — decide what happens at a line end and hold to it.
- No cell is narrower or wider than its cell slot; no glyph bleeds into a
  neighbour's slot.
- Column alignment holds at every DPI scaling listed above.
- The fallback chain actually resolves: record **which font** rendered each
  script. A CJK glyph falling back to a proportional font is a fail, not a
  cosmetic issue.

**Record:** a table of script → resolved font → measured advance in cells, per
DPI scaling, plus a screenshot of the ruler overlay at 200 columns.

**Fails if:** any CJK cell is not exactly 2 cells wide, or any glyph is rendered
by a fallback proportional font.

---

## 5. Frame cost under 8 ms with `MYGO_FRAME_STATS=1`

**Status: never measured — there is no UI to measure.** No application window
has ever been launched on this machine.

**Background you must not misread.** The only performance numbers that exist
anywhere are MyGo's own, from `docs/ui/performance.md`, taken **2026-10-08 on
Apple M5 / macOS arm64** with `CGO_ENABLED=0 GOMAXPROCS=1` and **CPU-rendered
`ui.Tester` frames**. This app runs on **Windows / Direct3D 11**. Those numbers
do not transfer. Any claim that "8 ms is fine" based on them is unfounded until
this item is closed. (R4.)

**Procedure**

1. Build and run the real app on this Windows machine — not `ui.Tester`, not a
   headless benchmark. Real window, real GPU, real font stack.
2. Set the frame-stats threshold:

   ```powershell
   $env:MYGO_FRAME_STATS = "1"    # log every frame over 8 ms
   mygo build
   .\build\windows-amd64\SerialAssistant.exe
   ```

   `MYGO_FRAME_STATS=4` sets a different threshold in ms; `=all` logs everything.
   MyGo only paints on input, `Invalidate`, `After` or an active animation, so an
   idle window produces no frames and is not a measurement.
3. Drive the **worst realistic case**, which is not a quiet terminal: 10,000
   lines of received text in the terminal **and** 20 chart series at 2,000
   points each, updating continuously at 921600 baud from the loopback of item 1.
4. Run **5 minutes** and capture the entire frame-stats log.
5. Repeat at 100 % / 125 % / 150 % DPI.
6. Then, and only then, repeat under `ui.Tester` for the unit tests — and label
   those results clearly as CPU-rendered, because that is what they are.

**Pass criteria**

- **Zero** frames over 8 ms across the 5-minute worst case.
- No frame over 33 ms at any point (a dropped frame at 60 Hz is visible).
- Sustained 60 fps while scrolling the 10,000-line terminal **and** animating 20
  series.
- UI stays responsive during a burst: the window must not freeze while the
  reader drains a 4 KiB read.

**If it fails, degrade in this order** (R4/R5):

1. Cap the chart's update rate (draw at 30 Hz instead of 60).
2. Reduce the series count.
3. Shrink the terminal's retained lines below 10,000.
4. **Only if still failing:** drop below fully opaque lines. Semi-transparent
   strokes fall back to `StrokePath` (CPU rasterisation) — see R5. Opaque lines
   only, always.

**Record:** the raw frame-stats log, the worst-case content description, the
DPI scaling, the GPU/backend in use (Direct3D 11, or WARP software rendering if
no driver worked — record which, because WARP numbers are not D3D11 numbers),
and the throughput achieved.

---

## Signing off

When an item passes, record: date, operator, host, hardware, exact command run,
raw output, and pass/fail. Then update the row in
[`acceptance-s0-s1.md`](acceptance-s0-s1.md) from `BLOCKED ON HARDWARE` /
`NOT VERIFIED` to **hardware-verified**, citing the artefact you recorded.

Do not write "已验收" / "verified" for an item whose procedure above was not run
end to end on a real device.