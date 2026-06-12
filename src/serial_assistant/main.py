"""FastAPI server for serial assistant with WebSocket support."""

import asyncio
import json
import os
import time
from contextlib import asynccontextmanager
from typing import Optional

from fastapi import FastAPI, WebSocket, WebSocketDisconnect, HTTPException
from fastapi.staticfiles import StaticFiles
from pydantic import BaseModel

from .serial_manager import SerialConfig, SerialManager

# Global serial manager instance
serial_manager = SerialManager()

# Active WebSocket connections
active_connections: set[WebSocket] = set()

# Send history
send_history: list[dict] = []
MAX_HISTORY = 20

# Main event loop reference for thread-safe callbacks
main_event_loop: Optional[asyncio.AbstractEventLoop] = None


class PortConfig(BaseModel):
    """Port configuration model."""
    port: str
    baudrate: int = 9600
    bytesize: int = 8
    parity: str = "N"
    stopbits: int = 1
    flowcontrol: str = "None"


class SendData(BaseModel):
    """Send data model."""
    data: str
    mode: str = "ascii"  # "ascii" or "hex"
    add_newline: bool = False


class AutoSendConfig(BaseModel):
    """Auto-send configuration."""
    enabled: bool
    data: str = ""
    mode: str = "ascii"
    add_newline: bool = False
    interval: int = 1000  # milliseconds


# Auto-send state
auto_send_task: Optional[asyncio.Task] = None
auto_send_config: AutoSendConfig = AutoSendConfig(enabled=False)


def get_timestamp() -> str:
    """Get current timestamp string."""
    now = time.time()
    milliseconds = int((now % 1) * 1000)
    return time.strftime("%H:%M:%S", time.localtime(now)) + f".{milliseconds:03d}"


def format_bytes_as_hex(data: bytes) -> str:
    """Format bytes as hex string."""
    return " ".join(f"{b:02X}" for b in data)


def hex_string_to_bytes(hex_str: str) -> bytes:
    """Convert hex string to bytes."""
    # Remove spaces and non-hex characters
    hex_str = "".join(c for c in hex_str if c.isdigit() or c.lower() in "abcdef")
    if len(hex_str) % 2 != 0:
        hex_str = hex_str[:-1] + "0" + hex_str[-1:]
    return bytes.fromhex(hex_str)


def add_to_history(data: str, mode: str, add_newline: bool):
    """Add send data to history."""
    global send_history
    entry = {
        "data": data,
        "mode": mode,
        "add_newline": add_newline,
        "timestamp": get_timestamp(),
    }
    # Remove duplicates at the beginning
    send_history = [h for h in send_history if not (
        h["data"] == data and h["mode"] == mode and h["add_newline"] == add_newline
    )]
    send_history.insert(0, entry)
    send_history = send_history[:MAX_HISTORY]


def status_callback(status: str, message: str):
    """Callback for serial status changes."""
    if main_event_loop and main_event_loop.is_running():
        asyncio.run_coroutine_threadsafe(
            broadcast_message({
                "type": "status",
                "status": status,
                "message": message,
                "timestamp": get_timestamp(),
            }),
            main_event_loop,
        )


def data_callback(data: bytes):
    """Callback for received serial data."""
    try:
        # Use the stored main event loop for thread-safe execution
        if main_event_loop and main_event_loop.is_running():
            stats = serial_manager.get_stats()
            asyncio.run_coroutine_threadsafe(
                broadcast_message({
                    "type": "data",
                    "direction": "rx",
                    "ascii": data.decode("utf-8", errors="replace"),
                    "hex": format_bytes_as_hex(data),
                    "timestamp": get_timestamp(),
                    "bytes": len(data),
                    "stats": {
                        "tx_bytes": stats.tx_bytes,
                        "rx_bytes": stats.rx_bytes,
                        "tx_count": stats.tx_count,
                        "rx_count": stats.rx_count,
                    },
                }),
                main_event_loop
            )
    except Exception as e:
        print(f"Data callback error: {e}")


async def broadcast_message(message: dict):
    """Broadcast message to all connected WebSockets."""
    disconnected = set()
    for ws in active_connections:
        try:
            await ws.send_json(message)
        except Exception:
            disconnected.add(ws)

    # Remove disconnected clients
    for ws in disconnected:
        active_connections.discard(ws)


