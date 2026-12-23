# SerialPortTool（Serial Assistant）项目说明

> 核对范围：2026-12-20 工作树（含 SQLite 直写录制、分卷/保留、Parquet 导出、回放节奏与终端单行上限）。
> 2026-12-20 更新：录制已改为直接写入 SQLite（无 JSONL、无 DuckDB 镜像），支持分卷/保留、CSV/Parquet/.bin 导出与按记录时间回放；终端单行 rune 上限默认 2048 且可配置。本文中关于 JSONL / DuckDB 的段落仅作历史记录，当前实现见 README 与 docs/recording-integration.md。
> 2026-12-20 实跑 `go build` / `go vet` / `gofmt` / `go test` / `go test -race` 均为通过，数字与命令见第 6 节。
> 本文只写仓库里能查到的东西；文档说法与代码行为不一致的地方单列在第 8 节。

## 一、这是什么

一个跨平台（Windows / Linux）桌面串口调试与数据观察工具：枚举并打开串口，按 ASCII 或 HEX 收发数据，在滚动终端里看原始报文，同时把遥测数值画成 20 通道曲线；在此之上又加了频谱、文件分包发送、配置导入导出和录制/回放。

它已经不是早期的网页版。旧的 Python/FastAPI 服务与 TypeScript/HTML 前端已从工作树和 `HEAD` 删除，只留在 git 历史里（`README.md`「Legacy stack」）。现在整套界面由 Go + MyGo 自己在 GPU 上绘制，没有 WebView2、没有浏览器运行时、没有 Node。

一句话区别：**它真的接串口**。老版本的发送接口只是把消息广播回浏览器，背后没有硬件（`README.md`「Why the rebuild」）。

## 二、主要功能

界面是左侧连接侧栏 + 五个标签页，顺序为终端 / 实时曲线 / 频谱 / 文件传输 / 配置（`internal/app/app.go:38` 的 `TabLabels`，`internal/app/view.go:55` 的分发）。频谱紧跟在曲线后面：同一批样本先看时域走势，再看频率成分。

| 区域 | 能做什么 | 代码位置 |
|---|---|---|
| 连接侧栏 | 端口枚举与刷新；虚拟设备 `VIRTUAL_IOT`；波特率预设 9600–3,000,000，自定义值校验范围 50–4,000,000；数据位 5–8、校验 None/Odd/Even、停止位 1/2、流控（仅 None 可用）；DTR/RTS；TX/RX 字节与包计数、溢出计数、实时速率；打开/断开 | `view.go:168` 起，`internal/app/connection.go`，`port.go` 的 `Validate` |
| 终端 | 虚拟化 rope 缓冲与自动滚动；ASCII/HEX 显示；时间戳；暂停；发送历史；定时重复发送；非法 HEX 报错并给出位置 | `internal/uikit/terminal.go`，`internal/app/send.go` |
| 实时曲线 | 20 通道折线；窗口点数 100–5000；分隔符（含自定义）；Y 轴自动/固定；平滑；图例逐通道开关与重命名；暂停 | `internal/uikit/chart.go`，`internal/app/chart_actions.go` |
| 频谱 | FFT 4–16384（非 2 的幂向上取整到下一个 2 的幂并提示实际点数与 Δf）、重叠率、矩形/Hann/Blackman-Harris/Flat-top 窗；峰值/RMS/PSD/ASD；平均与峰值保持；显示平滑（默认关闭 0%，可手动开启，只影响曲线与读数）；线性/dB、频率上下限；带单位的 kHz/MHz 刻度；滚轮以指针为锚缩放、拖动平移、双击回全带宽；缩小/放大/全带宽按钮；时频图；两点选区、峰值插值、谐波；CSV 导出 | `internal/app/spectrum_*.go`，`internal/uikit/spectrum.go` |
| 文件传输 | 按分包大小与包间隔发送文件；进度按实际写入字节更新；可取消；读写失败与短写有反馈 | `internal/app/file_send.go` |
| 配置 | JSON 导入/导出（原生文件对话框），保存串口、终端、发送、曲线点数与遥测解析预设；导入前校验 | `internal/app/config_actions.go`，`view.go:893` |
| 录制/回放 | SQLite 直写录制（WAL、批量提交、分卷/保留、CSV/Parquet/.bin 导出）；原始字节块；通道动态增减会扩展 schema（重复名取最后值、缺失为 NULL），解码丢弃行/溢出记为下一采样 gap（无后续采样则 truncated）；回放支持暂停、按样本/块序号跳转、选区分析、返回实时采集、按记录时间回放 | `internal/recording/recording.go`，`internal/app/recording.go`、`recording_view.go` |

