package app

import (
	"math"
	"testing"
	"time"
)

func TestCadenceMedianIgnoresNonPositiveIntervals(t *testing.T) {
	var c cadence
	c.observe(10 * time.Millisecond)
	c.observe(0)
	c.observe(-time.Second)
	for i := 0; i < 8; i++ {
		c.observe(20 * time.Millisecond)
	}
	if c.samples() != 9 || c.median() != 20*time.Millisecond {
		t.Fatalf("samples=%d median=%v", c.samples(), c.median())
	}
	if math.Abs(c.rate()-50) > 1e-9 {
		t.Fatalf("rate=%v", c.rate())
	}
	if c.locked() {
		t.Fatal("eight frames must not lock a cadence")
	}
	c.observe(20 * time.Millisecond)
	for i := 0; i < 8; i++ {
		c.observe(20 * time.Millisecond)
	}
	if !c.locked() || !c.steady() {
		t.Fatalf("steady cadence not locked: n=%d jitter=%v", c.samples(), c.jitter())
	}
}

func TestCadenceMedianSurvivesOneStall(t *testing.T) {
	var c cadence
	for i := 0; i < 32; i++ {
		c.observe(2 * time.Millisecond)
	}
	c.observe(5 * time.Second)
	if c.median() != 2*time.Millisecond {
		t.Fatalf("stall moved the median: %v", c.median())
	}
	if c.gaps() != 1 || !c.steady() {
		t.Fatalf("stall not counted as one gap without disturbing the estimate: gaps=%d steady=%v", c.gaps(), c.steady())
	}
}

func TestPacketTimesSplitOneRead(t *testing.T) {
	m := New(nil, nil)
	first := time.Unix(1700000000, 0)
	// The first read has no previous timestamp to split against.
	times := m.packetTimes(4, first)
	for i, at := range times {
		if !at.Equal(first) {
			t.Fatalf("first read packet %d = %v, want %v", i, at, first)
		}
	}
	// Twenty lines arriving 100 ms later occupy that interval, last in place.
	second := first.Add(100 * time.Millisecond)
	times = m.packetTimes(20, second)
	if !times[19].Equal(second) {
		t.Fatalf("last packet = %v, want %v", times[19], second)
	}
	if got := times[1].Sub(times[0]); got != 5*time.Millisecond {
		t.Fatalf("per-line spacing = %v, want 5ms", got)
	}
	if median := m.arrival.median(); median != 5*time.Millisecond {
		t.Fatalf("median interval = %v, want 5ms", median)
	}
}

func TestPacketTimesReusedBufferHasNoStaleTimes(t *testing.T) {
	m := New(nil, nil)
	base := time.Unix(1700000000, 0)
	m.packetTimes(8, base)
	// Growing into the reused buffer must overwrite every slot, not expose a
	// timestamp left by the previous read.
	times := m.packetTimes(4, base.Add(time.Second))
	for i, at := range times {
		if at.IsZero() || at.Before(base) {
			t.Fatalf("reused packet %d = %v, stale or zero", i, at)
		}
	}
	// A zero arrival means "unknown" and must clear the reused buffer rather
	// than return the previous read's times.
	for i, at := range m.packetTimes(4, time.Time{}) {
		if !at.IsZero() {
			t.Fatalf("zero-arrival packet %d = %v, want the zero time", i, at)
		}
	}
}

func TestPacketTimesCompressABurstAfterALongPause(t *testing.T) {
	m := New(nil, nil)
	base := time.Unix(1700000000, 0)
	for i := 0; i < 20; i++ {
		m.packetTimes(1, base.Add(time.Duration(i)*10*time.Millisecond))
	}
	// A ten second pause must not be spread into ten seconds of samples.
	times := m.packetTimes(10, base.Add(10*time.Second))
	if span := times[9].Sub(times[0]); span > 200*time.Millisecond {
		t.Fatalf("burst spread over %v", span)
	}
	if m.arrival.median() != 10*time.Millisecond {
		t.Fatalf("clamped burst moved the median: %v", m.arrival.median())
	}
}
