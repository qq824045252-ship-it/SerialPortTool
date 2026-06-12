"""Serial port manager with asyncio support for non-blocking I/O."""

import asyncio
import threading
import time
from dataclasses import dataclass, field
from typing import Callable, Optional

import serial
import serial.tools.list_ports

from .virtual_port import VirtualPort, VirtualPortConfig


@dataclass
class SerialConfig:
    """Serial port configuration."""

    port: str
    baudrate: int = 9600
    bytesize: int = 8
    parity: str = "N"
    stopbits: int = 1
    flowcontrol: str = "None"
    timeout: float = 0.1


@dataclass
class PortInfo:
    """Serial port information."""

    port: str
    description: str
    hwid: str
    vid: Optional[int] = None
    pid: Optional[int] = None

    def __post_init__(self):
        """Parse VID/PID from hwid."""
        try:
            if "VID:" in self.hwid:
                vid_start = self.hwid.find("VID:") + 4
                vid_end = self.hwid.find("PID:", vid_start)
                if vid_end > 0:
                    self.vid = int(self.hwid[vid_start:vid_end].strip("= "), 16)
                pid_start = self.hwid.find("PID:", vid_start) + 4
                pid_end = self.hwid.find(" ", pid_start)
                if pid_end > 0:
                    self.pid = int(self.hwid[pid_start:pid_end].strip("= "), 16)
                else:
                    self.pid = int(self.hwid[pid_start:].strip("= "), 16)
        except (ValueError, IndexError):
            pass


@dataclass
class SerialStats:
    """Serial communication statistics."""

    tx_bytes: int = 0
    rx_bytes: int = 0
    tx_count: int = 0
    rx_count: int = 0
    start_time: Optional[float] = None

    def reset(self):
        """Reset statistics."""
        self.tx_bytes = 0
        self.rx_bytes = 0
        self.tx_count = 0
        self.rx_count = 0
        self.start_time = time.time()


