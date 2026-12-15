# 性能优化记录（2026-12-12）

基线见 `docs/performance-report-2026-12-12.md`。本轮先用 `-cpuprofile` / `-memprofile`
在现有 `perf` 框架上定位，再只改**低风险、可单测验证**的热点；每项保留改前改后数字。
未改任何测量代码的所有权语义，未调整界面帧率与实时频谱限额。

## 1. 已实施（9 项）

### 1.1 虚拟设备生成器：`fmt.Sprintf` → 直接格式化，再到角度加法

`internal/serial/virtual.go`：每行 20 个 `fmt.Sprintf("%.2f")`，共 41 次分配。
现在直接格式化进调用方的 `[]byte`（`appendVirtualSensorPayload`），生成器复用缓冲区，
每行只在投递时复制一次。分成两步后，每行成本约为改前的 1/8：

| 基准（`BenchmarkVirtualSensorPayload`，5 次） | 时间 | 分配 |
|---|---|---|
| 改前：20 × `fmt.Sprintf("%.2f")` | 2244–2315 ns/行 | 608 B, 41 allocs |
| 第一步：`strconv.AppendFloat` 写进 `[]byte` | 1443–1516 ns/行 | 288 B, 1 alloc |
| 第二步：角度加法 + `appendFixed2`（当前） | 298–311 ns/行 | 288 B, 1 alloc |

第二步的两处改动：

- 每行原来 40 次 `math.Sin`（每通道两个分量）。通道相位是常量差，用
  `sin(a+φ) = sin(a)cosφ + cos(a)sinφ` 预计算相位常量（`channelSpecs`）后，每行
  只剩 2 次 `math.Sincos`，波形仍按各自的到期时刻求值。
- `appendFixed2` 直接写两位小数：`strconv` 的通用定点格式化占生成器 CPU 的三成。
  乘法会引入舍入误差，所以只在 `|scaled-round| ≤ 0.5-1e-9` 时走快路径；边界值、
  NaN/Inf、负数与 ≥1e9 回退 `strconv`，保证与 `"%.2f"` 逐字节一致
  （`TestAppendFixed2MatchesStrconv`）。`TestVirtualWavePhasesMatchDirectSine` 则把
  发射值与直接 sin 定义对齐（差 <1e-10，远小于 0.005 的打印步长）。

同一文件还把 `VirtualPort.Read` 的热路径提前：数据已就绪时不再走
`time.After`（每次调用新建 timer + channel）。1000 Hz 下原来每行一个 timer。
等待路径的 timer 复用见 1.9。

### 1.2 节奏估计：排序不再分配

`internal/app/cadence.go`：`median()`/`jitter()` 每次调用都 `make` 一个 128 元素
切片再 `sort.Slice`。而 `handleRXAt` 每读会经 `observe`、`packetTimes`、`lockCadence`
多次调用，仪器标题每帧还会再调。现在复用结构体内的 scratch 数组 + `slices.Sort`。

| 基准（`BenchmarkCadenceMedian`，3 次） | 改前 | 改后 |
|---|---|---|
| 时间 | 365–374 ns/op | 73–75 ns/op |
| 分配 | 1080 B/op, 3 allocs/op | 0 B/op, 0 allocs/op |

这一项同时是堆分配的最大来源：27 秒三档运行共分配 239 MB，其中
`cadence.median` 占 81 MB（34%），改后为 0。

### 1.3 遥测解码：缓存 `CHn` 标签

`internal/app/telemetry.go`：每行先给每个字段生成 `"CH"+itoa`，命名字段（如
`温度:24.50`）随后又把它覆盖，20 个字段就是 20 次无效分配。现在：
命名字段直接用名字；未命名字段取包级不可变表 `defaultChannelNames`（`CH1..CH64`）。

| 基准 | 改前 | 改后 |
|---|---|---|
| 单行 259 B | 1926–2095 ns, 954 B, 24 allocs | 1458–1525 ns, 880 B, 4 allocs |
| 4 KiB 突发 | 31.9–33.6 µs, 16.7 kB, 373 allocs | 23.3–25.2 µs, 15.5 kB, 53 allocs |

上表的“改后”只包含 1.3；1.6/1.7 之后同一基准进一步降到单行
1435–1508 ns / 560 B / 3 allocs，4 KiB 突发 22.9–23.8 µs / 9088 B / 33 allocs。

### 1.4 终端接收：每次 `Append` 一次 rope 写入 → 按批写入

`internal/uikit/terminal.go`：每次 `Append` 都调 `TextBuffer.Replace`，rope 在
`Join` 时把落点所在的叶子 `strings.Clone`（最多 4 KiB）。串口流是每秒数百次小读，
于是 rope 写入成为应用侧最大开销。

