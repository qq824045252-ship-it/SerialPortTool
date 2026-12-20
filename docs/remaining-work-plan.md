# 后续工作计划与执行记录（2026-12-20）

范围：SQLite 直写录制已完成（无 JSONL、无 DuckDB 镜像）。本文件记录本轮已执行项、验证结果和仍未完成的后续阶段。

## 本轮执行（已完成）

| 项 | 内容 | 状态 / 验证 |
|---|---|---|
| A1 崩溃恢复集成测试 | 子进程写入 250 样本，等首批 100 行提交后 `Process.Kill`（Unix SIGKILL）；父进程重开数据库，读出已提交行并以 `ErrIncomplete` 结束 | `TestCrashRecoveryKeepsCommittedBatches` 通过 |
| A2 只读回放回退 | `Open` 先读写打开以恢复 WAL；无 WAL 且文件不可写时回退 `mode=ro&immutable=1`；有非空 WAL 仍需写权限 | `TestReadOnlyReplayFallsBackWithoutWAL` 通过（非 Windows） |
| A3 录制基准 | 20 通道 × 1000 样本完整建库/写入/批量提交/关闭 | `BenchmarkRecorder20Channels`：约 4.41 ms/1000 样本（4.4 µs/样本，含关闭），28.3k allocs/op |
| A4 完整性能基线（Linux） | `go test -tags perf ./internal/perf -run TestRuntime` 全量跑完 | app 管线 50/500/1000 Hz CPU 1.69%/3.70%/4.08% 单核，交付率 99.996%；45 s 500 Hz 浸泡堆 4.4–7.9 MB 无增长；首次终端 1.13 ms、首次图表 3.60 ms、图表组件 1.02 ms；`app_replay` 1000 Hz 8.08% 单核 |
| A5 Tab 切换异常归因 | `-cpuprofile` + `pprof` | 57 ms ≈ 20 帧 × 2.8 ms：终端 `TextAreaBuffer` 的动画/延迟回调让 `ui.Tester.settle()` 在一次 `Frame()` 里连续跑满 20 帧，每帧重建图表（`Chart.drawSeries` → `StrokePolyline` → CPU `rasterizePath`）。真机受 vsync 限制，不等价于连续 20 帧渲染；仍需真机 `MYGO_FRAME_STATS=1` 复核 |
| A6 文档同步 | README 增加 Linux 构建产物与 SQLite 录制说明；`docs/recording-integration.md` 重写；`docs/ui-logic-verification.md`、`AGENT-BRIEF.md` 更新；删除 DuckDB 文档/脚本 | 已更新 |
| A7 录制语义放宽（动态通道 / 丢弃行） | 后续新通道名通过 `Recorder.AddChannels` 扩展 schema（`ALTER TABLE samples ADD COLUMN chN` + `channels` 行 + `sessions.channel_count` 同事务），历史行为 NULL；同包重复名取最后值、缺失通道为 NULL；解码丢弃行/溢出不再判失败，而是记为下一采样 `gap`（停止前无后续采样则 `truncated`）；应用与录制遥测队列均从 1024 提高到 8192（各约 8 s @ 1 kHz） | `TestRecordingSchemaChangeExtendsChannels`、`TestRecorderAddChannelsExtendsSchema`、`TestRecorderAddChannelsValidates`、`TestRecordingDiscardedTelemetryBecomesGap`、`TestRecordingPendingDiscardMarksTruncatedAtStop` 通过 |
| B1 真实串口驱动验证（部分） | Linux PTY 回环：`/dev/ptmx` 分配伪终端，经 `RealBackend.Open` 和完整 `Session` 读写 | `TestRealBackendLoopbackOverPTY`、`TestSessionWithRealBackendOverPTY` 通过；真实物理串口仍未验证 |
| B2 原始字节流录制 | SQLite `raw_chunks` 表、`RawRecorder`/`StartRaw`、`Replay.NextRaw`、读协程侧 tap、UI “录制原始字节”开关、原始回放（终端 + 解码/图表）、暂停/跳转/选区按块序号 | `raw_test.go`、`recording_raw_test.go` 通过 |
| B2a 回放节奏控制 | UI 增加“按记录时间回放”开关（默认关）；原始回放按相邻块接收时间等待，遥测回放按相邻样本时间等待；相邻间隔超过 2 秒按 2 秒等待；暂停、跳转、选区、关闭节奏或停止回放都能立即打断等待 | `TestRawReplayPacingFollowsRecordedTimestamps`、`TestRawReplayPacingCanBeDisabledMidWait`、`TestTelemetryReplayPacingFollowsRecordedTimestamps` 通过 |
| B2b 导出 CSV / 原始字节 `.bin` | `recording.ExportCSV` 流式导出样本（序号、UnixNano、RFC3339 UTC、gap、device、各通道列）；`recording.ExportRaw` 按块拼接原始字节；UI “导出 CSV / 导出原始字节 (.bin)”按钮；`main.go` 原生保存对话框；不完整录制导出已提交部分并返回 `ErrIncomplete` | `TestExportTelemetryCSV`、`TestExportRawBin`、`TestExportRejectsWrongModeAndReportsIncomplete`、`TestRecordingExportWritesCSVAndBin` 通过 |
| B2c 高波特率原始录制验证 | 4 Mbaud 一秒等效流量（100 块 × 4 KiB = 400 KB）完整写入/读回 | `TestRawRecorderHighRateRoundTrip` 通过；`BenchmarkRawRecorder4Mbaud` ≈ 2.09 ms / 400 KB（≈195 MB/s，含建库、批量提交与关闭） |
| B2d 块序号 / 样本序号提示 | 原始回放显示“跳转块序号”“块选区起点 / 终点”与“原始字节回放：序号按读取块计数”，遥测回放显示样本序号；节奏开关在两种回放都显示 | `TestRecordingReplayLabelsDistinguishChunksAndSamples` 通过 |
| B3 录制运维 | 录制前磁盘剩余空间检查（Linux `FreeBytes`，低于 256 MB 警告）；UI 显示录制状态消息与 `.db-wal/.db-shm` 拷贝提示；`recording.Options` 支持 `MaxBytes`、`BatchRows`、`BatchInterval`、`Synchronous`（FULL/NORMAL/OFF）、`LimitBehavior`（LimitTruncate/LimitComplete）；达到大小上限自动分卷（首卷为所选路径，后续 `stem-002.ext`…，按需惰性建卷），`保留卷数` 只删除本次会话创建的旧卷；UI/配置暴露文件大小上限、保留卷数、批量行数/间隔、同步模式并校验 | `TestRecorderStopsAtSizeLimit`、`TestRawRecorderStopsAtSizeLimit`、`TestRecorderBatchOptionsCommitImmediately`、`TestRecorderLimitCompleteLeavesCleanSegment`、`TestRecordingRotatesSegmentsAndRetainsNewest`、`TestRawRecordingRotatesSegmentsAndRetainsNewest`、`TestRecordingSettingsConfigRoundTrip`、`TestCrashRecoveryKeepsCommittedBatches`、`TestDiskFullAbortPreservesCommittedRows`、`TestWALStaysBoundedAndCheckpointsOnClose` 通过 |
| B4 性能复核与终端单行上限 | 终端 4M rune 单行基准暴露 MyGo v0.5.5 `internal/text.visualStops` 为 O(行 rune²)：16K≈40 ms、32K≈123 ms、100K≈1 s、250K≈6.3 s、4M 需数分钟。单行 rune 上限默认 2048 且可配置（终端页“单行上限”/配置 `terminal_line_runes`，API 传 0 可关闭；总 4M rune 内存上限保留）：2048 单行流式追加+一帧 ≈ 2.29 ms。Xvfb + llvmpipe 下 `MYGO_FRAME_STATS=1` 实测 491 帧：中位 7.0 ms、p95 20.1 ms（首帧 126 ms），5000 行终端重帧 build ≈ 11–14 ms，来自 MyGo v0.5.5 `TextAreaBuffer` 每帧经 `displayText` 复制整条 rope。图表 20×2000 帧 ≈ 5.25 ms，pprof 55% 在 MyGo `StrokePolyline` 光栅化，`sync()` 非热点。频谱时频图：按 version 缓存归一化峰值、预计算每行频率边界，静态 8.9→6.75 ms、流式 10.2→7.29 ms/帧，allocs 85→52 | `TestTerminalBoundsSingleLineForLayout`、`TestTerminalLineRuneLimitIsConfigurable` 通过；基准与帧统计见上 |
| B5 驱动说明 | `docs/recording-integration.md` 增加驱动固定版本、Go 1.28 `sqlite_anygo` 约束、可替换后备说明 | 文档已更新；`modernc.org/sqlite` 后备与旧 `.jsonl` 导入按用户决定**明确不做** |
| B6 文件选择器、导出与回放 | `RecordingFileDialog` / `RecordingExportDialog` 注入；main.go 接入原生保存/打开对话框（`.db` 过滤）；UI “选择保存路径 / 选择回放文件”按钮；导出 CSV / 原始字节 `.bin` / Parquet（`recording.ExportParquet`，parquet-go v0.34.0）；遥测与原始回放都支持“按记录时间回放”（相邻间隔上限 2 秒）；终端单行上限可配置；删除与项目无关的 `DESIGN.md` | `TestRecordingFileDialogsSetPath`、`TestRecordingExportWritesCSVAndBin`、`TestExportParquet`、`TestExportParquetRejectsRawAndReportsIncomplete`、`TestTelemetryReplayPacingFollowsRecordedTimestamps`、`TestRawReplayPacingFollowsRecordedTimestamps`、`TestRawReplayPacingCanBeDisabledMidWait` 通过；`DESIGN.md` 已删除 |

