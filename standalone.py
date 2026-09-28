"""Standalone application entry point (used for PyInstaller build).

Starts the Serial Assistant web server and auto-opens the browser.
Passes the FastAPI app object directly to uvicorn so it works in a frozen
PyInstaller bundle (no importlib string import needed).

Usage:
    standalone.py [--host HOST] [--port PORT] [--no-browser]
"""

import argparse
import threading
import time
import webbrowser


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="串口助手 Serial Assistant")
    parser.add_argument("--host", default="0.0.0.0", help="监听地址 (默认 0.0.0.0)")
    parser.add_argument("--port", type=int, default=8001, help="监听端口 (默认 8001)")
    parser.add_argument(
        "--no-browser", action="store_true", help="启动后不自动打开浏览器"
    )
    return parser.parse_args()


def main() -> None:
    args = parse_args()

    import uvicorn
    from serial_assistant.main import app

    if not args.no_browser:
        def _open_browser() -> None:
            time.sleep(1.5)
            webbrowser.open(f"http://localhost:{args.port}")

        threading.Thread(target=_open_browser, daemon=True).start()

    uvicorn.run(app, host=args.host, port=args.port, log_level="info")


if __name__ == "__main__":
    main()
