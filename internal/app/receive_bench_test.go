package app

import (
	"testing"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

// BenchmarkHandleRXAt measures one read of the full receive pipeline: timestamped
// terminal append, telemetry decode, and chart push. It is the path the
// UI thread runs for every read, so its allocations are what the scratch
// buffers in Model exist to remove.
func BenchmarkHandleRXAt(b *testing.B) {
	m := New(serial.NewMockBackend(), func(fn func()) { fn() })
	line := []byte(serial.GenerateVirtualSensorPayload(0))
	at := time.Unix(1700000000, 0)
	b.ReportAllocs()
	b.SetBytes(int64(len(line)))
	for b.Loop() {
		at = at.Add(2 * time.Millisecond)
		m.handleRXAt(line, at)
	}
}