本轮验证：`gofmt -l .`、`go vet ./...`、`go build ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./...`、`CGO_ENABLED=0 go test -count=1 ./...`、`go tool mygo vet .`、`go tool mygo build`、`go test -tags perf ./internal/perf -run TestRuntime` 全部通过。顶层测试函数 366 个（`grep '^func Test' internal`）。

### 本轮基准数字（Linux, Intel Ultra 9 285H, headless）

| 基准 | 结果 |
|---|---|
| `BenchmarkRawRecorder4Mbaud`（100 × 4 KiB = 400 KB，含建库/提交/关闭） | 2.09 ms/op，≈195 MB/s，946 allocs/op |
| `BenchmarkTerminalLongSingleLine`（2048 rune 单行，追加 1 字节 + 一帧） | 2.29 ms/op，228 allocs/op |
| `BenchmarkTerminalLongSingleLine` 旧上限 4M rune | 无法完成：100K≈1 s、250K≈6.3 s，按平方外推 4M 需数十分钟 |
| `BenchmarkChartRender`（20 通道 × 2000 点，每帧新增 20 样本） | 5.25 ms/op，162 allocs/op；pprof 约 55% 在 `ui.StrokePolyline` 的 MyGo 光栅化，`Chart.sync` 未进前 20 |
| `BenchmarkSpectrumHeatmapStatic`（120×512 历史，同版本重绘） | 6.75 ms/op，52 allocs/op（优化前 8.9 ms，85 allocs） |
| `BenchmarkSpectrumHeatmapStreaming`（每帧 `SetHistoryView` 新版本） | 7.29 ms/op，52 allocs/op（优化前 10.2 ms，85 allocs） |

