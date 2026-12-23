package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/uikit"
)

func (m *Model) renderSpectrumTab(c *ui.Context) {
	s := &m.spectrum
	if !m.spectrumTabSeen {
		m.spectrumTabSeen = true
		if s.analyzer == nil && m.liveTelemetry {
			m.spectrumStart()
		}
	}
	// Display settings are axis configuration, not acquisition: applying them on
	// every build is what makes the drawn axes match the fields in 显示.
	m.spectrumDisplay()
	t := c.Theme()
	ui.Column(c).Grow(1).Fill().Gap(8).Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			components.Text(c, "频谱分析").FontSize(11).Bold().SingleLine()
			selectField(c, &s.Mode, []string{"频谱", "时频图"}, "频谱显示模式").Width(76)
			if components.Button(c, m.SpectrumPauseLabel(), components.ButtonSecondary).Clicked() {
				m.SpectrumTogglePause()
			}
			oldSize := s.Size
			selectField(c, &s.Size, spectrumFFTSizes, "频谱点数").Width(70)
			if s.Size != oldSize && s.analyzer != nil {
				m.spectrumApply()
			}
			spanBox := components.TextBox(c, &s.Span, components.TextBoxOptions{}).Width(70).Label("频谱有效带宽 Hz").
				Placeholder("带宽 Hz")
			if spanBox.Submitted() && s.analyzer != nil {
				m.spectrumApply()
			}
			oldScale := s.Scale
			selectField(c, &s.Scale, []string{"线性", "dB"}, "幅度刻度").Width(60)
			if s.Scale != oldScale {
				m.spectrumDisplay()
			}
			s.Channel = m.spectrumChannelValue(s.Channel)
			if idx, ok := spectrumChannelIndex(s.Channel); ok && len(m.captureOrder) > 0 && idx-1 < len(m.captureOrder) {
				s.channel = idx - 1
			}
			oldChannel := s.Channel
			m.multiSelectChannelDropdown(c, 92)
			if s.Channel != oldChannel && s.analyzer != nil {
				m.spectrumApply()
			}
			// Axis controls sit beside the plot they act on: the same window can
			// also be zoomed with the wheel, panned by dragging and reset by a
			// double click, and every route writes the 显示 fields.
			if components.Button(c, "缩小", components.ButtonSecondary).Width(64).Clicked() {
				m.spectrumZoom(1.6)
			}
			if components.Button(c, "放大", components.ButtonSecondary).Width(64).Clicked() {
				m.spectrumZoom(1 / 1.6)
			}
			if components.Button(c, "全带宽", components.ButtonSecondary).Width(64).Clicked() {
				m.spectrumResetZoom()
			}
			ui.Spacer(c)
			if s.analyzer == nil {
				if components.Button(c, "启动频谱分析", components.ButtonSecondary).Clicked() {
					m.spectrumStart()
				}
			}
			if components.Button(c, settingsToggleLabel(s.Advanced), components.ButtonSecondary).Clicked() {
				s.Advanced = !s.Advanced
			}
		})
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			components.Text(c, m.spectrumParamText()).FontSize(11).TextColor(t.TextMuted).SingleLine()
			if window := m.spectrumWindowText(); window != "" {
				ui.Spacer(c)
				components.Text(c, window).FontSize(11).TextColor(t.TextMuted).SingleLine()
			}
		})
		// One notice line instead of one row per condition: the plot keeps the
		// height, and a warning colour is reserved for lines that ask for action.
		if notice, warning := m.spectrumNoticeText(); notice != "" {
			color := t.TextMuted
			if warning {
				color = t.Warning
			}
			components.Text(c, notice).FontSize(11).TextColor(color).SingleLine()
		}
		ui.Row(c).Grow(1).Fill().Gap(8).Children(func() {
			ui.Column(c).Grow(1).Fill().Gap(8).Children(func() {
				ui.Column(c).Grow(1).Fill().Background(t.Surface).Border(1, t.Border).Padding(8).Gap(6).Children(func() {
					if s.Mode == "时频图" {
						s.plot.SetMode(uikit.SpectrumHeatmap)
					} else {
						s.plot.SetMode(uikit.SpectrumLine)
					}
					x, y := s.spectrumAxisLabels()
					s.plot.SetAxisLabels(x, y)
					s.plot.SetPrimaryLabel(m.spectrumChannelLabel(s.channel))
					s.plot.View(c).Grow(1).Fill()
					if len(s.overlays) > 0 && len(s.ChannelReadouts) > 0 {
						// One reading per selected parameter, next to its colour: the
						// primary measurement line alone described only CH1 and made the
						// other visible peaks look unmeasured.
						ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
							for _, ro := range s.ChannelReadouts {
								color := uikit.SeriesColor(ro.Channel)
								if ro.Channel == s.channel {
									color = t.Accent
								}
								ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
									ui.Box(c).Size(10, 10).Radius(2).Background(color)
									components.Text(c, ro.Label+"  "+ro.Value).FontSize(10).TextColor(t.Text).SingleLine()
								})
							}
						})
					} else if s.Mode != "时频图" && len(s.overlays) > 0 {
						ui.Row(c).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
							ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
								ui.Box(c).Size(10, 10).Radius(2).Background(t.Accent)
								components.Text(c, m.spectrumChannelLabel(s.channel)).FontSize(10).TextColor(t.Text).SingleLine()
							})
							for i := range s.overlays {
								channel := s.overlays[i].channel
								label := fmt.Sprintf("CH%d", channel+1)
								if channel >= 0 && channel < len(m.captureOrder) {
									label += " · " + m.captureOrder[channel]
								}
								color := uikit.SeriesColor(channel)
								ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
									ui.Box(c).Size(10, 10).Radius(2).Background(color)
									components.Text(c, label).FontSize(10).TextColor(t.Text).SingleLine()
								})
							}
						})
					}
					// Single-channel readings keep the detailed primary measurement;
					// multi-channel pages show each selected parameter above instead.
					if len(s.overlays) == 0 && s.Measurement != "" {
						components.Text(c, s.Measurement).FontSize(11).TextColor(t.Text).SingleLine()
					}
				})
			})
			if s.Advanced {
				m.renderSpectrumSettings(c)
			}
		})
	})
}

