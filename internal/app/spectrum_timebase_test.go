package app

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

// newSpectrumTimeBaseModel applies a minimal rectangular 8-point analyzer so a
// test can feed exactly one full window without overlapping history.
func newSpectrumTimeBaseModel(rate string) *Model {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Overlap, s.Window = "8", rate, "0", "矩形"
	m.spectrumApply()
	return m
}

func spectrumTimestamp(seconds float64) TelemetryMetadata {
	return TelemetryMetadata{TimestampSeconds: seconds, HasTimestamp: true}
}

func TestSpectrumDeviceTimestampLocksRate(t *testing.T) {
	m := newSpectrumTimeBaseModel("1000")
	s := &m.spectrum
	if s.analyzer == nil {
		t.Fatal(s.Message)
	}
	base := time.Unix(100, 0)
	configured := s.configuredInterval
	for i := 0; i <= 30; i++ {
		ts := float64(i) * 0.002 // device clock runs at 500 Hz
		at := base.Add(time.Duration(ts * float64(time.Second)))
		m.spectrumReceive([]float64{math.Sin(float64(i))}, at, spectrumTimestamp(ts))
	}
	if s.source != spectrumSourceDevice || s.interval != 2*time.Millisecond || s.analyzer.SampleRate() != 500 {
		t.Fatalf("device clock not locked: source=%q interval=%v rate=%v", s.source, s.interval, s.analyzer.SampleRate())
	}
	if s.configuredInterval != configured {
		t.Fatalf("configured fallback changed: %v", s.configuredInterval)
	}
	// Host arrival locking must not relabel a device-timestamp grid.
	for i := 0; i < cadenceLockFrames; i++ {
		m.arrival.observe(time.Millisecond)
	}
	m.lockCadence()
	if s.source != spectrumSourceDevice || s.interval != 2*time.Millisecond {
		t.Fatalf("host cadence overrode device clock: source=%q interval=%v", s.source, s.interval)
	}
}

func TestSpectrumDeviceGapRestartsWindowAndCounts(t *testing.T) {
	m := newSpectrumTimeBaseModel("1000")
	s := &m.spectrum
	base := time.Unix(200, 0)
	feed := func(ts float64, value float64) {
		at := base.Add(time.Duration(ts * float64(time.Second)))
		m.spectrumReceive([]float64{value}, at, spectrumTimestamp(ts))
	}
	for i := 0; i <= 20; i++ {
		feed(float64(i)*0.002, math.Sin(float64(i)))
	}
	if s.device.rate.gaps() != 0 {
		t.Fatalf("unexpected gaps: %d", s.device.rate.gaps())
	}
	feed(1.0, 0) // a full second lost between frames
	if !strings.Contains(s.Message, "重新采集") {
		t.Fatalf("gap not reported: %s", s.Message)
	}
	for i := 1; i <= 8; i++ {
		feed(1.0+float64(i)*0.002, math.Sin(float64(i)))
	}
	if s.device.rate.gaps() != 1 {
		t.Fatalf("gap count = %d", s.device.rate.gaps())
	}
	if len(s.history) != 1 || len(s.historyTimes) != 1 {
		t.Fatalf("history did not restart: %d, %d", len(s.history), len(s.historyTimes))
	}
}

func TestSpectrumDeviceTimestampFallback(t *testing.T) {
	m := newSpectrumTimeBaseModel("1000")
	s := &m.spectrum
	base := time.Unix(300, 0)
	for i := 0; i <= 20; i++ {
		ts := float64(i) * 0.002
		m.spectrumReceive([]float64{float64(i)}, base.Add(time.Duration(ts*float64(time.Second))), spectrumTimestamp(ts))
	}
	if s.source != spectrumSourceDevice || s.interval != 2*time.Millisecond {
		t.Fatalf("setup did not lock device clock: %s %v", s.source, s.interval)
	}
	m.spectrumReceive([]float64{1}, base.Add(time.Second), TelemetryMetadata{})
	if s.source == spectrumSourceDevice || s.interval != s.configuredInterval {
		t.Fatalf("fallback did not restore configured rate: source=%q interval=%v configured=%v", s.source, s.interval, s.configuredInterval)
	}
	if s.device.hasLast || !strings.Contains(s.Message, spectrumDeviceFallbackMessage) {
		t.Fatalf("fallback state: hasLast=%v message=%s", s.device.hasLast, s.Message)
	}
	if text := m.spectrumTimeBaseText(); strings.Contains(text, spectrumSourceDevice) {
		t.Fatalf("diagnostics still claim device time: %s", text)
	}
}

