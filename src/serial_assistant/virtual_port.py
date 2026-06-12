"""Virtual serial port simulating IoT device with temperature and humidity data."""

import asyncio
import random
import threading
import time
from dataclasses import dataclass
from typing import Callable, Optional


@dataclass
class VirtualPortConfig:
    """Virtual port configuration."""

    port: str = "VIRTUAL_IOT"
    baudrate: int = 9600
    interval_us: float = 1000.0  # 1ms default
    channel_count: int = 20  # 20 data channels
    value_min: float = 0.0
    value_max: float = 100.0


class VirtualPort:
    """Virtual serial port simulating IoT sensor device."""

    def __init__(self):
        self._config: Optional[VirtualPortConfig] = None
        self._connected = False
        self._stop_event = threading.Event()
        self._send_thread: Optional[threading.Thread] = None
        self._data_queue: asyncio.Queue = asyncio.Queue()
        self._status_callback: Optional[Callable[[str, str], None]] = None
        self._data_callback: Optional[Callable[[bytes], None]] = None
        self._lock = threading.Lock()
        self._rx_bytes = 0
        self._tx_bytes = 0
        self._rx_count = 0
        self._tx_count = 0

    def set_callbacks(
        self,
        status_callback: Optional[Callable[[str, str], None]] = None,
        data_callback: Optional[Callable[[bytes], None]] = None,
    ):
        """Set callback functions for status and data events."""
        self._status_callback = status_callback
        self._data_callback = data_callback

    @property
    def is_open(self) -> bool:
        """Check if virtual port is open."""
        return self._connected

    def connect(self, config: VirtualPortConfig) -> tuple[bool, str]:
        """Connect to virtual port."""
        try:
            if self._connected:
                return False, "Already connected to virtual port"

            self._config = config
            self._connected = True
            self._stop_event.clear()

            # Start data generation thread
            self._send_thread = threading.Thread(target=self._data_loop, daemon=True)
            self._send_thread.start()

            if self._status_callback:
                self._status_callback("connected", f"Connected to {config.port}")

            return True, "Connected to virtual IoT device"

        except Exception as e:
            return False, f"Error: {str(e)}"

    def disconnect(self) -> tuple[bool, str]:
        """Disconnect from virtual port."""
        try:
            self._connected = False
            self._stop_event.set()

            if self._send_thread and self._send_thread.is_alive():
                self._send_thread.join(timeout=0.5)

            self._send_thread = None

            if self._status_callback:
                self._status_callback("disconnected", "Disconnected from virtual port")

            return True, "Disconnected successfully"
        except Exception as e:
            return False, f"Error disconnecting: {str(e)}"

    def _generate_sensor_data(self) -> bytes:
        """Generate simulated multi-channel sensor data with channel names."""
        cfg = self._config
        count = cfg.channel_count if cfg else 20
        vmin = cfg.value_min if cfg else 0.0
        vmax = cfg.value_max if cfg else 100.0

        # 20 channel names
        channel_names = [
            "温度", "湿度", "压力", "风速", "光照",
            "电压", "电流", "功率", "频率", "相位",
            "CO2", "PM25", "噪音", "振动", "液位",
            "流量", "转速", "扭矩", "位移", "应变"
        ]

        # Generate named values for each channel
        values = []
        for i in range(count):
            name = channel_names[i] if i < len(channel_names) else f"通道{i+1}"
            val = random.uniform(vmin, vmax)
            values.append(f"{name}:{val:.2f}")
        data_str = ",".join(values) + "\r\n"
        return data_str.encode("utf-8")

    def _data_loop(self):
        """Background thread for generating sensor data."""
        interval_sec = self._config.interval_us / 1_000_000.0 if self._config else 0.0001

        # Get the main event loop
        try:
            main_loop = asyncio.get_event_loop()
        except RuntimeError:
            main_loop = None

        while not self._stop_event.is_set() and self._connected:
            try:
                data = self._generate_sensor_data()

                with self._lock:
                    self._tx_bytes += len(data)
                    self._tx_count += 1

                # Call data callback directly (synchronous)
                if self._data_callback:
                    try:
                        self._data_callback(data)
                    except Exception as e:
                        print(f"Virtual port data callback error: {e}")

                # Sleep for interval
                time.sleep(interval_sec)

            except Exception as e:
                print(f"Virtual port data loop error: {e}")
                if not self._stop_event.is_set():
                    break

        # Connection lost
        if self._connected and self._status_callback:
            try:
                self._status_callback("disconnected", "Virtual port stopped")
            except Exception:
                pass
        self._connected = False

    async def _async_data_callback(self, data: bytes):
        """Async wrapper for data callback."""
        if self._data_callback:
            self._data_callback(data)

    async def _async_status_callback(self, status: str, message: str):
        """Async wrapper for status callback."""
        if self._status_callback:
            self._status_callback(status, message)

    def read(self, size: int = 1024) -> bytes:
        """Read data from virtual port (returns empty as this is TX-only simulation)."""
        return b""

    def write(self, data: bytes) -> int:
        """Write data to virtual port (simulated, counts as RX)."""
        with self._lock:
            self._rx_bytes += len(data)
            self._rx_count += 1
        return len(data)

    def flush(self):
        """Flush virtual port."""
        pass

    def close(self):
        """Close virtual port."""
        self.disconnect()

    def get_stats(self) -> dict:
        """Get virtual port statistics."""
        with self._lock:
            return {
                "tx_bytes": self._tx_bytes,
                "rx_bytes": self._rx_bytes,
                "tx_count": self._tx_count,
                "rx_count": self._rx_count,
            }

    def reset_stats(self):
        """Reset statistics."""
        with self._lock:
            self._tx_bytes = 0
            self._rx_bytes = 0
            self._tx_count = 0
            self._rx_count = 0

    async def get_data(self) -> bytes:
        """Get data from queue (async)."""
        return await self._data_queue.get()

    def get_config(self) -> Optional[VirtualPortConfig]:
        """Get current configuration."""
        return self._config
