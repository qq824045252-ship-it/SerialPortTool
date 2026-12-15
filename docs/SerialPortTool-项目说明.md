# SerialPortTool（Serial Assistant）项目说明

> 核对范围：HEAD `ac40416`（2026-12-14）+ 工作树未提交改动（含示波器移除、频谱标签提前与坐标轴缩放）。
> 2026-12-14 实跑 `go build` / `go vet` / `gofmt` / `go test` 均为通过，数字与命令见第 6 节。
> 本文只写仓库里能查到的东西；文档说法与代码行为不一致的地方单列在第 8 节。

## 一、这是什么

一个 Windows 桌面串口调试与数据观察工具：枚举并打开串口，按 ASCII 或 HEX 收发数据，在滚动终端里看原始报文，同时把遥测数值画成 20 通道曲线；在此之上又加了频谱、文件分包发送、配置导入导出和录制/回放。

它已经不是早期的网页版。旧的 Python/FastAPI 服务与 TypeScript/HTML 前端已从工作树和 `HEAD` 删除，只留在 git 历史里（`README.md`「Legacy stack」）。现在整套界面由 Go + MyGo 自己在 GPU 上绘制，没有 WebView2、没有浏览器运行时、没有 Node。

一句话区别：**它真的接串口**。老版本的发送接口只是把消息广播回浏览器，背后没有硬件（`README.md`「Why the rebuild」）。

## 二、主要功能

界面是左侧连接侧栏 + 五个标签页，顺序为终端 / 实时曲线 / 频谱 / 文件传输 / 配置（`internal/app/app.go:38` 的 `TabLabels`，`internal/app/view.go:55` 的分发）。频谱紧跟在曲线后面：同一批样本先看时域走势，再看频率成分。

| 区域 | 能做什么 | 代码位置 |
|---|---|---|
| 连接侧栏 | 端口枚举与刷新；虚拟设备 `VIRTUAL_IOT`；波特率预设 9600–3,000,000，自定义值校验范围 50–4,000,000；数据位 5–8、校验 None/Odd/Even、停止位 1/2、流控（仅 None 可用）；DTR/RTS；TX/RX 字节与包计数、溢出计数、实时速率；打开/断开 | `view.go:168` 起，`internal/app/connection.go`，`port.go` 的 `Validate` |
| 终端 | 虚拟化 rope 缓冲与自动滚动；ASCII/HEX 显示；时间戳；暂停；发送历史；定时重复发送；非法 HEX 报错并给出位置 | `internal/uikit/terminal.go`，`internal/app/send.go` |
| 实时曲线 | 20 通道折线；窗口点数 100–5000；分隔符（含自定义）；Y 轴自动/固定；平滑；图例逐通道开关与重命名；暂停 | `internal/uikit/chart.go`，`internal/app/chart_actions.go` |
| 频谱 | FFT 4–2048（2 的幂）、重叠率、矩形/Hann/Blackman-Harris/Flat-top 窗；峰值/RMS/PSD/ASD；平均与峰值保持；线性/dB、频率上下限；带单位的 Hz/kHz/MHz 刻度；滚轮以指针为锚缩放、拖动平移、双击回全带宽；缩小/放大/全带宽按钮；时频图；两点选区、峰值插值、谐波；CSV 导出 | `internal/app/spectrum_*.go`，`internal/uikit/spectrum.go` |
| 文件传输 | 按分包大小与包间隔发送文件；进度按实际写入字节更新；可取消；读写失败与短写有反馈 | `internal/app/file_send.go` |
| 配置 | JSON 导入/导出（原生文件对话框），保存串口、终端、发送、曲线点数与遥测解析预设；导入前校验 | `internal/app/config_actions.go`，`view.go:893` |
| 录制/回放 | v2 NDJSON 录制（版本头 + 样本 + 结束记录，CRC-32 覆盖头与样本）；有界队列，溢出报错而不是静默丢样；回放支持暂停、按样本序号跳转、选区分析、返回实时采集 | `internal/recording/recording.go`，`internal/app/recording.go`、`recording_view.go` |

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
- **非 Windows 平台**——只有 `windows/amd64` 构建产物；MyGo 理论跨平台，但本仓库没有 macOS/Linux 的构建或验证记录。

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
| 静态检查 | `go vet ./...` | 退出码 0 |
| 格式 | `gofmt -l main.go internal` | 无输出 |
| 空白检查 | `git diff --check` | 退出码 0 |
| 单元测试 | `go test -count=1 ./...` | 5 个包全 `ok`（app 2.689s / duckdb 0.043s / recording 0.196s / serial 1.691s / uikit 1.261s） |
| 测试规模 | `grep '^func Test'` | 350 个顶层测试函数：app 147、serial 106、uikit 59、recording 22、duckdb 5、perf 11 |

