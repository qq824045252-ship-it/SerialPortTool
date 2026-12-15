# 串口助手性能测试报告（2026-12-12）

**结论：软件接收路径的吞吐上限约为 3.5–5.8 GiB/s，比 UI 支持的最高波特率（4 Mbaud）高三个数量级以上；内置 VIRTUAL_IOT 虚拟设备在 50 / 500 / 1000 Hz 下实际交付 99.99% / 99.97% / 99.64% 的目标行率，端到端（终端 + 解码 + 示波器 + 图表）CPU 占用为 1.4% / 10.6% / 13.7%（单核百分比），45 秒连续采集内存无增长。真实串口硬件本机不存在（枚举到 0 个端口），因此本轮全部是模拟/回环测量，不能代表真实 UART/USB 链路。**

---

## 1. 测了什么，没测什么

| | 本轮覆盖 | 说明 |
|---|---|---|
| 串口软件接收路径 | ✅ | 读循环 → `onData` → 回调 → 环形缓冲，用进程内合成端口驱动 |
| 发送路径 | ✅ | `Session.Write` 经写入槽、计数器和即时接收端口 |
| 内置虚拟设备 VIRTUAL_IOT | ✅ | 50 / 500 / 1000 Hz，含生成器开销 |
| 应用层整链路 | ✅ | 终端、遥测解码、示波器、20 通道图表，无窗口 |
| 界面帧构建（CPU） | ✅ | `ui.Tester` 1120×760，含 Tab 切换对比 |
| 真实串口 / USB 驱动 / 921600 baud | ❌ | 本机 `serial.NewRealBackend().Ports()` 返回 0 个端口 |
| GPU / D3D11 帧与帧率 | ❌ | 未开窗口；`ui.Tester` 是 CPU 光栅，不是 GPU 提交 |
| 流控（RTS/CTS、XON/XOFF） | ❌ | 项目按设计未实现，见 README |

本机 PnP 里能列出 `COM3/5/6/10–14`（状态 `Unknown`），是历史残留设备节点，`go.bug.st/serial` 枚举不到任何可用端口，与 README「本机枚举为空」一致。

## 2. 运行环境

| 项 | 值 |
|---|---|
| 机器 | Intel Core Ultra 9 285H，16 核 / 16 线程，31.4 GB 内存 |
| 系统 | Windows 11 专业版 10.0.26300 |
| Go | go1.27.1 windows/amd64，`CGO_ENABLED=0`，GOMAXPROCS=16 |
| 依赖 | MyGo v0.5.5、Onevra v2026.13、`go.bug.st/serial` v1.8.0 |
| 串口 | 真实端口 0 个（`serial.NewRealBackend().Ports()`） |
| 时钟分辨率 | `time.Now()` 最小间隔 302–307 µs，中位约 1 ms，最大 1.7–2.0 ms |

时钟分辨率是本轮最重要的测量限制：**单次事件的亚毫秒延迟无法用 `time.Now()` 分辨**，只有「批量求均值」的方式能测出微秒级往返。

## 3. 测试方法

三层测量，全部走生产代码的公开 API，未修改任何生产文件：

1. **串口软件层**：`serial.NewSession` + 进程内端口（合成高速流 / 回环 / 预生成回放），测量上限吞吐、往返延迟、逐行交付率。
2. **应用层**：`app.New(backend, updater)`，`updater` 直接同步执行（比 `win.Update` 更严格，不做 UI 线程延迟）；接 VIRTUAL_IOT 或用相同字节格式的回放端口，测整条接收链路。
3. **界面帧**：`ui.NewTester(model.View, 1120, 760)` 逐帧计时，纯 CPU 构建。

CPU 用 `GetProcessTimes`（用户+内核，全线程）前后差值除以墙钟；跨进程复核用 PowerShell `Get-Process .CPU`，两者一致（0.88 s vs 0.83 s）。内存用 `runtime.ReadMemStats`（HeapAlloc）与进程工作集；未做 GC 调优，未控制后台负载与电源策略。

## 4. 结果

### 4.1 逐行交付率与 CPU（Session 层 5 秒窗口，应用层 8 秒窗口）