录制入口在实时曲线设置侧栏的「记录」分组（`view.go` 调用 `RecordingControls`）。

## 三、适用场景

- **嵌入式/单片机串口联调**：看原始字节、按 HEX 发命令、定时重发、看回包。
- **传感器/遥测可视化**：设备按行输出 CSV、`key:value` 或 JSON，直接画 20 通道曲线，再切频谱看频率成分。
- **没有硬件的开发与验收**：`VIRTUAL_IOT` 虚拟设备按 1–1000 Hz 生成 20 路带正弦纹理的遥测，界面、解析、录制回放都能在无设备时跑通。
- **现场取证**：把一段采集录成文件，事后回放、选区分析、导出 CSV。
- **教学演示**：串口参数、帧格式、HEX 与 ASCII 的差别可以直接在界面上对照。

不适合或需谨慎的场景：

- **需要硬件流控的链路**（RTS/CTS、XON/XOFF）——后端明确拒绝，见第 7 节。
- **需要计量级精度的测量**——通道值未校准，PSD/ASD 单位是「输入单位²/Hz」，不能当瓦特用；时间基准是主机接收时间推算的。
- **非 Windows 平台**——已有 `linux/amd64` 构建产物与 Xvfb 运行验证（`go tool mygo build`、`MYGO_FRAME_STATS`）；macOS 尚未构建或验证。

## 四、技术栈

| 组件 | 版本 | 作用 |
|---|---|---|
| Go | 1.27.1 | 全部实现语言，`CGO_ENABLED=0`，无 cgo |
| MyGo | v0.5.5 | 原生窗口与 GPU 绘制（Metal / Direct3D 11 / OpenGL，WARP 软件回退） |
| Onevra | v0.2026.13 | UI 组件与调色板；应用外壳的颜色全部取自它的主题 |
| go.bug.st/serial | v1.8.0 | 纯 Go 串口驱动，无 cgo |
| NSIS（经 `mygo build`） | — | 生成独立 exe 与安装包 |

`go.mod` 里还有 `tool github.com/egoist/mygo/cmd/mygo` 指令，所以 `go tool mygo vet` 也能用。

构建/验证命令（`go` 与 `mygo` 不在 PATH 上，需要先加）：

```powershell
$env:PATH="C:\Users\servi\AppData\Local\Programs\Go\bin;C:\Users\servi\go\bin;$env:PATH"
go build ./... ; go vet ./... ; gofmt -l . ; go test -count=1 ./...
& "C:\Users\servi\go\bin\mygo.exe" build     # 产物在 build/windows-amd64/
```

窗口默认 1120×760，最小 880×600（`main.go`）。

## 五、架构

```text
main.go                        MyGo 窗口，把 app.Model 装成 Content
└─ internal/app                UI 状态与控制器，五个标签页
   ├─ view.go / settings_rail  布局；所有仪表共用一个 320px 设置侧栏
   ├─ connection / send / file 连接、发送、文件分包
   ├─ spectrum_*               频谱与时频、测量、CSV 导出
   └─ recording(_view)         录制与回放
        │ 只依赖接口
internal/serial                Settings / Port / Backend / Session
   ├─ backend.go               RealBackend（go.bug.st/serial）
   ├─ mock.go / virtual.go     Mock 后端与 VIRTUAL_IOT 20 通道仿真
   └─ session.go / codec.go    状态机、读协程、RX 环形缓冲、HEX 编解码
internal/uikit                 Terminal / Chart / SpectrumPlot
internal/recording             v2 录制格式与回放读取
```

几条决定行为的约束（都能在代码注释里找到理由）：

- **契约层不碰硬件**。`internal/serial/port.go` 定义 `Settings`、`Port`、`Backend`；`Settings.Validate()` 是表单和后端共用的唯一规则。枚举不到端口返回空列表和 `nil`，不是错误。
- **会话状态机是唯一事实源**。`Disconnected → Opening → Connected`，失败进 `Error`，`Closing` 是真实可观察状态，所以「打开途中关闭」会 join 这次尝试而不是漏掉端口（`session.go`）。UI 只读状态，改动一律走 Session 方法。
- **I/O 不上 UI 线程**。枚举、打开、读取、文件发送都在 goroutine，结果用注入的 `win.Update` 回到主线程；`win.Invalidate()` 只重绘。
- **速率是窗口值**。`Stats.TXRate/RXRate` 至少按 250 ms 窗口测量并在两次测量间保持，因为界面一帧内会多次轮询，按「距上次调用的字节数」会瞬间归零。
- **频率窗口只有一个事实源**。`SpectrumPlot` 的滚轮缩放、拖动平移和双击复位都经 `SetFrequencyRangeHandler` 写回 `FreqLow/FreqHigh`，下一帧再由 `spectrumDisplay` 读回同一对数；窗口被钳制在数据范围内，最窄为全带宽的 1/2048，拉回全宽即恢复自动量程，FFT 点数变化后仍跟随新带宽。
- **时间基准是实测的，不是假设的**。`cadence` 保存最近 128 个帧间隔，取中位数与 MAD 作为抖动，超过 1.5 倍中位数算一次中断；实测节奏锁定后会重算频谱采样率，避免把「假定采样率」当成事实（`AGENTS.md`「Time base and frequency axis are measured」）。
- **组件不存 `ui.Element`**。每帧重建，只保留 `ui.Handle` 和模型字段，否则第二帧就是过期值。