// spectrumParamText is the one line of applied acquisition numbers above the
// plot, one short token per setting. Everything else the chart states through
// its axis labels and tick values.
func (m *Model) spectrumParamText() string {
	s := &m.spectrum
	if s.analyzer == nil {
		return "频谱未启动：点“启动频谱分析”，或连接虚拟设备自动启动"
	}
	rate := fmt.Sprintf("采样率 %.5g Hz", s.analyzer.SampleRate())
	if source := s.source; source == "" || source == spectrumSourceForm || source == spectrumSourceArrival {
		rate += "（假定）"
	}
	parts := []string{
		m.spectrumChannelLabel(s.channel),
		rate,
		fmt.Sprintf("频点间隔 %.4g Hz", s.analyzer.SampleRate()/float64(s.analyzer.Size())),
		s.activeWindow,
	}
	if s.decimateFactor > 1 {
		parts = append(parts, fmt.Sprintf("抽取 %d× · 有效采样率 %.6g Hz · 带宽 %.6g Hz", s.decimateFactor, s.analyzer.SampleRate(), s.analyzer.SampleRate()/2))
	} else if s.activeSpan > 0 {
		parts = append(parts, fmt.Sprintf("带宽 %.6g Hz", s.analyzer.SampleRate()/2))
	}
	if s.overlap > 0 {
		parts = append(parts, fmt.Sprintf("%g%% 重叠", 100*float64(s.overlap)/float64(s.size)))
	}
	if s.activeAverage > 1 {
		parts = append(parts, fmt.Sprintf("平均 %d 次", s.activeAverage))
	}
	if s.activeHold {
		parts = append(parts, "峰值保持")
	}
	if s.activeQuantity != "峰值" {
		parts = append(parts, s.activeQuantity)
	}
	if len(s.overlays) > 0 {
		parts = append(parts, fmt.Sprintf("叠加 %d 通道", len(s.overlays)))
	}
	if s.lastPadded > 0 {
		parts = append(parts, fmt.Sprintf("%d 点零填充", s.lastPadded))
	}
	if s.Mode == "时频图" {
		parts = append(parts, fmt.Sprintf("%d 窗", len(s.history)))
	}
	return strings.Join(parts, " · ")
}

