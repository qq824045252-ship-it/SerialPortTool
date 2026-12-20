# Data format contract (MyGo v0.4.0)

This document freezes the on-disk and JSON formats written by the MyGo build so
a future Rust + `gpui-component` implementation can read every historical
recording and import the same configuration without translation.

All timestamps in recordings are **host receive time** (Unix nanoseconds in
SQLite; RFC 3339 UTC in exports). SQLite files are created by
`github.com/liustack/sqlite` (pure Go, `CGO_ENABLED=0`).

## 1. SQLite recording (`.db`)

One database file holds one session. A cleanly closed recording is a single
self-contained file; while recording, keep the `-wal` and `-shm` sidecars with
it (SQLite recovers them on open). `PRAGMA user_version = 2`,
`sessions.format_version = 2`.

### `sessions` (single row, `session_id = 1`)

| Column | Type | Meaning |
| :--- | :--- | :--- |
| `session_id` | INTEGER PK | always `1` |
| `format_version` | INTEGER | `2` |
| `started_at` | INTEGER | Unix nanoseconds (UTC) |
| `finished_at` | INTEGER NULL | Unix nanoseconds when closed |
| `time_base` | TEXT | e.g. `host receive time` |
| `channel_count` | INTEGER | current channel count (grows on schema change) |
| `sample_count` | INTEGER | committed telemetry rows |
| `status` | TEXT | `recording`, `complete`, `aborted`, `truncated` |
| `truncated` | INTEGER | `1` when the capture ended with missing data |
| `truncation_reason` | TEXT NULL | human-readable reason |
| `device` | TEXT NULL | JSON device metadata (optional) |
| `settings` | TEXT NULL | JSON recording settings (optional) |
| `mode` | TEXT | `telemetry` or `raw` |
| `chunk_count` | INTEGER | raw chunk count (`raw` mode) |

### `channels`

| Column | Type | Meaning |
| :--- | :--- | :--- |
| `channel_index` | INTEGER PK | 0-based order matching `samples.chN` (`ch1` is index 0) |
| `name` | TEXT | channel label (e.g. `温度`, `CH1`) |
| `unit` | TEXT | unit label, usually empty |

Channels discovered after the first sample extend both `channels` and the
`samples` table (`ALTER TABLE samples ADD COLUMN chN REAL`); earlier rows read
NULL for the new columns.

### `samples` (telemetry mode)

| Column | Type | Meaning |
| :--- | :--- | :--- |
| `sample_index` | INTEGER PK | 0-based monotonic sample index |
| `sample_time` | INTEGER | Unix nanoseconds (host receive time) |
| `gap` | TEXT NULL | discontinuity reason (decoder loss / discarded line) |
| `device` | TEXT NULL | per-sample device metadata JSON (optional) |
| `ch1..chN` | REAL NULL | channel values; NULL means missing (never zero-filled) |

### `raw_chunks` (raw-byte mode)

| Column | Type | Meaning |
| :--- | :--- | :--- |
| `chunk_index` | INTEGER PK | 0-based read index |
| `received_ns` | INTEGER | Unix nanoseconds |
| `gap` | INTEGER | `1` when bytes were skipped while paused |
| `last_byte` | INTEGER NULL | final skipped byte when `gap = 1` |
| `data` | BLOB | exact bytes returned by the read |

### Replay semantics

- Telemetry replay streams rows ordered by `sample_index`; `Seek`/`Select` use
  the primary key; a complete read verifies `sessions.sample_count`.
- Raw replay streams chunks ordered by `chunk_index`; pause/seek/select use
  chunk indexes.
- Recorded-time pacing waits the interval between adjacent samples/chunks and
  caps a single wait at 2 seconds.
- An incomplete recording still replays every committed row; exporters return
  `ErrIncomplete` after writing those rows.

## 2. Exports

### CSV (`ExportCSV`)

Header: `sample_index,sample_time_ns,sample_time_utc,gap,device,<channel names…>`
followed by one row per sample. Missing channel values are empty fields.
Raw recordings are rejected with `ErrRawRecording`.

### Parquet (`ExportParquet`)

Parquet schema `samples`, columns sorted by name by parquet-go:

| Column | Parquet type | Notes |
| :--- | :--- | :--- |
| `sample_index` | INT64 | 0-based |
| `sample_time_ns` | INT64 | UTC Unix nanoseconds |
| `sample_time_utc` | STRING | RFC 3339 UTC |
| `gap` | optional STRING | empty → NULL |
| `device` | optional STRING | empty → NULL |
| `<channel name>` | optional DOUBLE | one per channel; duplicate names get `_` suffix |

## 3. Configuration JSON (`config_version: 1`)

`ExportConfig` writes `config_version: 1`; `DeserializeConfig` accepts missing
(0) or 1 and rejects newer versions. Writes are atomic: a temporary file in the
destination directory is written, fsynced, closed and `os.Rename`d over the
target.

