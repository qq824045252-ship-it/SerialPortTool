# SerialPortTool 缺陷验收报告

- 报告日期：2026-11-10
- 被测提交：`3f70284`（工作树干净，`git status` 无改动）
- 测试人：验收测试 Vivion 1109
- 约束：只读测试，**未修改任何产品代码**；临时探针程序运行后已删除
- 结论一句话：**构建、静态检查、326 个测试函数全部通过，但“发送反馈 / 配置导入导出 / 遥测分隔符”三条链路存在功能性缺陷，与 `docs/` 中的验收宣称不一致。**

## 一、结论与优先级

| # | 严重度 | 缺陷 | 位置 | 实测结论 |
|---|---|---|---|---|
| 1 | 高 | 发送/打开失败对用户不可见：`Model.LastError` 只写不读 | `internal/app/send.go:13,28,48`；全仓库无渲染引用 | 非法 HEX `"GG"` 发送失败，界面无任何错误文字 |
| 2 | 高 | “导出当前配置”不生成任何文件；界面无导入入口 | `internal/app/view.go:859-865` | 只显示“配置已导出 (N 字节)”，磁盘无文件 |
| 3 | 高 | 自定义分隔符被每次收数据重置回标签值，遥测解析失效 | `internal/app/receive.go:50` | 选“自定义”并把分隔符设为竖线后，收到两列数据得到 0 个样本 |
| 4 | 中高 | 配置往返丢失自定义波特率 | `internal/app/config_actions.go:11,35-38,74` | 导出 250000 → 导入变 115200 |
| 5 | 中 | 定时发送间隔 <10 ms 被静默改成 1000 ms，界面仍显示原值 | `internal/app/send.go:85-88` | 设 5 ms，1.3 s 内只发 1 次；20 ms 对照 400 ms 发 19 次 |
| 6 | 中 | 文件分包发送的写错误被吞掉，进度停在原地且无提示 | `internal/app/file_send.go:60-63` | 写失败后 `LastError=""`、`StatusMessage` 仍是“已连接” |
| 7 | 中 | HEX 发送模式下“添加换行”复选框无效 | `internal/app/send.go:26` | HEX+CRLF 只写出 `"AB"`，无 `0D 0A` |
| 8 | 中 | 固定 Y 轴范围输入非法时静默忽略并关闭自动缩放 | `internal/app/chart_actions.go:52-58` | YMin=100/YMax=0 → 范围 (-1,1)，无提示 |
| 9 | 中低 | 空输入发送静默返回成功，无法只发一个换行 | `internal/app/send.go:18-20` | 空输入 + LF：无错误、无写入 |
| 10 | 中低 | “数据格式 (CSV/JSON)”下拉无任何消费者，是死控件 | `internal/app/view.go:738`；`ChartFormat` 无其它引用 | 选 CSV 仍解析 JSON；选 JSON 仍解析 CSV |
| 11 | 低 | 图表“暂停/继续”按钮的 `SetLive` 参数写反 | `internal/app/view.go:703-709` | 暂停后 `Chart.Live()=true`；继续后 `=false` |
| 12 | 低 | 清空自定义通道名无法恢复默认名 `CHn` | `internal/app/chart_actions.go:92-96` | 清空并应用后仍显示旧名 |
| 13 | 低 | 表头用表单值而非实际连接参数；连接中刷新端口会把选中端口改成别的端口 | `internal/app/view.go:109`；`internal/app/connection.go:34-41` | 实际连 COM1，表头/表单变 COM2；“自定义”直接显示为波特率 |
| 14 | 低 | 发送失败仍写入发送历史 | `internal/app/send.go:23`（早于 :25 的校验） | 失败输入 `"ZZ"` 成为历史首项 |
| 15 | 低 | 真实端口枚举错误被 `AppBackend.Ports` 吞掉 | `internal/serial/virtual.go:276-281` | 枚举失败时只剩虚拟设备且无错误 |
| 16 | 文档 | 验收文档数字过期：宣称 138 个测试函数，实际 326 个 | `docs/acceptance-full.md:87` | 见“已通过项” |

## 二、环境与执行方式

| 项 | 值 |
|---|---|
| OS / Go | Windows（Git Bash 调用），`go1.27.1 windows/amd64` |
| 被测二进制 | `go build ./...` 成功（未重新打包 `build/` 下的旧产物） |
| 验证方式 | ① 官方命令矩阵；② 临时探针 `_probe/main.go`：用 `serial.NewMockBackend` + `app.New` 驱动真实 `Model` API，逐条复现后删除 |
| 未使用 | 真实串口硬件、GUI 手工点击、`go test -race`（阻塞，见第五节） |

测试命令与结果（原始输出摘录）：