## 后续阶段（未执行，按优先级）

### B1 真实物理串口硬件验收（阻塞：本机无硬件）
- 按 `docs/hardware-verification-checklist.md` 执行枚举、常用波特率、921600 长时、拔插重连、Linux `/dev/tty*` 权限。
- 当前 Linux PTY 测试（`TestRealBackendLoopbackOverPTY`、`TestSessionWithRealBackendOverPTY`）验证的是真实驱动/termios/会话路径，不是物理 UART 或 USB 适配器。
- 决定是否实现硬件流控（RTS/CTS、XON/XOFF 目前仍拒绝打开）。

### B4 真机性能与界面
- 真机窗口（实际 GPU）跑 `MYGO_FRAME_STATS=1` / `MYGO_FRAME_STATS=4`，确认实际 GPU 帧时间与切 Tab 行为；目前只有 Xvfb + llvmpipe 软件渲染结果（491 帧，中位 7.0 ms，p95 20.1 ms）。
- MyGo v0.5.5 `TextAreaBuffer` 每帧经 `displayText` 复制整条 rope，5000 行终端 build ≈ 11–14 ms；受限于 MyGo 公共 API 无法避免，需关注上游版本。
- 复核图表每帧 sync（20×2000 点）、频谱时频图 `heatLevels` 重算热点；headless 复核已完成，剩余开销主要在 MyGo 光栅化，需真机 GPU 复核。

### B5 SQLite 驱动与兼容性（明确不做）
- `modernc.org/sqlite` 后备与旧 `.jsonl` 录制导入按用户决定不实现；当前固定使用 `github.com/liustack/sqlite`，旧 JSONL 不再可读。

### B3 录制运维剩余
- 录制中真实磁盘写满（非 RLIMIT_FSIZE 模拟）与长时间 WAL 行为的真机复核。
- 分卷、保留策略、durability 与批量参数已实现并可通过界面/配置调整。
