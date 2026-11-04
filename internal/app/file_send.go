package app

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/servi/SerialPortTool/internal/serial"
)

// StartFileSend begins chunked file transmission.
func (m *Model) StartFileSend() error {
	m.fileMu.Lock()
	defer m.fileMu.Unlock()

	if m.FileSending {
		return nil
	}
	if m.Session.State() != serial.StateConnected {
		return serial.ErrNotOpen
	}

	data, err := os.ReadFile(m.FilePath)
	if err != nil {
		m.LastError = err.Error()
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.fileCancel = cancel
	m.FileSending = true
	m.FileTotalBytes = len(data)
	m.FileSentBytes = 0

	chunkSize := int(m.FileChunkSize)
	if chunkSize <= 0 {
		chunkSize = 256
	}
	interval := time.Duration(m.FileIntervalMs) * time.Millisecond

	go func() {
		defer func() {
			m.Updater(func() {
				m.fileMu.Lock()
				m.FileSending = false
				m.fileCancel = nil
				m.fileMu.Unlock()
			})
		}()

		chunks := serial.SplitPackets(data, chunkSize)
		for _, chunk := range chunks {
			select {
			case <-ctx.Done():
				return
			default:
			}

			_, err := m.Session.Write(chunk)
			if err != nil {
				return
			}

			m.Updater(func() {
				m.FileSentBytes += len(chunk)
			})

			if interval > 0 {
				time.Sleep(interval)
			}
		}
	}()

	return nil
}

// CancelFileSend stops an in-progress file transmission.
func (m *Model) CancelFileSend() {
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	if m.fileCancel != nil {
		m.fileCancel()
		m.fileCancel = nil
		m.FileSending = false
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