```text
go vet ./...          -> 无输出（0 条）
gofmt -l .            -> 无输出（全部已格式化）
go build ./...        -> 成功
go test -count=1 ./... -> ok app 2.635s / recording 0.204s / serial 1.258s / uikit 1.268s
go test -count=1 -v ./... -> 500 PASS（含子测试），0 SKIP，0 FAIL
go test -coverprofile ... -> app 86.0% / recording 75.8% / serial 85.6% / uikit 92.1%
```

## 三、缺陷详情（含实测证据）

### 1. 发送/打开失败对用户完全不可见（高）

- 现象：HEX 模式输入 `GG` 点发送，返回错误并被写入 `m.LastError`，但 `LastError` 在整个仓库中只被赋值、从未被 UI 读取（`view.go` 只读 `Session.LastErrorString()`，那是会话级错误，不是发送错误）。
- 实测：`Send()` error = `serial: hex payload is a non-hex character: 'G' at position 0`；`model.LastError` 有值；`model.StatusMessage` 仍为 `"已连接到 COM1"`；端口写入 0 字节。用户看到的是“什么都没发生”。
- 影响：最常见的输入错误（HEX 非法字符、端口未连接）没有反馈，容易误判为程序卡死。
- 涉及：`internal/app/send.go:13,28,48`；`internal/app/view.go:118`（仅会话错误）。

### 2. “导出当前配置”不落盘，且没有导入入口（高）

- 现象：配置页按钮点击后调用 `m.ExportConfig()` 得到字节，随后只拼一条状态文字，字节被丢弃；`ImportConfig` 只在“重置为默认配置”内部使用，没有任何文件选择/粘贴入口。
- 实测：点击后界面文字为 `配置已导出 (N 字节)`，磁盘无新增文件。
- 影响：`docs/acceptance-full.md:110` 宣称 “Profile Import / Export **Mock-verified**”，实际产品能力只有内存里的一次序列化；用户无法备份或恢复配置。
- 涉及：`internal/app/view.go:859-865`；`internal/app/config_actions.go:8-29`。

### 3. 自定义分隔符不生效（高）

- 现象：`ApplyChartSettings` 正确把 `自定义` 解析成 `|` 并写入 `Decoder.Delimiter`，但每次收到数据 `handleRXAt` 都用原始标签覆盖：`m.Decoder.Delimiter = m.ChartDelimiter`（值仍是 `"自定义"`）。解析器按字面量 `"自定义"` 切分，整行无法拆分。
- 实测：
  - `ApplyChartSettings 后 Decoder.Delimiter="|"`
  - 收到 `1|2` 后 `Decoder.Delimiter="自定义"`，`Chart.Samples()=0`（期望 1 个 2 列样本）
- 附带问题：制表符选项 `"\\t"` 在 `ApplyChartSettings` 中被映射成 `","`（`chart_actions.go:35` 只匹配旧标签 `"制表符 (\\t)"`），只是靠 `receive.go:50` 的覆盖和 `parseLine` 的 `"\\t"` 特判才碰巧可用——说明分隔符规范化与消费路径没有单一来源。
- 涉及：`internal/app/receive.go:50`；`internal/app/chart_actions.go:28-44`；`internal/app/app.go:36`。

### 4. 配置往返丢失自定义波特率（中高）

- 现象：`ExportConfig` 保存 `BaudRate = SelectedBaud`，选“自定义”时存的是字面量“自定义”，`CustomBaud` 没有对应字段；导入后 `CustomBaud` 保持默认 `115200`。
- 实测：原模型 `BuildSettings().BaudRate=250000` → 导出 JSON 无 `250000`、`baud_rate="自定义"` → 导入后 `CustomBaud="115200"`，`BuildSettings().BaudRate=115200`。
- 影响：导出/导入声称的往返不成立；恢复配置后可能以错误波特率连接设备。
- 涉及：`internal/app/config.go:13-36`（`AppConfig` 无自定义波特率字段）；`internal/app/config_actions.go:11,35-38,74`。

### 5. 定时发送间隔 <10 ms 静默变成 1000 ms（中）

- 现象：`SetTimedSend` 对 `interval < 10ms` 的处理是直接替换成 `1000ms`（不是夹到 10 ms），界面同时仍显示 `(每 5 ms)`。
- 实测：间隔 5 ms，1.3 s 内实际发送 **1** 次（若生效应约 260 次）；20 ms 对照组 400 ms 内发送 19 次。
- 影响：高频率定时发送（如 500 Hz 模拟设备配套）静默失效；`docs/mygo-native-ui-assessment.md:130` 把“定时发送精度与停止”标为 ✅。
- 涉及：`internal/app/send.go:85-88`；显示处 `internal/app/view.go:461-462`。

### 6. 文件分包发送的写错误被吞掉（中）

