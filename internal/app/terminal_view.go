package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/framing"
)

// renderTerminalSettings is the terminal tab's settings rail: framing,
// encoding, search/filter/highlight and export.
func (m *Model) renderTerminalSettings(c *ui.Context) {
	t := c.Theme()
	settingsRail(c, "终端设置", "分帧与编码按组应用；搜索、过滤与高亮即时生效", &m.terminalSettingsScroll, func() {
		settingsSection(c, "分帧", "应用后生效", func() {
			if m.FramingModeLabel == "" {
				m.FramingModeLabel = framingModeLabel(m.FramingMode)
			}
			oldMode := m.FramingModeLabel
			selectField(c, &m.FramingModeLabel, FramingModeOptions, "分帧模式").
				Width(settingsControlWidth).
				OnChange(func() {
					m.FramingMode = framingModeKey(m.FramingModeLabel)
				})
			if m.FramingModeLabel != oldMode {
				m.FramingMode = framingModeKey(m.FramingModeLabel)
			}
			switch framing.Mode(m.FramingMode) {
			case framing.IdleTimeout:
				settingsLabel(c, "静默超时 (ms)")
				ui.NumberInput(c, &m.FramingIdleMs, 5, 200, 1).
					Width(120).Label("静默超时毫秒")
				settingsNote(c, "连续静默达到该间隔即切出一帧（5–200 ms）")
			case framing.Delimiter:
				settingsLabel(c, "定界符")
				components.TextBox(c, &m.FramingDelimiter, components.TextBoxOptions{}).
					Width(settingsControlWidth).Label("定界符")
				components.Checkbox(c, &m.FramingIncludeDelimiter, "帧中包含定界符")
				settingsNote(c, `支持 \r \n \t \xNN 或 hex:AA55`)
			default:
				settingsNote(c, "每次读取作为一个帧（原有行为）")
			}
			settingsAction(c, "应用分帧设置", true, func() {
				m.setActionResult("应用分帧设置", m.ApplyFramingSettings())
			})
		})

		settingsSection(c, "编码", "应用后生效", func() {
			settingsLabel(c, "接收文本编码")
			oldEncoding := m.TerminalEncoding
			selectField(c, &m.TerminalEncoding, TerminalEncodingOptions, "接收文本编码").
				Width(settingsControlWidth).
				OnChange(func() {
					m.setActionResult("应用编码", m.SetTerminalEncoding(m.TerminalEncoding))
				})
			if m.TerminalEncoding != oldEncoding {
				m.setActionResult("应用编码", m.SetTerminalEncoding(m.TerminalEncoding))
			}
			settingsNote(c, "GBK 适用于老式单片机/仪表中文日志；HEX 模式不受影响")
			settingsAction(c, "应用编码", true, func() {
				m.setActionResult("应用编码", m.SetTerminalEncoding(m.TerminalEncoding))
			})
		})

		settingsSection(c, "搜索与高亮", "即时生效", func() {
			oldQuery, oldRegex, oldFilter := m.TerminalSearch, m.TerminalSearchRegex, m.TerminalFilter
			settingsLabel(c, "搜索关键字")
			search := components.TextBox(c, &m.TerminalSearch, components.TextBoxOptions{}).
				Width(settingsControlWidth).Label("搜索关键字").Placeholder("关键字或正则")
			search.OnChange(func() { m.applyTerminalSearch() })
			if m.TerminalSearchFocus {
				search = search.Focus()
				m.TerminalSearchFocus = false
			}
			components.Checkbox(c, &m.TerminalSearchRegex, "正则表达式").
				OnChange(func() { m.applyTerminalSearch() })
			components.Checkbox(c, &m.TerminalFilter, "只显示匹配行").
				OnChange(func() { m.applyTerminalSearch() })
			if m.TerminalSearch != oldQuery || m.TerminalSearchRegex != oldRegex || m.TerminalFilter != oldFilter {
				m.applyTerminalSearch()
			}
			if m.TerminalSearchError != "" {
				components.Text(c, "正则错误："+m.TerminalSearchError).FontSize(10).TextColor(t.Danger)
			}
			matches := m.Term.SearchMatchCount()
			current := m.Term.SearchCurrent() + 1
			components.Text(c, fmt.Sprintf("匹配 %d 行 · 当前 %d", matches, current)).
				FontSize(10).TextColor(t.TextMuted).SingleLine()
			ui.Row(c).Gap(8).Children(func() {
				if components.Button(c, "上一个", components.ButtonSecondary).Width(120).Clicked() {
					m.Term.SearchPrev()
				}
				if components.Button(c, "下一个", components.ButtonSecondary).Width(120).Clicked() {
					m.Term.SearchNext()
				}
			})
			settingsNote(c, "4 组高亮关键字（大小写不敏感，逐行匹配）")
			for i := range m.TerminalHighlights {
				old := m.TerminalHighlights[i]
				components.TextBox(c, &m.TerminalHighlights[i], components.TextBoxOptions{}).
					Width(settingsControlWidth).
					Label(fmt.Sprintf("高亮关键字 %d", i+1)).
					Placeholder(fmt.Sprintf("高亮关键字 %d", i+1)).
					OnChange(func() { m.applyTerminalHighlights() })
				if m.TerminalHighlights[i] != old {
					m.applyTerminalHighlights()
				}
			}
		})

		settingsSection(c, "导出", "工具栏按钮", func() {
			settingsNote(c, "复制终端在终端工具栏；导出保存当前终端内容")
			ui.Row(c).Gap(8).Children(func() {
				if components.Button(c, "导出终端日志", components.ButtonSecondary).Width(145).Clicked() {
					m.ChooseTerminalExport("text")
				}
				if components.Button(c, "导出 HEX 转储", components.ButtonSecondary).Width(145).Clicked() {
					m.ChooseTerminalExport("hex")
				}
			})
		})
	})
}

