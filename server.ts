import http from "node:http";
import path from "node:path";
import { fileURLToPath } from "node:url";
import express, { Request, Response } from "express";
import { WebSocketServer, WebSocket } from "ws";

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);

interface PortConfig {
  port: string;
  baudrate?: number;
  bytesize?: number;
  parity?: string;
  stopbits?: number;
  flowcontrol?: string;
}

interface SendData {
  data: string;
  mode?: "ascii" | "hex";
  add_newline?: boolean;
}

interface AutoSendConfig {
  enabled: boolean;
  data?: string;
  mode?: "ascii" | "hex";
  add_newline?: boolean;
  interval?: number;
}

interface HistoryItem {
  data: string;
  mode: string;
  add_newline: boolean;
  timestamp: string;
}

const app = express();
app.use(express.json());

// Serve static frontend files
const publicDir = path.join(__dirname, "public");
app.use(express.static(publicDir));

// State
let isConnected = false;
let currentConfig: PortConfig | null = null;
let stats = {
  tx_bytes: 0,
  rx_bytes: 0,
  tx_count: 0,
  rx_count: 0,
};

let sendHistory: HistoryItem[] = [];
const MAX_HISTORY = 20;

let autoSendConfig: AutoSendConfig = { enabled: false };
let autoSendTimer: NodeJS.Timeout | null = null;

let virtualStreamTimer: NodeJS.Timeout | null = null;

// Helper: timestamp HH:MM:SS.mmm
function getTimestamp(): string {
  const now = new Date();
  const h = String(now.getHours()).padStart(2, "0");
  const m = String(now.getMinutes()).padStart(2, "0");
  const s = String(now.getSeconds()).padStart(2, "0");
  const ms = String(now.getMilliseconds()).padStart(3, "0");
  return `${h}:${m}:${s}.${ms}`;
}

// Helper: format bytes as hex string
function formatBytesAsHex(buffer: Buffer): string {
  return Array.from(buffer)
    .map((b) => b.toString(16).padStart(2, "0").toUpperCase())
    .join(" ");
}

// Helper: convert hex string to Buffer
function hexStringToBuffer(hexStr: string): Buffer {
  const cleanHex = hexStr.replace(/[^0-9a-fA-F]/g, "");
  const paddedHex = cleanHex.length % 2 !== 0 ? cleanHex.slice(0, -1) + "0" + cleanHex.slice(-1) : cleanHex;
  return Buffer.from(paddedHex, "hex");
}

function addToHistory(data: string, mode: string, addNewline: boolean) {
  const entry: HistoryItem = {
    data,
    mode,
    add_newline: addNewline,
    timestamp: getTimestamp(),
  };

  sendHistory = sendHistory.filter(
    (h) => !(h.data === data && h.mode === mode && h.add_newline === addNewline)
  );
  sendHistory.unshift(entry);
  if (sendHistory.length > MAX_HISTORY) {
    sendHistory = sendHistory.slice(0, MAX_HISTORY);
  }
}

// Create HTTP server
const server = http.createServer(app);

// WebSocket server setup
const wss = new WebSocketServer({ noServer: true });
const activeSockets = new Set<WebSocket>();

server.on("upgrade", (request, socket, head) => {
  const { pathname } = new URL(request.url || "", `http://${request.headers.host}`);
  if (pathname === "/ws") {
    wss.handleUpgrade(request, socket, head, (ws) => {
      wss.emit("connection", ws, request);
    });
  } else {
    socket.destroy();
  }
});

wss.on("connection", (ws: WebSocket) => {
  activeSockets.add(ws);

  // Send initial state
  ws.send(
    JSON.stringify({
      type: "init",
      connected: isConnected,
      config: currentConfig
        ? {
            port: currentConfig.port,
            baudrate: currentConfig.baudrate,
          }
        : null,
      stats: { ...stats },
      history: sendHistory,
    })
  );

  ws.on("message", (msgStr: string) => {
    try {
      const data = JSON.parse(msgStr.toString());
      if (data.action === "ping") {
        ws.send(JSON.stringify({ type: "pong" }));
      } else if (data.action === "get_status") {
        ws.send(
          JSON.stringify({
            type: "status_update",
            connected: isConnected,
            stats: { ...stats },
          })
        );
      }
    } catch {
      ws.send(
        JSON.stringify({
          type: "error",
          message: "Invalid JSON format",
        })
      );
    }
  });

  ws.on("close", () => {
    activeSockets.delete(ws);
  });

  ws.on("error", () => {
    activeSockets.delete(ws);
  });
});

function broadcast(message: Record<string, unknown>) {
  const json = JSON.stringify(message);
  for (const client of activeSockets) {
    if (client.readyState === WebSocket.OPEN) {
      try {
        client.send(json);
      } catch {
        activeSockets.delete(client);
      }
    }
  }
}

