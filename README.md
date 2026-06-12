# Serial Assistant - 串口调试助手

一个基于 **uv + Python + FastAPI + 原生 WebSocket** 构建的跨平台串口调试工具。

![Python](https://img.shields.io/badge/Python-3.10+-blue)
![FastAPI](https://img.shields.io/badge/FastAPI-0.104+-green)
![License](https://img.shields.io/badge/License-MIT-yellow)

## 功能特性

### 串口管理
- 自动扫描可用串口，显示名称、描述、VID/PID
- 支持配置波特率（9600-921600）、数据位、校验位、停止位、流控
- 实时同步串口状态（已连接/已断开/连接中）
- 串口异常断开自动检测并通知前端

### 数据收发
- **发送**: 支持 ASCII/Hex 模式切换，支持发送新行（\r\n），支持定时自动发送
- **接收**: 支持 ASCII/Hex 显示，自动滚动，支持暂停/继续接收
- **历史**: 保存最近 20 条发送记录，可快速重发

### 日志与显示
- 接收区带时间戳 `[HH:MM:SS.mmm]`
- 区分显示发送（蓝色）与接收（绿色）数据
- 一键清空接收区
- 显示收发字节统计（TX/RX bytes）

### 图表可视化
- 支持解析 CSV 格式数据（如 `value1,value2,value3`）
- 实时绘制成多系列折线图
- 使用 HTML5 Canvas 绘制，无需外部库

### 文件传输
- 支持选择文件通过串口发送
- 支持简单分包发送
- 显示发送进度条

### 配置管理
- 支持配置导出/导入（JSON 格式）

## 技术栈

- **包管理**: uv (使用 pyproject.toml)
- **后端**: Python 3.10+, FastAPI, pyserial, websockets
- **前端**: 纯 HTML + Vanilla JavaScript
- **架构**: 前后端通过 WebSocket 实时双向通信

## 快速开始

### 1. 安装 uv

```bash
curl -LsSf https://astral.sh/uv/install.sh | sh
# 或
pip install uv
```

### 2. 克隆并进入项目目录

```bash
cd serial-assistant
```

### 3. 安装依赖

```bash
uv sync
```

### 4. 启动应用

```bash
uv run python -m serial_assistant
```

### 5. 访问

打开浏览器访问: http://localhost:8000

## 项目结构

```
serial-assistant/
├── pyproject.toml
├── README.md
├── src/
│   └── serial_assistant/
│       ├── __init__.py
│       ├── main.py              # FastAPI 服务器 + WebSocket
│       ├── serial_manager.py    # 串口管理核心
│       └── static/
│           └── index.html       # 前端界面
```

## 使用说明

### 串口连接
1. 点击 **刷新串口** 按钮扫描可用串口
2. 选择要连接的串口
3. 配置波特率等参数
4. 点击 **连接** 按钮

### 数据发送
1. 在输入框中输入数据
2. 选择 ASCII 或 HEX 模式
3. 可选勾选 "添加换行"
4. 点击 **发送** 按钮或按 Enter 键

### 自动发送
1. 输入要发送的数据
2. 勾选 "自动发送" 并设置间隔时间
3. 点击 **启动** 按钮
4. 再次点击 **停止** 按钮停止自动发送

### 数据可视化
1. 切换到 **图表** 标签页
2. 串口接收到 CSV 格式数据（如 `23.5,45.2,67.8`）
3. 数据将自动实时绘制为折线图

### 文件传输
1. 切换到 **文件传输** 标签页
2. 拖拽或点击选择要发送的文件
3. 设置分包大小和间隔
4. 系统将自动分包发送

### 配置导出/导入
- 点击 **导出配置** 按钮保存当前设置
- 点击 **导入配置** 按钮加载已保存的设置

## API 端点

### REST API

| 方法 | 端点 | 说明 |
|------|------|------|
| GET | `/api/ports` | 列出可用串口 |
| POST | `/api/connect` | 连接串口 |
| POST | `/api/disconnect` | 断开串口 |
| GET | `/api/status` | 获取连接状态 |
| POST | `/api/send` | 发送数据 |
| GET | `/api/history` | 获取发送历史 |
| POST | `/api/clear-history` | 清空历史 |
| POST | `/api/reset-stats` | 重置统计 |
| POST | `/api/auto-send` | 配置自动发送 |

### WebSocket

- **端点**: `/ws`
- **消息类型**:
  - `init`: 初始化数据
  - `status`: 状态更新
  - `data`: 串口数据（发送/接收）
  - `error`: 错误信息

## 代码架构

### 后端架构

```
┌─────────────┐     ┌──────────────┐     ┌─────────────┐
│   FastAPI   │────▶│ SerialManager│────▶│   pyserial  │
│  WebSocket  │     │ (async+thread)│     │  (blocking) │
└─────────────┘     └──────────────┘     └─────────────┘
       │                     │
       │                     ▼
       │            ┌──────────────┐
       └────────────│ asyncio.Queue│
                    └──────────────┘
```

- 串口读写使用独立线程处理阻塞 I/O
- 通过 `asyncio.Queue` 实现线程与异步代码的数据传递
- WebSocket 连接使用集合管理，支持广播消息

### 前端架构

- 单页面应用，无构建工具依赖
- 原生 WebSocket API 实现实时通信
- 现代 CSS 布局（flex/grid）
- 暗色主题 UI 设计

## 注意事项

1. **权限问题**: Linux 系统下可能需要将用户加入 `dialout` 组:
   ```bash
   sudo usermod -a -G dialout $USER
   ```

2. **串口占用**: 如果串口被其他程序占用，连接会失败

3. **依赖安装**: 确保已安装 `uv` 包管理器

## 开发

### 运行开发服务器

```bash
uv run python -m serial_assistant
```

### 代码格式化

```bash
uv run ruff format
```

### 类型检查

```bash
uv run ruff check
```

## 许可证

MIT License