交付状态要分清三件事：

1. **已提交**（HEAD `ac40416`）：原生重写 S0–S7、20 通道曲线、终端、频谱与选区分析、统一设置侧栏、DuckDB 运行时镜像。
2. **只在工作树、未提交**（2026-12-14）：示波器整体移除、频谱选区样本环、接收与虚拟设备性能优化、DuckDB 行数检查以及相应文档都在这一批里。所以「当前能力」应以工作树为准，`git archive HEAD` 得到的是旧一版。
3. **打包产物比源码旧**：`build/windows-amd64/` 里的 `SerialAssistant.exe`（10.9 MB）和安装包（3.7 MB）生成于 2026-11-04，早于工作树的后续改动；要拿到与源码一致的安装包必须重新 `mygo build`。本轮没有重新打包。

文档里记录的历史覆盖率（`docs/bug-report-2026-11-10.md`，对应 `3f70284`）：app 86.0%、recording 75.8%、serial 85.6%、uikit 92.1%。这是文档记录值，本轮未复测。

## 七、未实现与未验证的限制

| 项 | 状态 | 依据 |
|---|---|---|
| 硬件流控 RTS/CTS、XON/XOFF | **未实现**。`Settings.FlowControl` 接受这两个值，但 `RealBackend.Open` 在碰驱动之前就返回 `ErrFlowControlUnsupported` | `internal/serial/backend.go:126`、`unavailableFlowControl`；`FlowNone` 是驱动原生默认，属于真 no-op |
| 真实串口 | **零验证**。本机 `Win32_SerialPort` 计数为 0（本轮用 PowerShell 实测），没有端口可开。README 也写明开发机上 `Ports()` 返回空 | 本机实测 + `README.md`「No hardware has been verified」 |
| 高速率 / 长时间 / 热插拔 | 未验证。921600 连跑 30 分钟、拔线重连、自动恢复都没有实测记录 | `docs/hardware-verification-checklist.md` 列了逐项步骤，尚未执行 |
| 采样时间与频率口径 | 有条件成立。没有设备序号或设备时间戳，频谱频率与 FFT 都按主机接收时间推测的节奏计算；虚拟设备按配置采样网格标注，真实线路依赖实测节奏（界面会写明锁定方式） | `spectrum_controller.go` 的节奏校验；`docs/instrument-expansion-performance-plan.md` 1B |
| 计量与校准 | 未校准。峰值/RMS/PSD/ASD 的幅度单位是「输入单位」，PSD 为「输入单位²/Hz」，不是瓦特 | `internal/app/spectrum_view.go` 的单位提示 |
| 性能 | 软件层与应用层已有运行时基线（`docs/performance-report-2026-12-12.md`，含 50/500/1000 Hz、峰值堆与 45 s 浸泡）；真实串口、GPU 帧率与 Tab 切换后的慢帧**未验证** | 基线报告第 6 节；优化记录见 `docs/performance-optimization-2026-12-12.md` |
| 竞态检测 | 本轮无法执行。`go test -race` 需要 cgo/GCC，本机没有 `gcc`；README 声称 race 干净，那是别的环境的历史结果 | 本轮 `which gcc` 失败 |
| 跨平台 | 只有 `windows/amd64` 构建与运行记录 | `mygo.json`、`build/` 产物 |
| 遥测元数据 | 解码器支持可选序号/设备时间戳映射，但与采集缺口的联动要按真实协议接入；仓库内没有真实协议样例 | `docs/telemetry-metadata-integration.md` |
| 频谱高级分析 | 双通道相位、互相关、传递函数、相干性仍是后续课题 | `docs/instrument-expansion-performance-plan.md` 阶段 5 |

