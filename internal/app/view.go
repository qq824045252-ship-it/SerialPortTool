package app

import (
	"fmt"
	"math"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
	"github.com/oneo-me/onevra/source/icons/lucide"
	"github.com/oneo-me/onevra/source/theme"
	"github.com/servi/SerialPortTool/internal/serial"
)

// View renders the entire native user interface with 1:1 replication of the
// Claude warm-canvas editorial web interface, drawn with Onevra components on
// top of the Onevra palette.
func (m *Model) View(c *ui.Context) {
	// Install the Onevra palette for this frame before any widget is built:
	// Onevra components never call SetTheme themselves, and every page builder
	// below (header, sidebar, terminal, chart, file, config) runs inside this
	// call, so they all share the installed palette and its dark variant.
	theme.Apply(c)
	t := c.Theme()

	ui.Column(c).Fill().Background(t.Background).Children(func() {
		// 1. Top Header Bar (Fixed natural height ~48px)
		m.renderHeader(c)

		// 2. Main Two-Column Body (Takes all remaining vertical space)
		ui.Row(c).Grow(1).Fill().Children(func() {
			// Left Sidebar (Fixed 236px width, scrollable, compact)
			m.renderSidebar(c)

			// Right Content Area (Takes remaining width and height). The left
			// inset is 12, not 16: the sidebar's scroll gutter already adds
			// breathing room, and two 16s on its right read as a dead strip
			// between the panels.
			ui.Column(c).Grow(1).Fill().Padding(12, 16, 16, 12).Gap(10).Background(t.Background).Children(func() {
				// Tabs Bar
				ui.Row(c).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Padding(0, 0, 4, 0).Children(func() {
					components.Tabs(c, &m.Tab, components.TabsUnderline, TabLabels...)
				})

				// Active Tab Content (Grow 1, Fill)
				ui.Column(c).Grow(1).Fill().Children(func() {
					switch m.Tab {
					case 0:
						m.renderTerminalTab(c)
					case 1:
						m.renderChartTab(c)
					case 2:
						m.renderFileTab(c)
					case 3:
						m.renderConfigTab(c)
					case 4:
						m.renderScopeTab(c)
					case 5:
						m.renderSpectrumTab(c)
					}
				})
			})
		})
	})
}

// selectField builds a Onevra drop-down over options, bound to *value. The
// label is the drop-down's accessible name. Onevra's Select composes MyGo's
// select behavior with its own themed trigger, panel and options, so the caller
// supplies the content of both parts.
func selectField(c *ui.Context, value *string, options []string, label string) ui.Element {
	sel := components.Select(c, value)
	sel.Trigger.Label(label).Children(func() {
		components.Text(c, *value).SingleLine()
	})
	sel.Popup(func(panel ui.Element) {
		for _, option := range options {
			item := sel.Item(option)
			item.Children(func() {
				components.Text(c, option).SingleLine()
			})
		}
	})
	return sel.Trigger
}

// renderHeader displays the application title, connection status badge, and traffic rate.
func (m *Model) renderHeader(c *ui.Context) {
	t := c.Theme()
	st := m.Session.State()

	ui.Row(c).Padding(10, 16).AlignItems(ui.Center).Background(t.Background).
		BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
		// Title with terracotta plug indicator box
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Box(c).Size(10, 10).Radius(2).Background(t.Accent)
			components.Text(c, "串口助手 (Serial Assistant) - 串口调试助手").
				FontSize(15).Bold().TextColor(t.Text).SingleLine()
		})

		ui.Spacer(c)

		// Connection status badge, tinted by the Onevra status tones.
		var statusText string
		tone := components.BadgeNeutral

		switch st {
		case serial.StateConnected:
			statusText = fmt.Sprintf("已连接 (%s @ %s)", m.SelectedPort, m.SelectedBaud)
			tone = components.BadgeSuccess
		case serial.StateOpening:
			statusText = fmt.Sprintf("正在连接 (%s)...", m.SelectedPort)
			tone = components.BadgeWarning
		case serial.StateClosing:
			statusText = "正在断开..."
			tone = components.BadgeWarning
		case serial.StateError:
			errStr := m.Session.LastErrorString()
			if errStr != "" {
				statusText = fmt.Sprintf("错误: %s", errStr)
			} else {
				statusText = "连接出错"
			}
			tone = components.BadgeDanger
		default:
			statusText = "○ 未连接"
		}

		components.Badge(c, statusText, components.BadgeOptions{Tone: tone}).AlignSelf(ui.Center)
	})
}

