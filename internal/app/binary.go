package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/telemetry"
)

// BinaryProtocolOptions lists the selectable receive decoders. "text" keeps
// the line-oriented telemetry decoder; the others use internal/telemetry's
// binary decoders.
var BinaryProtocolOptions = []string{"text", "justfloat", "modbus-rtu", "template"}

// binaryActive reports whether the receive path is decoding binary frames.
func (m *Model) binaryActive() bool {
	return m.BinaryProtocol != "" && m.BinaryProtocol != "text"
}

// SetBinaryProtocol validates cfg for protocol and installs it. Changing the
// protocol clears the chart and continuity state so old text samples are not
// interpreted under the new decoder.
func (m *Model) SetBinaryProtocol(protocol string, cfg telemetry.BinaryConfig) error {
	if protocol == "" {
		protocol = "text"
	}
	valid := false
	for _, opt := range BinaryProtocolOptions {
		if opt == protocol {
			valid = true
			break
		}
	}
	if !valid {
		return fmt.Errorf("不支持的二进制协议：%q", protocol)
	}
	if protocol == "text" {
		m.BinaryProtocol = "text"
		m.binaryDecoder = nil
	} else {
		cfg.Protocol = protocol
		dec, err := telemetry.NewBinaryDecoder(cfg)
		if err != nil {
			return err
		}
		m.BinaryProtocol = protocol
		m.BinaryConfig = cfg
		m.binaryDecoder = dec
	}
	m.Chart.Clear()
	m.resetChartChannelNames()
	m.resetCaptureNames()
	m.Decoder.Reset()
	m.ResetTelemetryContinuity()
	return nil
}

// decodeBinary feeds raw frame bytes through the binary decoder and emits
// each decoded packet through the same chart/recording/spectrum pipeline as
// text telemetry.
func (m *Model) decodeBinary(data []byte, received time.Time) {
	if m.binaryDecoder == nil {
		if err := m.SetBinaryProtocol(m.BinaryProtocol, m.BinaryConfig); err != nil {
			m.setActionResult("二进制协议解析", err)
			return
		}
		if m.binaryDecoder == nil {
			return
		}
	}
	packets, discarded := m.binaryDecoder.Feed(data)
	if discarded && m.recording.active != nil {
		m.recordingDiscard(m.recording.active, "binary frame discarded or malformed")
	}
	times := m.packetTimes(len(packets), received)
	for i, pkt := range packets {
		m.emitTelemetryPacket(pkt, times[i])
	}
	m.lockCadence()
}

// emitTelemetryPacket sends one decoded packet to the recorder, spectrum and
// chart. Both text and binary decoders share it so they behave identically.
func (m *Model) emitTelemetryPacket(pkt TelemetryPacket, at time.Time) {
	m.recordingReceive(pkt, at)
	values := m.receiveTelemetryPacket(pkt, at)
	if m.ChartPaused || values == nil {
		return
	}
	if len(pkt.Names) == 1 && len(pkt.Values) > 0 {
		// A one-value line is channel 0 regardless of its changing label; the
		// spectrum mapping above still treats a renamed line as a missing sample.
		name := pkt.Names[0]
		if name != "" && (len(m.chartCustomNames) == 0 || m.chartCustomNames[0] == "") {
			if ch := m.Chart.Channel(0); ch != nil && ch.Name() != name {
				ch.SetName(name)
			}
		}
		m.Chart.Push(pkt.Values[0])
		return
	}
	m.syncChartChannelNames()
	m.Chart.Push(values...)
}

// syncChartChannelNames follows the channel names parsed from the stream,
// unless the user applied a rename for that slot. The chart shares the
// capture's stable name-to-slot mapping, so heterogeneous log lines (e.g.
// "SetVoltage: ..." and "DAC8563 TX: ...") accumulate their own channels
// instead of overwriting each other positionally.
func (m *Model) syncChartChannelNames() {
	for i, name := range m.captureOrder {
		if i >= m.Chart.ChannelCount() || name == "" {
			continue
		}
		if i < len(m.chartCustomNames) && m.chartCustomNames[i] != "" {
			continue
		}
		ch := m.Chart.Channel(i)
		if ch.Name() != name {
			ch.SetName(name)
		}
	}
}

// renderBinaryProtocolSettings is the Config tab card for the receive
// protocol selector. Template and Modbus parameters come from config JSON.
func (m *Model) renderBinaryProtocolSettings(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Background(t.Background).Border(1, t.Border).Radius(8).
		Padding(12).Gap(8).Children(func() {
		renderSectionHeader(c, "二进制协议 (Binary Protocol)")
		old := m.BinaryProtocol
		settingsLabel(c, "接收解析协议")
		selectField(c, &m.BinaryProtocol, BinaryProtocolOptions, "接收解析协议").Width(220)
		if m.BinaryProtocol != old {
			if err := m.SetBinaryProtocol(m.BinaryProtocol, m.BinaryConfig); err != nil {
				m.BinaryProtocol = old
				m.setActionResult("切换二进制协议", err)
			} else {
				m.setActionResult("切换二进制协议", nil)
			}
		}
		components.Text(c, "justfloat = VOFA+ float32 小端 + 00 00 80 7F 帧尾；modbus-rtu = 03/04 寄存器响应；template = JSON 声明式帧模板").
			FontSize(10).TextColor(t.TextMuted)
		components.Text(c, "模板、Modbus 寄存器与缩放参数在配置 JSON 的 binary_config 中定义并导入").
			FontSize(10).TextColor(t.TextMuted)
		if m.BinaryProtocol != "text" {
			components.Text(c, "当前协议: "+m.BinaryProtocol).FontSize(10).Bold().TextColor(t.Text)
		}
	})
}
