package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/commands"
)

// DefaultCommandPresets returns the starter quick-command library.
func DefaultCommandPresets() []commands.Preset {
	return []commands.Preset{
		{Group: "通用", Name: "AT", Payload: "AT", Format: "ASCII", Newline: "CRLF"},
		{Group: "通用", Name: "AT+VERSION", Payload: "AT+VERSION", Format: "ASCII", Newline: "CRLF"},
	}
}

// SendCommandPreset encodes preset index and writes it to the open port.
func (m *Model) SendCommandPreset(index int) error {
	if index < 0 || index >= len(m.CommandPresets) {
		err := fmt.Errorf("快捷指令序号无效：%d", index)
		m.setActionResult("发送快捷指令", err)
		return err
	}
	preset := m.CommandPresets[index]
	data, err := preset.Encode()
	if err == nil {
		var writeErr error
		write, werr := m.serialWriter()
		if werr != nil {
			err = werr
		} else if n, werr := write(context.Background(), data); werr != nil {
			writeErr = werr
			err = werr
		} else if n != len(data) {
			writeErr = fmt.Errorf("写入不完整：%d/%d 字节", n, len(data))
			err = writeErr
		}
		if err == nil {
			m.addHistory(preset.Name)
		}
	}
	m.setActionResult("发送快捷指令", err)
	return err
}

// presetSelected reports whether preset i is checked for the queue.
func (m *Model) presetSelected(i int) bool {
	return i >= 0 && i < len(m.PresetSelected) && m.PresetSelected[i]
}

func (m *Model) ensurePresetSelection() {
	if len(m.PresetSelected) != len(m.CommandPresets) {
		next := make([]bool, len(m.CommandPresets))
		copy(next, m.PresetSelected)
		m.PresetSelected = next
	}
}

// SetPresetQueue starts or stops the delayed queue of checked presets. The
// queue writes the checked commands in list order and waits
// PresetQueueIntervalMs between them; Close and connection changes cancel it
// through cancelSends, the same path timed send uses.
func (m *Model) SetPresetQueue(enabled bool) {
	m.presetQueueMu.Lock()
	defer m.presetQueueMu.Unlock()
	if m.PresetQueueRunning == enabled {
		return
	}
	if !enabled {
		m.PresetQueueRunning = false
		if m.presetQueueCancel != nil {
			m.presetQueueCancel()
			m.presetQueueCancel = nil
		}
		m.StatusMessage, m.StatusIsError = "快捷指令队列已停止", false
		return
	}
	if err := commands.ValidateAll(m.CommandPresets); err != nil {
		m.setActionResult("启动快捷指令队列", err)
		return
	}
	var payloads [][]byte
	for i, preset := range m.CommandPresets {
		if !m.presetSelected(i) {
			continue
		}
		data, err := preset.Encode()
		if err != nil {
			m.setActionResult("启动快捷指令队列", err)
			return
		}
		payloads = append(payloads, data)
	}
	if len(payloads) == 0 {
		m.setActionResult("启动快捷指令队列", errors.New("请先勾选至少一条快捷指令"))
		return
	}
	ms := m.PresetQueueIntervalMs
	if !validTimedSendInterval(ms) {
		m.setActionResult("启动快捷指令队列", fmt.Errorf("队列间隔必须在 1–%d ms 之间", maxTimedSendIntervalMs))
		return
	}
	write, err := m.serialWriter()
	if err != nil {
		m.setActionResult("启动快捷指令队列", err)
		return
	}
	interval := time.Duration(ms * float64(time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	m.presetQueueCancel = cancel
	m.PresetQueueRunning = true
	m.setActionResult("启动快捷指令队列", nil)
	go func() {
		index := 0
		for {
			if ctx.Err() != nil {
				return
			}
			payload := payloads[index]
			index = (index + 1) % len(payloads)
			if _, err := write(ctx, payload); err != nil {
				if ctx.Err() != nil {
					return
				}
				m.Updater(func() {
					if ctx.Err() != nil {
						return
					}
					m.SetPresetQueue(false)
					m.setActionResult("快捷指令队列", err)
				})
				return
			}
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()
}
