package app

import (
	"testing"
	"time"
)

// BenchmarkCadenceMedian measures the per-read median estimate. handleRXAt
// asks for it from packetTimes, observe and lockCadence, and the instrument
// headers ask for it every frame, so it is on the hot path even though the
// ring itself is only 128 intervals long.
func BenchmarkCadenceMedian(b *testing.B) {
	var c cadence
	for i := 0; i < cadenceRing; i++ {
		c.observe(2*time.Millisecond + time.Duration(i)*time.Microsecond)
	}
	b.ReportAllocs()
	for b.Loop() {
		_ = c.median()
	}
}