// Virtual IoT Sensor Generator
const channelNames = [
  "温度", "湿度", "压力", "风速", "光照",
  "电压", "电流", "功率", "频率", "相位",
  "CO2", "PM25", "噪音", "振动", "液位",
  "流量", "转速", "扭矩", "位移", "应变"
];

// Baseline values for smooth realistic continuous telemetry
const channelBases = [
  24.5, 55.0, 101.3, 3.2, 450.0,
  220.0, 4.5, 990.0, 50.0, 12.0,
  420.0, 18.0, 45.0, 0.25, 68.0,
  15.5, 1450.0, 25.0, 1.2, 85.0
];

let tickCount = 0;

function generateVirtualSensorData(): string {
  tickCount++;
  const readings: string[] = [];

  for (let i = 0; i < channelNames.length; i++) {
    const base = channelBases[i];
    // Gentle sine oscillation + slight noise
    const wave = Math.sin(tickCount * 0.08 + i * 0.5) * (base * 0.1);
    const noise = (Math.random() - 0.5) * (base * 0.03);
    const value = Math.max(0, base + wave + noise);
    readings.push(`${channelNames[i]}:${value.toFixed(2)}`);
  }

  return readings.join(",") + "\r\n";
}

function startVirtualStream() {
  stopVirtualStream();
  virtualStreamTimer = setInterval(() => {
    if (!isConnected) {
      stopVirtualStream();
      return;
    }

    const ascii = generateVirtualSensorData();
    const buffer = Buffer.from(ascii, "utf-8");

    stats.rx_bytes += buffer.length;
    stats.rx_count += 1;

    broadcast({
      type: "data",
      direction: "rx",
      ascii,
      hex: formatBytesAsHex(buffer),
      timestamp: getTimestamp(),
      bytes: buffer.length,
      stats: { ...stats },
    });
  }, 100);
}

function stopVirtualStream() {
  if (virtualStreamTimer) {
    clearInterval(virtualStreamTimer);
    virtualStreamTimer = null;
  }
}

// Auto-send runner
function startAutoSend() {
  stopAutoSend();
  if (!autoSendConfig.enabled) return;

  const interval = Math.max(50, autoSendConfig.interval || 1000);
  autoSendTimer = setInterval(() => {
    if (!isConnected || !autoSendConfig.enabled) {
      stopAutoSend();
      return;
    }

    const rawData = autoSendConfig.data || "";
    let buffer: Buffer;
    if (autoSendConfig.mode === "hex") {
      buffer = hexStringToBuffer(rawData);
    } else {
      buffer = Buffer.from(rawData, "utf-8");
    }

    if (autoSendConfig.add_newline) {
      buffer = Buffer.concat([buffer, Buffer.from("\r\n")]);
    }

    stats.tx_bytes += buffer.length;
    stats.tx_count += 1;

    broadcast({
      type: "data",
      direction: "tx",
      ascii: rawData,
      hex: formatBytesAsHex(buffer),
      timestamp: getTimestamp(),
      bytes: buffer.length,
      stats: { ...stats },
    });

    // If simulated port, reply after slight latency
    if (currentConfig?.port !== "VIRTUAL_IOT") {
      setTimeout(() => {
        if (!isConnected) return;
        const replyStr = `[ECHO] ${rawData}\r\n`;
        const replyBuf = Buffer.from(replyStr, "utf-8");
        stats.rx_bytes += replyBuf.length;
        stats.rx_count += 1;
        broadcast({
          type: "data",
          direction: "rx",
          ascii: replyStr,
          hex: formatBytesAsHex(replyBuf),
          timestamp: getTimestamp(),
          bytes: replyBuf.length,
          stats: { ...stats },
        });
      }, 50);
    }
  }, interval);
}

function stopAutoSend() {
  if (autoSendTimer) {
    clearInterval(autoSendTimer);
    autoSendTimer = null;
  }
}

// REST API Endpoints

app.get("/", (_req: Request, res: Response) => {
  res.sendFile(path.join(publicDir, "index.html"));
});

app.get("/api/ports", (_req: Request, res: Response) => {
  res.json({
    ports: [
      {
        port: "VIRTUAL_IOT",
        description: "虚拟物联网设备 (温湿度传感器/多通道遥测)",
        hwid: "VIRTUAL:VID=0000:PID=0001",
        vid: 0,
        pid: 1,
      },
      {
        port: "COM1",
        description: "虚拟串口 COM1 (回环测试/指令模拟)",
        hwid: "VIRTUAL:VID=10C4:PID=EA60",
        vid: 4292,
        pid: 60000,
      },
      {
        port: "/dev/ttyUSB0",
        description: "USB 串行端口 (模拟仿真)",
        hwid: "USB:VID=1A86:PID=7523",
        vid: 6790,
        pid: 29987,
      },
    ],
  });
});