// renderSidebar renders the left parameter cards with editorial styling.
func (m *Model) renderSidebar(c *ui.Context) {
	t := c.Theme()
	st := m.Session.State()
	stats := m.Session.Stats()
	isConnected := st == serial.StateConnected
	isBusy := st == serial.StateOpening || st == serial.StateClosing

	// A connected line keeps moving even when it is silent: the session
	// measures the traffic rates over serial.RateWindow and the meter has to
	// be redrawn when a window closes, or the last reading would stay on
	// screen forever once the device stopped sending. Asking for one frame
	// per window is what turns the numbers back into a live meter.
	if isConnected {
		c.After(serial.RateWindow)
	}

	ui.Column(c).Width(236).Grow(0).FillHeight().Background(t.Background).
		BorderWidth(0, 1, 0, 0).BorderColor(t.Border).Children(func() {
		// Keep a narrow scrollbar gutter inside the sidebar.
		components.ScrollView(c, components.ScrollViewOptions{}).Grow(1).Fill().Children(func() {
			ui.Column(c).Width(232).Shrink(0).Padding(8).Gap(8).Children(func() {
				// Card 1: 串口配置 (Settings) - Clean, consolidated, never off-screen
				renderSectionCard(c, "串口配置 (Settings)", func() {
					// Port Selector with refresh button
					components.Text(c, "串口 (Port)").FontSize(10).TextColor(t.TextMuted).SingleLine()
					ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
						selectField(c, &m.SelectedPort, m.PortNames, "串口").Width(164)
						if components.IconButton(c, lucide.RotateCw(), "刷新串口列表", components.IconButtonPlain).Clicked() {
							m.RefreshPorts()
						}
					})

					// Port details label
					components.Text(c, m.SelectedPortDetails()).FontSize(10).TextColor(t.TextMuted).SingleLine()

					// Baud Rate
					components.Text(c, "波特率 (Baud Rate)").FontSize(10).TextColor(t.TextMuted).SingleLine()
					selectField(c, &m.SelectedBaud, BaudRateOptions, "波特率").Width(200)
					if m.SelectedBaud == "自定义" {
						components.TextBox(c, &m.CustomBaud, components.TextBoxOptions{}).
							Placeholder("输入波特率 (如 2000000)").Width(200).Label("自定义波特率")
					}

					// The sampling rate is a property of the simulated device,
					// not of a serial line: a real port's byte rate follows
					// its baud rate and the traffic on the wire, so offering
					// this control for a COM port invited a setting that
					// could never take effect. It is listed only while the
					// virtual device is the selected port.
					if m.SelectedPort == serial.VirtualIOTPortName {
						components.Text(c, "虚拟设备采样率").FontSize(10).TextColor(t.TextMuted).SingleLine()
						oldRate := m.SelectedRate
						selectField(c, &m.SelectedRate, m.streamingRateOptions(), "虚拟设备采样率").Width(200)
						if m.SelectedRate != oldRate {
							m.SetStreamingRate(m.SelectedRate)
						}
						ui.Row(c).Gap(4).Children(func() {
							components.TextBox(c, &m.CustomStreamingRate, components.TextBoxOptions{}).Width(125).Placeholder("1–1000 Hz").Label("自定义虚拟采样率 Hz")
							if components.Button(c, "设置", components.ButtonSecondary).Clicked() {
								rate, err := strconv.ParseFloat(m.CustomStreamingRate, 64)
								if err != nil || math.IsNaN(rate) || math.IsInf(rate, 0) || rate < 1 || rate > 1000 {
									m.StatusMessage = "虚拟设备采样率须在 1–1000 Hz 之间"
									m.StatusIsError = true
								} else {
									m.SetStreamingRate(strconv.FormatFloat(rate, 'f', -1, 64) + " Hz (自定义)")
									m.StatusMessage = "虚拟设备采样率已设置"
									m.StatusIsError = false
								}
							}
						})
						rate, err := strconv.ParseFloat(m.CustomStreamingRate, 64)
						invalid := m.CustomStreamingRate != "" && (err != nil || math.IsNaN(rate) || math.IsInf(rate, 0) || rate < 1 || rate > 1000)
						if invalid {
							components.Text(c, "无效输入：请输入 1–1000 Hz").FontSize(10).Bold().TextColor(t.Danger).SingleLine()
						}
						rateLabel := "连接后使用"
						if isConnected && m.Session.Settings().Port == serial.VirtualIOTPortName {
							rateLabel = "当前生效"
						}
						components.Text(c, fmt.Sprintf("%s：%.6g Hz", rateLabel, 1/streamingInterval(m.SelectedRate).Seconds())).FontSize(10).Bold().TextColor(t.TextMuted).SingleLine()
					}

					// Data bits, parity, stop bits and flow control share two
					// compact rows: four full-width fields would push the
					// statistics card below the fold on a 760-point window.
					compact := func(label string, value *string, options []string) {
						ui.Column(c).Width(96).Gap(2).Children(func() {
							components.Text(c, label).FontSize(10).TextColor(t.TextMuted).SingleLine()
							selectField(c, value, options, label).Width(96)
						})
					}
					ui.Row(c).Gap(8).Children(func() {
						compact("数据位", &m.SelectedDataBits, DataBitsOptions)
						compact("校验位", &m.SelectedParity, ParityOptions)
					})
					ui.Row(c).Gap(8).Children(func() {
						compact("停止位", &m.SelectedStopBits, StopBitsOptions)
						compact("流控", &m.SelectedFlow, FlowOptions)
					})

					// Connect / Disconnect Action Button (Full width, bold, never truncated)
					switch {
					case isConnected:
						if components.Button(c, "断开连接 (Close)", components.ButtonSecondary).
							Width(200).Background(t.Danger).TextColor(t.AccentText).Clicked() {
							m.ToggleConnection()
						}
					case isBusy:
						components.Button(c, "处理中...", components.ButtonSecondary).Width(200).Disabled(true)
					default:
						if components.Button(c, "打开串口 (Open)", components.ButtonPrimary).Width(200).Clicked() {
							m.ToggleConnection()
						}
					}

					// Modem control lines: one compact row instead of a divider
					// plus a label, so the statistics card stays above the fold.
					if isConnected {
						ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
							components.Text(c, "信号").FontSize(10).TextColor(t.TextMuted).SingleLine().Shrink(0)
							oldDTR := m.DTR
							components.Checkbox(c, &m.DTR, "DTR")
							if m.DTR != oldDTR {
								m.SetDTR(m.DTR)
							}

							oldRTS := m.RTS
							components.Checkbox(c, &m.RTS, "RTS")
							if m.RTS != oldRTS {
								m.SetRTS(m.RTS)
							}
						})
					}
				})

				// Card 2: 收发统计 (Statistics)
				renderSectionCard(c, "收发统计", func() {
					// 2x2 Stats Grid
					ui.Row(c).Gap(6).Children(func() {
						renderStatItem(c, "发送 (TX)", FormatBytes(stats.TXBytes), t.Accent)
						renderStatItem(c, "接收 (RX)", FormatBytes(stats.RXBytes), t.Success)
					})
					ui.Row(c).Gap(6).Children(func() {
						renderStatItem(c, "发送包数", strconv.FormatUint(stats.TXPackets, 10), t.Accent)
						renderStatItem(c, "接收次数", strconv.FormatUint(stats.RXReads, 10), t.Success)
					})

					// Realtime traffic bar. Onevra intentionally omits a meter, so
					// this stays a Box composition in the theme's own colors.
					txRate, rxRate := m.TrafficRates()
					ui.Column(c).Background(t.Background).Border(1, t.Border).
						Radius(6).Padding(5, 7).Gap(3).Children(func() {
						ui.Row(c).Gap(6).Children(func() {
							components.Text(c, "实时流量").FontSize(10).TextColor(t.TextMuted).SingleLine().Shrink(0)
							ui.Spacer(c)
							rateStr := fmt.Sprintf("TX %s · RX %s",
								FormatTrafficRate(txRate), FormatTrafficRate(rxRate))
							components.Text(c, rateStr).FontSize(10).TextColor(t.Text).SingleLine().Shrink(0)
						})
						// Traffic track
						ui.Row(c).Height(5).Radius(2.5).Background(t.SurfaceHover).Children(func() {
							// 256 KB/s full scale: the fastest telemetry the
							// app offers (500 Hz x 20 channels, ~130 KB/s)
							// sits at about half the track, so the bar keeps
							// room to grow instead of pinning at full width
							// the moment the device runs at its top rate.
							const maxBarRate = 256 * 1024.0
							var txW float32 = 0
							var rxW float32 = 0
							if txRate > 0 {
								frac := math.Min(1.0, txRate/maxBarRate)
								txW = float32(frac * 100)
								if txW < 4 {
									txW = 4
								}
							}
							if rxRate > 0 {
								frac := math.Min(1.0, rxRate/maxBarRate)
								rxW = float32(frac * 100)
								if rxW < 4 {
									rxW = 4
								}
							}
							if txW > 0 {
								ui.Box(c).Height(5).Radius(2.5).Background(t.Accent).Width(txW)
							}
							if rxW > 0 {
								ui.Box(c).Height(5).Radius(2.5).Background(t.Success).Width(rxW)
							}
						})
					})

					if stats.OverflowBytes > 0 {
						components.Text(c, fmt.Sprintf("溢出: %s", FormatBytes(stats.OverflowBytes))).
							FontSize(9).Bold().TextColor(t.Danger).SingleLine()
					}

					if components.Button(c, "重置统计", components.ButtonSecondary).Width(200).Clicked() {
						m.ClearCounters()
					}
				})

				// Breathing room so the last card never sits flush against
				// the clipped edge of the scroll viewport.
				ui.Box(c).Height(4)
			})
		})
	})
}

