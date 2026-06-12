#!/bin/bash
set -e

echo "[串口助手] 正在启动..."
echo ""

if [ ! -d ".venv" ]; then
    echo "[串口助手] 虚拟环境不存在，正在创建..."
    uv venv
    echo "[串口助手] 正在安装依赖..."
    uv sync
fi

echo "[串口助手] 服务地址: http://localhost:8001"
echo "[串口助手] 按 Ctrl+C 停止服务"
echo ""

exec uv run serial-assistant
