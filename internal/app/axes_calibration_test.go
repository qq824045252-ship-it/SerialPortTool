package app

import (
	"fmt"
	"math"
	"testing"
	"time"
)

// A real device emits one line every 100 ms (10 Hz). The form says 100 Hz, which
// used to scale every frequency reading by ten. Both instruments must report the
// 1 Hz signal they were given.
func TestMeasuredCadenceCorrectsBothAxes(t *testing.T) {
	m := New(nil, nil)
	m.ScopeTiming, m.ScopeRate, m.ScopeWindow = "固定采样率", "100", "10"
	m.ScopeApplyTiming()
	m.spectrum.Size, m.spectrum.Rate, m.spectrum.RemoveDC = "256", "100", false
	m.spectrum.Window = "矩形"
	m.spectrumApply()

	base := time.Unix(1700000000, 0)
	for i := 0; i < 400; i++ {
		at := base.Add(time.Duration(float64(i) / 10 * float64(time.Second)))
		value := math.Sin(2 * math.Pi * float64(i) / 10)
		m.handleRXAt([]byte(fmt.Sprintf("x:%.9f\n", value)), at)
	}

	if got := m.arrival.rate(); math.Abs(got-10) > 0.01 {
		t.Fatalf("measured cadence = %.4f Hz, want 10", got)
	}
	if got := 1 / m.Scope.interval.Seconds(); math.Abs(got-10) > 0.01 {
		t.Fatalf("scope time base = %.4f Hz, want the measured 10 Hz", got)
	}
	if got := m.spectrum.analyzer.sampleRate; math.Abs(got-10) > 0.01 {
		t.Fatalf("spectrum rate = %.4f Hz, want the measured 10 Hz", got)
	}
	if meas, ok := m.Scope.Measurements(0); !ok || !meas.FrequencyAvailable || math.Abs(meas.FrequencyHz-1) > 0.05 {
		t.Fatalf("scope frequency = %v (available=%v), want 1 Hz", meas.FrequencyHz, meas.FrequencyAvailable)
	}
	peak, err := m.spectrum.last.Peak(0, m.spectrum.last.Frequencies[len(m.spectrum.last.Frequencies)-1])
	if err != nil {
		t.Fatalf("spectrum peak: %v (%s)", err, m.spectrum.Message)
	}
	if math.Abs(peak.Frequency-1) > 0.1 {
		t.Fatalf("spectrum peak = %.4f Hz, want 1 Hz", peak.Frequency)
	}
}

// One read carrying twenty lines is 200 frames per second, not the 20 implied by
// one read every 100 ms and not the 100 Hz typed into the form.
func TestBatchReadUsesPerLineCadence(t *testing.T) {
	m := New(nil, nil)
	m.ScopeTiming, m.ScopeRate, m.ScopeWindow = "固定采样率", "100", "10"
	m.ScopeApplyTiming()

	base := time.Unix(1700000000, 0)
	line := 0
	for burst := 0; burst < 30; burst++ {
		var payload []byte
		for i := 0; i < 20; i++ {
			// Forty lines per cycle: at the real 5 ms per line that is 5 Hz.
			payload = fmt.Appendf(payload, "x:%.9f\n", math.Sin(2*math.Pi*float64(line)/40))
			line++
		}
		m.handleRXAt(payload, base.Add(time.Duration(burst)*100*time.Millisecond))
	}

	if got := 1 / m.Scope.interval.Seconds(); math.Abs(got-200) > 2 {
		t.Fatalf("scope time base = %.4f Hz, want 200 (20 lines per 100 ms)", got)
	}
	frames := m.Scope.Frames()
	if len(frames) < 100 {
		t.Fatalf("frames = %d", len(frames))
	}
	// Frames after the lock follow the measured cadence, not the typed 100 Hz.
	if step := frames[len(frames)-1].Time.Sub(frames[len(frames)-2].Time); math.Abs(step.Seconds()-0.005) > 0.0005 {
		t.Fatalf("locked step = %v, want 5ms", step)
	}
	// Forty lines per cycle at the measured 200 Hz is 5 Hz; the assumed 100 Hz
	// grid reported 2.5 Hz instead.
	meas, ok := m.Scope.DisplayWindowMeasurements(0, 900*time.Millisecond)
	if !ok || !meas.FrequencyAvailable || math.Abs(meas.FrequencyHz-5) > 0.2 {
		t.Fatalf("alternation frequency = %v (available=%v), want 5 Hz", meas.FrequencyHz, meas.FrequencyAvailable)
	}
}

// A device that stalls for half a second must break the segment instead of
// tiling the gap with invented samples, and the spectrum must not keep a window
// that spans the hole.
func TestRealGapStartsANewSegment(t *testing.T) {
	m := New(nil, nil)
	m.ScopeTiming, m.ScopeRate, m.ScopeWindow = "固定采样率", "100", "10"
	m.ScopeApplyTiming()
	m.spectrum.Size, m.spectrum.Rate = "16", "100"
	m.spectrumApply()

	base := time.Unix(1700000000, 0)
	feed := func(count int, start time.Duration) {
		for i := 0; i < count; i++ {
			at := base.Add(start + time.Duration(i)*10*time.Millisecond)
			m.handleRXAt([]byte(fmt.Sprintf("x:%d\n", i%2)), at)
		}
	}
	feed(20, 0)
	feed(20, 700*time.Millisecond) // a 510 ms hole between the two runs
	frames := m.Scope.Frames()
	gapSeen := false
	for i := 1; i < len(frames); i++ {
		if step := frames[i].Time.Sub(frames[i-1].Time); step > 100*time.Millisecond {
			gapSeen = true
		}
	}
	if !gapSeen {
		t.Fatal("the half-second stall was tiled over with invented samples")
	}
	if m.arrival.gaps() == 0 {
		t.Fatal("the stall was not counted as an interruption")
	}
	// No retained time-frequency row may straddle the hole.
	for _, at := range m.spectrum.historyTimes {
		if at.Before(base.Add(700 * time.Millisecond)) {
			t.Fatalf("history row at %v predates the gap", at.Sub(base))
		}
	}
}
