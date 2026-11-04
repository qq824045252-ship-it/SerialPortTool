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
			components.Text(c, "频谱分析").FontSize(15).Bold()
			selectField(c, &s.Mode, []string{"频谱", "时频图"}, "频谱显示模式").Width(100)
			if components.Button(c, m.ScopePauseLabel(), components.ButtonSecondary).Clicked() {
				m.ScopeTogglePause()
			}
			label := "设置与工具 ▾"
			if s.Advanced {
				label = "关闭设置 ▴"
			}
			if components.Button(c, label, components.ButtonSecondary).Clicked() {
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
	t := c.Theme()
	ui.Column(c).Width(330).Shrink(0).AlignSelf(ui.Stretch).Background(t.Surface).Border(1, t.Border).Padding(10).Gap(8).Children(func() {
		components.Text(c, "设置与工具").FontSize(14).Bold()
		components.Text(c, "更改分析参数后，请点击应用设置").FontSize(11).TextColor(t.TextMuted)
		ui.Scroll(c).Grow(1).Fill().TrackScroll(&s.settingsScroll).Children(func() {
			ui.Column(c).Fill().Gap(10).Children(func() {
				if s.analyzer != nil {
					components.Text(c, fmt.Sprintf("采样率 %.6g Hz · Nyquist %.6g Hz · %d 点 · Δf %.6g Hz · %s 窗 · 窗长 %.6g s", s.analyzer.sampleRate, s.analyzer.sampleRate/2, s.analyzer.size, s.analyzer.sampleRate/float64(s.analyzer.size), s.activeWindow, float64(s.analyzer.size)/s.analyzer.sampleRate)).FontSize(11).TextColor(t.TextMuted)
				}
				components.Text(c, "频点间隔不等于实际分辨能力；窗函数和观测时长影响相邻信号区分。").FontSize(11).TextColor(t.TextMuted)
				components.Text(c, "采集与分析").FontSize(13).Bold()
				ui.Row(c).Gap(8).Children(func() {
					spectrumInput(c, "通道", "频谱通道", &s.Channel, 60)
					spectrumInput(c, "FFT 点数", "频谱点数", &s.Size, 85)
					spectrumInput(c, "重叠 %", "频谱重叠率百分比", &s.Overlap, 75)
				})
				ui.Row(c).Gap(8).Children(func() {
					if !m.scopeVirtualConfigured() && !m.recording.replayDisplay {
						spectrumInput(c, "指定采样率 Hz（实测前回退）", "频谱采样率 Hz", &s.Rate, 110)
					}
					spectrumInput(c, "平均次数", "频谱平均次数", &s.Average, 85)
				})
				ui.Row(c).Gap(8).Children(func() {
					ui.Column(c).Gap(3).Children(func() {
						components.Text(c, "窗函数").FontSize(11)
						selectField(c, &s.Window, []string{"矩形", "Hann", "Blackman-Harris", "Flat-top"}, "频谱窗函数").Width(145)
					})
					ui.Column(c).Gap(3).Children(func() {
						components.Text(c, "数值").FontSize(11)
						selectField(c, &s.Quantity, []string{"峰值", "RMS", "PSD", "ASD"}, "频谱数值").Width(90)
					})
				})
				ui.Row(c).Gap(12).Children(func() {
					components.Checkbox(c, &s.RemoveDC, "去直流")
					components.Checkbox(c, &s.Hold, "峰值保持")
				})
				components.Text(c, "显示范围与刻度").FontSize(13).Bold()
				ui.Row(c).Gap(8).Children(func() {
					ui.Column(c).Gap(3).Children(func() {
						components.Text(c, "幅度刻度").FontSize(11)
						selectField(c, &s.Scale, []string{"线性", "dB"}, "幅度刻度").Width(100)
					})
					ui.Column(c).Gap(3).Children(func() {
						components.Text(c, "频率刻度").FontSize(11)
						selectField(c, &s.FrequencyScale, []string{"线性", "对数"}, "频率刻度").Width(100)
					})
				})
				ui.Row(c).Gap(8).Children(func() {
					spectrumInput(c, "频率下限 Hz", "频率下限", &s.FreqLow, 105)
					spectrumInput(c, "频率上限 Hz", "频率上限", &s.FreqHigh, 105)
				})
				components.Text(c, "频率范围 0–0 为自动范围").FontSize(11).TextColor(t.TextMuted)
				ui.Row(c).Gap(8).Children(func() {
					spectrumInput(c, "dB 参考值", "dB 参考值", &s.DBReference, 80)
					spectrumInput(c, "dB 下限", "dB 显示下限", &s.DBMin, 80)
					spectrumInput(c, "dB 上限", "dB 显示上限", &s.DBMax, 80)
				})
				unit := "输入单位"
				if s.activeQuantity == "PSD" {
					unit = "输入单位²/Hz"
				} else if s.activeQuantity == "ASD" {
					unit = "输入单位/√Hz"
				}
				components.Text(c, "dB 参考值单位："+unit).FontSize(11).TextColor(t.TextMuted)
				if components.Button(c, "应用频谱设置", components.ButtonPrimary).Clicked() {
					m.spectrumApply()
				}
				components.Text(c, "应用设置会清除参考曲线").FontSize(11).TextColor(t.TextMuted)
				components.Text(c, "暂停选区").FontSize(13).Bold()
				selectionLabel := "暂无保留帧"
				if m.Scope.count > 0 {
					selectionLabel = fmt.Sprintf("保留帧 0–%d（含首尾）", m.Scope.count-1)
				}
				components.Text(c, selectionLabel+"；也可在波形上选点").FontSize(11).TextColor(t.TextMuted)
				ui.Row(c).Gap(8).Children(func() {
					spectrumInput(c, "起点", "选区起点", &s.Start, 85)
					spectrumInput(c, "终点", "选区终点", &s.End, 85)
				})
				components.Text(c, "选区分析方式").FontSize(11)
				selectField(c, &s.SelectionMode, []string{"分窗时频", "选区整体频谱"}, "选区分析方式").Width(150)
				components.Text(c, "整体频谱使用全部选中样本：长度须等于 FFT 点数（4–2048，2 的幂）；分窗时频忽略不足一窗的末尾。 ").FontSize(11).TextColor(t.TextMuted)
				if components.Button(c, "分析选区", components.ButtonSecondary).Clicked() {
					m.spectrumSelection()
				}
				components.Text(c, "测量（最新原始帧；不测量平均或峰值保持）").FontSize(13).Bold()
				components.Checkbox(c, &s.Interpolate, "峰值频率三点插值（保留原频点）")
				components.Text(c, "峰值幅度为单个频点幅度；非整频点信号会泄漏到邻点，不能直接视为信号真实幅度。插值仅估计频率，不估计幅度。").FontSize(11).TextColor(t.TextMuted)
				components.Text(c, "弱信号、相邻峰和窗函数可能使频率插值产生偏差。").FontSize(11).TextColor(t.TextMuted)
				ui.Row(c).Gap(8).Children(func() {
					spectrumInput(c, "频带下限 Hz", "频带下限", &s.BandLow, 105)
					spectrumInput(c, "频带上限 Hz", "频带上限", &s.BandHigh, 105)
				})
				ui.Row(c).Gap(8).Children(func() {
					spectrumInput(c, "THD 基频 Hz", "THD 基频", &s.Fundamental, 100)
					spectrumInput(c, "谐波阶数", "THD 谐波阶数", &s.Harmonics, 75)
					spectrumInput(c, "半宽频点", "THD 积分半宽", &s.HalfWidth, 75)
				})
				if components.Button(c, "计算测量", components.ButtonSecondary).Clicked() {
					m.spectrumMeasure()
				}
				components.Text(c, "参考曲线与导出").FontSize(13).Bold()
				ui.Row(c).Gap(8).Children(func() {
					if components.Button(c, "保存参考", components.ButtonSecondary).Clicked() {
						s.plot.CaptureReference()
					}
					if components.Button(c, "清除参考", components.ButtonSecondary).Clicked() {
						s.plot.ClearReference()
					}
				})
				m.renderSpectrumExport(c)
			})
		})
	})
}

func spectrumInput(c *ui.Context, caption, label string, value *string, width float32) {
	ui.Column(c).Gap(3).Children(func() {
		components.Text(c, caption).FontSize(11)
		components.TextBox(c, value, components.TextBoxOptions{}).Width(width).Label(label)
	})
}