async def auto_send_loop():
    """Background task for auto-sending data."""
    global auto_send_config
    while auto_send_config.enabled:
        if serial_manager.is_connected():
            try:
                if auto_send_config.mode == "hex":
                    data = hex_string_to_bytes(auto_send_config.data)
                else:
                    data = auto_send_config.data.encode("utf-8")

                if auto_send_config.add_newline:
                    data += b"\r\n"

                success, msg = serial_manager.send(data)
                if success:
                    stats = serial_manager.get_stats()
                    await broadcast_message({
                        "type": "data",
                        "direction": "tx",
                        "ascii": auto_send_config.data,
                        "hex": format_bytes_as_hex(data),
                        "timestamp": get_timestamp(),
                        "bytes": len(data),
                        "stats": {
                            "tx_bytes": stats.tx_bytes,
                            "rx_bytes": stats.rx_bytes,
                            "tx_count": stats.tx_count,
                            "rx_count": stats.rx_count,
                        },
                    })
            except Exception as e:
                await broadcast_message({
                    "type": "error",
                    "message": f"Auto-send error: {str(e)}",
                    "timestamp": get_timestamp(),
                })

        await asyncio.sleep(auto_send_config.interval / 1000.0)


@asynccontextmanager
async def lifespan(app: FastAPI):
    """Application lifespan manager."""
    global main_event_loop
    # Startup
    main_event_loop = asyncio.get_event_loop()
    serial_manager.set_callbacks(status_callback, data_callback)
    yield
    # Shutdown
    serial_manager.disconnect()


app = FastAPI(
    title="Serial Assistant",
    description="Cross-platform serial assistant with WebSocket real-time communication",
    version="0.1.0",
    lifespan=lifespan,
)

# Get static directory path
static_dir = os.path.join(os.path.dirname(__file__), "static")
if os.path.exists(static_dir):
    app.mount("/static", StaticFiles(directory=static_dir), name="static")


@app.get("/")
async def root():
    """Serve the main HTML file."""
    index_path = os.path.join(static_dir, "index.html")
    if os.path.exists(index_path):
        with open(index_path, "r", encoding="utf-8") as f:
            from fastapi.responses import HTMLResponse
            return HTMLResponse(content=f.read())
    raise HTTPException(status_code=404, detail="index.html not found")


@app.get("/api/ports")
async def list_ports():
    """List available serial ports."""
    ports = SerialManager.list_ports()
    return {
        "ports": [
            {
                "port": p.port,
                "description": p.description,
                "hwid": p.hwid,
                "vid": p.vid,
                "pid": p.pid,
            }
            for p in ports
        ]
    }


@app.post("/api/connect")
async def connect_port(config: PortConfig):
    """Connect to serial port."""
    serial_config = SerialConfig(
        port=config.port,
        baudrate=config.baudrate,
        bytesize=config.bytesize,
        parity=config.parity,
        stopbits=config.stopbits,
        flowcontrol=config.flowcontrol,
    )

    success, message = serial_manager.connect(serial_config)
    if not success:
        raise HTTPException(status_code=400, detail=message)

    return {
        "success": True,
        "message": message,
        "config": {
            "port": config.port,
            "baudrate": config.baudrate,
            "bytesize": config.bytesize,
            "parity": config.parity,
            "stopbits": config.stopbits,
            "flowcontrol": config.flowcontrol,
        },
    }


@app.post("/api/disconnect")
async def disconnect_port():
    """Disconnect from serial port."""
    success, message = serial_manager.disconnect()
    return {"success": success, "message": message}


@app.get("/api/status")
async def get_status():
    """Get serial connection status."""
    config = serial_manager.get_config()
    stats = serial_manager.get_stats()
    return {
        "connected": serial_manager.is_connected(),
        "config": {
            "port": config.port if config else None,
            "baudrate": config.baudrate if config else None,
        } if config else None,
        "stats": {
            "tx_bytes": stats.tx_bytes,
            "rx_bytes": stats.rx_bytes,
            "tx_count": stats.tx_count,
            "rx_count": stats.rx_count,
        },
    }


