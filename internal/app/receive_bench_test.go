package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/uikit"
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

// BenchmarkHandleRXAtFilteredHighlighted measures the same path with a
// search/highlight active. Scans are throttled, so the steady-state cost is
// the per-frame dirty check rather than a full rope scan.
func BenchmarkHandleRXAtFilteredHighlighted(b *testing.B) {
	m := New(serial.NewMockBackend(), func(fn func()) { fn() })
	line := []byte(serial.GenerateVirtualSensorPayload(0))
	if err := m.Term.SetSearch("温度", false); err != nil {
		b.Fatal(err)
	}
	m.Term.SetFilter(true)
	if err := m.Term.SetHighlights([]uikit.Highlight{{Pattern: "温度", Color: ui.RGB(224, 108, 117)}}); err != nil {
		b.Fatal(err)
	}
	at := time.Unix(1700000000, 0)
	b.ReportAllocs()
	b.SetBytes(int64(len(line)))
	for b.Loop() {
		at = at.Add(2 * time.Millisecond)
		m.handleRXAt(line, at)
	}
}
