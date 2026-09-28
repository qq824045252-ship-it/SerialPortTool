@echo off
chcp 65001 >nul
title 构建串口助手独立应用
cd /d "%~dp0"

echo [构建] 同步依赖...
uv sync
if errorlevel 1 (
    echo [错误] 依赖同步失败
    pause
    exit /b 1
)

echo.
echo [构建] 使用 PyInstaller 打包独立 EXE...
echo.

uv run pyinstaller --noconfirm --clean ^
    --onefile --console ^
    --name SerialAssistant ^
    --version-file build\version_info.txt ^
    --add-data "src\serial_assistant\static;serial_assistant\static" ^
    --hidden-import serial.tools.list_ports ^
    --hidden-import serial.tools.list_ports_windows ^
    --hidden-import uvicorn.logging ^
    --hidden-import uvicorn.loops ^
    --hidden-import uvicorn.loops.auto ^
    --hidden-import uvicorn.protocols.http.auto ^
    --hidden-import uvicorn.protocols.websockets.auto ^
    --hidden-import uvicorn.lifespan.on ^
    standalone.py

if errorlevel 1 (
    echo.
    echo [错误] 打包失败
    pause
    exit /b 1
)

echo.
echo [构建] 完成: dist\SerialAssistant.exe
echo [构建] 直接双击运行，自动打开浏览器 http://localhost:8001
echo.
pause