注意「Mock 验证」不等于「硬件验证」：现有绿灯全部来自 Mock 后端与 `VIRTUAL_IOT` 虚拟设备。虚拟设备按 1–1000 Hz 生成数据，但实际到达节奏受 ticker 调度、缓冲与下游处理影响，选定速率只是目标值，不是达成值（`docs/instrument-performance-baseline.md`）。

## 八、文档与代码不一致

| 文档 | 文档说法 | 代码实际情况 |
|---|---|---|
| `DESIGN.md` | 整份文件是一套 Claude 官网设计系统分析（奶油底、珊瑚色、Copernicus 字体等 token） | 与本工具的功能、架构无关，代码也没有引用这些 token；界面颜色来自 Onevra 主题（`theme.Apply`）。它更像视觉参考素材，不是本项目的设计文档 |
| `AGENT-BRIEF.md` | 只列 S0–S7 已交付，称其为 live plan | S0–S7 之后的频谱、录制回放、DuckDB 镜像等波次没有覆盖；文件自称「live」但内容停在旧版本 |
| `docs/acceptance-full.md` | 138 个测试函数 | 当前 350 个；`docs/ui-logic-verification.md` 已把数字更正为 350 |
| `internal/serial/port.go` 注释 | 「a backend applies these itself; see the flowcontrol package」 | 仓库里没有 `flowcontrol` 包；实际实现是 `backend.go` 的 `unavailableFlowControl`，只支持 `FlowNone` |
| `docs/bug-report-2026-11-10*.md` | 列了 16 项问题（15 项功能缺陷 + 1 项测试函数数量过期），如发送失败不可见、配置不落盘、自定义分隔符被覆盖 | 发送、配置、分隔符、文件进度这几项在工作树已有修复与回归测试（`TestTerminalSendShowsRejectedHex`、`TestConfigButtonsSaveAndImportJSON`、`TestChartCustomDelimiterDecodesLiveSamples`、`TestFileTransferShowsWriteFailureAndProgress`）；报告本身未标注「已修复」，容易误读为现状 |
| `README.md` 验证段 | 「`go test -race` clean」 | 本机缺 GCC，race 无法执行；该结论无法在当前环境复现 |

`docs/ui-logic-verification.md` 是与当前源码最贴合的一份文档：它记录的测试函数数量、界面修复项和「返回实时采集」行为都与代码一致（测试数已在 2026-12-14 复跑后更正为 350）。

## 九、想继续往下做，先看这几处

- **示波器已整体移除（2026-12-14）**：触发、时间游标、占空比/脉宽/频率测量不再存在；同类能力只剩频谱页的「选区」分析（整段频谱或分窗时频）与回放选区。若要恢复事件捕获，先读 `docs/scope-vs-chart-review.md` 的评估，不要在旧实现上打补丁。
- 真实硬件验收：按 `docs/hardware-verification-checklist.md` 逐项执行，至少覆盖枚举、常用波特率、长时收发、拔插重连。没有这一步，任何「串口工具可用」的说法都还只是 Mock 结论。
- 硬件流控：`backend.go` 顶部注释已写明各平台要编程的 DCB / termios 常量。动之前先读 `flowControlApplier` 上方那段——驱动在 open 时会主动关掉握手位，`SetDTR/SetRTS` 还会把 `RTS_CONTROL_HANDSHAKE` 降回 `RTS_CONTROL_ENABLE`。
- 重新打包：`mygo build`，否则 `build/` 里的安装包仍是 11-04 的版本。
- 性能基线：按 `docs/instrument-performance-baseline.md` 的运行时协议跑 50/500 Hz、256/2048 点、线与时频图、60 秒与长时浸泡，记录慢帧与内测数据。目前只有 CPU 微基准。