## 六、当前完成度

本轮在当前工作树上实跑的结果：

| 检查 | 命令 | 结果 |
|---|---|---|
| 编译 | `go build ./...` | 退出码 0 |
| 静态检查 | `go vet ./...`、`go tool mygo vet .` | 退出码 0 |
| 格式 | `gofmt -l .` | 无输出 |
| 空白检查 | `git diff --check` | 退出码 0 |
| 单元测试 | `go test -count=1 ./...` | 4 个有测试的包全 `ok`（app / recording / serial / uikit；perf 仅 `-tags perf`） |
| 竞态 | `go test -race -count=1 ./...` | 全部 `ok`（Linux + GCC 16.2.1） |
| 无 cgo | `CGO_ENABLED=0 go test -count=1 ./...` | 全部 `ok` |
| 测试规模 | `grep '^func Test'` | 366 个顶层测试函数：app 155、serial 108、uikit 62、recording 30、perf 11 |

交付状态：

1. **已提交**（2026-12-20 开源发布提交）：原生重写 S0–S7、20 通道曲线、终端、频谱与选区分析、统一设置侧栏、SQLite 直写录制、原始字节录制、分卷/保留、CSV/Parquet/.bin 导出、按记录时间回放、终端单行上限等全部进入当前分支。
2. **构建产物**：Linux 构建产物在 `build/linux-amd64/`（`serialassistant`、`.deb`、`.tar.gz`）；Windows 安装包需在 Windows 上重新 `mygo build`，`build/windows-amd64/` 里的旧产物可能早于当前源码。
3. **硬件状态**：真实物理串口仍未验证（见第 7 节）。

文档里记录的历史覆盖率（`docs/bug-report-2026-11-10.md`，对应 `3f70284`）：app 86.0%、recording 75.8%、serial 85.6%、uikit 92.1%。这是文档记录值，本轮未复测。

## 七、未实现与未验证的限制

| 项 | 状态 | 依据 |
|---|---|---|
| 硬件流控 RTS/CTS、XON/XOFF | **未实现**。`Settings.FlowControl` 接受这两个值，但 `RealBackend.Open` 在碰驱动之前就返回 `ErrFlowControlUnsupported` | `internal/serial/backend.go:126`、`unavailableFlowControl`；`FlowNone` 是驱动原生默认，属于真 no-op |
| 真实串口 | **零物理验证**。本机端口枚举为空；Linux PTY 回环（`TestRealBackendLoopbackOverPTY`、`TestSessionWithRealBackendOverPTY`）覆盖真实驱动/termios/Session 路径，但不是物理串口 | `internal/serial/pty_linux_test.go` + `README.md`「No physical serial hardware has been verified」 |
| 高速率 / 长时间 / 热插拔 | 未验证。921600 连跑 30 分钟、拔线重连、自动恢复都没有实测记录 | `docs/hardware-verification-checklist.md` 列了逐项步骤，尚未执行 |
| 采样时间与频率口径 | 有条件成立。没有设备序号或设备时间戳，频谱频率与 FFT 都按主机接收时间推测的节奏计算；虚拟设备按配置采样网格标注，真实线路依赖实测节奏（界面会写明锁定方式） | `spectrum_controller.go` 的节奏校验；`docs/instrument-expansion-performance-plan.md` 1B |
| 计量与校准 | 未校准。峰值/RMS/PSD/ASD 的幅度单位是「输入单位」，PSD 为「输入单位²/Hz」，不是瓦特 | `internal/app/spectrum_view.go` 的单位提示 |
| 性能 | 软件层与应用层已有运行时基线（`docs/performance-report-2026-12-12.md`，含 50/500/1000 Hz、峰值堆与 45 s 浸泡）；Xvfb + llvmpipe 下 `MYGO_FRAME_STATS=1` 测得 491 帧、中位 7.0 ms、p95 20.1 ms；真实串口与真实 GPU 帧率**未验证** | 基线报告第 6 节；优化记录见 `docs/performance-optimization-2026-12-12.md` |
| 竞态检测 | 2026-12-20 在 Linux + GCC 16.2.1 上 `go test -race -count=1 ./...` 通过 | 本轮实跑 |
| 跨平台 | Windows 与 Linux/amd64 构建产物；Linux 有 Xvfb 运行验证；macOS 未构建 | `mygo.json`、`build/` 产物 |
| 遥测元数据 | 解码器支持可选序号/设备时间戳映射，但与采集缺口的联动要按真实协议接入；仓库内没有真实协议样例 | `docs/telemetry-metadata-integration.md` |
| 频谱高级分析 | 双通道相位、互相关、传递函数、相干性仍是后续课题 | `docs/instrument-expansion-performance-plan.md` 阶段 5 |