// spectrumNoticeText collects everything the page has to report on one line: a
// time base the spectrum cannot analyse, the last status phrase and a display
// setting the plot refused. Joining them keeps the chart from being pushed down
// by a stack of near-empty rows; the caller only colours the line as a warning
// when one of the parts asks for action.
func (m *Model) spectrumNoticeText() (text string, warning bool) {
	s := &m.spectrum
	var parts []string
	if m.selectionMsg != "" {
		parts = append(parts, m.selectionMsg)
	}
	if s.ConfigError != "" {
		parts = append(parts, s.ConfigError)
		warning = true
	}
	if s.Message != "" && s.Message != s.ConfigError {
		parts = append(parts, s.Message)
	}
	if s.DisplayError != "" {
		parts = append(parts, s.DisplayError)
		warning = true
	}
	return strings.Join(parts, "；"), warning
}

func (m *Model) renderSpectrumSettings(c *ui.Context) {
	s := &m.spectrum
	settingsRail(c, "频谱设置", "采集与分析需应用；显示即时生效", &s.settingsScroll, func() {
		if s.analyzer != nil {
			// The header keeps one short token per applied setting; the evidence
			// behind the rate (source, cadence, gaps, aliasing caveat) lives here,
			// where it can wrap and be re-read without costing the plot a row.
			settingsNote(c, m.spectrumTimeBaseText())
			settingsNote(c, fmt.Sprintf("%d 点 · Δf %.6g Hz · %s 窗 · 窗长 %.6g s", s.analyzer.Size(), s.analyzer.SampleRate()/float64(s.analyzer.Size()), s.activeWindow, float64(s.analyzer.Size())/s.analyzer.SampleRate()))
			if s.decimateFactor > 1 {
				settingsNote(c, fmt.Sprintf("抽取 %d× · 有效采样率 %.6g Hz · 带宽 %.6g Hz", s.decimateFactor, s.analyzer.SampleRate(), s.analyzer.SampleRate()/2))
			} else if s.activeSpan > 0 {
				settingsNote(c, fmt.Sprintf("带宽 %.6g Hz", s.analyzer.SampleRate()/2))
			}
		}
		settingsSection(c, "采集与分析", "应用后重启分析", func() {
			s.Channel = m.spectrumChannelValue(s.Channel)
			// Keep the active channel index aligned with the form so the
			// multi-select drop-down shows the chosen primary row.
			if idx, ok := spectrumChannelIndex(s.Channel); ok && len(m.captureOrder) > 0 && idx-1 < len(m.captureOrder) {
				s.channel = idx - 1
			}
			ui.Row(c).Gap(8).Children(func() {
				oldSize := s.Size
				settingsSelect(c, "FFT 点数", "频谱点数", &s.Size, spectrumFFTSizes, 82)
				if s.Size != oldSize && s.analyzer != nil {
					m.spectrumApply()
				}
				settingsField(c, "重叠 %", "频谱重叠率百分比", &s.Overlap, 70)
			})
			ui.Row(c).Gap(8).Children(func() {
				settingsField(c, "有效带宽 Hz（留空或 0 = 全带宽）", "频谱有效带宽 Hz", &s.Span, 110)
				settingsField(c, "平均次数", "频谱平均次数", &s.Average, 82)
			})
			ui.Row(c).Gap(8).Children(func() {
				if !m.virtualDeviceConfigured() && !m.recording.replayDisplay {
					settingsField(c, "采样率 Hz", "频谱采样率 Hz", &s.Rate, 110)
				}
				oldWindow, oldQuantity := s.Window, s.Quantity
				settingsSelect(c, "窗函数", "频谱窗函数", &s.Window, []string{"矩形", "Hann", "Blackman-Harris", "Flat-top"}, 130)
				settingsSelect(c, "数值", "频谱数值", &s.Quantity, []string{"峰值", "RMS", "PSD", "ASD"}, 130)
				if (s.Window != oldWindow || s.Quantity != oldQuantity) && s.analyzer != nil {
					m.spectrumApply()
				}
			})
			ui.Row(c).Gap(12).Children(func() {
				components.Checkbox(c, &s.RemoveDC, "去直流")
				components.Checkbox(c, &s.Hold, "峰值保持")
			})
			settingsAction(c, "应用频谱设置", true, m.spectrumApply)
		})
		settingsSection(c, "显示", "坐标轴配置即时生效", func() {
			ui.Row(c).Gap(8).Children(func() {
				oldScale := s.Scale
				settingsSelect(c, "幅度刻度", "幅度刻度", &s.Scale, []string{"线性", "dB"}, 120)
				if s.Scale != oldScale {
					m.spectrumDisplay()
				}
				settingsSelect(c, "频率刻度", "频率刻度", &s.FrequencyScale, []string{"线性", "对数"}, 120)
			})
			settingsField(c, "平滑 %", "频谱平滑", &s.Smooth, 100)
			ui.Row(c).Gap(8).Children(func() {
				settingsField(c, "频率下限 Hz", "频率下限", &s.FreqLow, 100)
				settingsField(c, "频率上限 Hz", "频率上限", &s.FreqHigh, 100)
			})

			if s.Scale != "dB" {
				ui.Row(c).Gap(8).Children(func() {
					settingsField(c, "幅度下限", "幅度下限", &s.AmpMin, 100)
					settingsField(c, "幅度上限", "幅度上限", &s.AmpMax, 100)
				})

			}
			ui.Row(c).Gap(8).Children(func() {
				settingsField(c, "dB 参考值", "dB 参考值", &s.DBReference, 76)
				settingsField(c, "dB 下限", "dB 显示下限", &s.DBMin, 76)
				settingsField(c, "dB 上限", "dB 显示上限", &s.DBMax, 76)
			})

		})
		settingsSection(c, "选区", "自动暂停", func() {
			settingsNote(c, m.spectrumSelectionPreview())
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				settingsField(c, "起点（样本序号）", "选区起点", &s.Start, 100)
				settingsField(c, "终点（样本序号）", "选区终点", &s.End, 100)
				if components.Button(c, "全选", components.ButtonSecondary).Width(70).Clicked() {
					m.spectrumSelectAll()
				}
			})

			settingsSelect(c, "选区分析方式", "选区分析方式", &s.SelectionMode, []string{"分窗时频", "选区整体频谱"}, settingsControlWidth)

			settingsAction(c, "分析选区", false, m.spectrumSelection)
			if s.SelectionMessage != "" {
				components.Text(c, s.SelectionMessage).FontSize(10).TextColor(c.Theme().Warning).Width(settingsControlWidth)
			}
		})
		settingsSection(c, "测量", "峰值随显示；功率/THD 取原始帧", func() {
			components.Checkbox(c, &s.Interpolate, "峰值频率三点插值（保留原频点）")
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

// multiSelectChannelDropdown is the spectrum channel control: one drop-down
// listing every parsed channel, with checkboxes so any set of channels can be
// chosen without a long checkbox column pushing the axis settings out of view.
func (m *Model) multiSelectChannelDropdown(c *ui.Context, width float32) {
	s := &m.spectrum
	multiSelectDropdown(c, "频谱通道", m.spectrumChannelSummary(), m.spectrumChannelPickOptions(),
		&s.channelMenu, width, func(i int, on bool) {
			m.setSpectrumChannelSelected(i, on)
		})
}

func spectrumInput(c *ui.Context, caption, label string, value *string, width float32) {
	ui.Column(c).Gap(3).Children(func() {
		components.Text(c, caption).FontSize(11)
		components.TextBox(c, value, components.TextBoxOptions{}).Width(width).Label(label)
	})
}
