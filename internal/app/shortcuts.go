package app

import (
	"errors"

	"github.com/egoist/mygo/ui"
)

// ShortcutHelp is the list shown in the in-app shortcuts panel.
var ShortcutHelp = []string{
	"Ctrl/Cmd+O  连接 / 断开",
	"Ctrl/Cmd+L  清空终端",
	"Ctrl/Cmd+P  暂停 / 恢复接收",
	"Ctrl/Cmd+Enter  发送当前输入",
	"Ctrl/Cmd+F  打开终端搜索并聚焦关键字",
	"Ctrl/Cmd+R  开始 / 停止录制",
	"Ctrl/Cmd+/  显示 / 隐藏本快捷键列表",
}

// installShortcuts registers the window-level keyboard shortcuts. ui.Cmd is
// Command on macOS and Control elsewhere.
func (m *Model) installShortcuts(c *ui.Context) {
	c.OnShortcut(ui.Cmd, ui.KeyO, func() { m.ToggleConnection() })
	c.OnShortcut(ui.Cmd, ui.KeyL, func() { m.ClearTerminal() })
	c.OnShortcut(ui.Cmd, ui.KeyP, func() { m.SetPause(!m.Paused) })
	c.OnShortcut(ui.Cmd, ui.KeyEnter, func() { m.sendFromUI() })
	c.OnShortcut(ui.Cmd, ui.KeyF, func() {
		m.TerminalSettingsOpen = true
		m.TerminalSearchFocus = true
	})
	c.OnShortcut(ui.Cmd, ui.KeyR, func() { m.toggleRecordingShortcut() })
	c.OnShortcut(ui.Cmd, ui.KeySlash, func() { m.ShortcutsOpen = !m.ShortcutsOpen })
}

func (m *Model) toggleRecordingShortcut() {
	if m.recording.active != nil || m.recording.closing != nil ||
		m.recording.rawActive != nil || m.recording.rawClosing != nil {
		m.RecordingStop()
		return
	}
	if m.recording.replayDisplay {
		m.ReplayStop()
		return
	}
	path := m.recording.Path
	if path == "" {
		m.setActionResult("开始录制", errors.New("请先选择录制保存路径"))
		return
	}
	m.setActionResult("开始录制", m.RecordingStart(path))
}