注意「Mock 验证」不等于「硬件验证」：现有绿灯来自 Mock 后端、`VIRTUAL_IOT` 虚拟设备与 Linux PTY 回环。虚拟设备按 1–1000 Hz 生成数据，但实际到达节奏受 ticker 调度、缓冲与下游处理影响，选定速率只是目标值，不是达成值（`docs/instrument-performance-baseline.md`）。

## 八、文档与代码不一致

| 文档 | 文档说法 | 代码实际情况 |
|---|---|---|
| `DESIGN.md` | 已删除（2026-12-20）。原内容是一套 Claude 官网设计系统分析（奶油底、珊瑚色、Copernicus 字体等 token） | 与本工具的功能、架构无关，代码也没有引用这些 token；界面颜色来自 Onevra 主题（`theme.Apply`） |
| `AGENT-BRIEF.md` | 已在 2026-12-20 顶部补充 SQLite 录制、分卷/保留、Parquet、回放节奏与单行上限说明；S0–S7 仍作为历史计划保留 | 当前实现见顶部更新与 `docs/recording-integration.md` |
| `docs/acceptance-full.md` | 138 个测试函数 | 当前 366 个；`docs/ui-logic-verification.md` 已把数字更正为 366 |
| `internal/serial/port.go` 注释 | 「a backend applies these itself; see the flowcontrol package」 | 仓库里没有 `flowcontrol` 包；实际实现是 `backend.go` 的 `unavailableFlowControl`，只支持 `FlowNone` |
| `docs/bug-report-2026-11-10*.md` | 列了 16 项问题（15 项功能缺陷 + 1 项测试函数数量过期），如发送失败不可见、配置不落盘、自定义分隔符被覆盖 | 发送、配置、分隔符、文件进度这几项在工作树已有修复与回归测试（`TestTerminalSendShowsRejectedHex`、`TestConfigButtonsSaveAndImportJSON`、`TestChartCustomDelimiterDecodesLiveSamples`、`TestFileTransferShowsWriteFailureAndProgress`）；报告本身未标注「已修复」，容易误读为现状 |
| `README.md` 验证段 | 「`go test -race` clean」 | 2026-12-20 在 Linux + GCC 16.2.1 上实跑 `go test -race -count=1 ./...` 通过；此前缺 GCC 的结论已过期 |

`docs/ui-logic-verification.md` 是与当前源码最贴合的一份文档：它记录的测试函数数量、界面修复项和「返回实时采集」行为都与代码一致（测试数已在 2026-12-20 复跑后更正为 366）。

## 九、想继续往下做，先看这几处

- **示波器已整体移除（2026-12-14）**：触发、时间游标、占空比/脉宽/频率测量不再存在；同类能力只剩频谱页的「选区」分析（整段频谱或分窗时频）与回放选区。若要恢复事件捕获，先读 `docs/scope-vs-chart-review.md` 的评估，不要在旧实现上打补丁。
- 真实硬件验收：按 `docs/hardware-verification-checklist.md` 逐项执行，至少覆盖枚举、常用波特率、长时收发、拔插重连。没有这一步，任何「串口工具可用」的说法都还只是 Mock 结论。
- 硬件流控：`backend.go` 顶部注释已写明各平台要编程的 DCB / termios 常量。动之前先读 `flowControlApplier` 上方那段——驱动在 open 时会主动关掉握手位，`SetDTR/SetRTS` 还会把 `RTS_CONTROL_HANDSHAKE` 降回 `RTS_CONTROL_ENABLE`。
- 重新打包：Linux 已用 `go tool mygo build` 生成 `build/linux-amd64/`；Windows 安装包需在 Windows 上重新 `mygo build`。
- 性能基线：按 `docs/instrument-performance-baseline.md` 的运行时协议跑 50/500 Hz、256/2048 点、线与时频图、60 秒与长时浸泡；Xvfb + llvmpipe 的帧统计已记录，真实 GPU 窗口仍需复核。
