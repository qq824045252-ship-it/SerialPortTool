# 串口助手界面与行为验收

范围是主界面中已经确认的界面与行为错位，覆盖终端、实时曲线、频谱、文件传输、配置、连接侧栏，以及回放结束后的操作。历史验收报告 [`acceptance-full.md`](acceptance-full.md) 的 138 个测试是 2026-10-19 对应版本的记录。当前源码（2026-12-20，录制改为 SQLite 直写、无 JSONL/DuckDB）包含 366 个顶层测试函数。

## 缺陷与代码债

| 入口 | 可观察结果 | 验证方式 |
|---|---|---|
| 终端发送 | 非法 HEX 显示失败原因且不写入历史。ASCII 和 HEX 共用 CRLF、LF、CR、None，允许只发换行。 | `TestTerminalSendShowsRejectedHex`、`TestModelSendASCIIAndHex` |
| 定时发送 | 控件设置间隔并启动真实写入。5 ms 不再被替换成 1000 ms。驱动写入在后台，停止后不会继续排队。 | `TestTerminalTimedSendRunsFromCheckbox`、`TestTimedSendCanStopWhileDriverIsWriting` |
| 文件发送 | 进度按实际写入字节更新。读写失败、短写和取消均有反馈。任务绑定启动时的连接，分包间隔从上一包写入完成后开始计算。 | `TestFileTransferShowsWriteFailureAndProgress`、`TestBoundWriterCannotWriteAfterReconnect`、`TestFileIntervalStartsAfterThePacketWasWritten` |
| 曲线解析与显示 | 自定义分隔符即时生效。两组应用按钮只提交各自设置，非法范围显示错误。调整点数保留最近样本和暂停状态，清空自定义名称可恢复 CHn。 | `TestChartCustomDelimiterDecodesLiveSamples`、`TestChartUIAppliesOnlyTheSelectedGroup`、`TestChartResizeWithSmoothing` |
| 频谱坐标轴 | 频谱紧跟曲线之后。滚轮以指针为锚缩放频率轴，拖动平移，双击回全带宽；缩小/放大/全带宽按钮与“显示”输入框写同一个窗口。刻度按 Hz/kHz/MHz 标注，dB 上下限就是纵轴，时频图的拖动沿纵向频率轴。 | `TestSpectrumWheelZoomAnchorsDragPansAndDoubleClickResets`、`TestSpectrumAxisGesturesWriteDisplayFields`、`TestSpectrumFrequencyTicksUseUnits`、`TestSpectrumFrequencyRangeDrawsTypedAxis` |
| 配置预设 | 原生选择器导入或保存 JSON。预设保留自定义波特率、分隔符、换行选项和已应用的曲线点数。非法选项校验失败时不修改现有设置。 | `TestConfigButtonsSaveAndImportJSON`、`TestInvalidConfigDoesNotChangeActiveSettings`、`TestModelConfigExportImport` |
| 回放 | 回放完成或读取失败后提供“返回实时采集”。返回时恢复实时采样时间基准，遥测在完整行边界重新同步。 | `TestRecordingReplayAnalysisAndIsolation` 点击“返回实时采集”并核对恢复后的样本。 |
| 录制导出、分卷/保留、大小上限与回放 | 录制面板提供“导出 CSV / 导出 Parquet / 导出原始字节 (.bin)”及原生保存对话框；不完整录制导出已提交部分；可选“文件大小上限 (MB)”达到后自动分卷（首卷为所选路径，后续 `stem-002.db`…），“保留卷数”只删除本次录制创建的旧卷；批量行数/间隔与同步模式（FULL/NORMAL/OFF）可调；通道动态增减会扩展 schema 而不失败，重复名取最后值、缺失通道为 NULL；解码丢弃行/溢出记为下一采样 gap（无后续采样则标记 truncated）；遥测与原始回放都可按记录时间节奏回放（间隔超 2 秒按 2 秒），序号提示区分“块序号”与“样本序号”。 | `TestRecordingExportWritesCSVAndBin`、`TestExportTelemetryCSV`、`TestExportParquet`、`TestExportRawBin`、`TestRecordingRotatesSegmentsAndRetainsNewest`、`TestRawRecordingRotatesSegmentsAndRetainsNewest`、`TestRecordingSettingsConfigRoundTrip`、`TestRecordingStopsAtSizeLimit`、`TestRawRecordingStopsAtSizeLimit`、`TestRecorderStopsAtSizeLimit`、`TestRawRecorderStopsAtSizeLimit`、`TestRecorderLimitCompleteLeavesCleanSegment`、`TestRecordingSchemaChangeExtendsChannels`、`TestRecorderAddChannelsExtendsSchema`、`TestRecorderAddChannelsValidates`、`TestRecordingDiscardedTelemetryBecomesGap`、`TestRecordingPendingDiscardMarksTruncatedAtStop`、`TestTelemetryReplayPacingFollowsRecordedTimestamps`、`TestRawReplayPacingFollowsRecordedTimestamps`、`TestRawReplayPacingCanBeDisabledMidWait`、`TestRecordingReplayLabelsDistinguishChunksAndSamples`。 |

