# SerialPortTool 残留缺陷复查（2026-11-23）

- 复查范围：当前工作树（HEAD `3f70284` + 复查时 24 个未提交修改，修复后为 29 个），Windows，Go 1.27.1
- 方式：只读代码审查 + 临时探针 + 现有测试；未改产品代码，探针文件已删除
- 一句话结论：**11-10 两份报告里的功能缺陷在当前工作树已基本修完并有回归测试；旧报告和 HEAD 版本仍带这些 bug。复查时还剩 4 个可复现问题，其中“录制停止”最值得先处理。**

> 修复状态（2026-11-23 晚）：本文列出的 R1–R4 已在当前工作树修复，详见 [fix-r1-r4-2026-11-23.md](fix-r1-r4-2026-11-23.md)。以下保留复查时的证据，供对照。

> 前提要说清：复查时 `git status` 显示 24 个已跟踪文件被修改、6 个原有未跟踪文件；修复后为 29 个修改、8 个未跟踪（含本报告与修复记录）。修复只在工作树，没有提交。直接看 `HEAD` 或双击根目录旧 exe，看到的仍是修复前的行为。

## 一、复查时未解决（R1–R4，现已修复）

| 编号 | 严重度 | 问题 | 实测影响 |
|---|---|---|---|
| R1 | 中高 | 接收仍在流动时点“停止录制”，只要解码器里还有半行，就判录制错误并留下 incomplete 文件 | 真实串口按块读取，一次 read 不保证落在换行边界（本轮无硬件，未实测比例）；现场取证可能拿不到“完整”标记的文件 |
| R2 | 中 | “导入回放”打开失败后仍停在“回放数据”状态 | 实时曲线被继续抑制，界面显示回放中但没有任何回放样本；必须手动点“返回实时采集”才恢复 |
| R3 | 中低 | 最小窗口 880×600 下标签栏被裁切 | “频谱仪 (Spectrum)”标签只剩约 24 px，基本不可读 |
| R4 | 低 | 录制起点不是干净的样本边界 | 启动前残留在解码器里的半行会被算进第一条录制样本 |

### R1 录制停止对“半行”零容忍（`internal/app/recording.go:192-203`）

`RecordingStop` 在停止瞬间检查两件事：排队中的 RX 回调数、解码器缓冲区里的半行字节数。任意一个不为 0，就调用 `recordingFail`，把录制判为失败并保留 `incomplete` 文件。

探针实测（工作树代码，临时测试已删除）：

```text
message="录制错误: recording stopped with 0 queued RX callbacks and 2 partial telemetry bytes; incomplete recording preserved at ...\capture"
```

即使排队回调为 0，只要有 2 个半行字节就会失败。真实串口按块读取，一次 read 是否刚好落在换行边界取决于驱动和报文节奏；本轮没有硬件，无法给出实际失败率。

这是刻意的保守策略：宁可标 incomplete，也不静默截断。但代价是用户无法在数据流动时正常收尾。可选处理方向（属于录制语义，需产品确认）：

1. 停止时丢弃半行，并在文件里记一个明确的截断标记，然后正常收尾；
2. 先停止接收/等待队列清空（有超时），再关闭录制；
3. 保留失败判定，但提供“停止并丢弃半行”与“取消停止”两个明确入口。

### R2 回放失败后仍压制实时曲线（`internal/app/recording.go:469-484`、`internal/app/receive.go:34-38`）

`ReplayRecording` 先把 `replayDisplay` 置为 true，然后才在后台打开文件。打开失败时，后台只做三件事：清空 `recording.replay`、把曲线设为非 live、写错误消息；**没有把 `replayDisplay` 复位**。

探针实测：

```text
message="回放错误: open ...\missing: The system cannot find the file specified."
replayDisplay=true live=false
samples before=0 after=0 replayDisplay=true
```

影响：错误消息出现了，但曲线页状态仍显示“回放数据”，`HandleRX` 在 `replayDisplay` 为 true 时直接返回，实时样本不会进入曲线。用户必须自己找到“返回实时采集”才能恢复。

建议：打开失败且尚未交付任何样本时自动回到实时采集；如果已经画出了一部分回放数据，再保留显示态并允许手动返回。

### R3 最小窗口下第六个标签被裁切（`main.go:29`、`internal/app/view.go:42`）

窗口声明的最小尺寸是 880×600，但标签栏没有滚动或换行。headless 实测同一标签的可见宽度：

