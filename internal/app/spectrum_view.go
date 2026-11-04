package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
	"github.com/servi/SerialPortTool/internal/uikit"
)

func (m *Model) renderSpectrumTab(c *ui.Context) {
	s := &m.spectrum
	m.spectrumGraphSelection()
	t := c.Theme()
	ui.Column(c).Grow(1).Fill().Gap(8).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			components.Text(c, "频谱分析").FontSize(11).Bold().SingleLine()
			selectField(c, &s.Mode, []string{"频谱", "时频图"}, "频谱显示模式").Width(100)
			if components.Button(c, m.ScopePauseLabel(), components.ButtonSecondary).Clicked() {
				m.ScopeTogglePause()
			}
			ui.Spacer(c)
			if components.Button(c, settingsToggleLabel(s.Advanced), components.ButtonSecondary).Clicked() {
				s.Advanced = !s.Advanced
			}
		})
		quality := m.samplingQualityText()
		if s.analyzer != nil {
			source := "表单指定（实测节奏未锁定）"
			if s.virtualRate && !m.recording.replayDisplay {
				source = "左侧虚拟设备配置"
			} else if m.recording.replayDisplay {
				source = "回放分析假定"
			} else if m.arrival.locked() && !differs(m.arrival.median(), s.interval) {
				source = "实测到达节奏"
			}
			quality = fmt.Sprintf("采样率 %.6g Hz · 来源：%s · 可分析频率上限 %.6g Hz · %s", s.analyzer.sampleRate, source, s.analyzer.sampleRate/2, quality)
		}
		components.Text(c, quality).FontSize(11).TextColor(t.TextMuted).SingleLine()
		message := s.Message
		if s.analyzer != nil && !s.virtualRate && m.Scope.interval > 0 && m.Scope.interval != s.interval {
			message = "示波器时间基准与频谱采样率不一致，无法分析示波器选区；" + message
		}
		components.Text(c, message).FontSize(11).TextColor(t.TextMuted).SingleLine()
		source := "图表：最新原始帧"
		if s.activeAverage > 1 {
			source = fmt.Sprintf("图表：平均结果（指数平均，次数 %d）", s.activeAverage)
		}
		if s.Mode == "时频图" {
			source = "时频图：各窗口平均结果；不应用峰值保持"
		} else if s.activeHold {
			source = "图表：逐频点历史最大值（峰值保持，可来自不同时刻）；测量仅适用于最新原始帧"
		}
		if s.Measurement != "" {
			components.Text(c, s.Measurement).FontSize(11).TextColor(t.TextMuted).SingleLine()
		}
		unit := "输入单位"
		if s.activeQuantity == "PSD" {
			unit = "输入单位²/Hz"
		} else if s.activeQuantity == "ASD" {
			unit = "输入单位/√Hz"
		}
		components.Text(c, source+"；dB 参考值单位："+unit+"；暂停后可点击波形两点选区。").FontSize(11).TextColor(t.TextMuted).SingleLine()
		ui.Row(c).Grow(1).Fill().Gap(8).Children(func() {
			ui.Column(c).Grow(1).Fill().Gap(8).Children(func() {
				ui.Column(c).Grow(3).Fill().Background(t.Surface).Border(1, t.Border).Padding(8).Children(func() {
					if s.Mode == "时频图" {
						s.plot.SetMode(uikit.SpectrumHeatmap)
					} else {
						s.plot.SetMode(uikit.SpectrumLine)
					}
					s.plot.View(c).Grow(1).Fill()
				})
				ui.Column(c).Grow(1).Fill().Background(t.Surface).Border(1, t.Border).Padding(8).Children(func() { s.waveform.View(c).Grow(1).Fill() })
			})
			if s.Advanced {
				m.renderSpectrumSettings(c)
			}
		})
	})
}