| 场景 | 目标 | 实测行/秒 | 交付率 | 字节/秒 | CPU（单核%） | µs/行 | 峰值堆 |
|---|---|---|---|---|---|---|---|
| 虚拟设备 + Session | 50 Hz | 50.0 | 99.996% | 12.9 KB | 0.31% | 62 | 3.1 MB |
| 虚拟设备 + Session | 500 Hz | 499.2 | 99.83% | 129.2 KB | 4.06% | 81 | 3.7 MB |
| 虚拟设备 + Session | 1000 Hz | 992.3 | 99.23% | 256.9 KB | 2.19% | 22 | 3.7 MB |
| 完整应用（虚拟设备） | 50 Hz | 50.0 | 99.99% | 12.9 KB | 1.37% | 273 | 9.2 MB |
| 完整应用（虚拟设备） | 500 Hz | 499.8 | 99.97% | 129.5 KB | 10.55% | 211 | 13.4 MB |
| 完整应用（虚拟设备） | 1000 Hz | 996.4 | 99.64% | 258.1 KB | 13.67% | 137 | 14.1 MB |
| 完整应用（回放，去掉生成器） | 50 Hz | 50.0 | 99.997% | 12.9 KB | 1.95% | 391 | 9.7 MB |
| 完整应用（回放，去掉生成器） | 500 Hz | 499.5 | 99.90% | 129.3 KB | 7.81% | 156 | 13.2 MB |
| 完整应用（回放，去掉生成器） | 1000 Hz | 995.2 | 99.52% | 257.6 KB | 14.45% | 145 | 13.3 MB |

- 每行约 259 字节；`gaps`、`rx_overflow_bytes`、`rx_dropped_bytes` 在 10–1000 Hz 全部为 0。
- CPU 是按 15.6 ms 记账粒度得到的值，单个数字有 ±0.3–2 个百分点的抖动；50 Hz 与 1000 Hz 的虚拟设备行比 500 Hz 的「µs/行」更低，是因为固定开销被分摊，不是更快。
- 「完整应用（虚拟设备）」比「回放」多出的 CPU 即模拟器自身（每行 20 次 `fmt.Sprintf`）的成本，500 Hz 时约 2.7 个百分点。

**45 秒浸泡（500 Hz，完整应用）**：22 458 行，499.03 行/秒（99.8%），CPU 8.65% 单核；堆在 8.08–14.79 MB 之间随 GC 波动，第 5 秒 8.08 MB、第 45 秒 13.76 MB，**无单调增长**；结束时 4 个 goroutine。500 Hz 8 秒窗口的进程工作集峰值为 27.0 MB。

### 4.2 软件路径上限与延迟

| 项目 | 结果 | 条件 |
|---|---|---|
| 接收上限，4 KiB 读块 | 3562 MiB/s，919 040 读/秒，CPU 158% | 合成流，无生成器/定时器/硬件 |
| 接收上限，64 KiB 读块 | 5845 MiB/s，105 203 读/秒，CPU 156% | 同上 |
| 发送上限，16 B 载荷 | 4.56 M 次/秒，69.6 MiB/s | 端口即时接收 |
| 发送上限，1 KiB 载荷 | 5.06 M 次/秒，4941 MiB/s | 同上 |
| 回环往返延迟 | 批量均值 1.15–1.53 µs；单次最大 0.53–1.0 ms | 16 B 回显，20 000 次批量计时 |

作为对照：921600 baud、8N1 的理论有效载荷约 92 KB/s。即使按最保守的 3562 MiB/s 上限，软件路径也有约 4 个数量级余量。**真实链路的瓶颈会在驱动、USB 帧调度和波特率上，不在本项目的 Go 代码里。**

### 4.3 界面帧（CPU 构建，1120×760，无 GPU）

| 场景 | 帧数 | 均值 | p50 | p95 | 最大 |
|---|---|---|---|---|---|
| 终端 Tab，首次打开 | 60 | 7.5 ms | 7.0 ms | 10.2 ms | 10.7 ms |
| 图表 Tab，首次打开（20 通道 × 2000 点） | 60 | 4.7 ms | 4.4 ms | 7.6 ms | 10.1 ms |
| 图表组件单独渲染 | 30 | 1.1 ms | 1.0 ms | — | 2.0 ms |
| 同一窗口内切换到图表 Tab 后 | 30 | 99.1 ms | 98.6 ms | — | — |

**发现：同一个 `ui.Tester` 里切换 Tab 后，目标 Tab 的帧时间从 4–7 ms 跳到约 97–180 ms，并持续不回落；每次切换堆增长约 4–8 MB。** 反向切换（先进图表再进终端）同样复现（152–180 ms）。用全新 tester 直接打开同一 Tab 又恢复到 4–7 ms，说明问题在「同一个窗口里切换视图」这条路径上，不在数据或图表组件本身（组件单独只有 1 ms）。

本轮**不能判定**这是 `ui.Tester` 的保留状态问题，还是真实窗口里虚拟化/视口在 Tab 重挂载后失效；需要真机 `MYGO_FRAME_STATS=1` 复核，见第 6 节。

### 4.4 现有基准（`-count=3`，括号内为三次范围）