// renderTerminalTab renders the terminal console and send bar with editorial cards.
func (m *Model) renderTerminalTab(c *ui.Context) {
	t := c.Theme()

	ui.Column(c).Grow(1).Fill().Gap(8).Children(func() {
		// 1. Terminal Container Card (Takes all remaining vertical space)
		ui.Column(c).Grow(1).Fill().Background(t.Surface).
			Border(1, t.Border).
			Radius(10).Padding(6, 8, 6, 8).Gap(4).Children(func() {
			// Terminal Toolbar. Onevra's controls are wider than MyGo's, so the
			// row wraps on a narrow window instead of clipping the last action.
			ui.Row(c).Padding(4, 10).Radius(6).Background(t.SurfaceHover).
				Border(1, t.Border).
				AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
				components.Text(c, "显示模式:").FontSize(11).TextColor(t.TextMuted).SingleLine().Shrink(0)
				// ASCII / HEX mode: a two-state choice bound to a persisted
				// bool, shown with Onevra's chosen-segment and quiet faces.
				if !m.HexMode {
					components.Button(c, "ASCII", components.ButtonToolbar)
					if components.Button(c, "HEX", components.ButtonGhost).Clicked() {
						m.HexMode = true
					}
				} else {
					if components.Button(c, "ASCII", components.ButtonGhost).Clicked() {
						m.HexMode = false
					}
					components.Button(c, "HEX", components.ButtonToolbar)
				}

				components.Text(c, "状态:").FontSize(11).TextColor(t.TextMuted).SingleLine().Shrink(0)
				termStatus := "就绪"
				if m.Session.State() == serial.StateConnected {
					termStatus = "接收中"
				}
				if m.Paused {
					termStatus = "已暂停"
				}
				components.Text(c, termStatus).FontSize(11).Bold().TextColor(t.Text).SingleLine()

				oldAuto := m.Autoscroll
				components.Checkbox(c, &m.Autoscroll, "自动滚屏")
				if m.Autoscroll != oldAuto {
					m.Term.SetAutoscroll(m.Autoscroll)
				}

				oldPaused := m.Paused
				components.Checkbox(c, &m.Paused, "暂停接收")
				if m.Paused != oldPaused {
					m.SetPause(m.Paused)
				}

				components.Checkbox(c, &m.ShowTimestamp, "显示时间戳")

				ui.Spacer(c)

				if components.Button(c, "清空终端", components.ButtonSecondary).Clicked() {
					m.ClearTerminal()
				}
			})

			// Terminal Output Frame on the recessed theme surface (Grow 1, Fill).
			// The frame keeps 6/8 px of inset so the first and last visible
			// lines do not sit on the border: text touching a card edge reads
			// as clipped even when the line is whole.
			ui.Column(c).Grow(1).Fill().Background(t.Background).
				Border(1, t.Border).
				Radius(6).Padding(6, 8, 6, 8).Children(func() {
				m.Term.View(c).Grow(1).Fill()
			})
		})

		// 2. Input Area Card (Fixed height, ALWAYS visible at the bottom)
		ui.Column(c).Shrink(0).Background(t.Surface).
			Border(1, t.Border).
			Radius(10).Padding(8, 10).Gap(6).Children(func() {
			// Input Toolbar
			ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
				components.Text(c, "发送模式:").FontSize(11).TextColor(t.TextMuted).SingleLine().Shrink(0)
				// Send ASCII / HEX mode: the same two-state Onevra pair, bound
				// to the persisted SendFormat string.
				if m.SendFormat != "HEX" {
					components.Button(c, "ASCII", components.ButtonToolbar)
					if components.Button(c, "HEX", components.ButtonGhost).Clicked() {
						m.SendFormat = "HEX"
					}
				} else {
					if components.Button(c, "ASCII", components.ButtonGhost).Clicked() {
						m.SendFormat = "ASCII"
					}
					components.Button(c, "HEX", components.ButtonToolbar)
				}

				// Add Newline toggle
				addNewline := m.SendNewline == "CRLF"
				oldNewline := addNewline
				components.Checkbox(c, &addNewline, "添加换行")
				if addNewline != oldNewline {
					if addNewline {
						m.SendNewline = "CRLF"
					} else {
						m.SendNewline = "None"
					}
				}

				// Auto-send toggle
				oldTimed := m.TimedSendEnabled
				components.Checkbox(c, &m.TimedSendEnabled, "定时发送")
				if m.TimedSendEnabled != oldTimed {
					m.SetTimedSend(m.TimedSendEnabled)
				}
				if m.TimedSendEnabled {
					components.Text(c, fmt.Sprintf("(每 %.0f ms)", m.TimedSendIntervalMs)).
						FontSize(11).TextColor(t.Accent).SingleLine()
				}
			})

			// Input Text Field & Action Buttons
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				if len(m.SendHistory) > 0 {
					history := components.Select(c, &m.SendInput)
					history.Trigger.Width(120).Label("发送历史").Children(func() {
						components.Text(c, "发送历史").SingleLine()
					})
					history.Popup(func(panel ui.Element) {
						panel.Width(280).Children(func() {
							components.ScrollView(c, components.ScrollViewOptions{}).Height(180).FillWidth().Children(func() {
								ui.Column(c).FillWidth().Children(func() {
									for _, h := range m.SendHistory {
										item := history.Item(h)
										item.Children(func() {
											components.Text(c, h).SingleLine()
										})
									}
								})
							})
							if components.Button(c, "清空历史", components.ButtonGhost).Clicked() {
								m.SendHistory = nil
							}
						})
					})
				}
				components.TextBox(c, &m.SendInput, components.TextBoxOptions{}).
					Fill().Placeholder("输入要发送的数据 (ASCII 或 HEX)...").Label("发送数据")

				if components.Button(c, "发送 (Send)", components.ButtonPrimary).Width(120).Clicked() {
					_ = m.Send()
				}
				if components.Button(c, "清空", components.ButtonSecondary).Width(60).Clicked() {
					m.SendInput = ""
				}
			})
		})
	})
}