Core fields: `port`, `baud_rate`, `custom_baud`, `data_bits`, `parity`,
`stop_bits`, `flow_control`, `initial_dtr`, `initial_rts` (`保持` / `低` / `高`),
`hex_mode`, `show_timestamp`, `autoscroll`,
`send_format`, `send_newline`, `send_input`, `timed_interval_ms`,
`send_history`, `chart_delimiter`, `custom_delimiter`, `chart_window`,
`recording_max_mb`, `recording_retention`, `recording_batch_rows`,
`recording_batch_ms`, `recording_sync`, `terminal_line_runes`,
`telemetry_metadata`.

### 3.1 Framing

```json
{
  "framing_mode": "raw",
  "framing_idle_ms": 20,
  "framing_delimiter": "\\n",
  "framing_include_delimiter": false
}
```

- `framing_mode`: `raw` (one frame per read), `idle` (silence timeout,
  5–200 ms), `delimiter` (split on a byte sequence).
- `framing_delimiter`: plain text with escapes `\r \n \t \0 \xNN`, or
  `hex:AA55` / `hex:AA 55` for arbitrary bytes.

### 3.2 Terminal encoding

`terminal_encoding`: `UTF-8` (default), `GBK`, or `Latin-1`. Applies to the
terminal display and line-oriented telemetry text; HEX mode and binary
protocols use raw bytes.

### 3.3 Quick command presets

```json
{
  "preset_queue_interval_ms": 1000,
  "command_presets": [
    {
      "group": "通用",
      "name": "read holding",
      "payload": "01 03 00 00 00 02",
      "format": "HEX",
      "newline": "CRLF",
      "checksum": "CRC16-Modbus"
    }
  ]
}
```

- `format`: `ASCII` (default) or `HEX` (same syntax as the send box: spaces,
  `:` `-`, optional `0x`).
- `newline`: `None` (default), `CRLF`, `LF`, `CR`.
- `checksum`: `None` (default), `CRC16-Modbus`, `CRC8` (CRC-8/SMBUS poly
  0x07 init 0x00), `XOR` (1 byte), `Sum8` (1 byte). The checksum covers the
  payload bytes and is appended **before** the newline. CRC-16/Modbus is
  appended low byte first (Modbus wire order).

### 3.4 Binary protocols

```json
{
  "binary_protocol": "justfloat",
  "binary_config": {
    "protocol": "justfloat",
    "justfloat": {"names": ["温度", "压力"], "max_channels": 20},
    "modbus": {
      "slave": 1,
      "function": 3,
      "start": 0,
      "count": 2,
      "data_type": "i16",
      "scale": 1,
      "offset": 0,
      "names": ["a", "b"]
    },
    "template": {
      "name": "sensor",
      "header": "AA 55",
      "frame_size": 0,
      "length": {"offset": 2, "size": 1, "endian": "little", "includes_header": false},
      "checksum": {"kind": "CRC16-Modbus", "start": 0},
      "channels": [
        {"name": "temp", "byte_offset": 3, "type": "u16", "endian": "little", "scale": 1, "offset": 0}
      ]
    }
  }
}
```

- `binary_protocol`: `text` (default line decoder), `justfloat`, `modbus-rtu`,
  `template`. For non-text protocols `binary_config` is required and must
  validate.
- **JustFloat (VOFA+)**: little-endian float32 values followed by the tail
  `00 00 80 7F`; up to `max_channels` (default 20) values per frame; names
  default to `CH1…CHn`.
- **Modbus RTU**: function `03`/`04` responses
  (`slave, func, byteCount, data…, crcLo, crcHi`), CRC-16/Modbus verified.
  Registers are big-endian. `data_type`: `u16` (default), `i16`, `u32`, `i32`,
  `f32` (32-bit types span two registers, high register first). Each value is
  `raw * scale + offset` (`scale` defaults to 1). `slave = 0` accepts any slave;
  `count > 0` limits extracted values.
- **Template**: `header` is hex bytes. Frame length is either fixed
  `frame_size` or read from the `length` field:
  - `includes_header: true` → field value is the total frame length;
  - `includes_header: false` (default) → total = header bytes + field value.
  The length field's own bytes are included in that total. `checksum` covers
  bytes from `start` (default 0) to the last 1 byte (CRC8/XOR/Sum8) or 2 bytes
  (CRC16-Modbus, low byte first) of the frame. `channels[].byte_offset` is
  measured from frame start; `type` is `u8/i8/u16/i16/u32/i32/f32`; `endian`
  defaults to `little`; value = `raw * scale + offset`. Out-of-range channels
  decode as NaN and mark the frame discarded.

## 4. Compatibility rules

- New optional JSON fields may be added without bumping `config_version`.
  Removing or changing the meaning of a field requires a new version.
- Recording `format_version` is `2`; readers must reject unknown versions
  instead of guessing column meanings.
- Channel order is schema order (`ch1` ↔ `channels.channel_index = 0`); names
  are labels and may repeat or change between sessions.