现在 `Append` 只做三件事：把上一包留下的半个 UTF-8 字符接上、清洗非法字节、
把结果追加到 `pendingText`；真正的 rope 写入发生在

- `View`（一帧开始，排版前必须落盘，语义与改前完全一致）；
- `pendingText ≥ 16 KiB`；
- 距上次写入 ≥ 16 ms；
- `Text` / `LineCount` / `Buffer`——这三个访问器都先 `flush`，所以批处理对调用方不可见。

顺带把清洗循环换成"先 `utf8.Valid`，非法才逐 rune 解码"：合法 UTF-8（串口文本的
绝大多数）走一次 `append`，非法字节仍按"最长子部分一个 `U+FFFD`"的既有策略处理。

| 基准（`internal/uikit`，81 B/次追加，3 次） | 改前（每次 Append 即写） | 改后（批处理） |
|---|---|---|
| 容量 1（每行都 trim） | 285–345 ns, 272 B, 3 allocs | 98–103 ns, 175 B, 0 allocs |
| 容量 100（每行都 trim） | 4.15–5.07 µs, 7498 B, 12 allocs | 108–112 ns, 199 B, 0 allocs |
| 容量 10000（只写不 trim） | 6.27–7.26 µs, ~8.3 kB, 24 allocs | 140–143 ns, 202 B, 0 allocs |
| 容量 500 且始终满（`BenchmarkTerminalTrimming`） | — | 159–164 ns, 200 B, 0 allocs |

"改前"由 `BenchmarkTerminalAppendFlushEach` 现场测出（`Append` 后立即 `flush()`），
与改后基准同机同轮运行，因此这组比值不依赖历史数字。容量 100/10000 的 40 倍差距来自
两处：rope 叶子复制从"每次读一次"变成"每 16 KiB 一次"，以及 `trim` 的
`Snapshot`+`LineCount` 从每次读一次变成每次写入一次。

新增单测固定了批处理的四条契约：首次 `Append` 立即写（没有可等待的上一次写入）、
窗口内的多次追加只写一次、超过 16 KiB 的突发只写一次、`View` 一定把待写字节落盘；
另有"700 次混合追加后文本与拼接结果逐字节相同"与"合法/非法字节混批仍按原策略处理"。

### 1.5 虚拟设备：每 tick 一行 → 每 5 ms 一批（每行仍按自己的采样时刻求值）

`internal/serial/virtual.go`：原来 `time.NewTicker(interval)`，1000 Hz 就是每秒 1000 次
唤醒 + 1000 次投递。现在生成器按 `max(interval, 5 ms)` 唤醒，一次把**所有到期**的样本
生成进同一个批次（上限 64 行），并且每行的相位用它的**到期时刻**而不是唤醒时刻计算，
所以波形、行数、采样率语义都不变；唤醒上限被触及时按原生成器"丢 tick"的行为跳过积压，
并保持在间隔网格上。慢速率（≥5 ms）唤醒周期就等于采样间隔，不额外空转。

**适用范围**：这条批处理只属于这个**确定性周期生成器**。真实串口仍是驱动有多少数据
就 `Read` 多少次、每次 `Read` 立即 `onData`，应用侧没有时间窗合并；虚拟设备的命令回复
（`Write`）也直接进 stream，不经过批次。批次最多引入 `virtualBatchTick`（5 ms）的投递
延迟，小于 60 fps 的一帧；每行仍按到期时刻求值，`TestVirtualBatchesKeepEverySampleAtItsDueTime`
用 3 ms（非 5 ms 倍数）逐字节比对，证明没有丢样本或相位偏移。如果将来虚拟设备要模拟
**无规律/事件驱动**的到达，必须在事件点单独投递，不能并入批次。

`Read` 也相应改了：一个批次可能大于调用方的读缓冲（`DefaultReadChunk` 是 4096，
1000 Hz 下 5 ms 批次约 1.3 kB，但测试与自定义缓冲会更小），因此装不下的尾部保存在
`partial` 里由下一次 `Read` 先返回，而不是像改前那样直接丢掉。`consume` 有独立单测
（8 字节缓冲读完整个批次，字节与顺序逐一比对）。

| 会话实测（`TestRuntimeVirtualSession`，5 s/档） | 改前 | 改后 |
|---|---|---|
| 读取次数 @500 Hz | ~500 次/s | 200 次/s |
| 读取次数 @1000 Hz | ~1000 次/s | 200 次/s |
| 交付率（行/请求） | 0.9999 | 0.9999（gaps 0，overflow 0） |
| 进程 CPU @1000 Hz（会话） | — | 0–1.25% |

### 1.6 遥测解码：`strings.Split` → 就地扫描