- 现象：`StartFileSend` 的协程里 `Write` 出错直接 `return`，既不写 `LastError` 也不改 `StatusMessage`；进度条停在已发送字节数，看上去像正常结束或卡住。
- 实测：16 字节文件、8 字节分包、注入 `write buffer full` 后：`FileSending=false, FileSentBytes=0/16, LastError="", StatusMessage="已连接到 COM1"`。
- 影响：断开线缆/流控阻塞造成的发送失败无法定位。
- 涉及：`internal/app/file_send.go:60-63`。

### 7. HEX 发送模式下“添加换行”无效（中）

- 现象：终端页“添加换行”复选框在 HEX 模式下仍可见可勾选，但 `Send()` 在 HEX 分支把 `appendNewline` 硬编码为 `false`；`Session.Send` 本身支持两种模式加换行。
- 实测：HEX + CRLF → 实际写入 `"AB"`；ASCII + CRLF → `"AB41 42\r\n"`（含 CRLF）。
- 影响：`docs/mygo-native-ui-assessment.md:54` 宣称“发送（ASCII/HEX、加换行）”已实现；HEX 用户勾选后无效果。
- 涉及：`internal/app/send.go:25-31`；控件 `internal/app/view.go:441-455`。

### 8. 固定 Y 轴范围输入非法时静默忽略（中）

- 现象：`ApplyChartSettings` 校验 `yMax > yMin` 失败时既不回退到自动缩放，也不提示，仍然 `SetAutoScale(false)`，继续用上一次的固定范围（初始 -1..1）。
- 实测：YMin=100、YMax=0 → `AutoScale=false, FixedRange=(-1,1), StatusMessage=""`。
- 影响：用户以为轴范围已生效，实际波形被压在 -1..1 之外不可见。
- 涉及：`internal/app/chart_actions.go:52-58`。

### 9. 空输入发送静默成功（中低）

- 现象：`Send()` 在 `len(input)==0` 时直接 `return nil`，不写端口也不报错；因此“只发一个换行”（常见于协议握手中）无法实现。
- 实测：空输入 + LF → `error=nil`，写入为空串。
- 涉及：`internal/app/send.go:17-20`。

### 10. “数据格式 (CSV/JSON)”是死控件（中低）

- 现象：`ChartFormat` 只在初始化、配置导出和下拉框本身出现，解析路径从不读取它；解码器始终自动识别 JSON/CSV。
- 实测：格式=CSV 时输入 JSON 行仍解析出 1 个样本；格式=JSON 时输入 CSV 行仍解析出样本。
- 影响：设置项误导用户，属于“看似可配、实际无效”。
- 涉及：`internal/app/view.go:738`；`internal/app/app.go:119,196`。

### 11. 图表“暂停/继续”按钮 `SetLive` 参数写反（低）

- 现象：`m.Chart.SetLive(m.ChartPaused && m.Chart.Samples() > 0)`，暂停时把 live 设为 true，继续时设为 false，与 `SetLive` 文档语义相反。
- 实测：暂停后 `Chart.Live()=true`；继续后 `Chart.Live()=false`。继续后要等下一次 `Push` 才会重新请求帧，设备静默时图表不再刷新。
- 涉及：`internal/app/view.go:703-709`。

### 12. 清空自定义通道名无法恢复默认名（低）

- 现象：`ApplyChartSettings` 仅在名称非空时 `SetName`，清空输入框后旧名字保留，无法回到 `CH1`。
- 实测：设“温度”后再清空并应用 → `CH1.Name="温度"`。
- 涉及：`internal/app/chart_actions.go:92-96`。

### 13. 表头/表单用“选择值”而非“实际连接值”（低）

- 现象：表头 `已连接 (%s @ %s)` 用 `m.SelectedPort` 与 `m.SelectedBaud` 渲染，而不是 `Session.Settings()`；`SelectedBaud=="自定义"` 时直接显示“@ 自定义”。
- 实测：实际连接 `BaudRate=115200`，但表头按 `SelectedBaud="自定义"` 输出；连接中刷新端口后，会话仍连 COM1 而 `SelectedPort` 被改成 COM2。
- 涉及：`internal/app/view.go:109,112`；`internal/app/connection.go:34-41`。

### 14. 发送失败仍写入发送历史（低）

- 现象：`addHistory(input)` 在校验之前执行，非法 HEX 也会进入历史，用户会在历史里反复选中一个永远失败的输入。
- 实测：发送 `"ZZ"` 失败后 `SendHistory[0]="ZZ"`。
- 涉及：`internal/app/send.go:22-23`。

### 15. 真实端口枚举错误被吞掉（低）

