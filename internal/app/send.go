package app

import (
	"context"
	"time"

	"github.com/servi/SerialPortTool/internal/serial"
)

// Send transmits the current SendInput according to format and newline rules.
func (m *Model) Send() error {
	if m.Session.State() != serial.StateConnected {
		m.LastError = "串口未连接"
		return serial.ErrNotOpen
	}

	input := m.SendInput
	if len(input) == 0 {
		return nil
	}

	// Record history
	m.addHistory(input)

	if m.SendFormat == "HEX" {
		_, err := m.Session.Send(true, input, false)
		if err != nil {
			m.LastError = err.Error()
			return err
		}
		return nil
	}

	// ASCII mode: append chosen newline
	appendNL := false
	payload := input
	switch m.SendNewline {
	case "CRLF":
		appendNL = true
	case "LF":
		payload += "\n"
	case "CR":
		payload += "\r"
	}

	_, err := m.Session.Send(false, payload, appendNL)
	if err != nil {
		m.LastError = err.Error()
		return err
	}
	return nil
}

func (m *Model) addHistory(item string) {
	if len(m.SendHistory) > 0 && m.SendHistory[0] == item {
		return
	}
	m.SendHistory = append([]string{item}, m.SendHistory...)
	if len(m.SendHistory) > 20 {
		m.SendHistory = m.SendHistory[:20]
	}
}

// SetTimedSend starts or stops periodic transmission.
func (m *Model) SetTimedSend(enabled bool) {
	m.timedSendMu.Lock()
	defer m.timedSendMu.Unlock()

	if m.TimedSendEnabled == enabled {
		return
	}
	m.TimedSendEnabled = enabled

	if !enabled {
		if m.timedSendCancel != nil {
			m.timedSendCancel()
			m.timedSendCancel = nil
		}
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.timedSendCancel = cancel

	interval := time.Duration(m.TimedSendIntervalMs) * time.Millisecond
	if interval < 10*time.Millisecond {
		interval = 1000 * time.Millisecond
	}

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.Updater(func() {
					if m.Session.State() == serial.StateConnected {
						_ = m.Send()
					}
				})
			}
		}
	}()
}
