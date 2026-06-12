@echo off
chcp 65001 >nul
title 串口助手

cd /d "%~dp0"

echo [串口助手] 正在同步依赖...
echo.

uv sync
if errorlevel 1 (
    echo.
    echo [错误] 依赖同步失败
    pause
    exit /b 1
)

echo.
echo [串口助手] 服务地址: http://localhost:8001
echo [串口助手] 按 Ctrl+C 停止服务
echo.

uv run python -m serial_assistant

if errorlevel 1 (
    echo.
    echo [错误] 启动失败
    pause
)
