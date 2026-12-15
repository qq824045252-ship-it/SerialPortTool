package app

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
)

// telemetryMetadataSettings holds editable drafts separately from the active mapping.
type telemetryMetadataSettings struct {
	sequence, bits, timestamp, unit, message string
	initialized                              bool
}

func (m *Model) syncTelemetryMetadataSettings() {
	s := &m.capture.metadataSettings
	*s = telemetryMetadataSettings{bits: "32", unit: "1", initialized: true}
	if c := m.Decoder.metadata; c != nil {
		s.sequence, s.timestamp = c.SequenceField, c.TimestampField
		if c.SequenceField != "" {
			s.bits = strconv.FormatUint(uint64(c.SequenceBits), 10)
		}
		if c.TimestampField != "" {
			s.unit = strconv.FormatFloat(c.TimestampSecondsPerUnit, 'g', -1, 64)
		}
	}
}

func (m *Model) applyTelemetryMetadataSettings() error {
	s := &m.capture.metadataSettings
	c := TelemetryMetadataConfig{SequenceField: strings.TrimSpace(s.sequence), TimestampField: strings.TrimSpace(s.timestamp)}
	if c.SequenceField == "" && c.TimestampField == "" {
		return m.ConfigureTelemetryMetadata(nil)
	}
	if c.SequenceField != "" {
		bits, err := strconv.ParseUint(strings.TrimSpace(s.bits), 10, 32)
		if err != nil {
			return fmt.Errorf("序号位数无效")
		}
		c.SequenceBits = uint(bits)
	}
	if c.TimestampField != "" {
		unit, err := strconv.ParseFloat(strings.TrimSpace(s.unit), 64)
		if err != nil {
			return fmt.Errorf("时间单位无效")
		}
		c.TimestampSecondsPerUnit = unit
	}
	return m.ConfigureTelemetryMetadata(&c)
}

// renderTelemetryMetadataSettings can be placed in the configuration tab.
func (m *Model) renderTelemetryMetadataSettings(c *ui.Context) {
	s := &m.capture.metadataSettings
	if !s.initialized {
		m.syncTelemetryMetadataSettings()
	}
	ui.Column(c).Gap(6).Children(func() {
		components.Text(c, "遥测元数据（可选）").FontSize(12).Bold()
		components.Text(c, "填写精确字段名；位置格式使用 CH1、CH2。留空则保留为普通通道。").FontSize(11)
		ui.Row(c).Gap(8).Children(func() {
			spectrumInput(c, "序号字段", "遥测序号字段", &s.sequence, 110)
			spectrumInput(c, "序号位数 (1–53)", "遥测序号位数", &s.bits, 100)
			spectrumInput(c, "时间戳字段", "遥测时间戳字段", &s.timestamp, 110)
			spectrumInput(c, "每单位秒数", "遥测时间单位秒数", &s.unit, 110)
		})
		ui.Row(c).Gap(8).Children(func() {
			if components.Button(c, "应用元数据", components.ButtonSecondary).Clicked() {
				if err := m.applyTelemetryMetadataSettings(); err != nil {
					s.message = err.Error()
				} else {
					s.message = "元数据设置已应用"
				}
			}
			if components.Button(c, "关闭元数据", components.ButtonSecondary).Clicked() {
				if err := m.ConfigureTelemetryMetadata(nil); err != nil {
					s.message = err.Error()
				} else {
					m.syncTelemetryMetadataSettings()
					s.message = "元数据已关闭"
				}
			}
		})
		if s.message != "" {
			components.Text(c, s.message).FontSize(11)
		}
	})
}