`internal/app/telemetry.go` 的 `parseDelimited` 原来先 `strings.Split(line, td.Delimiter)`
得到一个 `[]string`（20 个字段就是 20 个字符串头 + 一次分配），只为了再走一遍循环。
现在按分隔符就地切片：字段数仍用一次 `strings.Count` 得到，`values`/`names` 各按最终
长度分配一次；分隔符为空时保留 `strings.Split` 的按 rune 语义（`parseFields`），
多字节分隔符与尾随空字段也与改前一致（见 `TestTelemetryDecoderDelimiterBoundaries`、
`TestTelemetryDecoderEmptyDelimiterKeepsRuneSplit`）。

| 基准 | 改前（1.3 后） | 改后 |
|---|---|---|
| 单行 259 B | 1458–1525 ns, 880 B, 4 allocs | 1435–1508 ns, 560 B, 3 allocs |
| 4 KiB 突发 | 23.3–25.2 µs, 15.5 kB, 53 allocs | 22.9–23.8 µs, 9088 B, 33 allocs |

### 1.7 一批多包：按换行数预留结果切片

同一文件：`feedChecked` 每读一次都从 `var packets []TelemetryPacket` 开始，4 KiB 的
突发有十几行，切片按 1、2、4、8… 增长。现在先用一次 `strings.Count(td.buf, "\n")`
得到本批行数并 `make(..., 0, n)`，多行读取就只剩一次分配；单行读取行为不变。

它与 1.6 一起解释突发从 53 降到 33 allocs：每行少一个 `[]string`（约 16 次），
一批少 4 次切片增长。

### 1.8 接收路径 scratch：每读/每包少 6 次分配

`internal/app/app.go` 的 `Model` 新增三个只由 UI 线程 `handleRXAt` 使用的 scratch：
`terminalText`（带时间戳的终端文本）、`rxTimes`（一批包的到达时刻）、`scopeValues`
（一帧的 20 通道值；下游 `spectrumReceive`/`AddFrame` 都复制，见 D12）。它们都在下一次
读之前被消费完，因此复用不改变任何调用方可见的所有权。

| `BenchmarkHandleRXAt`（单行 20 通道，2 ms 间隔，5 次） | 改前 | 改后 |
|---|---|---|
| 时间 | 3.66–3.82 µs | 3.36–3.57 µs |
| 分配 | 2223 B, 11 allocs | 1695 B, 5 allocs |

改前每读的 `var text []byte` 随 `AppendFormat` 增长、`make([]time.Time, count)`、每包
`make([]float64, 20)` 各一次；改后只剩解码返回值本身的所有权分配（读字符串、
`values`、`names`、packets 切片与终端待写缓冲的增长）。

### 1.9 虚拟设备 `Read`：每次等待的 timer → 一个复用 timer

1.1 只去掉了“数据已就绪”时的 timer；设备持续流式时下一批还没到，`Read` 仍会在每次
等待里 `time.NewTimer`（timer + channel 两个对象）。端口只有一个读 goroutine，现在
`VirtualPort` 保存一个 `readTimer`，等待前 `Reset`；Go 1.23 起 channel 型 timer 可以
直接 `Reset`，不需要先 Stop 再排空。新增 `TestVirtualPortReadTimeoutReusesTheWaitTimer`：
连续三次超时都必须等满各自的上限，上一次的到期值不能让下一次提前返回。

| 1000 Hz app 管道，9 s `-memprofile` | 改前 | 改后 |
|---|---|---|
| `time.NewTimer` 分配（采样粒度 512 kB） | ~1024 kB | 0（未出现） |

绝对量不大，但它是每个 5 ms 等待一次、每秒 200 次的固定垃圾；改后等待路径只剩
channel 接收。

## 2. 端到端复核（`go test -tags perf -run TestRuntimeAppPipeline`）

同一台机器、同一轮里先 `git stash` 掉 1.4/1.5 两处改动跑一遍（改前），最终代码
（1.1–1.9 全部生效）再连跑 3 遍，每档 8 s、1 s 预热：

| 场景 | 改前 CPU（单核%） | 最终 CPU（3 次） | 读取次数/s（改前 → 最终） | 峰值堆（改前 → 最终） |
|---|---|---|---|---|
| 50 Hz | — | 1.76 / 1.17 / 0.39% | 50 → 50 | 7.3 → 7.1–7.4 MB |
| 500 Hz | 5.86% | 2.15 / 4.10 / 1.56% | 500 → 200 | 12.1 → 11.0–11.5 MB |
| 1000 Hz | 12.30% | 3.12 / 4.30 / 3.91% | 996 → 200 | 13.6 → 12.7–13.5 MB |

