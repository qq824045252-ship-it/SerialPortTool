package app

import (
	"math"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/recording"
)

// RecordingControls renders the native recording and replay controls.
func (m *Model) RecordingControls(c *ui.Context) {
	ui.Column(c).Gap(6).Children(func() {
		ui.Text(c, "录制 / 回放（SQLite .db 文件路径）")
		ui.TextInput(c, &m.recording.Path)
		ui.Row(c).Gap(6).Children(func() {
			if ui.Button(c, "选择保存路径").Clicked() {
				m.ChooseRecordingFile(true)
			}
			if ui.Button(c, "选择回放文件").Clicked() {
				m.ChooseRecordingFile(false)
			}
		})
		ui.Text(c, "录制中请连同 .db-wal/.db-shm 一起保留；正常停止后合并为单个 .db").FontSize(10).TextColor(c.Theme().TextMuted)
		components.Checkbox(c, &m.RecordingRaw, "录制原始字节（不解析遥测）")
		ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, "文件大小上限 (MB)")
			ui.NumberInput(c, &m.RecordingMaxMB, 0, 100000, 1).Width(90).Label("录制文件大小上限 MB")
			ui.Text(c, "0 = 不分卷")
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, "保留卷数")
			ui.NumberInput(c, &m.RecordingRetention, 0, 100000, 1).Width(90).Label("保留卷数（0=全部）")
			ui.Text(c, "0 = 全部")
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, "批量行数")
			ui.NumberInput(c, &m.RecordingBatchRows, 1, 10000, 1).Width(80).Label("录制批量行数")
			ui.Text(c, "间隔 ms")
			ui.NumberInput(c, &m.RecordingBatchMs, 1, 60000, 1).Width(80).Label("录制批量间隔毫秒")
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "同步")
			selectField(c, &m.RecordingSync, RecordingSyncOptions, "录制同步模式").Width(110)
		})
		ui.Text(c, "达到大小上限后自动分卷；保留卷数只删除本次录制创建的旧卷；FULL 最安全").FontSize(10).TextColor(c.Theme().TextMuted)
		if m.recording.currentPath != "" && m.recording.currentPath != m.recording.Path {
			ui.Text(c, "当前卷: "+m.recording.currentPath).FontSize(10).TextColor(c.Theme().TextMuted).SingleLine()
		}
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
				if err := m.ReplayRecording(m.recordingTargetPath(), m.recordingReplaySample); err != nil {
					m.recording.Message = err.Error()
				}
			}
			if m.recording.replayDisplay {
				if ui.Button(c, "返回实时采集").Clicked() {
					m.ReplayStop()
				}
			}
		})
		ui.Row(c).Gap(6).Children(func() {
			if components.Button(c, "导出 CSV", components.ButtonSecondary).Disabled(m.recording.exportBusy).Clicked() {
				m.ChooseRecordingExport("csv")
			}
			if components.Button(c, "导出原始字节 (.bin)", components.ButtonSecondary).Disabled(m.recording.exportBusy).Clicked() {
				m.ChooseRecordingExport("bin")
			}
			if components.Button(c, "导出 Parquet", components.ButtonSecondary).Disabled(m.recording.exportBusy).Clicked() {
				m.ChooseRecordingExport("parquet")
			}
		})
		rawReplay := m.recording.replay != nil && m.recording.replay.raw.Load()
		if m.recording.replay != nil {
			if rawReplay {
				ui.Text(c, "原始字节回放：序号按读取块计数").FontSize(10).TextColor(c.Theme().TextMuted).SingleLine()
			}
			oldPaced := m.recording.replayPaced
			components.Checkbox(c, &m.recording.replayPaced, "按记录时间回放")
			if m.recording.replayPaced != oldPaced {
				if err := m.ReplaySetPaced(m.recording.replayPaced); err != nil {
					m.recording.replayPaced = oldPaced
					m.recording.Message = err.Error()
				}
			}
			if m.recording.replayPaced {
				ui.Text(c, "相邻记录间隔超过 2 秒按 2 秒等待").FontSize(10).TextColor(c.Theme().TextMuted).SingleLine()
			}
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
				if rawReplay {
					ui.Text(c, "跳转块序号")
				} else {
					ui.Text(c, "跳转样本序号")
				}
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
				if rawReplay {
					ui.Text(c, "块选区起点 / 终点（从0计数，终点不含；0表示到末尾）")
				} else {
					ui.Text(c, "样本选区起点 / 终点（从0计数，终点不含；0表示到末尾）")
				}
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
		if m.recording.spaceWarning != "" {
			ui.Text(c, m.recording.spaceWarning).FontSize(11).TextColor(c.Theme().Danger).SingleLine()
		}
		if m.recording.Message != "" {
			ui.Text(c, m.recording.Message).FontSize(11).TextColor(c.Theme().TextMuted).SingleLine()
		}
	})
}

// A discontinuity starts a fresh analysis segment so measurements never cross it.
func (m *Model) recordingReplaySample(meta recording.Metadata, sample recording.Sample) {
	if sample.Gap != "" {
		m.selection.Clear()
		m.Chart.Clear()
	}
	m.Chart.SetChannelCount(len(meta.Channels))
	m.ensureChannelCustomNames(len(meta.Channels))
	clear(m.captureNames)
	m.captureOrder = m.captureOrder[:0]
	values := make([]float64, len(meta.Channels))
	for i := range values {
		values[i] = math.NaN()
	}
	for i, ch := range meta.Channels {
		if i < m.Chart.ChannelCount() {
			m.Chart.Channel(i).SetName(ch.Name)
		}
		m.captureNames[ch.Name] = i
		m.captureOrder = append(m.captureOrder, ch.Name)
		if i < len(sample.Values) && sample.Values[i] != nil {
			values[i] = *sample.Values[i]
		}
	}
	m.growCaptureValues(len(m.captureOrder))
	copy(m.captureValues, values)
	m.spectrumReceive(values, sample.Time)
	if !m.ChartPaused {
		m.Chart.Push(values...)
	}
}
