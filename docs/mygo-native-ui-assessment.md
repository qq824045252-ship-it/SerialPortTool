# SerialPortTool → MyGo native UI 重构评估

> **历史文档（2026-10-19）。** 本文中的 `server.ts`、`public/index.html`、
> Python/FastAPI、`.venv`、`node_modules` 等描述的是重构前的旧技术栈；这些
> 文件已在原生版落地时从工作区与 `HEAD` 移除，只保留在 git 历史
> （`125ccf1` 及更早）中。文中“仍保留作参照 / 尚未提交”等状态属于当时快照。

**路线 B（Go 自绘，无 WebView2）· 范围 P2（对等现有前端）· 流控自写 shim · 验收以 mock 为准**

---

## 结论

**可行。但"可行"不是决策依据，"值不值"才是。**

三条判断，按重要性排序：

1. **UI 层不是瓶颈。** MyGo `ui` 包具备承载该工具的完整原语：虚拟化 `List`、`Text.Selectable`、系统字体回退（含中文）、`Painter.StrokePolyline` 与 `chart.MinMax` 就是为"每帧变化的多千点折线"设计的，`ui.Tester` 支持无头测试。缺的是成品组件，不是底层能力。
2. **真正的缺口在串口侧，且与路线无关。** 当前 `server.ts` 是**仿真后端**：端口硬编码（`server.ts:328`）、`/api/send` 不写硬件、`package.json` 里没有 `serialport`。无论选 A 还是 B，第一步都是补真串口层。把这一点当成"重构的额外工作"是误判——它是欠账。
3. **P2 一次性交付的风险集中在前 60% 时间没有可验收产出。** 终端与曲线都要自写，正确性又依赖真实数据形态（分包边界、突发速率、断线时序）。建议按 S0–S7 切片，每片独立验收，而不是 30–44 人日后一次性验收。

**反驳我自己**：如果唯一目标是"尽快拿到能用的真串口工具"，B 是 A 的 4–6 倍成本，且收益（启动快、内存低、不依赖 WebView2、原生无障碍）对调试工具而言是锦上添花。选 B 的正当理由必须是"产品定位要求原生质感/要脱离浏览器运行时"，而不是"不喜欢 JS 技术栈"。若理由是后者，应回到 A。

---

## 一、事实基线（实测，非推断）

| 项 | 证据 | 结论 |
|---|---|---|
| MyGo 版本与工具链 | `mygo 0.5.5`；`mygo doctor` 6/6 通过（Go 1.27.1、bun 1.4.2、WebView2 155.0.4283.62、makensis 3.13、signtool 10.0.26100、gh） | 本机可开发、可打包 |
| 构建产物 | `mygo build` 实跑 8.5 s → `build/windows-amd64/demo.exe` 9.3 MB + `demo Setup 0.1.0 amd64.exe` 3.1 MB | 无 cgo；不需要 WebView2 |
| 渲染后端 | `docs/ui/rendering.md`：Metal / Direct3D 11 / OpenGL；无驱动时用 WARP 软件渲染 | 驱动异常有退路 |
| 帧调度 | 同上：只在输入、`Invalidate`、`After` 或动画变化时绘制；空闲不画；`MYGO_FRAME_STATS=1` 输出 >8 ms 的帧 | 可做帧预算观测 |
| 串口库 | `go.bug.st/serial v1.8.0` 纯 Go 编译通过（probe 3.4 MB）；许可证 BSD-style | 可用 |
| 串口枚举 | 本机 `enumerator.GetDetailedPortsList()` 返回 `[] <nil>` | **无硬件可测** |
| 端口信息字段 | `enumerator.PortDetails`：Name/IsUSB/VID/PID/SerialNumber/Configuration/Manufacturer/Product；USB 描述符需主动 probing（默认关闭，可能干扰部分设备） | 可还原 `description`，但需权衡 |
| 现有后端 | `server.ts` 549 行；`/api/ports` 硬编码 3 个端口（:328）；`/api/send` 只广播不写串口（:429）；默认端口 3000（:544） | 仿真实现 |
| 现有前端 | `public/index.html` 4,746 行 / 183 KB：CSS 33,229 字符、结构 24,811 字符、脚本 117,125 字符；63 个控件 id；7 个 REST 端点 + `/ws` | 单文件，无构建 |
| 前端交互边界 | 无 `localStorage`（设置不持久化）；无图表缩放/平移/游标；无 ANSI 解析；仅终端画布有 `wheel` 滚动（:4258） | P2 范围比"WebGL 级交互"小 |
| 性能基准 | `docs/ui/performance.md`：1,000 静态标签 397 µs/帧；百万行列表可见行 14.5 µs/帧；1,000 标签保留堆 2.50 MB。**测量环境为 Apple M5 / macOS / `ui.Tester` CPU 帧 / `GOMAXPROCS=1`** | 不能外推到 Windows/D3D11 |
| 流控 | `serial.Mode` 仅 BaudRate/DataBits/Parity/StopBits/InitialStatusBits（`serial.go:98-104`）；无导出握手开关 | **必须自写 shim** |
| 仓库状态 | HEAD `125ccf1` 已删除全部 Python 源码与 `pyproject.toml`；`dist/SerialAssistant.exe` 17 MB 是 8 月旧 Python 产物；`AGENTS.md`、`README.md` 仍写 Python/8001 | 文档与代码已脱节 |