| 窗口尺寸 | “频谱仪 (Spectrum)”可见宽度 | 完整宽度 |
|---|---:|---:|
| 1120×760（默认） | 113.3 px | 113.3 px |
| 1013×758（175% DPI 实测尺寸） | 113.3 px | 113.3 px |
| 880×600（声明的最小尺寸） | 23.8 px | 113.3 px |

在最小尺寸下，标签右边缘正好停在 880 px，约 79% 的标签被窗口裁掉。现有布局测试只覆盖 1120×760 和 1013×758，没有覆盖声明的最小尺寸。

### R4 录制起点混入启动前的半行（`internal/app/recording.go:65-90`）

`RecordingStart` 没有清空 `Decoder.buf`。探针先送入 `pre:1,`（不完整行），再开始录制，然后送入 `post:2\n`；录到的第一条样本是：

```text
channels=[{pre } {post }] values=[1 2]
```

也就是说，录制启动前到达的 `pre:1,` 被算进了录制。是否应该丢弃这段预录数据属于录制语义，需要确认；但当前行为与“切换解析器/导入回放时会丢弃半行”的处理不一致，容易让回放者误判样本时间边界。

### 修复状态

| 编号 | 状态 | 修复要点 | 验证 |
|---|---|---|---|
| R1 | 已修复 | 停止时丢弃排队回调与半行，footer 记 `truncated` / `truncation_reason`，正常收尾 | `TestRecordingStopMarksDiscardedTail`、`TestRoundTripTruncatedRecording` |
| R2 | 已修复 | 打开失败且未交付样本时自动回到实时采集；已交付后失败保留回放画面 | `TestReplayOpenFailureReturnsToLiveCapture`、`TestReplayFailureAfterDeliveryKeepsReplayDisplay` |
| R3 | 已修复 | 标签栏横向滚动，880×600 下可完整查看并点击“频谱仪 (Spectrum)” | `TestTabsReachableAtMinimumWindowSize` |
| R4 | 已修复 | 启动时仅在确有半行时丢弃，并跳过该行剩余字节 | `TestRecordingStartDiscardsPreStartPartialLine` |

详见 [fix-r1-r4-2026-11-23.md](fix-r1-r4-2026-11-23.md)。

## 二、11-10 报告核对

主报告 16 项、补充报告 8 项加 1 项测试缺口，当前工作树的核对结果：

| 类别 | 当前状态 | 证据 |
|---|---|---|
| 发送错误不可见、失败仍进历史、空输入、HEX 加换行 | 已修 | `internal/app/send.go`、`serial/codec.go`；`TestTerminalSendShowsRejectedHex`、`app_test.go:117`、`session_test.go:903` |
| 配置导出不落盘/无导入入口、自定义波特率丢失 | 已修 | 原生文件对话框 + `ImportConfig` 校验；`TestConfigButtonsSaveAndImportJSON`、`TestInvalidConfigDoesNotChangeActiveSettings` |
| 自定义分隔符被接收覆盖、制表符映射、通道名无法恢复 | 已修 | `receive.go` 不再写回下拉标签；`TestChartCustomDelimiterDecodesLiveSamples`、`TestChartUIAppliesOnlyTheSelectedGroup` |
| 定时发送 5 ms 变 1000 ms、高速下无法停止 | 已修 | 间隔改为 1 ms 起校验；`TestTerminalTimedSendRunsFromCheckbox`、`TestTimedSendCanStopWhileDriverIsWriting` |
| 文件发送吞写错误、取消不计在途包 | 已修 | `file_send.go` 汇总错误与进度；`TestFileTransferShowsWriteFailureAndProgress`、`TestCancelledFileCountsTheInFlightPacket` |
| 固定 Y 轴非法输入静默、暂停按钮 `SetLive` 反了、改点数清空曲线 | 已修 | `applyChartDisplay` 先校验后应用；`view.go` 的 `SetLive(!m.ChartPaused …)`；`Chart.SetWindow` 保留最近样本 |
| 侧栏按钮被压扁、终端时间戳取处理时刻、换行勾选框只表达 CRLF | 已修 | `TestVirtualSidebarCanScrollToFullResetButton`、`TestTerminalUsesReceiveTimeAcrossSplitLines`；换行改为下拉选项 |
| “数据格式 (CSV/JSON)”死控件 | 已删除 | 全仓库已无 `ChartFormat` 引用 |
| N7：HEX 按读取批次成行，ASCII 按设备行 | **未改，按设计保留** | `receive.go:69-81`；`docs/ui-logic-verification.md` 已列入“架构使然差异” |
| 文档测试数字 | 部分更正 | `ui-logic-verification.md` 和项目说明写 341；`acceptance-full.md` 仍是 138 |

