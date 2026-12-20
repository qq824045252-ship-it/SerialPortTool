package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

// Send transmits the current SendInput according to format and newline rules.
func (m *Model) Send() error {
	write, err := m.serialWriter()
	if err == nil {
		request := m.prepareSend()
		err = request.write(context.Background(), write)
		m.finishSend(request.input, err)
	} else {
		m.setActionResult("发送", err)
	}
	return err
}

func (m *Model) sendFromUI() {
	write, err := m.serialWriter()
	if err != nil {
		m.setActionResult("发送", err)
		return
	}
	request := m.prepareSend()
	if request.err != nil {
		m.setActionResult("发送", request.err)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.manualSendCancel = cancel
	go func() {
		err := request.write(ctx, write)
		m.Updater(func() {
			if ctx.Err() == nil {
				m.cancelManualSend()
				m.finishSend(request.input, err)
			}
		})
	}()
}

func (m *Model) cancelManualSend() {
	if m.manualSendCancel != nil {
		m.manualSendCancel()
		m.manualSendCancel = nil
	}
}

func (m *Model) serialWriter() (serial.Writer, error) {
	write, err := m.Session.BindWriter()
	if err != nil {
		return nil, fmt.Errorf("串口未连接：%w", err)
	}
	return write, nil
}

type sendRequest struct {
	input string
	data  []byte
	err   error
}

func (m *Model) prepareSend() sendRequest {
	input := m.SendInput
	data, err := serial.EncodeSend(m.SendFormat == "HEX", input, m.SendNewline)
	if errors.Is(err, serial.ErrEmptySend) {
		err = errors.New("请输入发送内容或选择换行符")
	}
	return sendRequest{input: input, data: data, err: err}
}

func (request sendRequest) write(ctx context.Context, write serial.Writer) error {
	if request.err != nil {
		return request.err
	}
	n, err := write(ctx, request.data)
	if err == nil && n != len(request.data) {
		return io.ErrShortWrite
	}
	return err
}

func (m *Model) finishSend(input string, err error) {
	if err == nil && input != "" {
		m.addHistory(input)
	}
	m.setActionResult("发送", err)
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

const maxTimedSendIntervalMs = 3_600_000

func validTimedSendInterval(ms float64) bool {
	return ms >= 1 && ms <= maxTimedSendIntervalMs
}

// SetTimedSend starts or stops periodic transmission.
func (m *Model) SetTimedSend(enabled bool) {
	m.timedSendMu.Lock()
	defer m.timedSendMu.Unlock()

	if m.TimedSendEnabled == enabled {
		return
	}
	if !enabled {
		m.TimedSendEnabled = false
		m.timedSendCancel()
		m.timedSendCancel = nil
		m.StatusMessage, m.StatusIsError = "定时发送已停止", false
		return
	}
	write, err := m.serialWriter()
	if err != nil {
		m.setActionResult("启动定时发送", err)
		return
	}
	ms := m.TimedSendIntervalMs
	if !validTimedSendInterval(ms) {
		m.setActionResult("启动定时发送", fmt.Errorf("间隔必须在 1–%d ms 之间", maxTimedSendIntervalMs))
		return
	}
	interval := time.Duration(ms * float64(time.Millisecond))
	ctx, cancel := context.WithCancel(context.Background())
	m.timedSendCancel = cancel
	m.TimedSendEnabled = true
	m.setActionResult("启动定时发送", nil)

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		prepared := make(chan sendRequest, 1)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			m.Updater(func() {
				if ctx.Err() == nil {
					prepared <- m.prepareSend()
				}
			})
			var request sendRequest
			select {
			case <-ctx.Done():
				return
			case request = <-prepared:
			}
			err := request.write(ctx, write)
			m.Updater(func() {
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					m.SetTimedSend(false)
					m.setActionResult("定时发送", err)
				} else if request.input != "" {
					m.addHistory(request.input)
				}
			})
			if err != nil {
				return
			}
		}
	}()
}