## 架构使然差异

- ASCII 终端按文本换行，HEX 按串口读取批次显示原始字节。时间戳取接收回调时刻。仪表估算同一批多条遥测的各自采样时间，录制元数据采用相同口径。暂停或回放跨过半行时，解析器从下一条完整行重新同步。切换分隔符会开启新的采集段，保留手动名称并重新识别自动标签。
- 无换行流的总内存上限是 4M rune；单行默认限 2048 rune（终端页“单行上限”/配置 `terminal_line_runes` 可调，API 传 0 可关闭），超出时保留最新内容。原因是 MyGo v0.5.5 的光标停靠点计算随行长度平方增长（100K rune 单行约 1 秒，4M 需数分钟），不设单行上限会让终端布局冻结。
- 配置文件保存串口、终端、发送、曲线点数和遥测解析预设。界面列出该范围。应用或重置预设需要先断开串口并退出回放。录制、保存或查看回放期间，解析设置锁定。实时曲线继续自动识别 JSON、分隔字段和键值对。
- 串口写入可取消尚未进入驱动的任务。已经交给驱动的写入由驱动完成，文件取消会计入这部分实际写入的字节。旧任务的后续数据不会发往重连后的端口。

## 低成本体验对齐

- 标题栏显示会话实际打开的端口和波特率。连接期间锁定串口参数，刷新设备列表保留正在连接或已连接的端口。界面上的串口刷新在后台执行，错误显示出来，虚拟设备仍可使用。流控下拉按后端支持的模式显示。DTR、RTS 由驱动确认后再更新复选框。
- 操作结果显示在活动页面的标签栏下方。文件分包大小与间隔可从原来显示这两个数值的位置编辑。定时运行时锁定间隔控件。
- Windows 原生窗口以 175% DPI 验证。侧栏滚动后，“重置统计”按钮高 32.57 DIP，完整进入可见区。通过原生对话框导出并从磁盘解析 JSON，导入自定义值后窗口显示 `已连接 (VIRTUAL_IOT @ 250000)`。
- 标签顺序为终端、实时曲线、频谱、文件传输、配置；880×600 下标签栏可横向滚动到每一项。频谱页把缩放读数放在工具栏第二行，只保留一行提示，图区高度不被说明文字挤占。

## 待澄清盲区

- 2026-12-20 在 Linux 上实跑：`gofmt -l .` 无输出，`go build ./...`、`go vet ./...`、`go tool mygo vet .`、`go test -count=1 ./...`、`go test -race -count=1 ./...`、`CGO_ENABLED=0 go test -count=1 ./...`、`git diff --check` 通过。
- 串口收发使用虚拟/模拟设备验证；Linux PTY 回环（`/dev/ptmx`）覆盖真实驱动/termios/Session 路径，但未接物理串口，也未验证 921600 长时与拔插重连。Xvfb + llvmpipe 下 `MYGO_FRAME_STATS=1` 测得 491 帧、中位 7.0 ms、p95 20.1 ms；真实 GPU 窗口未验证。
- 构建产物位于 `build/linux-amd64/`（Linux）与 `build/windows-amd64/`（Windows）。兼容旧 JSON 结构，并对导入的选项和范围进行校验；带 `custom_baud` 或 `custom_delimiter` 的 JSON 在旧程序中会丢失这两个附加字段。