---

## 二、P2 能力映射（对等现有前端）

| 现有功能 | 现有实现 | MyGo native UI 落点 | 自写量 |
|---|---|---|---|
| 端口枚举与选择 | `GET /api/ports` + `#portList` | `enumerator` + `ui.List`（行内两列：端口名/描述） | 小 |
| 串口参数表单 | `#baudrate/#bytesize/#parity/#stopbits/#flowcontrol` | `ui.Form` + `ui.Select` + `ui.NumberInput` | 小 |
| 连接/断开状态 | 轮询 + `#connectionStatusDot` | 状态机字段驱动；`Window.Update` 通知 | 小 |
| 数据接收显示 | `TerminalWebGLRenderer` + `FontAtlas`（字形图集） | 行缓冲 + `Painter.Text` 等宽排版；`ui.List` 虚拟化；`Selectable` 支持选择复制 | **大** |
| 发送（ASCII/HEX、加换行） | `POST /api/send` | `SerialService.Send`；HEX 解析移入 Go | 小 |
| 发送历史（20 条） | 服务端数组 + `#historyPanel` | 环形切片 + `ui.List` | 小 |
| 定时发送 | `setInterval` | `time.Ticker` + 状态校验 | 小 |
| 暂停/恢复接收 | `#pauseBtn` | 布尔位，读线程继续消费但跳过追加 | 小 |
| TX/RX 统计与速率条 | `#txBytes/#rxBytes/#trafficRate` | 原子计数 + 每帧采样 | 小 |
| 20 通道实时曲线 | `ChartWebGLRenderer`，`maxPoints=2000/序列` | `chart.MinMax` 降采样 + `StrokePolyline`；`AnimationFrame` 拉取样本 | **大** |
| 曲线设置（限帧/线宽/网格/轴值/点/平滑/窗口/Y 轴固定/通道显隐与配色） | `settings.*` + 面板 | `ui` 控件 + 主题色；设置在 Go 结构体 | 中 |
| CSV 解析与分隔符 | 前端正则 | Go `encoding/csv`（更稳，且不受渲染线程影响） | 小 |
| 文件分包发送 | `FileReader` + 定时切片 | `Dialog.Open` + `os.ReadFile` + ticker 切片 | 中 |
| 配置导入导出 | `#configFileInput` + JSON | `Dialog.Open/Save` + `App.Path(PathUserData)` | 小 |
| 提示条 | `#toastContainer` | `ui/toast` | 小 |
| 主题（暖色画布 + 深色变量） | CSS 变量 | `ui.Theme`（可跟系统外观） | 中 |

**不需要迁移**：WebGL2 上下文创建、着色器程序、`FontAtlas` 字形图集、`ChartWebGLRenderer` 的缓冲区管理、Service Worker/静态资源服务、WebSocket 重连逻辑。这些在 native UI 路线下全部作废（117 KB JS + 33 KB CSS）。

---

## 三、四个真实缺口

### G1 真串口层不存在（严重度：高，路线无关）
现有后端是仿真。需要新建：枚举、打开/关闭、读线程、写、超时、断线检测、重连、统计。约 4–6 人日，且**这部分在 A 路线同样要做**。

