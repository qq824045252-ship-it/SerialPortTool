# 串口助手界面与行为验收

范围是主界面中已经确认的界面与行为错位，覆盖终端、实时曲线、频谱、文件传输、配置、连接侧栏，以及回放结束后的操作。历史验收报告 [`acceptance-full.md`](acceptance-full.md) 的 138 个测试是 2026-10-19 对应版本的记录。当前源码（2026-12-14，移除示波器、频谱前移并加坐标轴缩放后）包含 350 个顶层测试函数。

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

## 架构使然差异

- ASCII 终端按文本换行，HEX 按串口读取批次显示原始字节。时间戳取接收回调时刻。仪表估算同一批多条遥测的各自采样时间，录制元数据采用相同口径。暂停或回放跨过半行时，解析器从下一条完整行重新同步。切换分隔符会开启新的采集段，保留手动名称并重新识别自动标签。
- 配置文件保存串口、终端、发送、曲线点数和遥测解析预设。界面列出该范围。应用或重置预设需要先断开串口并退出回放。录制、保存或查看回放期间，解析设置锁定。实时曲线继续自动识别 JSON、分隔字段和键值对。
- 串口写入可取消尚未进入驱动的任务。已经交给驱动的写入由驱动完成，文件取消会计入这部分实际写入的字节。旧任务的后续数据不会发往重连后的端口。

## 低成本体验对齐

- 标题栏显示会话实际打开的端口和波特率。连接期间锁定串口参数，刷新设备列表保留正在连接或已连接的端口。界面上的串口刷新在后台执行，错误显示出来，虚拟设备仍可使用。流控下拉按后端支持的模式显示。DTR、RTS 由驱动确认后再更新复选框。
- 操作结果显示在活动页面的标签栏下方。文件分包大小与间隔可从原来显示这两个数值的位置编辑。定时运行时锁定间隔控件。
- Windows 原生窗口以 175% DPI 验证。侧栏滚动后，“重置统计”按钮高 32.57 DIP，完整进入可见区。通过原生对话框导出并从磁盘解析 JSON，导入自定义值后窗口显示 `已连接 (VIRTUAL_IOT @ 250000)`。
- 标签顺序为终端、实时曲线、频谱、文件传输、配置；880×600 下标签栏可横向滚动到每一项。频谱页把缩放读数放在工具栏第二行，只保留一行提示，图区高度不被说明文字挤占。

## 待澄清盲区

- `go build ./...`、`go vet ./...`、`go tool mygo vet .`、`go test -count=1 ./...` 和 `git diff --check` 通过。重点界面回归与重连写入回归分别重复运行 8 次通过。`gofmt -l main.go internal` 无输出。
- `CGO_ENABLED=1 go test -race -count=1 ./...` 在本机缺少 GCC，未产生竞态检测结果。串口收发使用虚拟或模拟设备验证，未接真实串口、测试长时间高频写入或构建安装包。
- 可运行文件位于 `build/ui-logic/SerialAssistant.exe`。回滚时恢复本次列出的源码改动，基线为 `3f70284`。兼容旧 JSON 结构，并对导入的选项和范围进行校验。带 `custom_baud` 或 `custom_delimiter` 的 JSON 在旧程序中会丢失这两个附加字段。