- 现象：`AppBackend.Ports` 对 `ab.real.Ports()` 的错误只判断不返回，始终 `nil`；配合缺陷 1（`RefreshPorts` 的错误写进没人读的 `LastError`），枚举失败完全静默，只剩虚拟设备。
- 涉及：`internal/serial/virtual.go:276-281`；`internal/app/connection.go:14-18`。

### 16. 验收文档数字过期（文档）

- `docs/acceptance-full.md:87` 写“**138 test functions**，0 failures, 0 skips”，实测 `go test -list` 为 **326** 个 Test 函数（app 163 / serial 98 / uikit 58 / recording 7）。文档结论仍成立（全部通过），但统计口径需要更新。

## 四、已通过项（正向验证）

| 检查 | 结果 | 证据 |
|---|---|---|
| `go build ./...` | 通过 | 无输出、退出码 0 |
| `go vet ./...` | 通过 | 无输出 |
| `gofmt -l .` | 通过 | 无输出 |
| `go test -count=1 ./...` | 4 个包全 ok | app 2.635s / recording 0.204s / serial 1.258s / uikit 1.268s |
| 测试明细 | 500 PASS / 0 SKIP / 0 FAIL | `go test -v` 日志计数 |
| 覆盖率 | app 86.0% / recording 75.8% / serial 85.6% / uikit 92.1% | `go test -coverprofile` |
| 频谱标定 | 幅度 1.000000、RMS 0.707107、ΣPSD·Δf 0.500000 | Hann/256 点/256 Hz/32 Hz 正弦，全部命中期望值 |
| CSV 解码、HEX 编解码、分包、环形缓冲、录制回放 | 由测试覆盖并通过 | 单元测试清单 |

## 五、未验证项与阻塞

| 项 | 状态 | 原因 / 影响面 |
|---|---|---|
| `go test -race -count=1 ./...` | **阻塞** | 本机 `go: -race requires cgo`；`CGO_ENABLED=0` 与 `-race` 互斥，未取得竞态结论。并发路径（Session 状态机、录制队列、Updater）当前只有逻辑审查，没有竞态证据。 |
| 真实串口硬件 | 未验证 | 无可用串口硬件；本次全部通过 `MockBackend` 与逻辑审查覆盖，`docs/hardware-verification-checklist.md` 的条目未执行 |
| GUI 交互 | 未验证 | 未启动窗口手工点击；缺陷 2/11/13 的“按钮行为”按 `Model` 调用与代码路径确认，渲染层未做像素级核对 |
| 录制在高速率下停止 | 未验证 | `RecordingStop` 对 `rxPending>0` 会直接判失败（`internal/app/recording.go:192-199`），真实 UI 回调排队时是否频繁触发未实测 |
| 导出/导入的文件对话框 | 未验证 | 代码中不存在 `Dialog`/剪贴板调用（全局检索为空），因此判定为“无入口”，而非“入口隐藏” |

## 六、复现要点（供开发自查，本次未改代码）

探针程序使用 `serial.NewMockBackend` + `app.New`，全部为公开 `Model` 方法调用，可直接复跑：

```go
mb := serial.NewMockBackend(serial.PortInfo{Name: "COM1"})
m := app.New(mb, func(fn func()) { fn() })   // 同步 Updater
m.SelectedPort, m.SelectedBaud = "COM1", "115200"
_ = m.Open()                                  // 等待 StateConnected
// 缺陷 3：m.ChartDelimiter="自定义"; m.CustomDelimiter="|"; m.ApplyChartSettings(); m.HandleRX([]byte("1|2\r\n"))
// 缺陷 5：m.TimedSendIntervalMs=5; m.SetTimedSend(true); 统计 mb.LastPort().Written() 数量
// 缺陷 7：m.SendFormat="HEX"; m.SendInput="41 42"; m.SendNewline="CRLF"; _ = m.Send(); 检查 WrittenString()
```

上述探针的原始输出与报告中“实测”各行一致；`_probe/` 目录在取数后已删除，工作树恢复为干净状态（仅本报告新增）。

## 七、建议的处理顺序（不含代码修改）

1. 先把“错误可见性”打通（缺陷 1、6、8、15）：统一的 `LastError → StatusMessage` 出口，一处渲染。
2. 再修“功能与宣称不符”（缺陷 2、3、4、5、7、10）：导出落盘 + 导入入口、分隔符单一来源、配置字段补全、定时间隔夹取到 10 ms、HEX 换行、删除或实现数据格式。
3. 最后处理体验与显示（缺陷 9、11、12、13、14）与文档统计（缺陷 16）。

## 八、回读核对

- 本文件写入后已从同一路径重新读取：标题、16 行缺陷表、4 个包的测试结论、阻塞项均存在且与一次执行输出一致。
- 报告内所有 `file:line` 引用在写报告时逐条 `grep -n` 复核（commit `3f70284`，行号以该提交为准）。