固定 Y 轴非法输入目前只有代码校验，未找到专门的回归测试；这是测试缺口，不是未修功能。

## 三、已执行的验证

| 检查 | 命令 | 结果 |
|---|---|---|
| 编译 | `go build ./...` | 通过，退出码 0 |
| 静态检查 | `go vet ./...` | 无输出 |
| MyGo 检查 | `go tool mygo vet .` | 退出码 0 |
| 格式 | `gofmt -l main.go internal` | 无输出 |
| 空白 | `git diff --check` | 退出码 0 |
| 单元测试 | `go test -count=1 ./...` | 4 个包全 ok（app 约 2.5 s） |
| 重复运行 | `go test -count=3 ./internal/app ./internal/serial` | 两包全 ok |
| 测试规模 | `grep '^func Test'` | 复查时 341 个顶层测试函数、517 个 RUN；修复后 346 个顶层测试函数、524 个 RUN（含子测试），0 FAIL、0 SKIP |
| 竞态 | `CGO_ENABLED=1 go test -race ./internal/serial` | **阻塞**：`cgo: C compiler "gcc" not found` |

## 四、未验证与交付风险

| 项 | 现状 | 影响 |
|---|---|---|
| 真实串口硬件 | 本机无串口，零验证 | 所有绿灯只证明 Mock/虚拟设备；枚举、DTR/RTS、断线重连未跑 |
| 高速率/长时/热插拔 | 无实测记录 | 921600 连跑、拔线恢复没有数据 |
| 竞态检测 | 缺 GCC，`-race` 无法执行 | 并发路径只有逻辑审查 |
| 运行性能 | 只有 CPU 微基准 | 原生窗口 50/500 Hz 长时帧预算未执行 |
| 硬件流控 | RTS/CTS、XON/XOFF 未实现，打开前直接拒绝 | 需要硬件流控的链路不可用 |
| 打包产物 | `build/windows-amd64` 是 11-04；根目录 `SerialPortTool-run.exe` 是 11-03 | 都不含 11-21 工作树修复；`build/ui-logic/SerialAssistant.exe` 才是当前源码版本 |
| 提交状态 | 复查时 24 个修改未提交；修复后 29 个修改未提交 | 新克隆/HEAD 仍是旧行为 |
| 文档 | README 仍写四个标签和“race clean”，`acceptance-full.md` 仍写 138 | 容易被误读为现状 |
| 计量 | 峰值/RMS/PSD 未校准，PSD 单位是输入单位²/Hz | 不能当计量仪器用 |

## 五、建议处理顺序

> 以下为复查时的排序；R1–R4 已按此顺序完成，详见修复记录。

1. **R1 录制停止**：先定语义（丢弃半行还是等待队列），再改 `RecordingStop`，否则现场录制很容易拿到 incomplete 文件。
2. **R2 回放失败状态**：打开失败且无样本时自动 `ReplayStop`，避免实时曲线被无声压制。
3. **R3 最小窗口标签**：给标签栏加横向滚动/换行或缩短标签，并把 880×600 加入布局测试。
4. **R4 录制起点**：确认是否丢弃启动前半行，并补一条边界测试。
5. 重新 `mygo build`、跑真实硬件清单，再决定是否提交工作树。

## 六、复现与回读

探针使用包内临时 `_test.go`，调用公开或同包 `Model` API，运行后已删除；删除后 `git status` 恢复为 24 个修改 + 6 个未跟踪文件。本报告是新增的第 7 个未跟踪文件。

```go
// R1：录制中留下半行再停止
m.RecordingStart(path)
m.HandleRX([]byte("1,2\n3,"))
m.RecordingStop() // 消息含 "incomplete recording"

// R2：回放文件不存在
m.ReplayRecording(missing, m.recordingReplaySample)
// 等待 recording.replay == nil 后：replayDisplay=true、Chart.Samples() 不再增长

// R3：最小窗口
tt := ui.NewTester(m.View, 880, 600)
tt.Frame()
tt.Find("频谱仪 (Spectrum)") // 可见宽度约 23.8 px
```

- 本文件已从同一路径回读，四个残留问题、旧报告核对表、验证矩阵和阻塞项均存在。
- 报告中所有 `file:line` 与测试名均按当前工作树核对；未验证项已在第四节列明，没有把计划中的检查写成已通过。
