package app

import (
	"errors"
	"fmt"
	"strings"
)

// TerminalExportText formats the current terminal content for export. kind
// "text" writes the displayed text (with timestamps/hex as configured); kind
// "hex" writes a 16-byte-per-line hex dump of that text.
func (m *Model) TerminalExportText(kind string) ([]byte, error) {
	text := m.Term.FilteredText()
	switch kind {
	case "", "text":
		return []byte(text), nil
	case "hex":
		return []byte(hexDump([]byte(text))), nil
	default:
		return nil, fmt.Errorf("未知终端导出格式：%q", kind)
	}
}

// ChooseTerminalExport asks for a destination and writes the terminal export.
func (m *Model) ChooseTerminalExport(kind string) {
	action := "导出终端日志"
	if kind == "hex" {
		action = "导出终端 HEX 转储"
	}
	data, err := m.TerminalExportText(kind)
	if err != nil {
		m.setActionResult(action, err)
		return
	}
	choosePath := m.TerminalExportDialog
	if choosePath == nil {
		m.setActionResult(action, errors.New("文件选择器不可用"))
		return
	}
	go func() {
		path, err := choosePath(kind)
		if err == nil && path != "" {
			err = writeConfigFile(path, data)
		}
		m.Updater(func() {
			if path == "" && err == nil {
				return
			}
			m.setActionResult(action, err)
		})
	}()
}

// hexDump formats data as offset + 16 hex bytes + ASCII gutter.
func hexDump(data []byte) string {
	var b strings.Builder
	for off := 0; off < len(data); off += 16 {
		end := off + 16
		if end > len(data) {
			end = len(data)
		}
		fmt.Fprintf(&b, "%08x  ", off)
		for i := 0; i < 16; i++ {
			if off+i < end {
				fmt.Fprintf(&b, "%02x ", data[off+i])
			} else {
				b.WriteString("   ")
			}
			if i == 7 {
				b.WriteByte(' ')
			}
		}
		b.WriteString(" |")
		for _, c := range data[off:end] {
			if c >= 0x20 && c < 0x7f {
				b.WriteByte(c)
			} else {
				b.WriteByte('.')
			}
		}
		b.WriteString("|\n")
	}
	return b.String()
}
