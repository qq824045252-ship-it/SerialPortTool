# Instrument computational baseline

Measured on the current working tree (which already contained uncommitted instrument changes), Windows amd64, Intel Core Ultra 9 285H, Go 1.27.1, CGO_ENABLED=0, MyGo module/tool 0.5.5. The standalone `mygo` on PATH reports 0.7.1; it was not used for these measurements. Go benchmark suffix `-16` indicates GOMAXPROCS=16. Measurements are CPU microbenchmarks, not a native application build or GPU frames. Background activity and power settings were not controlled.

From the repository root, with the project Go toolchain on PATH:

```sh
CGO_ENABLED=0 go test ./internal/app -run '^$' -bench '^BenchmarkInstrument' -benchmem -benchtime=1s -count=3
```

On Windows PowerShell set `$env:CGO_ENABLED='0'` and omit the inline assignment. Setup and input generation are outside the timer. The deterministic input is a two-tone signal; spectrum uses periodic Hann and mean removal, 500 Hz assumed sample rate. Capture includes analyzer construction and output allocation; Analyze reuses its analyzer. Scope snapshot includes a deep copy of 2048 frames and one channel's full measurement including frequency. AddFrame measures a full rolling buffer, without trigger or timestamp generation. Each table row lists the three raw run results in order, not percentiles.

| Operation | ns/op, three runs | B/op, three runs | allocs/op |
|---|---|---|---|
| AddFrame, 1 channel | 15.77, 15.63, 15.50 | 8, 8, 8 | 1 |
| AddFrame, 20 channels | 58.25, 53.48, 53.21 | 160, 160, 160 | 1 |
| Snapshot + measurement, 1 channel | 150767, 150388, 145579 | 114688, 114688, 114688 | 2049 |
| Snapshot + measurement, 20 channels | 215694, 203177, 214518 | 425987, 425988, 425986 | 2049 |
| Analyze, 256 samples | 6084, 5917, 6068 | 9856, 9856, 9856 | 6 |
| Analyze, 2048 samples | 53348, 52226, 61628 | 80128, 80128, 80128 | 6 |
| Capture, 256 samples, 50% overlap, 8 windows | 54159, 55523, 59648 | 82128, 82128, 82128 | 51 |
| Capture, 2048 samples, 50% overlap, 128 windows | 7530261, 7773565, 7575311 | 10291286, 10291285, 10291282 | 771 |

The largest tested batch is about 7.5–7.8 ms and 10.3 MB per capture; the 20-channel snapshot plus one measurement takes about 0.20–0.22 ms and 426 kB. These are useful candidates for profiling, not a ranking of whole-application bottlenecks: operations have different sizes and frequencies, and allocation totals are not retained heap. The 128-window capture uses 132096 samples (264.192 seconds at the assumed 500 Hz), exceeding the 2048-frame scope buffer; it is an API limit stress case, not a reachable live selection. The 8-window case uses 1152 samples (2.304 seconds). Spectrum analysis is single-channel; the scope benchmark covers 1 and 20 channels. The spectrum UI defaults to 256 points and 50% overlap; 2048 points and 128 capture windows exercise existing capture limits.

A future end-to-end virtual-device matrix should record 50 and 500 requested samples/s, 1 and 20 displayed channels, 256 and 2048 FFT points, 0% and 50% overlap, line and heatmap modes, and 60-second and longer soak runs, subject to actual virtual-device, live analysis, and capture limits. Record achieved rate and rejected settings rather than assuming each combination is supported. These combinations were **not** run here. In particular, microbenchmarks do not measure serial throughput, parser or update queues, queue backlog, UI frame-time distribution, `MYGO_FRAME_STATS=1` slow frames, GPU rendering, or long-term retained memory. No hardware or real-window result is implied. Actual virtual frequency and sample continuity are not established by the assumed analyzer sample rate.

Validation: `CGO_ENABLED=0 go test -count=1 ./...` passed for all packages. An initial package benchmark attempt failed while the shared working tree was changing (`NewModel` undefined in a newly present test); a later full test and the package benchmark above passed. The computational benchmark was also run successfully using an explicit list of the three production files and benchmark file. No production code or live spectrum limits were changed by this work. Full phase 0 acceptance, including runtime measurements and an application-wide bottleneck ranking, remains open.

## Native UI runtime baseline protocol and execution status

A separate attempt to measure the actual native UI could not be completed: `computer_exec` was not available in the agent's tool set. No window interaction, virtual-device connection, live traffic, frame log, or runtime measurement was observed in this attempt. The results above remain computational measurements only; they are not evidence for this protocol. The working tree already contained concurrent uncommitted application changes and this document was already untracked; record the actual revision and working-tree state with every future run.

For a reproducible interactive run on Windows, start the app using the project's MyGo toolchain and runtime logging. Run from a PowerShell terminal with the project root as the working directory:

```powershell
$env:PATH='C:\Users\servi\AppData\Local\Programs\Go\bin;C:\Users\servi\go\bin;' + $env:PATH
$env:CGO_ENABLED='0'
$env:MYGO_FRAME_STATS='1'
& 'C:\Users\servi\go\bin\mygo.exe' dev
```

Capture the terminal output externally and note the start and end time for each case. `MYGO_FRAME_STATS=1` logs frames slower than 8 ms; it does not report the total frame count or a full frame-time distribution. For a separate diagnostic run, `MYGO_FRAME_STATS=all` logs every rendered frame and permits distribution calculations, but logging itself can affect timings. MyGo's frame measurements describe its frame processing and rendering submission; they do not establish GPU completion time. The development launcher may rebuild and generate artifacts, so account for that when reproducing under a restricted workspace.

In the native window select `VIRTUAL_IOT`, connect, and confirm traffic before measuring. The implementation generates 20 named sensor values per line; selecting 1 displayed channel does not reduce the input payload. The virtual sampling selector maps 50 Hz to 20 ms and 500 Hz to 2 ms, but ticker scheduling, a full 1024-entry stream buffer, and downstream processing can reduce actual delivered throughput. A selected rate is therefore a target, not proof of achieved rate. Use available UI counters and a timed interval for RX bytes/s; do not convert bytes to samples/s without counting complete received lines. The current UI/runtime logging alone does not expose a reliable drop count or update-queue depth.

Run each supported case for 60 seconds after connection and warmup, separately for 50 and 500 Hz; record the active tab, actual visible channels, requested and observed settings, elapsed time, RX bytes, slow-frame log count and durations, process CPU and working set at the beginning and end. Exercise scope/chart and spectrum line/heatmap views with 1 and 20 visible channels where supported, and record accepted FFT size and overlap for 256/2048 points and 0%/50%. Mark unavailable or rejected combinations explicitly. Repeat representative cases for a longer soak and record its actual duration. Capture process CPU and memory using an external process monitor; distinguish working set from Go heap and report the sampling method. Save raw logs outside this restricted workspace if permitted and identify their locations. Compare with a logging-disabled run to assess instrumentation overhead.

No acceptance threshold is asserted here: the baseline is descriptive until measured. This runtime protocol has not been executed or validated in this session, and no real-device hardware verification is claimed.