app.post("/api/connect", (req: Request, res: Response): any => {
  const config: PortConfig = req.body;
  if (!config || !config.port) {
    return res.status(400).json({ detail: "Port name is required" });
  }

  if (isConnected) {
    return res.status(400).json({ detail: "Already connected to a port" });
  }

  isConnected = true;
  currentConfig = {
    port: config.port,
    baudrate: config.baudrate || 9600,
    bytesize: config.bytesize || 8,
    parity: config.parity || "N",
    stopbits: config.stopbits || 1,
    flowcontrol: config.flowcontrol || "None",
  };

  const message = `Connected to ${config.port}`;

  broadcast({
    type: "status",
    status: "connected",
    message,
    timestamp: getTimestamp(),
  });

  if (config.port === "VIRTUAL_IOT") {
    startVirtualStream();
  }

  return res.json({
    success: true,
    message,
    config: currentConfig,
  });
});

app.post("/api/disconnect", (_req: Request, res: Response) => {
  isConnected = false;
  currentConfig = null;
  stopVirtualStream();
  stopAutoSend();
  autoSendConfig.enabled = false;

  broadcast({
    type: "status",
    status: "disconnected",
    message: "Disconnected from serial port",
    timestamp: getTimestamp(),
  });

  res.json({
    success: true,
    message: "Disconnected successfully",
  });
});

app.get("/api/status", (_req: Request, res: Response) => {
  res.json({
    connected: isConnected,
    config: currentConfig
      ? {
          port: currentConfig.port,
          baudrate: currentConfig.baudrate,
        }
      : null,
    stats: { ...stats },
  });
});

app.post("/api/send", (req: Request, res: Response): any => {
  if (!isConnected) {
    return res.status(400).json({ detail: "Not connected to serial port" });
  }

  const { data, mode = "ascii", add_newline = false }: SendData = req.body;
  if (data === undefined || data === null) {
    return res.status(400).json({ detail: "Data field is required" });
  }

  try {
    let sendBuffer: Buffer;
    if (mode === "hex") {
      sendBuffer = hexStringToBuffer(data);
    } else {
      sendBuffer = Buffer.from(data, "utf-8");
    }

    if (add_newline) {
      sendBuffer = Buffer.concat([sendBuffer, Buffer.from("\r\n")]);
    }

    stats.tx_bytes += sendBuffer.length;
    stats.tx_count += 1;

    addToHistory(data, mode, add_newline);

    broadcast({
      type: "data",
      direction: "tx",
      ascii: data,
      hex: formatBytesAsHex(sendBuffer),
      timestamp: getTimestamp(),
      bytes: sendBuffer.length,
      stats: { ...stats },
    });

    // Provide interactive responses for simulated non-virtual-stream ports
    if (currentConfig?.port !== "VIRTUAL_IOT") {
      const trimmed = data.trim().toUpperCase();
      setTimeout(() => {
        if (!isConnected) return;
        let reply = "";
        if (trimmed === "AT") {
          reply = "OK\r\n";
        } else if (trimmed === "AT+VERSION" || trimmed === "VERSION") {
          reply = "+VERSION: SerialAssistant v1.0.0\r\n";
        } else if (trimmed === "PING") {
          reply = "PONG\r\n";
        } else if (trimmed === "STATUS") {
          reply = `+STATUS: ONLINE, BAUD=${currentConfig?.baudrate}\r\n`;
        } else {
          reply = `[RECV] ${data}\r\n`;
        }

        const replyBuf = Buffer.from(reply, "utf-8");
        stats.rx_bytes += replyBuf.length;
        stats.rx_count += 1;

        broadcast({
          type: "data",
          direction: "rx",
          ascii: reply,
          hex: formatBytesAsHex(replyBuf),
          timestamp: getTimestamp(),
          bytes: replyBuf.length,
          stats: { ...stats },
        });
      }, 40);
    }

    return res.json({ success: true, message: "Data sent successfully" });
  } catch (err: any) {
    return res.status(400).json({ detail: err?.message || "Failed to process send data" });
  }
});

app.get("/api/history", (_req: Request, res: Response) => {
  res.json({ history: sendHistory });
});

app.post("/api/clear-history", (_req: Request, res: Response) => {
  sendHistory = [];
  res.json({ success: true });
});

app.post("/api/reset-stats", (_req: Request, res: Response) => {
  stats = {
    tx_bytes: 0,
    rx_bytes: 0,
    tx_count: 0,
    rx_count: 0,
  };
  res.json({ success: true });
});

app.post("/api/auto-send", (req: Request, res: Response) => {
  const config: AutoSendConfig = req.body;
  autoSendConfig = {
    enabled: Boolean(config.enabled),
    data: config.data || "",
    mode: config.mode || "ascii",
    add_newline: Boolean(config.add_newline),
    interval: Number(config.interval) || 1000,
  };

  if (autoSendConfig.enabled) {
    startAutoSend();
  } else {
    stopAutoSend();
  }

  res.json({ success: true, enabled: autoSendConfig.enabled });
});

const PORT = Number(process.env.PORT) || 3000;
const HOST = "0.0.0.0";

server.listen(PORT, HOST, () => {
  console.log(`Serial Assistant server listening on http://${HOST}:${PORT}`);
});
