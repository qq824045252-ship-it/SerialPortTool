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
				components.ScrollView(c, components.ScrollViewOptions{Axes: components.ScrollHorizontal}).Shrink(0).Children(func() {
					ui.Row(c).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Padding(0, 0, 4, 0).Children(func() {
						components.Tabs(c, &m.Tab, components.TabsUnderline, TabLabels...)
					})
				})

				if m.StatusMessage != "" {
					color := t.TextMuted
					if m.StatusIsError {
						color = t.Danger
					}
					components.Text(c, m.StatusMessage).FontSize(12).TextColor(color).Shrink(0)
				}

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
			settings := m.Session.Settings()
			statusText = fmt.Sprintf("已连接 (%s @ %d)", settings.Port, settings.EffectiveBaudRate())
			tone = components.BadgeSuccess
		case serial.StateOpening:
			statusText = fmt.Sprintf("正在连接 (%s)...", m.Session.Settings().Port)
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
	formLocked := isConnected || isBusy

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
		components.ScrollView(c, components.ScrollViewOptions{}).Grow(1).Fill().Shrink(0).Children(func() {
			ui.Column(c).Width(232).Shrink(0).Padding(8).Gap(8).Children(func() {
				// Card 1: 串口配置 (Settings) - Clean, consolidated, never off-screen
				renderSectionCard(c, "串口配置 (Settings)", func() {
					// Port Selector with refresh button
					components.Text(c, "串口 (Port)").FontSize(10).TextColor(t.TextMuted).SingleLine()
					ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
						selectField(c, &m.SelectedPort, m.PortNames, "串口").Width(164).Disabled(formLocked)
						if components.IconButton(c, lucide.RotateCw(), "刷新串口列表", components.IconButtonPlain).
							Disabled(m.refreshingPorts).Clicked() {
							m.refreshPortsFromUI()
						}
					})

					// Port details label
					components.Text(c, m.SelectedPortDetails()).FontSize(10).TextColor(t.TextMuted).SingleLine()

					// Baud Rate
					components.Text(c, "波特率 (Baud Rate)").FontSize(10).TextColor(t.TextMuted).SingleLine()
					selectField(c, &m.SelectedBaud, BaudRateOptions, "波特率").Width(200).Disabled(formLocked)
					if m.SelectedBaud == "自定义" {
						components.TextBox(c, &m.CustomBaud, components.TextBoxOptions{}).
							Placeholder("输入波特率 (如 2000000)").Width(200).Label("自定义波特率").Disabled(formLocked)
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
						selectField(c, &m.SelectedRate, optionsWithCurrent(StreamingRateOptions, m.SelectedRate), "虚拟设备采样率").Width(200)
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

					// The card holds two kinds of settings, and they used to run
					// together in one undifferentiated column: how to reach the
					// port (port, baud) and how each byte is framed. A divider and
					// a caption is the whole fix; the fields keep their order.
					ui.Box(c).Height(1).Background(t.Border)
					components.Text(c, "帧格式 (Framing)").FontSize(10).Bold().TextColor(t.TextMuted).SingleLine()

					// Data bits, parity, stop bits and flow control share two
					// compact rows: four full-width fields would push the
					// statistics card below the fold on a 760-point window.
					compact := func(label string, value *string, options []string) {
						ui.Column(c).Width(96).Gap(2).Children(func() {
							components.Text(c, label).FontSize(10).TextColor(t.TextMuted).SingleLine()
							selectField(c, value, options, label).Width(96).Disabled(formLocked)
						})
					}
					ui.Row(c).Gap(8).Children(func() {
						compact("数据位", &m.SelectedDataBits, DataBitsOptions)
						compact("校验位", &m.SelectedParity, ParityOptions)
					})
					ui.Row(c).Gap(8).Children(func() {
						compact("停止位", &m.SelectedStopBits, StopBitsOptions)
						flowOptions := make([]string, 0, len(FlowOptions))
						for _, option := range FlowOptions {
							if m.supportsFlowControl(m.SelectedPort, option) {
								flowOptions = append(flowOptions, option)
							}
						}
						compact("流控", &m.SelectedFlow, flowOptions)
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
							dtr, rts := m.DTR, m.RTS
							components.Checkbox(c, &dtr, "DTR")
							if dtr != m.DTR {
								m.SetDTR(dtr)
							}
							components.Checkbox(c, &rts, "RTS")
							if rts != m.RTS {
								m.SetRTS(rts)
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

				paused := m.Paused
				components.Checkbox(c, &paused, "暂停接收")
				if paused != m.Paused {
					m.SetPause(paused)
				}

				components.Checkbox(c, &m.ShowTimestamp, "显示时间戳")

				if m.HexMode {
					components.Text(c, "每次读取显示一行").FontSize(10).TextColor(t.TextMuted).SingleLine()
				}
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
			ui.Row(c).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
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

				components.Text(c, "换行").FontSize(11).TextColor(t.TextMuted).SingleLine()
				selectField(c, &m.SendNewline, SendNewlineOptions, "发送换行符").Width(88)

				timed := m.TimedSendEnabled
				components.Checkbox(c, &timed, "定时发送")
				if timed != m.TimedSendEnabled {
					m.SetTimedSend(timed)
				}
				ui.NumberInput(c, &m.TimedSendIntervalMs, 1, maxTimedSendIntervalMs, 1).
					Width(95).Label("定时发送间隔（毫秒）").Disabled(m.TimedSendEnabled)
				components.Text(c, "ms").FontSize(11).TextColor(t.TextMuted).SingleLine()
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

				if components.Button(c, "发送 (Send)", components.ButtonPrimary).Width(120).
					Disabled(m.manualSendCancel != nil).Clicked() {
					m.sendFromUI()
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
		// Toolbar: what the scope is doing, and the four actions that change it.
		// Settings live in the rail so the plot is never shrunk by a drawer that
		// pushes the trace into a 150-point strip.
		ui.Row(c).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
			components.Text(c, m.scopeStatusText()).FontSize(11).Bold().SingleLine()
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
			ui.Spacer(c)
			if components.Button(c, settingsToggleLabel(m.ScopeSettingsOpen), components.ButtonSecondary).Clicked() {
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
		components.Text(c, m.samplingQualityText()).FontSize(11).TextColor(t.TextMuted).SingleLine()
		if m.ScopeMessage != "" {
			components.Text(c, m.ScopeMessage).FontSize(11).TextColor(t.Text).Bold().SingleLine()
		}
		if m.recording.Message != "" {
			components.Text(c, m.recording.Message).FontSize(11).TextColor(t.Text).Bold().SingleLine()
		}
		ui.Row(c).Grow(1).Fill().Gap(8).Children(func() {
			ui.Column(c).Grow(1).Fill().Gap(6).Children(func() {
				ui.Column(c).Grow(1).Fill().Background(t.Background).Border(1, t.Border).Radius(6).Padding(8).Children(func() {
					if m.ScopePlot != nil {
						m.ScopePlot.OnLegendClick = func(channel int) { m.ScopeChannel = strconv.Itoa(channel + 1) }
						m.ScopePlot.View(c).Grow(1).Fill()
					}
				})
				components.Text(c, m.scopeReadingsText()).FontSize(11).TextColor(t.TextMuted).SingleLine()
				if m.ScopePlot != nil {
					a, b := m.ScopePlot.CursorTimes()
					components.Text(c, m.scopeGraphCursorText(a, b)).FontSize(11).TextColor(t.TextMuted).SingleLine()
				}
			})
			if m.ScopeSettingsOpen {
				m.renderScopeSettings(c)
			}
		})
	})
}

// scopeStatusText names the acquisition state once, for the toolbar.
func (m *Model) scopeStatusText() string {
	// The capture state wins over the link state: an armed capture that is
	// waiting for its trigger says so even when the port form is not connected.
	switch {
	case m.Scope == nil:
		return "未初始化"
	case m.Scope.Triggered():
		return "采集完成"
	case m.ScopePaused:
		return "已暂停"
	case m.Scope.Armed():
		return "等待触发 / 采集中"
	case m.Session.State() != serial.StateConnected:
		return "未连接"
	}
	return "采集中"
}

// scopeReadingsText summarises the channel inside the displayed window.
func (m *Model) scopeReadingsText() string {
	channel, err := strconv.Atoi(m.ScopeChannel)
	if err != nil || m.Scope == nil || channel < 1 || channel > m.Scope.channels {
		return "统计（显示窗口）: 暂无数据"
	}
	values, ok := m.Scope.DisplayWindowMeasurements(channel-1, m.ScopePlot.Window())
	if !ok {
		return "统计（显示窗口）: 暂无数据"
	}
	text := fmt.Sprintf("CH%d · N %d · 最小 %.4g · 最大 %.4g · 均值 %.4g · RMS %.4g · 峰峰 %.4g", channel, values.Count, values.Min, values.Max, values.Mean, values.RMS, values.PeakToPeak)
	if values.FrequencyAvailable {
		text += fmt.Sprintf(" · 频率 %.4g Hz", values.FrequencyHz)
	} else {
		text += " · 频率 --"
	}
	if values.DutyCycleAvailable {
		text += fmt.Sprintf(" · 占空比 %.4g%%", values.DutyCyclePercent)
	} else {
		text += " · 占空比 --"
	}
	return text
}

// renderScopeSettings is the scope's settings rail: acquisition, trigger, then
// recording. Acquisition and trigger apply separately because they change
// different things: the time base restarts the capture, the trigger arms it.
func (m *Model) renderScopeSettings(c *ui.Context) {
	state := m.scopeCursor()
	if state.triggerKind == "" {
		state.triggerKind, state.pulseMin, state.pulseMax = "边沿", "1ms", "100ms"
	}
	settingsRail(c, "示波器设置", "采集与触发分别应用；工具栏负责暂停、清空与布防", &m.scopeSettingsScroll, func() {
		settingsSection(c, "采集", "应用后重启采集", func() {
			switch {
			case m.scopeVirtualLive():
				settingsNote(c, fmt.Sprintf("虚拟设备采样率 %.6g Hz 由左侧配置决定", 1/streamingInterval(m.SelectedRate).Seconds()))
				settingsSelect(c, "时间基准", "时间基准", &m.ScopeTiming, []string{"接收时间", "固定采样率"}, settingsControlWidth)
			case m.recording.replayDisplay:
				settingsNote(c, "来源：回放时间")
			default:
				settingsSelect(c, "时间基准", "时间基准", &m.ScopeTiming, []string{"接收时间", "固定采样率"}, settingsControlWidth)
				// Kept visible on reception timing too: the field is what the user
				// fills in before switching to a grid, and hiding it made "应用采集"
				// silently fall back to a value that could not be edited.
				settingsField(c, "指定采样率 Hz（实测前回退）", "采样率 Hz", &m.ScopeRate, 110)
			}
			settingsField(c, "窗口 s", "时间窗口 秒", &m.ScopeWindow, 110)
			settingsAction(c, "应用采集", true, m.ScopeApplyTiming)
			settingsNote(c, m.cadenceText())
		})
		settingsSection(c, "触发", "工具栏按钮布防", func() {
			ui.Row(c).Gap(8).Children(func() {
				settingsField(c, "通道（从 1 开始）", "触发及统计通道，从 1 开始", &m.ScopeChannel, 70)
				settingsField(c, "阈值", "触发阈值", &m.ScopeLevel, 80)
			})
			if channel, err := strconv.Atoi(m.ScopeChannel); err == nil && m.ScopePlot != nil && channel >= 1 && channel <= m.ScopePlot.ChannelCount() {
				settingsNote(c, fmt.Sprintf("图例 %d · %s", channel, m.ScopePlot.Channel(channel-1).Name()))
			}
			settingsSelect(c, "触发类型", "触发类型", &state.triggerKind, []string{"边沿", "脉宽"}, settingsControlWidth)
			// The pulse bounds sit next to the selector that reveals them; below
			// the trigger mode they were a screenful away from the control that
			// makes them matter.
			if state.triggerKind == "脉宽" {
				ui.Row(c).Gap(8).Children(func() {
					settingsField(c, "最小脉宽", "最小脉宽", &state.pulseMin, 80)
					settingsField(c, "最大脉宽", "最大脉宽", &state.pulseMax, 80)
				})
				settingsNote(c, "上升沿=高脉冲，下降沿=低脉冲；脉宽需要固定采样率，且假定间隔准确、无缺帧")
			}
			ui.Row(c).Gap(8).Children(func() {
				settingsSelect(c, "触发模式", "触发模式", &m.ScopeMode, []string{"单次", "正常", "自动"}, 128)
				settingsSelect(c, "触发沿", "触发沿", &m.ScopeEdge, []string{"上升沿", "下降沿"}, 128)
			})
			settingsField(c, "迟滞", "触发迟滞：上升沿先低于阈值减迟滞，下降沿先高于阈值加迟滞", &m.ScopeHysteresis, 80)
			ui.Row(c).Gap(8).Children(func() {
				settingsField(c, "前帧", "触发前帧数", &m.ScopePre, 80)
				settingsField(c, "后帧", "触发后帧数", &m.ScopePost, 80)
			})
			settingsNote(c, "配置后点工具栏的「应用触发」或「单次捕获」布防")
		})
		settingsSection(c, "记录", "采集到录制文件", func() {
			m.RecordingControls(c)
		})
	})
}

// renderChartTab renders the 20-channel telemetry waveform chart with the same
// settings rail as the other instruments.
func (m *Model) renderChartTab(c *ui.Context) {
	t := c.Theme()

	ui.Column(c).Grow(1).Fill().Background(t.Surface).
		Border(1, t.Border).
		Radius(10).Padding(10).Gap(8).Children(func() {
		ui.Row(c).Padding(6, 12).Radius(6).Background(t.SurfaceHover).
			Border(1, t.Border).
			AlignItems(ui.Center).Gap(10).Children(func() {
			components.Text(c, fmt.Sprintf("遥测样本: %d", m.Chart.Samples())).
				FontSize(11).Bold().TextColor(t.Text).SingleLine().Shrink(0)
			status, color := "等待串口连接", t.TextMuted
			switch {
			case m.ChartPaused:
				status = "已暂停"
			case m.recording.replayDisplay:
				status, color = "回放数据", t.Accent
			case m.Paused:
				status = "串口接收已暂停"
			case m.Session.State() == serial.StateConnected:
				status, color = "实时采集中", t.Success
			}
			ui.Box(c).Size(6, 6).Radius(3).Background(color)
			components.Text(c, status).FontSize(10).TextColor(color).SingleLine()

			ui.Spacer(c)

			if components.Button(c, "清空图表", components.ButtonSecondary).Clicked() {
				m.ClearChart()
			}
			pauseLabel := "暂停"
			if m.ChartPaused {
				pauseLabel = "继续"
			}
			if components.Button(c, pauseLabel, components.ButtonSecondary).Clicked() {
				m.ChartPaused = !m.ChartPaused
				m.Chart.SetLive(!m.ChartPaused && m.Chart.Samples() > 0 &&
					(m.Session.State() == serial.StateConnected || m.recording.replay != nil))
			}
			if components.Button(c, settingsToggleLabel(m.ChartSettingsOpen), components.ButtonSecondary).Clicked() {
				m.ChartSettingsOpen = !m.ChartSettingsOpen
			}
		})

		ui.Row(c).Grow(1).Fill().Gap(8).Children(func() {
			ui.Column(c).Grow(1).Fill().Background(t.Background).
				Border(1, t.Border).
				Radius(6).Padding(8, 12, 8, 8).Children(func() {
				m.Chart.View(c).Grow(1).Fill()
			})
			if m.ChartSettingsOpen {
				m.renderChartSettings(c)
			}
		})
	})
}

// renderChartSettings is the chart's settings rail: parsing, display and channels
// in one panel, each group applied by its own button.
func (m *Model) renderChartSettings(c *ui.Context) {
	settingsRail(c, "图表设置", "解析即时生效，显示与通道按组应用", &m.chartSettingsScroll, func() {
		settingsSection(c, "解析", "即时生效", func() {
			locked := m.telemetrySettingsLocked()
			settingsLabel(c, "数据分隔符")
			selectField(c, &m.ChartDelimiter, DelimiterOptions, "数据分隔符").Width(settingsControlWidth).Disabled(locked)
			if m.ChartDelimiter == "自定义" {
				settingsLabel(c, "自定义分隔符")
				components.TextBox(c, &m.CustomDelimiter, components.TextBoxOptions{}).
					Width(settingsControlWidth).Label("自定义分隔符").Disabled(locked)
			}
			if locked {
				settingsNote(c, "结束录制、保存或回放后可更改分隔符")
			}
			if err := m.applyChartParser(); err != nil {
				components.Text(c, err.Error()).FontSize(10).TextColor(c.Theme().Danger)
			}
			settingsNote(c, "自动识别 JSON、分隔字段和键值对")
		})
		settingsSection(c, "显示", "应用后生效", func() {
			ui.Row(c).Gap(8).Children(func() {
				settingsSelect(c, "数据点数量", "数据点数量", &m.ChartWindow, optionsWithCurrent(ChartWindowOptions, m.ChartWindow), 128)
				settingsSelect(c, "Y轴范围", "Y轴范围", &m.ChartYAxisMode, []string{"自动缩放", "固定范围"}, 128)
			})
			if m.ChartYAxisMode == "固定范围" {
				ui.Row(c).Gap(8).Children(func() {
					settingsField(c, "最小值", "Y轴最小值", &m.ChartYMin, 120)
					settingsField(c, "最大值", "Y轴最大值", &m.ChartYMax, 120)
				})
			}
			settingsSelect(c, "线条粗细", "线条粗细", &m.ChartLineWidth, []string{"1px", "2px", "3px", "4px", "5px"}, 120)
			components.Checkbox(c, &m.ChartShowGrid, "显示网格")
			components.Checkbox(c, &m.ChartShowPoints, "显示数据点")
			components.Checkbox(c, &m.ChartFPSLimit, "限制刷新率 (30 FPS)")
			components.Checkbox(c, &m.ChartShowAxisValues, "显示 X/Y 轴数值")
			components.Checkbox(c, &m.ChartSmooth, "开启平滑")
			if m.ChartSmooth {
				settingsField(c, "平滑窗口", "平滑窗口", &m.ChartSmoothWindow, 90)
			}
			settingsAction(c, "应用显示设置", true, func() {
				m.setActionResult("应用显示设置", m.applyChartDisplay())
			})
		})
		settingsSection(c, "通道", "勾选即显示；名称应用后生效", func() {
			ui.Row(c).Gap(8).Children(func() {
				if components.Button(c, "全选", components.ButtonSecondary).Width(128).Clicked() {
					m.SelectAllChannels(true)
				}
				if components.Button(c, "全不选", components.ButtonSecondary).Width(128).Clicked() {
					m.SelectAllChannels(false)
				}
			})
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
					ui.Box(c).Size(10, 10).Radius(2).Background(ch.Color())
					components.Text(c, ch.Name()).Label("当前通道名称").FontSize(10).Bold().TextColor(c.Theme().Text).Width(56).SingleLine()
					if idx < len(m.ChannelCustomNames) {
						components.TextBox(c, &m.ChannelCustomNames[idx], components.TextBoxOptions{}).
							Placeholder("重命名").Width(130).Label("通道名称")
					}
				})
			}
			if m.recording.replayDisplay {
				settingsNote(c, "返回实时采集后可应用通道名称")
			} else {
				settingsAction(c, "应用通道设置", false, func() {
					m.applyChartChannels()
					m.setActionResult("应用通道设置", nil)
				})
			}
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

		// File path
		ui.Column(c).Background(t.Background).
			Border(1, t.Border).
			Radius(8).Padding(16).Gap(8).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				components.Text(c, "文件路径:").FontSize(12).TextColor(t.TextMuted).SingleLine().Shrink(0)
				components.TextBox(c, &m.FilePath, components.TextBoxOptions{}).
					Fill().Placeholder("请输入文件路径...").Label("文件路径").Disabled(m.FileSending)
			})
			components.Text(c, fmt.Sprintf("当前文件: %s", m.ShortFileName())).FontSize(11).TextColor(t.Text)
		})

		ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
			components.Text(c, "包大小（字节）").FontSize(12).TextColor(t.Text)
			ui.NumberInput(c, &m.FileChunkSize, 1, maxFileChunkSize, 1).Width(100).
				Label("包大小（字节）").Disabled(m.FileSending)
			components.Text(c, "分包间隔（毫秒）").FontSize(12).TextColor(t.Text)
			ui.NumberInput(c, &m.FileIntervalMs, 0, maxTimedSendIntervalMs, 1).Width(100).
				Label("分包间隔（毫秒）").Disabled(m.FileSending)
		})

		ui.Row(c).Gap(10).Children(func() {
			if m.FileSending {
				if components.Button(c, "取消发送", components.ButtonSecondary).
					Background(t.Danger).TextColor(t.AccentText).Disabled(m.fileCancelling).Clicked() {
					m.CancelFileSend()
				}
			} else {
				if components.Button(c, "开始发送文件", components.ButtonPrimary).Clicked() {
					_ = m.StartFileSend()
				}
			}
		})

		// Progress Indicator
		if m.FileTotalBytes > 0 {
			pct := float64(m.FileSentBytes) / float64(m.FileTotalBytes) * 100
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

		ui.Row(c).Gap(10).Wrap().Children(func() {
			if components.Button(c, "导出配置 (JSON)", components.ButtonSecondary).
				Disabled(m.configFileBusy).Clicked() {
				m.chooseConfigFile(true)
			}
			locked := m.configFileBusy || m.connectionFormLocked() || m.telemetrySettingsLocked()
			if components.Button(c, "导入配置 (JSON)", components.ButtonSecondary).
				Disabled(locked).Clicked() {
				m.chooseConfigFile(false)
			}
			if components.Button(c, "重置配置预设", components.ButtonSecondary).
				Disabled(locked).Clicked() {
				data, err := SerializeConfig(DefaultConfig())
				if err == nil {
					err = m.ImportConfig(data)
				}
				m.setActionResult("重置配置", err)
			}
		})
		if m.telemetrySettingsLocked() {
			components.Text(c, "结束录制、保存或回放后可导入或重置配置").FontSize(11).TextColor(t.TextMuted)
		} else if m.connectionFormLocked() {
			components.Text(c, "断开串口后可导入或重置配置").FontSize(11).TextColor(t.TextMuted)
		}
		components.Text(c, "预设包含串口、终端、发送、曲线数据点数量与遥测解析设置").FontSize(11).TextColor(t.TextMuted)

		m.renderTelemetryMetadataSettings(c)

		// Diagnostic Info Box
		ui.Column(c).Background(t.Background).
			Border(1, t.Border).
			Radius(8).Padding(14).Gap(6).Children(func() {
			components.Text(c, "设备与系统信息:").FontSize(12).Bold().TextColor(t.Text)
			components.Text(c, fmt.Sprintf("当前选中设备: %s", m.SelectedPortDetails())).FontSize(11).TextColor(t.Text)
			components.Text(c, fmt.Sprintf("已列出端口数: %d", len(m.Ports))).FontSize(11).TextColor(t.Text)
			components.Text(c, "串口驱动: go.bug.st/serial v1.8.0 (带纯Go虚拟传感器通道)").FontSize(11).TextColor(t.Text)
			components.Text(c, "原生渲染器: MyGo native UI (Direct3D 11 / WARP, 无浏览器运行时)").
				FontSize(11).TextColor(t.Text)
		})

	})
}