| 基准 | 结果 |
|---|---|
| 示波器 AddFrame，1 通道 | 18.6–18.7 ns |
| 示波器 AddFrame，20 通道 | 68–74 ns |
| 示波器 快照+测量，1 / 20 通道 | 170 µs / 252–286 µs（114 kB / 426 kB） |
| 频谱 Analyze 256 / 2048 点 | 7.1–7.3 µs / 60–61 µs |
| 频谱 Capture 8 窗 / 128 窗 | 60–63 µs / 8.1–12.1 ms（10.1 MB） |
| 图表 Push（20 通道） | 55–80 ns，0 分配 |
| 图表 Render（900×600，20×2000） | 17.3–18.7 ms |
| 终端 Append（81 B 行） | 448–468 ns（容量 1）～2.4–3.3 µs（容量 100/10000），23–33 MB/s |
| 遥测解码（单行 259 B） | 2.08–2.25 µs/行，954 B/op，24 allocs/op |
| 遥测解码（4 KiB 突发） | 33–34 µs |

### 4.5 应用层 CPU 去向（pprof，1000 Hz 回放，仅看相对占比）

`handleRXAt` 占样本 40.0%，其中 `appendTerminalRX` 占 30.6%，`Terminal.Append` 占 24.4%，`rope.Replace` 占 16.8%，`rope.ByteOfRune` 占 9.4%。**终端文本缓冲是应用侧最大开销，约为解码器单行成本（2.2 µs）的数十倍**；示波器与图表不在前几位。

> pprof 总样本（3.4 s）明显高于 `GetProcessTimes`（1.16 s），两者口径不一致，故本文只用 pprof 判断相对占比，不用它报绝对 CPU。

## 5. 结论

1. **吞吐不是瓶颈。** 软件接收上限 3.5–5.8 GiB/s，UI 允许的最高 4 Mbaud 也只有约 400 KB/s；任何波特率下都不会被这段 Go 代码卡住。
2. **虚拟设备准确。** 50–500 Hz 交付率 99.8% 以上；1000 Hz 为 99.2–99.6%。未到达的行（500 Hz 约 0.2%，1000 Hz 约 0.4–0.8%）在生成器的 1024 槽队列满时被丢弃，接收侧 gaps/overflow 均为 0，不是接收路径丢数据。
3. **应用侧开销在终端文本缓冲，不在协议解析。** 1000 Hz 时约 14% 单核；解码只占 2.2 µs/行。终端换行缓冲的 rope 替换是首要优化对象。
4. **内存有界。** 峰值堆 14 MB、工作集 27 MB，45 秒浸泡无增长；终端容量上限是有效的。
5. **界面首次打开达标，切换后异常。** 首次打开 4–7.5 ms/帧（CPU 构建）；同窗口切换 Tab 后 97–180 ms/帧，需真机复核后才能定性。

## 6. 未验证项与下一步

| 项目 | 状态 | 具体动作 |
|---|---|---|
| 真实串口 921600 baud 长时吞吐 | 未验证 | 需硬件；按 `docs/hardware-verification-checklist.md` 执行 |
| 真实驱动读超时、USB 调度、热插拔 | 未验证 | 同上 |
| Tab 切换后帧时间暴涨 | 未定性 | `MYGO_FRAME_STATS=1` 启动真机窗口，切换 Tab 看慢帧日志与堆曲线；同时用 pprof 看布局/虚拟化 |
| GPU/D3D11 实际帧率 | 未测量 | 真机窗口 + `MYGO_FRAME_STATS=all`，记录帧分布 |
| 流控 | 不适用 | 项目按设计拒绝，见 README |

## 7. 复现

仓库内新增测试工具包（`perf` 构建标签，不影响常规 `go test ./...`）：

```powershell
$env:PATH="C:\Users\servi\AppData\Local\Programs\Go\bin;C:\Users\servi\go\bin;$env:PATH"
$env:CGO_ENABLED='0'

# 全部运行时测量（约 2.5 分钟）
go test -tags perf ./internal/perf -run 'TestRuntime' -v -count=1 -timeout 15m

# 现有微基准
go test ./internal/app ./internal/uikit -run '^$' -bench . -benchmem -count=3
go test -tags perf ./internal/perf -run '^$' -bench . -benchmem -count=3

# 进程工作集与 CPU（外部复核）
go test -c -tags perf -o generated/perf/perf.test.exe ./internal/perf
.\generated\perf\perf.test.exe -test.run 'TestRuntimeAppPipeline/500Hz' -test.v -test.cpuprofile generated/perf/app500.cpu
go tool pprof -top -cum .\generated\perf\perf.test.exe .\generated\perf\app500.cpu
```

本轮原始输出：`generated/perf/runtime-all.log`、`runtime-matrix.log`、`microbench.log`、`decoder-bench.log`、`switch.log`、`ws-500.stdout.log`（`generated/` 已在 `.gitignore` 中）。

测试文件：

- `internal/perf/doc.go` — 包说明与运行方式
- `internal/perf/runtime_test.go` — 环境、上限、延迟、虚拟设备、应用、浸泡、帧与 Tab 切换
- `internal/perf/bench_test.go` — 解码器基准

测量代码未改动任何生产文件；`go build ./...`、`go vet ./...`、`gofmt -l .` 与 `CGO_ENABLED=0 go test -count=1 ./...` 均通过。