### G2 流控 API 缺失（严重度：高，已决定自写）
`go.bug.st/serial` 公开 API 无流控开关：
- Windows：`DCB.fRtsControl` / `fOutxCtsFlow` / `fOutX` / `fInX` 需自行 `SetCommState`；库内 `RTS_CONTROL_HANDSHAKE` 常量仅内部定义（`serial_windows.go:148-160`）。
- Unix：需 `termios` 置 `CRTSCTS`、`IXON/IXOFF`；库内 `setTermSettingsCtsRts` 未导出（`serial_unix.go:397-402`）。
- 成本 2–4 人日；风险是 DCB 字段填错导致端口直接打不开，且只能真机验证。

### G3 终端与曲线必须自写（严重度：中高）
- 终端：无现成终端控件。需实现行环形缓冲、按单元格对齐（中文占 2 格）、时间戳列、收发着色、选择复制、滚轮与自动滚动、暂停时保留缓冲。
- 曲线：`ui/chart` 是 headless 绘图 API，不提供现成的多序列交互图表。需自建序列状态、降采样、坐标轴、图例、通道开关。**但底层原语是匹配的**：`chart.MinMax` 明确面向"每帧重画数千点"，`StrokePolyline` 在 GPU 上逐段绘制；官方 `examples/chart-streaming` 为 3 路 × 15,000 点 @1,000/s。
- 已知退化：半透明线条会回退到 `StrokePath`（CPU 光栅化），多序列半透明叠加时性能与观感都会下降。要么不透明，要么限制序列数。

### G4 无硬件验收（严重度：高，已验证）
本机枚举为空。以下门槛无法闭合：921600 baud 连续 30 分钟字节对账、拔插 20 次自动恢复、流控握手真实性。交付结论必须写"mock 验证通过，真机待验"，不能写"已验收"。

---

## 四、性能路径与不确定项

**RX 关键路径**（见架构图）：读线程阻塞 `Read`（300 ms 超时轮询退出）→ 定长环形缓冲（溢出丢旧并计数，UI 可见告警）→ 20 ms 聚合 → `Window.Update` 追加样本 → `chart.MinMax` 按像素列取 min/max → `StrokePolyline` 单次提交。

**容量口径**：921600 baud ≈ 92 KB/s 原始；60 Hz 下每帧约 1.5 KB。这个量对 `StrokePolyline` 不构成压力，压力在**帧构建**（视图重建 + 文本排版），而非数据传输。

**不确定项（必须写进验收报告）**：
- 官方基准是 M5/macOS 的 CPU 帧测量，Windows/D3D11 无同口径数据。
- 终端 1 万行 + 20 序列曲线同屏时的帧构建耗时，未知。
- 中文等宽字体的单元格度量（是否严格等宽、fallback 后的对齐）需实机校验。
- 高 DPI 下字形图集重建开销未测。

---

## 五、分阶段计划（30–44 人日）

| 阶段 | 内容 | 人日 | 验收 | 回滚点 |
|---|---|---|---|---|
| S0 | Port 接口定义 + mockPort + 行为契约测试（golden JSON）；重写 `AGENTS.md`/`README.md`；删除/归档旧 `dist` 产物 | 1–2 | `go test ./...` 全绿；文档命令可执行 | tag `s0` |
| S1 | SerialService：枚举、打开、读线程、写、超时、断线、重连、统计 | 4–6 | mock 注入断线/取消/溢出用例全绿 | tag `s1` |
| S2 | 流控 shim（Windows DCB + Unix termios），`FlowControl` 字段贯通 | 2–4 | Windows 上 DCB 写入后 `GetCommState` 回读一致（需真机） | tag `s2` |
| S3 | UI 骨架：窗口、布局、主题、表单、端口列表、状态机可视化、toast | 5–7 | 手动冒烟 + `ui.Tester` 快照用例 | tag `s3` |
| S4 | 终端：行缓冲、虚拟化、等宽/中文度量、选择复制、暂停、滚轮 | 5–7 | 1 万行滚动 ≤8 ms/帧；选择复制正确 | tag `s4` |
| S5 | 曲线：样本环形区、MinMax 降采样、坐标轴/图例、通道显隐与配色、Y 轴固定、限帧 | 6–8 | 20 序列 ×2,000 点稳定 60 fps（本机实测记录） | tag `s5` |
| S6 | 交互补齐：定时发送、文件分包、配置导入导出、历史、统计条、CSV 分隔符 | 5–7 | 逐项对照 P2 清单打勾 | tag `s6` |
| S7 | 打包（NSIS）、图标、版本信息、验收报告、真机待验清单 | 2–3 | `mygo build` 产物可安装启动 | tag `s7` |