func (m *Model) renderSpectrumSettings(c *ui.Context) {
	s := &m.spectrum
	settingsRail(c, "频谱设置", "先设采集与分析，再选选区或测量；每组单独应用", &s.settingsScroll, func() {
		if s.analyzer != nil {
			settingsNote(c, fmt.Sprintf("采样率 %.6g Hz · Nyquist %.6g Hz · %d 点 · Δf %.6g Hz · %s 窗 · 窗长 %.6g s", s.analyzer.sampleRate, s.analyzer.sampleRate/2, s.analyzer.size, s.analyzer.sampleRate/float64(s.analyzer.size), s.activeWindow, float64(s.analyzer.size)/s.analyzer.sampleRate))
		}
		settingsSection(c, "采集与分析", "应用后重启分析", func() {
			ui.Row(c).Gap(8).Children(func() {
				settingsField(c, "通道", "频谱通道", &s.Channel, 60)
				settingsField(c, "FFT 点数", "频谱点数", &s.Size, 82)
				settingsField(c, "重叠 %", "频谱重叠率百分比", &s.Overlap, 70)
			})
			ui.Row(c).Gap(8).Children(func() {
				if !m.scopeVirtualConfigured() && !m.recording.replayDisplay {
					settingsField(c, "指定采样率 Hz（实测前回退）", "频谱采样率 Hz", &s.Rate, 110)
				}
				settingsField(c, "平均次数", "频谱平均次数", &s.Average, 82)
			})
			settingsSelect(c, "窗函数", "频谱窗函数", &s.Window, []string{"矩形", "Hann", "Blackman-Harris", "Flat-top"}, settingsControlWidth)
			settingsSelect(c, "数值", "频谱数值", &s.Quantity, []string{"峰值", "RMS", "PSD", "ASD"}, settingsControlWidth)
			ui.Row(c).Gap(12).Children(func() {
				components.Checkbox(c, &s.RemoveDC, "去直流")
				components.Checkbox(c, &s.Hold, "峰值保持")
			})
			settingsAction(c, "应用频谱设置", true, m.spectrumApply)
			settingsNote(c, "应用会按新时间基准重新采集，并清除参考曲线")
		})
		settingsSection(c, "显示", "随应用生效", func() {
			ui.Row(c).Gap(8).Children(func() {
				settingsSelect(c, "幅度刻度", "幅度刻度", &s.Scale, []string{"线性", "dB"}, 120)
				settingsSelect(c, "频率刻度", "频率刻度", &s.FrequencyScale, []string{"线性", "对数"}, 120)
			})
			ui.Row(c).Gap(8).Children(func() {
				settingsField(c, "频率下限 Hz", "频率下限", &s.FreqLow, 100)
				settingsField(c, "频率上限 Hz", "频率上限", &s.FreqHigh, 100)
			})
			settingsNote(c, "频率范围 0–0 为自动；对数刻度不含 DC")
			ui.Row(c).Gap(8).Children(func() {
				settingsField(c, "dB 参考值", "dB 参考值", &s.DBReference, 76)
				settingsField(c, "dB 下限", "dB 显示下限", &s.DBMin, 76)
				settingsField(c, "dB 上限", "dB 显示上限", &s.DBMax, 76)
			})
			unit := "输入单位"
			if s.activeQuantity == "PSD" {
				unit = "输入单位²/Hz"
			} else if s.activeQuantity == "ASD" {
				unit = "输入单位/√Hz"
			}
			settingsNote(c, "dB 参考值单位："+unit+"；dB 上下限就是纵轴范围")
		})
		settingsSection(c, "选区", "需先暂停", func() {
			selectionLabel := "暂无保留帧"
			if m.Scope.count > 0 {
				selectionLabel = fmt.Sprintf("保留帧 0–%d（含首尾）", m.Scope.count-1)
			}
			settingsNote(c, selectionLabel+"；也可在波形上点两点选区")
			ui.Row(c).Gap(8).Children(func() {
				settingsField(c, "起点", "选区起点", &s.Start, 100)
				settingsField(c, "终点", "选区终点", &s.End, 100)
			})
			settingsSelect(c, "选区分析方式", "选区分析方式", &s.SelectionMode, []string{"分窗时频", "选区整体频谱"}, settingsControlWidth)
			settingsNote(c, "整体频谱要求选区长度等于 FFT 点数；分窗时频忽略末尾不足一窗的样本")
			settingsAction(c, "分析选区", false, m.spectrumSelection)
		})
		settingsSection(c, "测量", "最新原始帧", func() {
			components.Checkbox(c, &s.Interpolate, "峰值频率三点插值（保留原频点）")
			settingsNote(c, "峰值幅度取自单个频点；插值只估计频率，不估计幅度")
			ui.Row(c).Gap(8).Children(func() {
				settingsField(c, "频带下限 Hz", "频带下限", &s.BandLow, 100)
				settingsField(c, "频带上限 Hz", "频带上限", &s.BandHigh, 100)
			})
			ui.Row(c).Gap(8).Children(func() {
				settingsField(c, "THD 基频 Hz", "THD 基频", &s.Fundamental, 95)
				settingsField(c, "谐波阶数", "THD 谐波阶数", &s.Harmonics, 70)
				settingsField(c, "半宽频点", "THD 积分半宽", &s.HalfWidth, 70)
			})
			settingsAction(c, "计算测量", false, m.spectrumMeasure)
		})
		settingsSection(c, "参考与导出", "只影响显示与文件", func() {
			ui.Row(c).Gap(8).Children(func() {
				if components.Button(c, "保存参考", components.ButtonSecondary).Width(128).Clicked() {
					s.plot.CaptureReference()
				}
				if components.Button(c, "清除参考", components.ButtonSecondary).Width(128).Clicked() {
					s.plot.ClearReference()
				}
			})
			m.renderSpectrumExport(c)
		})
	})
}

func spectrumInput(c *ui.Context, caption, label string, value *string, width float32) {
	ui.Column(c).Gap(3).Children(func() {
		components.Text(c, caption).FontSize(11)
		components.TextBox(c, value, components.TextBoxOptions{}).Width(width).Label(label)
	})
}
