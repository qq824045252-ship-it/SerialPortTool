@echo off
chcp 65001 >nul

echo [串口助手] 正在查找并停止服务...

for /f "tokens=2 delims=," %%a in ('tasklist /fi "WINDOWTITLE eq 串口助手" /fo csv /nh 2^>nul') do (
    echo [串口助手] 终止进程 PID: %%a
    taskkill /PID %%a /F >nul 2>&1
    echo [串口助手] 已停止
    goto :done
)

for /f "tokens=2 delims=," %%a in ('tasklist /fi "IMAGENAME eq python.exe" /fo csv /nh 2^>nul') do (
    wmic process where "ProcessId=%%a" get CommandLine /value 2>nul | findstr "serial_assistant" >nul
    if not errorlevel 1 (
        echo [串口助手] 终止进程 PID: %%a
        taskkill /PID %%a /F >nul 2>&1
        echo [串口助手] 已停止
        goto :done
    )
)

echo [串口助手] 未找到运行中的服务

:done
timeout /t 1 >nul