func (m *Model) renderScopeTab(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Grow(1).Fill().Background(t.Surface).Border(1, t.Border).Radius(10).Padding(10).Gap(8).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
			status := "采集中"
			if m.Session.State() != serial.StateConnected {
				status = "未连接"
			}
			if m.Scope == nil {
				status = "未初始化"
			} else if m.Scope.Triggered() {
				status = "采集完成"
			} else if m.ScopePaused {
				status = "已暂停"
			} else if m.Scope.Armed() {
				status = "等待触发 / 采集中"
			}
			components.Text(c, status).FontSize(11).Bold().SingleLine()
			pause := "暂停"
			if m.ScopePaused || (m.Scope != nil && m.Scope.Triggered()) {
				pause = "继续"
			}
			if components.Button(c, pause, components.ButtonSecondary).Clicked() {
				m.ScopeTogglePause()
			}
			if components.Button(c, "清空", components.ButtonSecondary).Clicked() {
				m.ScopeReset()
			}
			armLabel := "应用触发"
			if m.ScopeMode == "单次" {
				armLabel = "单次捕获"
			}
			if components.Button(c, armLabel, components.ButtonPrimary).Clicked() {
				m.ScopeArm()
			}
			settings := "设置 ▾"
			if m.ScopeSettingsOpen {
				settings = "设置 ▴"
			}
			if components.Button(c, settings, components.ButtonSecondary).Clicked() {
				m.ScopeSettingsOpen = !m.ScopeSettingsOpen
			}
			if m.ScopePlot != nil {
				components.Text(c, fmt.Sprintf("显示窗口 %s", m.ScopePlot.Window())).FontSize(11).TextColor(t.TextMuted).SingleLine()
				components.Text(c, fmt.Sprintf("最多 %d 帧", scopeFrameCapacity)).FontSize(11).TextColor(t.TextMuted).SingleLine()
				if m.Scope != nil && m.Scope.interval == 0 {
					components.Text(c, "实际时长取决于帧率").FontSize(11).TextColor(t.TextMuted).SingleLine()
				}
			}
		})
		if m.ScopeSettingsOpen {
			components.ScrollView(c, components.ScrollViewOptions{}).Height(150).FillWidth().Children(func() {
				ui.Column(c).Gap(6).Padding(8).Background(t.SurfaceHover).Radius(6).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
						if m.scopeVirtualLive() {
							components.Text(c, fmt.Sprintf("当前虚拟设备采样率 %.6g Hz", 1/streamingInterval(m.SelectedRate).Seconds())).FontSize(11).SingleLine()
							components.Text(c, "时间基准").FontSize(11).SingleLine()
							selectField(c, &m.ScopeTiming, []string{"接收时间", "固定采样率"}, "时间基准").Width(130)
						} else if m.recording.replayDisplay {
							components.Text(c, "来源：回放时间").FontSize(11).SingleLine()
						} else {
							components.Text(c, "时间基准").FontSize(11).SingleLine()
							selectField(c, &m.ScopeTiming, []string{"接收时间", "固定采样率"}, "时间基准").Width(130)
							components.Text(c, "指定采样率 Hz（实测前回退）").FontSize(11).SingleLine()
							components.TextBox(c, &m.ScopeRate, components.TextBoxOptions{}).Width(80).Label("采样率 Hz")
						}
						components.Text(c, "窗口 s").FontSize(11).SingleLine()
						components.TextBox(c, &m.ScopeWindow, components.TextBoxOptions{}).Width(75).Label("时间窗口 秒")
						if components.Button(c, "应用时间", components.ButtonSecondary).Clicked() {
							m.ScopeApplyTiming()
						}
						components.Text(c, m.cadenceText()).FontSize(11).TextColor(t.TextMuted).SingleLine()
					})
					ui.Row(c).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
						components.Text(c, "通道（从 1 开始）").FontSize(11).SingleLine()
						components.TextBox(c, &m.ScopeChannel, components.TextBoxOptions{}).Width(55).Label("触发及统计通道，从 1 开始")
						if channel, err := strconv.Atoi(m.ScopeChannel); err == nil && m.ScopePlot != nil && channel >= 1 && channel <= m.ScopePlot.ChannelCount() {
							components.Text(c, fmt.Sprintf("图例 %d · %s", channel, m.ScopePlot.Channel(channel-1).Name())).FontSize(11).SingleLine()
						}
						components.Text(c, "触发模式").FontSize(11).SingleLine()
						selectField(c, &m.ScopeMode, []string{"单次", "正常", "自动"}, "触发模式").Width(90)
						selectField(c, &m.ScopeEdge, []string{"上升沿", "下降沿"}, "触发沿").Width(100)
						components.Text(c, "阈值").FontSize(11).SingleLine()
						components.TextBox(c, &m.ScopeLevel, components.TextBoxOptions{}).Width(65).Label("触发阈值")
						components.Text(c, "迟滞").FontSize(11).SingleLine()
						components.TextBox(c, &m.ScopeHysteresis, components.TextBoxOptions{}).Width(65).Label("触发迟滞：上升沿先低于阈值减迟滞，下降沿先高于阈值加迟滞")
						components.Text(c, "前/后帧").FontSize(11).SingleLine()
						components.TextBox(c, &m.ScopePre, components.TextBoxOptions{}).Width(55).Label("触发前帧数")
						components.TextBox(c, &m.ScopePost, components.TextBoxOptions{}).Width(55).Label("触发后帧数")
					})
					ui.Row(c).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
						state := m.scopeCursor()
						if state.triggerKind == "" {
							state.triggerKind, state.pulseMin, state.pulseMax = "边沿", "1ms", "100ms"
						}
						components.Text(c, "触发类型").FontSize(11).SingleLine()
						selectField(c, &state.triggerKind, []string{"边沿", "脉宽"}, "触发类型").Width(100)
						if state.triggerKind == "脉宽" {
							components.Text(c, "脉宽范围（含边界）").FontSize(11).SingleLine()
							components.TextBox(c, &state.pulseMin, components.TextBoxOptions{}).Width(80).Label("最小脉宽")
							components.TextBox(c, &state.pulseMax, components.TextBoxOptions{}).Width(80).Label("最大脉宽")
							components.Text(c, "上升沿=高脉冲，下降沿=低脉冲").FontSize(11).SingleLine()
							components.Text(c, "需应用固定采样率；假设间隔准确且无缺帧").FontSize(11).SingleLine()
						}
					})
					m.RecordingControls(c)
				})
			})
		}
		components.Text(c, m.samplingQualityText()).FontSize(11).TextColor(t.TextMuted).SingleLine()
		if m.ScopeMessage != "" {
			components.Text(c, m.ScopeMessage).FontSize(11).TextColor(t.Text).Bold()
		}
		if m.recording.Message != "" {
			components.Text(c, m.recording.Message).FontSize(11).TextColor(t.Text).Bold()
		}
		ui.Column(c).Grow(1).Fill().Background(t.Background).Border(1, t.Border).Radius(6).Padding(8).Children(func() {
			if m.ScopePlot != nil {
				m.ScopePlot.OnLegendClick = func(channel int) { m.ScopeChannel = strconv.Itoa(channel + 1) }
				m.ScopePlot.View(c).Grow(1).Fill()
			}
		})
		readings := "统计（显示窗口）: 暂无数据"
		if channel, err := strconv.Atoi(m.ScopeChannel); err == nil && m.Scope != nil && channel >= 1 && channel <= m.Scope.channels {
			if values, ok := m.Scope.DisplayWindowMeasurements(channel-1, m.ScopePlot.Window()); ok {
				readings = fmt.Sprintf("CH%d · N %d · 最小 %.4g · 最大 %.4g · 均值 %.4g · RMS %.4g · 峰峰 %.4g", channel, values.Count, values.Min, values.Max, values.Mean, values.RMS, values.PeakToPeak)
				if values.FrequencyAvailable {
					readings += fmt.Sprintf(" · 频率 %.4g Hz", values.FrequencyHz)
				} else {
					readings += " · 频率 --"
				}
				if values.DutyCycleAvailable {
					readings += fmt.Sprintf(" · 占空比 %.4g%%", values.DutyCyclePercent)
				} else {
					readings += " · 占空比 --"
				}
			}
		}
		components.Text(c, readings).FontSize(11).TextColor(t.TextMuted).SingleLine()
		if m.ScopePlot != nil {
			a, b := m.ScopePlot.CursorTimes()
			components.Text(c, m.scopeGraphCursorText(a, b)).FontSize(11).TextColor(t.TextMuted).SingleLine()
		}
	})
}

