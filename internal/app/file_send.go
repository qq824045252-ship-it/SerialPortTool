package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

const maxFileChunkSize = 1024 * 1024

// StartFileSend begins chunked file transmission.
func (m *Model) StartFileSend() error {
	m.fileMu.Lock()
	defer m.fileMu.Unlock()

	if m.FileSending {
		return nil
	}
	path := strings.TrimSpace(m.FilePath)
	var err error
	switch {
	case m.Session.State() != serial.StateConnected:
		err = fmt.Errorf("串口未连接：%w", serial.ErrNotOpen)
	case path == "":
		err = errors.New("请输入文件路径")
	case m.FileChunkSize != math.Trunc(m.FileChunkSize) || m.FileChunkSize < 1 || m.FileChunkSize > maxFileChunkSize:
		err = fmt.Errorf("包大小必须是 1–%d 字节之间的整数", maxFileChunkSize)
	case math.IsNaN(m.FileIntervalMs) || m.FileIntervalMs < 0 || m.FileIntervalMs > maxTimedSendIntervalMs:
		err = fmt.Errorf("分包间隔必须在 0–%d ms 之间", maxTimedSendIntervalMs)
	}
	if err != nil {
		m.setActionResult("发送文件", err)
		return err
	}

	write, err := m.Session.BindWriter()
	if err != nil {
		m.setActionResult("发送文件", err)
		return err
	}
	m.fileRun++
	run := m.fileRun
	m.FileTotalBytes, m.FileSentBytes = 0, 0
	ctx, cancel := context.WithCancel(context.Background())
	m.fileCancel = cancel
	m.FileSending, m.fileCancelling = true, false
	m.StatusMessage, m.StatusIsError = "正在读取待发送文件…", false
	chunkSize := int(m.FileChunkSize)
	interval := time.Duration(m.FileIntervalMs * float64(time.Millisecond))

	go func() {
		sent, err := m.sendFile(ctx, run, write, path, chunkSize, interval)
		m.Updater(func() {
			m.fileMu.Lock()
			defer m.fileMu.Unlock()
			defer cancel()
			if run != m.fileRun {
				return
			}
			m.FileSentBytes = sent
			if m.fileCancel == nil {
				return
			}
			m.FileSending, m.fileCancelling = false, false
			m.fileCancel = nil
			if errors.Is(err, context.Canceled) || err == nil && ctx.Err() != nil {
				m.StatusMessage, m.StatusIsError = "文件发送已取消", false
			} else {
				m.setActionResult("发送文件", err)
			}
		})
	}()
	return nil
}

func (m *Model) sendFile(ctx context.Context, run uint64, write serial.Writer, path string, size int, interval time.Duration) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if len(data) == 0 {
		return 0, errors.New("文件为空")
	}
	m.Updater(func() {
		m.fileMu.Lock()
		defer m.fileMu.Unlock()
		if run == m.fileRun {
			m.FileTotalBytes = len(data)
			if ctx.Err() == nil {
				m.StatusMessage = "正在发送文件…"
			}
		}
	})
	var written atomic.Int64
	var queued atomic.Bool
	return write.SendFile(ctx, data, size, interval, func(n int) {
		written.Add(int64(n))
		if queued.CompareAndSwap(false, true) {
			m.Updater(func() {
				queued.Store(false)
				m.fileMu.Lock()
				defer m.fileMu.Unlock()
				if run == m.fileRun {
					m.FileSentBytes = int(written.Load())
				}
			})
		}
	})
}

// CancelFileSend stops an in-progress file transmission.
func (m *Model) CancelFileSend() {
	m.cancelFileSend(false)
}

func (m *Model) cancelFileSend(disconnecting bool) {
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	if m.fileCancel != nil {
		m.fileCancel()
		m.fileCancelling = true
		m.StatusMessage, m.StatusIsError = "正在取消文件发送…", false
		if disconnecting {
			m.fileCancel = nil
			m.FileSending, m.fileCancelling = false, false
			m.StatusMessage = "串口断开，文件发送已中止"
		}
	}
}

// IsFileSending reports whether a file transfer is currently running.
func (m *Model) IsFileSending() bool {
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	return m.FileSending
}

// ShortFileName returns the base name of FilePath.
func (m *Model) ShortFileName() string {
	if m.FilePath == "" {
		return "未选择文件"
	}
	return filepath.Base(m.FilePath)
}
