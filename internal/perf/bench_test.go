//go:build perf

package perf

import (
	"testing"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/app"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

// BenchmarkTelemetryDecodeLine is the per-line cost of the telemetry decoder
// for the 20-channel VIRTUAL_IOT line format the app actually receives.
func BenchmarkTelemetryDecodeLine(b *testing.B) {
	line := serial.GenerateVirtualSensorPayload(0)
	dec := app.NewTelemetryDecoder(",")
	b.SetBytes(int64(len(line)))
	b.ReportAllocs()
	for b.Loop() {
		if packets := dec.Feed(line); len(packets) != 1 {
			b.Fatalf("decoded %d packets, want 1", len(packets))
		}
	}
}

// BenchmarkVirtualSensorPayload is the VIRTUAL_IOT line generator: one
// 20-channel line per virtual tick. It is production code (the built-in
// simulated device), so its cost shows up in the application pipeline numbers
// as the difference between "virtual device" and "replay".
func BenchmarkVirtualSensorPayload(b *testing.B) {
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		_ = serial.GenerateVirtualSensorPayload(int64(i))
	}
}

// BenchmarkTelemetryDecodeBurst measures one 4 KiB read carrying many lines,
// which is what a fast line delivers per read.
func BenchmarkTelemetryDecodeBurst(b *testing.B) {
	line := serial.GenerateVirtualSensorPayload(0)
	var burst []byte
	for len(burst) < 4096 {
		burst = append(burst, line...)
	}
	text := string(burst)
	dec := app.NewTelemetryDecoder(",")
	b.ReportAllocs()
	for b.Loop() {
		dec.Feed(text)
	}
}