// renderChartTab renders the 20-channel telemetry waveform chart in an editorial card.
func (m *Model) renderChartTab(c *ui.Context) {
	t := c.Theme()

	ui.Column(c).Grow(1).Fill().Background(t.Surface).
		Border(1, t.Border).
		Radius(10).Padding(10).Gap(8).Children(func() {
		// Chart Toolbar matching public/index.html:1504-1509
		ui.Row(c).Padding(6, 12).Radius(6).Background(t.SurfaceHover).
			Border(1, t.Border).
			AlignItems(ui.Center).Gap(10).Children(func() {
			isPaused := m.ChartPaused
			// Telemetry stats summary on the left
			components.Text(c, fmt.Sprintf("遥测样本: %d", m.Chart.Samples())).
				FontSize(11).Bold().TextColor(t.Text).SingleLine().Shrink(0)
			if !isPaused {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Background(t.Success)
					components.Text(c, "实时采集中").FontSize(10).TextColor(t.Success).SingleLine()
				})
			} else {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Background(t.TextMuted)
					components.Text(c, "已暂停").FontSize(10).TextColor(t.TextMuted).SingleLine()
				})
			}

			ui.Spacer(c)

			// Original 4 Toolbar Buttons from public/index.html:1504-1509:
			if components.Button(c, "清空图表", components.ButtonSecondary).Clicked() {
				m.ClearChart()
			}

			pauseLabel := "暂停"
			if isPaused {
				pauseLabel = "继续"
			}
			if components.Button(c, pauseLabel, components.ButtonSecondary).Clicked() {
				m.ChartPaused = !isPaused
				m.Chart.SetLive(isPaused && m.Chart.Samples() > 0)
			}

			// Series Settings Toggle Button (Matches public/index.html:1507)
			if components.Button(c, "参数显示", components.ButtonSecondary).Clicked() {
				m.ChartSeriesOpen = !m.ChartSeriesOpen
				if m.ChartSeriesOpen {
					m.ChartSettingsOpen = false
				}
			}

			// Chart Settings Toggle Button (Matches public/index.html:1508)
			if components.Button(c, "设置", components.ButtonSecondary).Clicked() {
				m.ChartSettingsOpen = !m.ChartSettingsOpen
				if m.ChartSettingsOpen {
					m.ChartSeriesOpen = false
				}
			}
		})

		// Main Chart Body: Waveform Plot on Left + Toggleable Settings/Series Drawer on Right
		ui.Row(c).Grow(1).Fill().Gap(8).Children(func() {
			// Live Waveform Plot Area on the recessed theme surface (Grow 1, Fill)
			ui.Column(c).Grow(1).Fill().Background(t.Background).
				Border(1, t.Border).
				Radius(6).Padding(8, 12, 8, 8).Children(func() {
				m.Chart.View(c).Grow(1).Fill()
			})

			// 1. Chart Settings Panel (Original web index.html:1511-1610)
			if m.ChartSettingsOpen {
				m.renderChartSettingsPanel(c)
			}

			// 2. Series Settings Panel (Original web index.html:1613-1625)
			if m.ChartSeriesOpen {
				m.renderChartSeriesPanel(c)
			}
		})
	})
}