@app.post("/api/send")
async def send_data(data: SendData):
    """Send data to serial port."""
    if not serial_manager.is_connected():
        raise HTTPException(status_code=400, detail="Not connected to serial port")

    try:
        if data.mode == "hex":
            send_bytes = hex_string_to_bytes(data.data)
        else:
            send_bytes = data.data.encode("utf-8")

        if data.add_newline:
            send_bytes += b"\r\n"

        success, message = serial_manager.send(send_bytes)
        if not success:
            raise HTTPException(status_code=400, detail=message)

        # Add to history
        add_to_history(data.data, data.mode, data.add_newline)

        # Get updated stats
        stats = serial_manager.get_stats()

        # Broadcast to all clients
        await broadcast_message({
            "type": "data",
            "direction": "tx",
            "ascii": data.data,
            "hex": format_bytes_as_hex(send_bytes),
            "timestamp": get_timestamp(),
            "bytes": len(send_bytes),
            "stats": {
                "tx_bytes": stats.tx_bytes,
                "rx_bytes": stats.rx_bytes,
                "tx_count": stats.tx_count,
                "rx_count": stats.rx_count,
            },
        })

        return {"success": True, "message": message}
    except Exception as e:
        raise HTTPException(status_code=400, detail=str(e))


@app.get("/api/history")
async def get_history():
    """Get send history."""
    return {"history": send_history}


@app.post("/api/clear-history")
async def clear_history():
    """Clear send history."""
    global send_history
    send_history = []
    return {"success": True}


@app.post("/api/reset-stats")
async def reset_stats():
    """Reset statistics."""
    serial_manager.reset_stats()
    return {"success": True}


@app.post("/api/auto-send")
async def set_auto_send(config: AutoSendConfig):
    """Configure auto-send."""
    global auto_send_task, auto_send_config

    # Stop existing auto-send
    if auto_send_task and not auto_send_task.done():
        auto_send_config.enabled = False
        auto_send_task.cancel()
        try:
            await auto_send_task
        except asyncio.CancelledError:
            pass

    auto_send_config = config

    if config.enabled:
        auto_send_task = asyncio.create_task(auto_send_loop())

    return {"success": True, "enabled": config.enabled}


@app.websocket("/ws")
async def websocket_endpoint(websocket: WebSocket):
    """WebSocket endpoint for real-time communication."""
    await websocket.accept()
    active_connections.add(websocket)

    try:
        # Send initial status
        config = serial_manager.get_config()
        stats = serial_manager.get_stats()
        await websocket.send_json({
            "type": "init",
            "connected": serial_manager.is_connected(),
            "config": {
                "port": config.port if config else None,
                "baudrate": config.baudrate if config else None,
            } if config else None,
            "stats": {
                "tx_bytes": stats.tx_bytes,
                "rx_bytes": stats.rx_bytes,
                "tx_count": stats.tx_count,
                "rx_count": stats.rx_count,
            },
            "history": send_history,
        })

        # Keep connection alive and handle client messages
        while True:
            try:
                message = await websocket.receive_text()
                data = json.loads(message)

                # Handle client commands
                if data.get("action") == "ping":
                    await websocket.send_json({"type": "pong"})
                elif data.get("action") == "get_status":
                    config = serial_manager.get_config()
                    stats = serial_manager.get_stats()
                    await websocket.send_json({
                        "type": "status_update",
                        "connected": serial_manager.is_connected(),
                        "stats": {
                            "tx_bytes": stats.tx_bytes,
                            "rx_bytes": stats.rx_bytes,
                            "tx_count": stats.tx_count,
                            "rx_count": stats.rx_count,
                        },
                    })

            except json.JSONDecodeError:
                await websocket.send_json({
                    "type": "error",
                    "message": "Invalid JSON",
                })
            except Exception as e:
                await websocket.send_json({
                    "type": "error",
                    "message": str(e),
                })

    except WebSocketDisconnect:
        pass
    except Exception as e:
        print(f"WebSocket error: {e}")
    finally:
        active_connections.discard(websocket)


def main():
    """Main entry point."""
    import uvicorn
    uvicorn.run(
        "serial_assistant.main:app",
        host="0.0.0.0",
        port=8001,
        reload=False,
        log_level="info",
    )


if __name__ == "__main__":
    main()