class SerialManager:
    """Manages serial port operations with asyncio support."""

    def __init__(self):
        self._serial: Optional[serial.Serial] = None
        self._virtual_port: Optional[VirtualPort] = None
        self._config: Optional[SerialConfig] = None
        self._stats = SerialStats()
        self._read_thread: Optional[threading.Thread] = None
        self._stop_event = threading.Event()
        self._data_queue: asyncio.Queue = asyncio.Queue()
        self._status_callback: Optional[Callable[[str, str], None]] = None
        self._data_callback: Optional[Callable[[bytes], None]] = None
        self._lock = threading.Lock()
        self._connected = False
        self._is_virtual = False

    def set_callbacks(
        self,
        status_callback: Optional[Callable[[str, str], None]] = None,
        data_callback: Optional[Callable[[bytes], None]] = None,
    ):
        """Set callback functions for status and data events."""
        self._status_callback = status_callback
        self._data_callback = data_callback

    @staticmethod
    def list_ports() -> list[PortInfo]:
        """List available serial ports including virtual port."""
        ports = []

        # Add virtual IoT device port first
        ports.append(
            PortInfo(
                port="VIRTUAL_IOT",
                description="虚拟物联网设备 (温湿度传感器)",
                hwid="VIRTUAL:VID=0000:PID=0001",
                vid=0,
                pid=1,
            )
        )

        # Add real serial ports
        for port in serial.tools.list_ports.comports():
            ports.append(
                PortInfo(
                    port=port.device,
                    description=port.description or "Unknown",
                    hwid=port.hwid or "",
                )
            )
        return ports

    def is_connected(self) -> bool:
        """Check if serial port is connected."""
        if self._is_virtual and self._virtual_port:
            return self._connected and self._virtual_port.is_open
        return self._connected and self._serial is not None and self._serial.is_open

    def get_stats(self) -> SerialStats:
        """Get current statistics."""
        # If connected to virtual port, get its stats
        if self._is_virtual and self._virtual_port:
            virtual_stats = self._virtual_port.get_stats()
            # Update our stats from virtual port
            # Note: virtual port "tx" = device sending = user receiving (rx)
            #       virtual port "rx" = device receiving = user sending (tx)
            with self._lock:
                self._stats.rx_bytes = virtual_stats.get("tx_bytes", 0)
                self._stats.tx_bytes = virtual_stats.get("rx_bytes", 0)
                self._stats.rx_count = virtual_stats.get("tx_count", 0)
                self._stats.tx_count = virtual_stats.get("rx_count", 0)
        return self._stats

    def reset_stats(self):
        """Reset statistics."""
        self._stats.reset()
        if self._is_virtual and self._virtual_port:
            self._virtual_port.reset_stats()

    def _get_parity(self, parity: str) -> str:
        """Convert parity string to serial parity constant."""
        parity_map = {
            "N": serial.PARITY_NONE,
            "E": serial.PARITY_EVEN,
            "O": serial.PARITY_ODD,
            "M": serial.PARITY_MARK,
            "S": serial.PARITY_SPACE,
        }
        return parity_map.get(parity.upper(), serial.PARITY_NONE)

    def _get_stopbits(self, stopbits: int) -> float:
        """Convert stopbits to serial stopbits constant."""
        stopbits_map = {
            1: serial.STOPBITS_ONE,
            1.5: serial.STOPBITS_ONE_POINT_FIVE,
            2: serial.STOPBITS_TWO,
        }
        return stopbits_map.get(stopbits, serial.STOPBITS_ONE)

    def _get_bytesize(self, bytesize: int):
        """Convert bytesize to serial bytesize constant."""
        bytesize_map = {
            5: serial.FIVEBITS,
            6: serial.SIXBITS,
            7: serial.SEVENBITS,
            8: serial.EIGHTBITS,
        }
        return bytesize_map.get(bytesize, serial.EIGHTBITS)

    def _get_flowcontrol(self, flowcontrol: str) -> tuple[bool, bool]:
        """Get RTS/CTS and XON/XOFF settings from flow control string."""
        flow = flowcontrol.lower()
        rtscts = flow in ["rts/cts", "hardware"]
        xonxoff = flow in ["xon/xoff", "software"]
        return rtscts, xonxoff

    def connect(self, config: SerialConfig) -> tuple[bool, str]:
        """Connect to serial port."""
        try:
            # Check if already connected
            if self._connected:
                return False, "Already connected to a port"

            # Check if it's virtual port
            if config.port == "VIRTUAL_IOT":
                return self._connect_virtual(config)

            # Connect to real serial port
            return self._connect_real(config)

        except serial.SerialException as e:
            error_msg = str(e)
            if "Permission denied" in error_msg:
                return False, f"Permission denied: {config.port} may be in use"
            elif "No such file" in error_msg:
                return False, f"Port not found: {config.port}"
            else:
                return False, f"Serial error: {error_msg}"
        except Exception as e:
            return False, f"Error: {str(e)}"

    def _connect_virtual(self, config: SerialConfig) -> tuple[bool, str]:
        """Connect to virtual IoT device port."""
        try:
            self._virtual_port = VirtualPort()
            self._virtual_port.set_callbacks(self._status_callback, self._data_callback)

            virtual_config = VirtualPortConfig(
                port=config.port,
                baudrate=config.baudrate,
                interval_us=1000.0,  # 1ms interval
                channel_count=20,
                value_min=0.0,
                value_max=100.0,
            )

            success, message = self._virtual_port.connect(virtual_config)
            if success:
                self._config = config
                self._connected = True
                self._is_virtual = True
                self._stats.reset()
                # Trigger status callback directly (we're in main thread here)
                if self._status_callback:
                    self._status_callback("connected", f"Connected to {config.port}")
                return True, message
            else:
                self._virtual_port = None
                return False, message

        except Exception as e:
            self._virtual_port = None
            return False, f"Virtual port error: {str(e)}"

    def _connect_real(self, config: SerialConfig) -> tuple[bool, str]:
        """Connect to real serial port."""
        try:
            if self._serial is not None and self._serial.is_open:
                return False, "Already connected to a port"

            rtscts, xonxoff = self._get_flowcontrol(config.flowcontrol)

            self._serial = serial.Serial(
                port=config.port,
                baudrate=config.baudrate,
                bytesize=self._get_bytesize(config.bytesize),
                parity=self._get_parity(config.parity),
                stopbits=self._get_stopbits(config.stopbits),
                timeout=config.timeout,
                rtscts=rtscts,
                xonxoff=xonxoff,
            )

            self._config = config
            self._connected = True
            self._is_virtual = False
            self._stop_event.clear()
            self._stats.reset()

            # Start read thread
            self._read_thread = threading.Thread(target=self._read_loop, daemon=True)
            self._read_thread.start()

            if self._status_callback:
                self._status_callback("connected", f"Connected to {config.port}")

            return True, "Connected successfully"

        except serial.SerialException as e:
            error_msg = str(e)
            if "Permission denied" in error_msg:
                return False, f"Permission denied: {config.port} may be in use"
            elif "No such file" in error_msg:
                return False, f"Port not found: {config.port}"
            else:
                return False, f"Serial error: {error_msg}"
        except Exception as e:
            return False, f"Error: {str(e)}"

    def disconnect(self) -> tuple[bool, str]:
        """Disconnect from serial port."""
        try:
            self._connected = False
            self._stop_event.set()

            if self._is_virtual and self._virtual_port:
                success, message = self._virtual_port.disconnect()
                self._virtual_port = None
                self._is_virtual = False
                return success, message

            if self._read_thread and self._read_thread.is_alive():
                self._read_thread.join(timeout=1.0)

            if self._serial and self._serial.is_open:
                self._serial.close()

            self._serial = None
            self._read_thread = None

            if self._status_callback:
                self._status_callback("disconnected", "Disconnected from port")

            return True, "Disconnected successfully"
        except Exception as e:
            return False, f"Error disconnecting: {str(e)}"

    def _read_loop(self):
        """Background thread for reading serial data."""
        buffer = b""
        while not self._stop_event.is_set() and self._serial and self._serial.is_open:
            try:
                data = self._serial.read(1024)
                if not data:
                    continue

                with self._lock:
                    self._stats.rx_bytes += len(data)

                buffer += data

                # Parse complete lines from buffer
                while True:
                    # Find the earliest line ending (\n or \r)
                    newline_pos = buffer.find(b"\n")
                    cr_pos = buffer.find(b"\r")

                    if newline_pos == -1 and cr_pos == -1:
                        break

                    if newline_pos == -1:
                        pos = cr_pos
                    elif cr_pos == -1:
                        pos = newline_pos
                    else:
                        pos = min(newline_pos, cr_pos)

                    line = buffer[:pos]
                    buffer = buffer[pos + 1 :]

                    # Skip any consecutive \r or \n
                    while buffer.startswith(b"\r") or buffer.startswith(b"\n"):
                        buffer = buffer[1:]

                    with self._lock:
                        self._stats.rx_count += 1

                    if self._data_callback:
                        self._data_callback(line)

                    # Put data in queue for async consumers
                    try:
                        asyncio.run_coroutine_threadsafe(
                            self._data_queue.put(line),
                            asyncio.get_event_loop(),
                        )
                    except RuntimeError:
                        pass

                # Safety flush: prevent unbounded buffer growth if no newlines
                if len(buffer) > 4096:
                    line = buffer
                    buffer = b""
                    # Strip trailing \r for \r\n compatibility
                    if line.endswith(b"\r"):
                        line = line[:-1]
                    with self._lock:
                        self._stats.rx_count += 1
                    if self._data_callback:
                        self._data_callback(line)
                    try:
                        asyncio.run_coroutine_threadsafe(
                            self._data_queue.put(line),
                            asyncio.get_event_loop(),
                        )
                    except RuntimeError:
                        pass

            except serial.SerialException as e:
                if not self._stop_event.is_set():
                    if self._status_callback:
                        self._status_callback("error", f"Serial read error: {str(e)}")
                    self._connected = False
                break
            except Exception:
                if not self._stop_event.is_set():
                    break

        # Connection lost
        if self._connected and self._status_callback:
            self._status_callback("disconnected", "Connection lost (device removed)")
        self._connected = False

    def send(self, data: bytes) -> tuple[bool, str]:
        """Send data to serial port."""
        try:
            # Handle virtual port
            if self._is_virtual and self._virtual_port:
                bytes_written = self._virtual_port.write(data)
                with self._lock:
                    self._stats.tx_bytes += bytes_written
                    self._stats.tx_count += 1
                return True, f"Sent {bytes_written} bytes to virtual port"

            # Handle real serial port
            if not self._serial or not self._serial.is_open:
                return False, "Not connected to serial port"

            bytes_written = self._serial.write(data)
            self._serial.flush()

            with self._lock:
                self._stats.tx_bytes += bytes_written
                self._stats.tx_count += 1

            return True, f"Sent {bytes_written} bytes"
        except serial.SerialException as e:
            return False, f"Serial write error: {str(e)}"
        except Exception as e:
            return False, f"Error: {str(e)}"

    async def get_data(self) -> bytes:
        """Get data from queue (async)."""
        return await self._data_queue.get()

    def get_config(self) -> Optional[SerialConfig]:
        """Get current configuration."""
        return self._config