// renderChartSettingsPanel renders the original Chart Settings Panel matching index.html:1511-1610.
func (m *Model) renderChartSettingsPanel(c *ui.Context) {
	t := c.Theme()

	ui.Column(c).Width(280).Shrink(0).AlignSelf(ui.Stretch).Background(t.Surface).
		Border(1, t.Border).
		Radius(8).Padding(10).Gap(8).Children(func() {
		// Header row with close button
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			renderSectionHeader(c, "图表设置")
			ui.Spacer(c)
			if components.Button(c, "✕", components.ButtonGhost).Clicked() {
				m.ChartSettingsOpen = false
			}
		})

		// Scrollable settings groups
		components.ScrollView(c, components.ScrollViewOptions{}).Grow(1).Fill().Children(func() {
			ui.Column(c).Gap(10).Padding(0, 4, 0, 0).Children(func() {
				// 1. 数据解析 (Data Parsing)
				components.Text(c, "数据分隔符").FontSize(11).Bold().TextColor(t.Text).SingleLine()
				selectField(c, &m.ChartDelimiter, DelimiterOptions, "数据分隔符").Width(250)
				if m.ChartDelimiter == "自定义" {
					components.TextBox(c, &m.CustomDelimiter, components.TextBoxOptions{}).
						Placeholder("输入自定义分隔符...").Width(250).Label("自定义分隔符")
				}

				components.Text(c, "数据格式").FontSize(11).Bold().TextColor(t.Text).SingleLine()
				chartFormats := []string{"CSV (逗号分隔)", "JSON"}
				selectField(c, &m.ChartFormat, chartFormats, "数据格式").Width(250)

				// 2. 显示设置 (Display Settings)
				components.Text(c, "数据点数量 (100-2000)").FontSize(11).Bold().TextColor(t.Text).SingleLine()
				selectField(c, &m.ChartWindow, ChartWindowOptions, "数据点数量").Width(250)

				components.Text(c, "Y轴范围").FontSize(11).Bold().TextColor(t.Text).SingleLine()
				yAxisModes := []string{"自动缩放", "固定范围"}
				selectField(c, &m.ChartYAxisMode, yAxisModes, "Y轴范围").Width(250)

				if m.ChartYAxisMode == "固定范围" {
					ui.Row(c).Gap(8).Children(func() {
						ui.Column(c).Width(120).Gap(2).Children(func() {
							components.Text(c, "最小值").FontSize(10).TextColor(t.TextMuted).SingleLine()
							components.TextBox(c, &m.ChartYMin, components.TextBoxOptions{}).
								Placeholder("0").Width(120).Label("Y轴最小值")
						})
						ui.Column(c).Width(120).Gap(2).Children(func() {
							components.Text(c, "最大值").FontSize(10).TextColor(t.TextMuted).SingleLine()
							components.TextBox(c, &m.ChartYMax, components.TextBoxOptions{}).
								Placeholder("100").Width(120).Label("Y轴最大值")
						})
					})
				}

				// 3. 样式与功能 (Style & Functionality)
				components.Text(c, "线条粗细").FontSize(11).Bold().TextColor(t.Text).SingleLine()
				lineWidthOptions := []string{"1px", "2px", "3px", "4px", "5px"}
				selectField(c, &m.ChartLineWidth, lineWidthOptions, "线条粗细").Width(250)

				components.Checkbox(c, &m.ChartShowGrid, "显示网格")
				components.Checkbox(c, &m.ChartShowPoints, "显示数据点")
				components.Checkbox(c, &m.ChartFPSLimit, "限制刷新率 (30 FPS)")
				components.Checkbox(c, &m.ChartShowAxisValues, "显示 X/Y 轴数值")
				components.Checkbox(c, &m.ChartSmooth, "开启平滑")
				if m.ChartSmooth {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						components.Text(c, "平滑窗口:").FontSize(11).TextColor(t.TextMuted).SingleLine()
						components.TextBox(c, &m.ChartSmoothWindow, components.TextBoxOptions{}).
							Placeholder("10").Width(80).Label("平滑窗口")
					})
				}

				// 4. Action Buttons (Apply & Clear)
				ui.Box(c).Height(4)
				if components.Button(c, "应用设置", components.ButtonPrimary).Width(250).Clicked() {
					m.ApplyChartSettings()
				}
				if components.Button(c, "清空图表数据", components.ButtonSecondary).Width(250).Clicked() {
					m.ClearChart()
				}
			})
		})
	})
}