func TestSpectrumTimeBaseDiagnostics(t *testing.T) {
	m := newSpectrumTimeBaseModel("1000")
	base := time.Unix(400, 0)
	for i := 0; i <= 24; i++ {
		ts := float64(i) * 0.002
		m.spectrumReceive([]float64{float64(i % 3)}, base.Add(time.Duration(ts*float64(time.Second))), spectrumTimestamp(ts))
	}
	text := m.spectrumTimeBaseText()
	for _, want := range []string{"频谱时间基准：" + spectrumSourceDevice, "采样率 500 Hz", "可分析上限 250 Hz", "中位间隔 2 ms", "缺口 0 次"} {
		if !strings.Contains(text, want) {
			t.Fatalf("diagnostics missing %q: %s", want, text)
		}
	}
}

func TestSpectrumAliasingWarningAndMessage(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Overlap, s.Window, s.RemoveDC = "32", "64", "0", "矩形", false
	m.spectrumApply()
	frames := make([]selectionCaptureFrame, 32)
	for i := range frames {
		frames[i] = selectionCaptureFrame{Time: time.Unix(0, 0).Add(time.Duration(i) * s.interval), Value: math.Cos(math.Pi * float64(i))}
	}
	m.spectrumAnalyze(frames, false)
	if !strings.Contains(s.alias, "混叠提示") || !strings.Contains(s.alias, "奈奎斯特") {
		t.Fatalf("alias warning missing: %q", s.alias)
	}
	if !strings.Contains(s.Message, s.alias) {
		t.Fatalf("alias warning not in message: %s", s.Message)
	}
}

func TestTimestampOnlyMappingKeepsSpectrumTimeBase(t *testing.T) {
	m := newSpectrumTimeBaseModel("1000")
	s := &m.spectrum
	if err := m.ConfigureTelemetryMetadata(&TelemetryMetadataConfig{TimestampField: "t", TimestampSecondsPerUnit: 1}); err != nil {
		t.Fatal(err)
	}
	base := time.Unix(500, 0)
	for i := 0; i <= 10; i++ {
		ts := float64(i) * 0.002
		for _, pkt := range m.Decoder.Feed(fmt.Sprintf("t:%g,x:%d\n", ts, i)) {
			m.receiveTelemetryPacket(pkt, base.Add(time.Duration(ts*float64(time.Second))))
		}
	}
	if s.source != spectrumSourceDevice || s.interval != 2*time.Millisecond {
		t.Fatalf("timestamp-only mapping lost the spectrum clock: source=%q interval=%v message=%s", s.source, s.interval, s.Message)
	}
	// A timestamp alone cannot prove continuity, so the capture keeps
	// only the frame after the latest boundary; the spectrum history must remain.
	if m.selection.Count() > 1 {
		t.Fatalf("capture bridged a timestamp-only boundary: %d frames", m.selection.Count())
	}
	if len(s.history) == 0 {
		t.Fatalf("spectrum window did not complete: %s", s.Message)
	}
}

func TestSpectrumContinuityBoundaryRestoresConfiguredRate(t *testing.T) {
	m := newSpectrumTimeBaseModel("1000")
	s := &m.spectrum
	base := time.Unix(600, 0)
	for i := 0; i <= 20; i++ {
		ts := float64(i) * 0.002
		m.spectrumReceive([]float64{float64(i)}, base.Add(time.Duration(ts*float64(time.Second))), spectrumTimestamp(ts))
	}
	if s.source != spectrumSourceDevice || s.interval != 2*time.Millisecond {
		t.Fatalf("setup did not lock device clock: %s %v", s.source, s.interval)
	}
	// A real continuity break invalidates the device-derived interval; the next
	// host-only frame must use the configured rate, not the stale device one.
	m.selectionMetadataBoundary()
	m.spectrumReceive([]float64{1}, base.Add(time.Second), TelemetryMetadata{})
	if s.interval != s.configuredInterval || s.source == spectrumSourceDevice {
		t.Fatalf("continuity boundary kept stale device rate: source=%q interval=%v configured=%v", s.source, s.interval, s.configuredInterval)
	}
}

func TestSpectrumVirtualReconfigureKeepsSourceAndFallback(t *testing.T) {
	m := newSpectrumTimeBaseModel("1000")
	s := &m.spectrum
	m.spectrumReconfigureVirtualRate(20 * time.Millisecond)
	if s.analyzer == nil {
		t.Fatal(s.Message)
	}
	if s.source != spectrumSourceVirtual || s.configuredInterval != 20*time.Millisecond || s.interval != 20*time.Millisecond {
		t.Fatalf("virtual reconfigure: source=%q configured=%v interval=%v", s.source, s.configuredInterval, s.interval)
	}
}