CPU 记账粒度为 15.6 ms（`GetProcessTimes`），8 秒样本里一个 tick 就是 0.2 个百分点，
且 `runtime.ReadMemStats` 采样本身 Stop-The-World，所以 CPU 只作方向性参考；不随噪声
变化的量是**读取次数从每秒 ~1000 降到恒定 200**（即唤醒、投递、`onData` 回调、终端
`Append` 的次数同降 5 倍）与上表的微基准。交付率、gaps、overflow 在三档均未变化
（1000 Hz 为 0.99992–0.99998，gaps 0，overflow 0；未到达的行由生成器的 1024 槽队列在
满载时丢弃）。

最终代码的 9 s / 1000 Hz `-cpuprofile` 中，生成器（`runGenerator` 含 `appendFixed2`）
仍占 34%，但整进程样本只有 5.5% 单核：业务侧已经没有显式热点，剩下的是定时器唤醒
（`runtime.semawakeup` 24%）与调度本身。

## 3. 测试稳定性

`internal/app/app_test.go:TestVirtualDeviceRunsAtSelectedRateAndReportsTraffic` 在本轮
`go test -count=20` 下暴露为**既有**竞态（把 1.4/1.5 的改动 `git stash` 后同样失败）：
`Session.State()` 在读取 goroutine 上先变成 Connected，而"把采样率下发给虚拟设备"发生在
排队的 `OnStateChange` 回调里（UI 线程），测试看到 Connected 就断言间隔，偶发读到初始的
20 ms。现在测试在 `q.drain()` 循环里等到 `vp.Interval() == 2 ms` 再断言，`-count=20` 通过。
产品侧行为未改：连接建立后一帧内生效。

## 4. 下一步（按实测收益排序）

1. **界面帧**：CPU 构建的 2 s 样本中，MyGo 栅格化/文字排版（`raster.glyphs`、
   `scene.SubpixelCoverage`、`text.paragraph`）占大部分，业务代码不是主因。
   真正影响用户的是基线报告里的 **Tab 切换后 97–180 ms/帧**，需真机
   `MYGO_FRAME_STATS=1` + pprof 定性后才能决定是缓存、虚拟化还是框架问题。
2. **剩余分配（所有权受限）**：最终 9 s / 1000 Hz `-memprofile`（含进程启动）里，
   `Session.onData` 的 `append([]byte(nil), p...)` 仍是最大单项（4.1–5.1 MB，15–16%）。
   这是回调把切片交给延迟执行的 `win.Update` 所必需的所有权复制；要池化必须先给回调
   一个“UI 线程已消费”的归还点，属 API 变更，本轮不做。其次 `parseDelimited` 的
   `values`/`names`（2.0–4.1 MB）与 `feedChecked` 的 packets 切片（1.5 MB）同样是把
   结果交给调用方的所有权对象；终端 `flush` 的 rope 叶子克隆（1.5–4.1 MB）在框架
   内部，外部只能继续降低写入次数（已经 ≤200 次/s）。
3. **终端 trim**：容量满时每次写入都要 `Snapshot`+`LineCount`。当前每次写入最多处理
   16 KiB 新文本，已经是每秒 ≤200 次；若要再降，可按“写入后行数超出多少”增量记账，
   但会与 `LineCount` 的硬边界断言冲突，收益也小于本轮，暂不做。
4. **生成器**：`appendFixed2` 仍占 9 s CPU 样本的 10%、生成器合计 34%，但整进程只有
   5.5% 单核，进一步压格式化的收益已低于维护成本；除非以后把虚拟设备做到 2000 Hz
   以上，否则不再动它。若要新增不规则/事件驱动的虚拟源，必须绕过 1.5 的批次、在事件点
   直接投递（真实串口路径本来就不受影响）。

## 5. 验证

```powershell
$env:PATH="C:\Users\servi\AppData\Local\Programs\Go\bin;C:\Users\servi\go\bin;$env:PATH"
go build ./... ; go vet ./... ; gofmt -l .          # 全部通过（gofmt 输出为空）
go test -count=1 ./...                              # internal/{serial,app,uikit,recording} 全绿
go test -run '^$' -bench 'BenchmarkTerminal' -benchmem -count=3 ./internal/uikit
go test -run '^$' -bench HandleRXAt -benchmem -count=5 ./internal/app
go test -tags perf -run '^$' -bench 'VirtualSensorPayload|TelemetryDecode' -benchmem ./internal/perf
go test -run '^$' -bench CadenceMedian -benchmem ./internal/app
go test -tags perf -count=1 -run TestRuntimeVirtualSession -v ./internal/perf
go test -tags perf -count=1 -run TestRuntimeAppPipeline -v ./internal/perf
```

未验证：`go test -race` 在本机不可用（`CGO_ENABLED=0` 且无 gcc，`-race` 要求 cgo）；
真实串口、GPU 帧率与 Tab 切换仍沿用基线报告中的"未验证"结论。