// renderShortcutsPanel lists the keyboard shortcuts; the header button or
// Ctrl/Cmd+/ toggles it.
func (m *Model) renderShortcutsPanel(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Shrink(0).Background(t.Surface).Border(1, t.Border).Radius(8).
		Padding(8, 10).Gap(2).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			components.Text(c, "快捷键 (Shortcuts)").FontSize(11).Bold().TextColor(t.Text)
			ui.Spacer(c)
			if components.Button(c, "关闭", components.ButtonGhost).Clicked() {
				m.ShortcutsOpen = false
			}
		})
		for _, line := range ShortcutHelp {
			components.Text(c, line).FontSize(10).TextColor(t.TextMuted).SingleLine()
		}
	})
}

// renderCommandPresets is the quick-command library card in the Config tab.
func (m *Model) renderCommandPresets(c *ui.Context) {
	t := c.Theme()
	m.ensurePresetSelection()
	ui.Column(c).Background(t.Background).Border(1, t.Border).Radius(8).
		Padding(12).Gap(8).Children(func() {
		renderSectionHeader(c, "快捷指令库 (Command Presets)")
		if len(m.CommandPresets) == 0 {
			components.Text(c, "暂无预设：在配置 JSON 的 command_presets 中定义").
				FontSize(11).TextColor(t.TextMuted)
		}
		for i := range m.CommandPresets {
			idx := i
			p := m.CommandPresets[i]
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				components.Checkbox(c, &m.PresetSelected[idx], "")
				label := p.Name
				if p.Group != "" {
					label = "[" + p.Group + "] " + label
				}
				components.Text(c, label).FontSize(11).Bold().TextColor(t.Text).SingleLine()
				components.Text(c, fmt.Sprintf("%s · 换行 %s · 校验 %s",
					presetFormatLabel(p.Format), presetNewlineLabel(p.Newline), presetChecksumLabel(p.Checksum))).
					FontSize(10).TextColor(t.TextMuted).SingleLine()
				ui.Spacer(c)
				if components.Button(c, "发送 "+p.Name, components.ButtonSecondary).Clicked() {
					_ = m.SendCommandPreset(idx)
				}
			})
		}
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			components.Text(c, "队列间隔 (ms)").FontSize(11).TextColor(t.TextMuted).SingleLine()
			ui.NumberInput(c, &m.PresetQueueIntervalMs, 1, maxTimedSendIntervalMs, 1).
				Width(100).Label("快捷指令队列间隔（毫秒）")
			if m.PresetQueueRunning {
				if components.Button(c, "停止队列", components.ButtonSecondary).Clicked() {
					m.SetPresetQueue(false)
				}
			} else {
				if components.Button(c, "开始队列", components.ButtonPrimary).Clicked() {
					m.SetPresetQueue(true)
				}
			}
		})
		settingsNote(c, "勾选后按列表顺序延时连发；断开连接会取消队列")
	})
}

func presetFormatLabel(v string) string {
	if v == "" {
		return "ASCII"
	}
	return v
}

func presetNewlineLabel(v string) string {
	if v == "" {
		return "None"
	}
	return v
}

func presetChecksumLabel(v string) string {
	if v == "" {
		return "None"
	}
	return v
}
