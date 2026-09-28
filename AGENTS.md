# AGENTS.md

## Commands
- Install deps: `uv sync`
- Run app: `uv run serial-assistant` or `uv run python -m serial_assistant`
- Build standalone exe: `build_standalone.cmd` (or `uv run pyinstaller --noconfirm --clean --onefile --console --name SerialAssistant --version-file build/version_info.txt --add-data "src/serial_assistant/static;serial_assistant/static" --hidden-import serial.tools.list_ports --hidden-import serial.tools.list_ports_windows --hidden-import uvicorn.logging --hidden-import uvicorn.loops --hidden-import uvicorn.loops.auto --hidden-import uvicorn.protocols.http.auto --hidden-import uvicorn.protocols.websockets.auto --hidden-import uvicorn.lifespan.on standalone.py`)
- Lint: `uv run ruff check`
- Format: `uv run ruff format`
- Test: `uv run pytest` (no test files exist yet)

## Gotchas
- Default port is **8001** (not 8000; README is wrong)
- Ruff uses **double quotes** (differs from Python default single quotes)
- `ruff check` is the lint/formatter only — no type checker is configured (README mislabels it)
- `package.json` is empty and unused; ignore `node_modules`
- **Exe build**: entry point is `standalone.py` (passes app object to uvicorn directly; string import `"serial_assistant.main:app"` fails in frozen PyInstaller apps). `dist/SerialAssistant.exe` auto-opens browser at http://localhost:8001 unless `--no-browser`; accepts `--host`/`--port`. Smoke test: `uv run build/ws_smoke_test.py` while exe is running.

## Architecture
- Single FastAPI app at `src/serial_assistant/main.py:main`, served by uvicorn
- Frontend: `src/serial_assistant/static/index.html` — single HTML file, vanilla JS, no build tools
- Serial I/O: `serial_manager.py` runs blocking pyserial calls in a background thread, feeds data to asyncio via `asyncio.Queue`
- `uv.lock` pins all dependency versions
- Packaging: PyInstaller (dev dep) bundles the app into onefile exe; static files are added as data (`serial_assistant/static`), uvicorn submodules passed as hidden imports