// renderChartSeriesPanel renders the original Series Settings Panel matching index.html:1613-1625.
func (m *Model) renderChartSeriesPanel(c *ui.Context) {
	t := c.Theme()

	ui.Column(c).Width(280).Shrink(0).AlignSelf(ui.Stretch).Background(t.Surface).
		Border(1, t.Border).
		Radius(8).Padding(10).Gap(8).Children(func() {
		// Header row with close button
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			renderSectionHeader(c, "参数显示")
			ui.Spacer(c)
			if components.Button(c, "✕", components.ButtonGhost).Clicked() {
				m.ChartSeriesOpen = false
			}
		})

		// Quick select all / unselect all button group
		ui.Row(c).Gap(8).Children(func() {
			if components.Button(c, "全选", components.ButtonSecondary).Width(120).Clicked() {
				m.SelectAllChannels(true)
			}
			if components.Button(c, "全不选", components.ButtonSecondary).Width(120).Clicked() {
				m.SelectAllChannels(false)
			}
		})

		// Scrollable list of all channels with color chip, toggle, and rename input
		components.ScrollView(c, components.ScrollViewOptions{}).Grow(1).Fill().Children(func() {
			ui.Column(c).FillWidth().Gap(8).Padding(0, 4, 0, 0).Children(func() {
				for i := 0; i < m.Chart.ChannelCount(); i++ {
					idx := i
					ch := m.Chart.Channel(idx)
					vis := m.Chart.Visible(idx)
					oldVis := vis
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						components.Checkbox(c, &vis, "")
						if vis != oldVis {
							m.Chart.SetVisible(idx, vis)
						}
						ui.Box(c).Size(12, 12).Radius(2).Background(ch.Color())
						components.Text(c, ch.Name()).FontSize(11).Bold().TextColor(t.Text).Width(42).SingleLine()

						// Rename input for each channel
						if idx < len(m.ChannelCustomNames) {
							components.TextBox(c, &m.ChannelCustomNames[idx], components.TextBoxOptions{}).
								Placeholder("重命名").Width(110).Label("通道名称")
						}
					})
				}

				ui.Box(c).Height(4)
				if components.Button(c, "应用设置", components.ButtonPrimary).Width(250).Clicked() {
					m.ApplyChartSettings()
				}
			})
		})
	})
}

