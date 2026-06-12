# AGENTS.md

## Commands
- Install deps: `uv sync`
- Run app: `uv run serial-assistant` or `uv run python -m serial_assistant`
- Lint: `uv run ruff check`
- Format: `uv run ruff format`
- Test: `uv run pytest` (no test files exist yet)

## Gotchas
- Default port is **8001** (not 8000; README is wrong)
- Ruff uses **double quotes** (differs from Python default single quotes)
- `ruff check` is the lint/formatter only — no type checker is configured (README mislabels it)
- `package.json` is empty and unused; ignore `node_modules`

## Architecture
- Single FastAPI app at `src/serial_assistant/main.py:main`, served by uvicorn
- Frontend: `src/serial_assistant/static/index.html` — single HTML file, vanilla JS, no build tools
- Serial I/O: `serial_manager.py` runs blocking pyserial calls in a background thread, feeds data to asyncio via `asyncio.Queue`
- `uv.lock` pins all dependency versions
