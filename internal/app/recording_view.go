package app

import (
	"math"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/servi/SerialPortTool/internal/recording"
	"github.com/servi/SerialPortTool/internal/uikit"
)

// RecordingControls renders the native recording and replay controls.
func (m *Model) RecordingControls(c *ui.Context) {
	ui.Column(c).Gap(6).Children(func() {
		ui.Text(c, "录制 / 回放（文件路径）")
		ui.TextInput(c, &m.recording.Path)
		ui.Row(c).Gap(6).Children(func() {
			if ui.Button(c, "开始录制").Clicked() {
				if err := m.RecordingStart(m.recording.Path); err != nil {
					m.recording.Message = err.Error()
				}
			}
			if ui.Button(c, "停止录制").Clicked() {
				m.RecordingStop()
			}
			if ui.Button(c, "导入回放").Clicked() {
				if err := m.ReplayRecording(m.recording.Path, m.recordingReplaySample); err != nil {
					m.recording.Message = err.Error()
				}
			}
			if ui.Button(c, "检查 DuckDB").Clicked() {
				m.CheckDuckDB()
			}
			if m.recording.replayDisplay {
				if ui.Button(c, "返回实时采集").Clicked() {
					m.ReplayStop()
				}
			}
		})
		if m.recording.replay != nil {
			ui.Row(c).Gap(6).Children(func() {
				if ui.Button(c, "暂停回放").Clicked() {
					if err := m.ReplayPause(true); err != nil {
						m.recording.Message = err.Error()
					}
				}
				if ui.Button(c, "继续回放").Clicked() {
					if err := m.ReplayPause(false); err != nil {
						m.recording.Message = err.Error()
					}
				}
				ui.Text(c, "跳转样本序号")
				ui.TextInput(c, &m.recording.seekIndex)
				if ui.Button(c, "跳转").Clicked() {
					index, err := strconv.ParseUint(m.recording.seekIndex, 10, 64)
					if err == nil {
						err = m.ReplaySeek(index)
					}
					if err != nil {
						m.recording.Message = "跳转错误: " + err.Error()
					}
				}
			})
			ui.Row(c).Gap(6).Children(func() {
				ui.Text(c, "选区起点 / 终点（从0计数，终点不含；0表示到末尾）")
				ui.TextInput(c, &m.recording.selectionStart)
				ui.TextInput(c, &m.recording.selectionEnd)
				if ui.Button(c, "应用选区").Clicked() {
					start, err := strconv.ParseUint(m.recording.selectionStart, 10, 64)
					var end uint64
					if err == nil {
						end, err = strconv.ParseUint(m.recording.selectionEnd, 10, 64)
					}
					if err == nil {
						err = m.ReplaySelect(start, end)
					}
					if err != nil {
						m.recording.Message = "选区错误: " + err.Error()
					}
				}
			})
		}
		if m.recording.duckdbCheck != "" {
			color := c.Theme().TextMuted
			if !m.recording.duckdbCheckOK {
				color = c.Theme().Danger
			}
			ui.Text(c, m.recording.duckdbCheck).FontSize(11).TextColor(color).SingleLine()
		}
		if m.recording.duckdbWarning != "" {
			ui.Text(c, m.recording.duckdbWarning).FontSize(11).TextColor(c.Theme().Danger).SingleLine()
		}
	})
}

// A discontinuity starts a fresh analysis segment so measurements never cross it.
func (m *Model) recordingReplaySample(meta recording.Metadata, sample recording.Sample) {
	if sample.Gap != "" {
		m.selection.Clear()
		m.Chart.Clear()
	}
	values := make([]float64, uikit.DefaultChannels)
	for i := range values {
		values[i] = math.NaN()
	}
	for i, ch := range meta.Channels {
		if i >= len(values) {
			break
		}
		if i < m.Chart.ChannelCount() {
			m.Chart.Channel(i).SetName(ch.Name)
		}
		m.captureNames[ch.Name] = i
		if i < len(sample.Values) && sample.Values[i] != nil {
			values[i] = *sample.Values[i]
		}
	}
	m.spectrumReceive(values, sample.Time)
	if !m.ChartPaused {
		m.Chart.Push(values...)
	}
}