// renderFileTab renders the chunked file transmission panel in an editorial card.
func (m *Model) renderFileTab(c *ui.Context) {
	t := c.Theme()

	ui.Column(c).Grow(1).Fill().Background(t.Surface).
		Border(1, t.Border).
		Radius(10).Padding(16).Gap(14).Children(func() {
		renderSectionHeader(c, "文件分包发送 (File Transfer)")

		// File Drop / Selection Box
		ui.Column(c).Background(t.Background).
			Border(1, t.Border).
			Radius(8).Padding(16).Gap(8).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				components.Text(c, "文件路径:").FontSize(12).TextColor(t.TextMuted).SingleLine().Shrink(0)
				components.TextBox(c, &m.FilePath, components.TextBoxOptions{}).
					Fill().Placeholder("请输入或选择文件绝对路径...").Label("文件路径")
			})
			components.Text(c, fmt.Sprintf("当前文件: %s", m.ShortFileName())).FontSize(11).TextColor(t.Text)
		})

		ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
			components.Text(c, fmt.Sprintf("包大小: %.0f 字节", m.FileChunkSize)).FontSize(12).TextColor(t.Text)
			components.Text(c, fmt.Sprintf("分包间隔: %.0f 毫秒", m.FileIntervalMs)).FontSize(12).TextColor(t.Text)
		})

		ui.Row(c).Gap(10).Children(func() {
			if m.FileSending {
				if components.Button(c, "取消发送", components.ButtonSecondary).
					Background(t.Danger).TextColor(t.AccentText).Clicked() {
					m.CancelFileSend()
				}
			} else {
				if components.Button(c, "开始发送文件", components.ButtonPrimary).Clicked() {
					_ = m.StartFileSend()
				}
			}
		})

		// Progress Indicator
		if m.FileSending || m.FileSentBytes > 0 {
			var pct float64
			if m.FileTotalBytes > 0 {
				pct = float64(m.FileSentBytes) / float64(m.FileTotalBytes) * 100
			}
			components.Text(c, fmt.Sprintf("发送进度: %d / %d 字节 (%.1f%%)",
				m.FileSentBytes, m.FileTotalBytes, pct)).FontSize(12).Bold().TextColor(t.Text)

			// Onevra's Progress takes the same 0..1 fraction the web UI used.
			components.Progress(c, pct/100).Width(360).Label("文件发送进度")
		}
	})
}

// renderConfigTab renders settings import/export and diagnostic details in an editorial card.
func (m *Model) renderConfigTab(c *ui.Context) {
	t := c.Theme()

	ui.Column(c).Grow(1).Fill().Background(t.Surface).
		Border(1, t.Border).
		Radius(10).Padding(16).Gap(14).Children(func() {
		renderSectionHeader(c, "配置管理与诊断信息 (Configuration)")

		// Configuration Import / Export
		ui.Row(c).Gap(10).Children(func() {
			if components.Button(c, "导出当前配置 (JSON)", components.ButtonSecondary).Clicked() {
				data, err := m.ExportConfig()
				if err == nil {
					m.StatusMessage = fmt.Sprintf("配置已导出 (%d 字节)", len(data))
					m.StatusIsError = false
				}
			}
			if components.Button(c, "重置为默认配置", components.ButtonSecondary).Clicked() {
				cfg := DefaultConfig()
				data, _ := SerializeConfig(cfg)
				_ = m.ImportConfig(data)
			}
		})

		m.renderTelemetryMetadataSettings(c)

		// Diagnostic Info Box
		ui.Column(c).Background(t.Background).
			Border(1, t.Border).
			Radius(8).Padding(14).Gap(6).Children(func() {
			components.Text(c, "设备与系统信息:").FontSize(12).Bold().TextColor(t.Text)
			components.Text(c, fmt.Sprintf("当前选中设备: %s", m.SelectedPortDetails())).FontSize(11).TextColor(t.Text)
			components.Text(c, fmt.Sprintf("可用端口总数: %d", len(m.Ports))).FontSize(11).TextColor(t.Text)
			components.Text(c, "串口驱动: go.bug.st/serial v1.8.0 (带纯Go虚拟传感器通道)").FontSize(11).TextColor(t.Text)
			components.Text(c, "原生渲染器: MyGo native UI (Direct3D 11 / WARP, 无浏览器运行时)").
				FontSize(11).TextColor(t.Text)
		})

		if m.StatusMessage != "" {
			col := t.Accent
			if m.StatusIsError {
				col = t.Danger
			}
			components.Text(c, m.StatusMessage).FontSize(12).Bold().TextColor(col)
		}
	})
}