**并行参照**：`public/index.html` 与 `server.ts` 在 S7 前不删除，作为行为参照实现（读代码对照，不运行）。旧 Python 版可从 `git show 17666ed:` 取回，用于核对 pyserial 的流控与断线语义。

---

## 六、验收矩阵

| 项 | mock 可验证 | 需真机 | 当前状态 |
|---|---|---|---|
| 状态机迁移（Disconnected/Opening/Connected/Error） | ✅ | — | 可闭合 |
| HEX 解析（含奇数位、非法字符、空串） | ✅ | — | 可闭合 |
| 分包边界（`packetSize`/`packetInterval`） | ✅ | — | 可闭合 |
| 定时发送精度与停止 | ✅ | — | 可闭合 |
| 溢出丢包计数与告警 | ✅ | — | 可闭合 |
| 帧构建 ≤8 ms（`MYGO_FRAME_STATS=1`） | ✅ | — | 可闭合（本机） |
| 921600 baud 连续 30 min 字节对账 | ❌ | ✅ | **未验证** |
| 拔插 20 次自动恢复 | ❌ | ✅ | **未验证** |
| RTS/CTS、XON/XOFF 真实握手 | ❌ | ✅ | **未验证** |
| 中文等宽单元格对齐（真实字体栈） | 部分 | ✅ | **未验证** |

---

## 七、风险登记

| ID | 风险 | 概率 | 影响 | 缓解 |
|---|---|---|---|---|
| R1 | 无真机导致串口语义错误在交付后才暴露 | 高 | 高 | mock 覆盖状态机与边界；交付声明"真机待验"；S2 前要求接入设备 |
| R2 | DCB 字段错误导致端口打不开 | 中 | 高 | 只改必需位；写入后回读校验；保留"仅 None"降级开关 |
| R3 | 终端自写超出估算（中文度量/选择/滚动交互） | 中高 | 中 | S4 独立验收；先做只读显示，选择复制可后置 |
| R4 | Windows/D3D11 帧耗时劣于 M5 基准 | 中 | 中 | S5 起用 `MYGO_FRAME_STATS` 建基线；设定 8 ms 阈值与降级策略（限帧、减序列） |
| R5 | 半透明多序列退化为 CPU 光栅 | 中 | 中 | 默认不透明；限制半透明序列数 |
| R6 | 枚举描述字段需主动 USB probing，可能干扰设备 | 低 | 中 | 默认关闭 probing；描述字段缺失时退化为 VID:PID |
| R7 | P2 范围蔓延（把"没有的"当"要迁移的"） | 中 | 中 | 以本文第二节清单为准；新增项单独评估 |

---

## 八、必须同步修正的仓库事实

1. `AGENTS.md`：全部命令（`uv sync`/`uv run`/`pytest`/PyInstaller）与架构描述已失效，需替换为 `go test`、`mygo dev`、`mygo build`、`mygo vet`。
2. `README.md`：Python/FastAPI/端口 8001 全部过时。
3. `dist/SerialAssistant.exe`（17 MB）：8 月旧 Python 产物，会误导验收，应删除或移入 `archive/`。
4. `package.json`：express/ws 与 MyGo 路线无关；若保留 `public/` 作参照，应标注"仅参照，不构建"。
5. 旧 Python 实现：仅在 git 历史（`17666ed`）中，必要时取回作为串口语义参照，不作为运行依赖。

---

## 九、决策记录（已确认）

| 决策 | 选择 | 影响 |
|---|---|---|
| 路线 | B：MyGo native ui，Go 自绘 | 现有 Web 前端不复用 |
| 范围 | P2：对等现有前端 | 30–44 人日 |
| 流控 | 自写 shim（Windows DCB + Unix termios） | +2–4 人日，需真机验证 |
| 验收 | mock 为准；真机项标"未验证" | 交付结论降级 |

---

## 附：架构图

`docs/mygo-native-ui-architecture.svg` — 五层结构、RX 数据链、状态机、验收门槛与硬约束。
