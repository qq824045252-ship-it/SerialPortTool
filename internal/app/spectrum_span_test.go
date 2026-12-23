package app

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestSpectrumEffectiveSpanAntiAliasDecimation feeds 500 Hz raw samples
// containing 20 Hz + 180 Hz tones with 有效带宽 50 Hz (5x decimation, 100 Hz
// effective). 180 Hz aliases onto 20 Hz at 100 Hz sampling, so the anti-alias
// filter must suppress it while the 20 Hz passband peak stays correct.
func TestSpectrumEffectiveSpanAntiAliasDecimation(t *testing.T) {
	signal := func(i int) float64 {
		t := float64(i) / 500
		return math.Sin(2*math.Pi*20*t) + math.Sin(2*math.Pi*180*t)
	}
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Span, s.Overlap, s.Window = "1024", "500", "50", "0", "Hann"
	m.spectrumApply()
	if s.analyzer == nil || s.ConfigError != "" {
		t.Fatalf("apply failed: %s", s.ConfigError)
	}
	if s.decimateFactor != 5 || s.analyzer.SampleRate() != 100 || s.analyzer.Size() != 1024 {
		t.Fatalf("decimation plan: factor=%d rate=%v size=%d", s.decimateFactor, s.analyzer.SampleRate(), s.analyzer.Size())
	}
	if s.interval != 10*time.Millisecond || s.inputInterval != 2*time.Millisecond {
		t.Fatalf("grid: interval=%v input=%v", s.interval, s.inputInterval)
	}
	if s.Span != "50" {
		t.Fatalf("span not synced to effective bandwidth: %q", s.Span)
	}
	base := time.Unix(1000, 0)
	for i := 0; i < 12000; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{signal(i)}}, base.Add(time.Duration(i)*2*time.Millisecond))
	}
	if len(s.history) < 2 {
		t.Fatalf("windows = %d, message=%s", len(s.history), s.Message)
	}
	m.spectrumDisplay()
	if lo, hi := s.plot.VisibleFrequencyBounds(); lo != 0 || math.Abs(hi-50) > 1e-9 {
		t.Fatalf("axis bounds = %g..%g Hz, want 0..50", lo, hi)
	}
	last := s.last
	if len(last.Frequencies) != 513 || math.Abs(last.Frequencies[512]-50) > 1e-9 {
		t.Fatalf("bins=%d last=%g", len(last.Frequencies), last.Frequencies[len(last.Frequencies)-1])
	}
	peakBin := 0
	for i := 1; i < len(last.Amplitudes); i++ {
		if last.Amplitudes[i] > last.Amplitudes[peakBin] {
			peakBin = i
		}
	}
	peakHz := last.Frequencies[peakBin]
	peakAmp := last.Amplitudes[peakBin]
	if math.Abs(peakHz-20) > 0.1 || peakAmp < 0.90 || peakAmp > 1.05 {
		t.Fatalf("20 Hz passband peak = %.4g Hz amp %.4g", peakHz, peakAmp)
	}
	if !strings.Contains(m.spectrumParamText(), "抽取 5× · 有效采样率 100 Hz · 带宽 50 Hz") {
		t.Fatalf("parameter bar missing decimation summary: %s", m.spectrumParamText())
	}

	// Only the 180 Hz tone: after 5x decimation any leakage would appear as a
	// 20 Hz alias. It must be at least 40 dB below the input amplitude.
	m2 := New(nil, nil)
	s2 := &m2.spectrum
	s2.Size, s2.Rate, s2.Span, s2.Overlap, s2.Window = "1024", "500", "50", "0", "Hann"
	m2.spectrumApply()
	for i := 0; i < 12000; i++ {
		tsec := float64(i) / 500
		v := math.Sin(2 * math.Pi * 180 * tsec)
		m2.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{v}}, base.Add(time.Duration(i)*2*time.Millisecond))
	}
	var maxAlias float64
	for _, v := range s2.last.Amplitudes {
		if v > maxAlias {
			maxAlias = v
		}
	}
	if atten := 20 * math.Log10(1/math.Max(maxAlias, 1e-30)); atten < 40 {
		t.Fatalf("180 Hz alias amplitude %.4g -> attenuation %.1f dB, want >= 40 dB", maxAlias, atten)
	}
}

func TestSpectrumEffectiveSpanNonDivisibleEcho(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Span = "256", "500", "40"
	m.spectrumApply()
	if s.decimateFactor != 6 || math.Abs(s.analyzer.SampleRate()-500.0/6) > 1e-9 {
		t.Fatalf("factor=%d rate=%g", s.decimateFactor, s.analyzer.SampleRate())
	}
	want := spectrumSpanText(500.0 / 6 / 2)
	if s.Span != want {
		t.Fatalf("actual bandwidth not echoed back: %q, want %q", s.Span, want)
	}
	text := m.spectrumParamText()
	if !strings.Contains(text, "抽取 6×") || !strings.Contains(text, "有效采样率") || !strings.Contains(text, "带宽") {
		t.Fatalf("parameter bar missing extraction details: %s", text)
	}
	// Empty/0/full-width spans pass through.
	for _, span := range []string{"", "0", "300"} {
		s.Span = span
		m.spectrumApply()
		if s.decimateFactor != 1 || s.analyzer.SampleRate() != 500 {
			t.Fatalf("span %q did not pass through: factor=%d rate=%g", span, s.decimateFactor, s.analyzer.SampleRate())
		}
	}
}

func TestSpectrumApplySyncsRoundedSize(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate = "2560", "500"
	m.spectrumApply()
	if s.size != 4096 || s.Size != "4096" {
		t.Fatalf("rounded FFT size not synced: s.size=%d s.Size=%q", s.size, s.Size)
	}
}

func TestSpectrumMeasureUsesDisplayedPeakBinForWarnings(t *testing.T) {
	freqs := []float64{0, 1, 2, 3, 4}
	psd := []float64{0, 0, 0, 0, 0}
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Window, s.Smooth, s.RemoveDC = "8", "64", "Hann", "80", true
	m.spectrumApply()
	m.spectrumDisplay()
	// Raw latest frame peaks at bin 2, smoothed display peaks at bin 0 (edge).
	m.spectrumUpdatePlot(Spectrum{Frequencies: freqs, Amplitudes: []float64{1, 0, 0, 0, 0}, PSD: psd}, true)
	s.last = Spectrum{Frequencies: freqs, Amplitudes: []float64{0, 0, 2, 0, 0}, PSD: psd}
	m.spectrumUpdatePlot(s.last, true)
	m.spectrumMeasure()
	if !strings.Contains(s.Measurement, "频带峰值 0 Hz") {
		t.Fatalf("measurement did not quote the displayed peak: %q", s.Measurement)
	}
	if !strings.Contains(s.Measurement, "幅度可能有偏差") {
		t.Fatalf("edge warning not judged on the displayed peak bin: %q", s.Measurement)
	}

	// Raw peaks at bin 2, smoothed display peaks at bin 1: the displayed bin
	// gets the low-frequency caveat even though the raw bin would not.
	m2 := New(nil, nil)
	s2 := &m2.spectrum
	s2.Size, s2.Rate, s2.Window, s2.Smooth, s2.RemoveDC = "8", "64", "Hann", "80", true
	m2.spectrumApply()
	m2.spectrumDisplay()
	m2.spectrumUpdatePlot(Spectrum{Frequencies: freqs, Amplitudes: []float64{0, 10, 0, 0, 0}, PSD: psd}, true)
	s2.last = Spectrum{Frequencies: freqs, Amplitudes: []float64{0, 0, 10, 0, 0}, PSD: psd}
	m2.spectrumUpdatePlot(s2.last, true)
	m2.spectrumMeasure()
	if !strings.Contains(s2.Measurement, "频带峰值 1 Hz") || !strings.Contains(s2.Measurement, "更低频不可分辨") {
		t.Fatalf("low-frequency caveat not judged on the displayed peak bin: %q", s2.Measurement)
	}
}

// TestSpectrumHostUSBBatchesDoNotResetWindow simulates 500 Hz telemetry
// batched every 10 ms (5 lines per USB read) and a real 300 ms stall. Normal
// batching must keep accumulating on the 2 ms grid; only the stall resets.
func TestSpectrumHostUSBBatchesDoNotResetWindow(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Overlap, s.Window = "64", "500", "0", "矩形"
	m.spectrumApply()
	if s.analyzer == nil || s.inputInterval != 2*time.Millisecond {
		t.Fatalf("setup: analyzer=%v interval=%v", s.analyzer != nil, s.inputInterval)
	}
	base := time.Unix(2000, 0)
	payload := make([]byte, 0, 128)
	next := 0
	feedBatch := func(at time.Time) {
		payload = payload[:0]
		for i := 0; i < 5; i++ {
			payload = append(payload, "x:"...)
			payload = append(payload, byte('0'+next%10))
			payload = append(payload, '\n')
			next++
		}
		m.handleRXAt(payload, at)
	}
	// 13 batches = 65 samples, enough to complete one 64-point window.
	for b := 0; b < 13; b++ {
		feedBatch(base.Add(time.Duration(b) * 10 * time.Millisecond))
		if s.liveCount == 0 && len(s.history) == 0 {
			t.Fatalf("batch %d cleared live window: message=%s", b, s.Message)
		}
	}
	if len(s.history) != 1 {
		t.Fatalf("USB-batched 500 Hz stream produced %d windows, want 1: %s", len(s.history), s.Message)
	}
	if len(s.last.Frequencies) != 33 {
		t.Fatalf("bins = %d, want 33", len(s.last.Frequencies))
	}
	// Feed a partial window, then stall 300 ms: the threshold is max(100ms,5*interval).
	for b := 0; b < 2; b++ {
		feedBatch(base.Add(time.Duration(13+b) * 10 * time.Millisecond))
	}
	if s.liveCount == 0 {
		t.Fatal("partial window was not accumulating before the stall")
	}
	stallAt := base.Add(1300 * time.Millisecond)
	m.handleRXAt([]byte("x:1\n"), stallAt)
	if !s.interrupted || s.liveCount != 1 {
		t.Fatalf("300 ms stall did not reset the window: interrupted=%v liveCount=%d message=%q", s.interrupted, s.liveCount, s.Message)
	}
}

func TestSpectrumTabSwitchAutoStartsOnLiveTelemetry(t *testing.T) {
	m := New(nil, nil)
	for i := 0; i < 4; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Unix(300, 0).Add(time.Duration(i)*20*time.Millisecond))
	}
	if m.spectrum.analyzer != nil || !m.liveTelemetry {
		t.Fatalf("setup: analyzer=%v live=%v", m.spectrum.analyzer != nil, m.liveTelemetry)
	}
	m.Tab = 2
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()
	if m.spectrum.analyzer == nil {
		t.Fatalf("switching to spectrum did not auto-start: %s", m.spectrum.Message)
	}
}

func TestSpectrumPendingRateAlignKeepsSpanOnLock(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Span, s.Overlap = "64", "", "5", "0"
	m.spectrumStart()
	if s.analyzer == nil || s.analyzer.SampleRate() != 10 || s.decimateFactor != 10 || s.inputInterval != 10*time.Millisecond {
		t.Fatalf("fallback start: analyzer=%v factor=%d input=%v", s.analyzer != nil, s.decimateFactor, s.inputInterval)
	}
	if !s.pendingRateAlign {
		t.Fatal("fallback start did not mark rate alignment pending")
	}
	for i := 0; i < cadenceLockFrames; i++ {
		m.arrival.observe(20 * time.Millisecond)
	}
	m.lockCadence()
	if s.analyzer.SampleRate() != 10 || s.decimateFactor != 5 || s.inputInterval != 20*time.Millisecond {
		t.Fatalf("lock did not realign to 50 Hz with Span 5: rate=%v factor=%d input=%v", s.analyzer.SampleRate(), s.decimateFactor, s.inputInterval)
	}
	if s.activeSpan != 5 || s.Span != "5" {
		t.Fatalf("Span not preserved across lock: active=%v field=%q", s.activeSpan, s.Span)
	}
	if s.pendingRateAlign {
		t.Fatal("pending alignment not cleared after lock")
	}
}

func TestSpectrumFFTSelectAutoAppliesFromToolbar(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate = "256", "500"
	m.spectrumApply()
	m.Tab = 2
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()
	if err := tt.Click("频谱点数"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("512"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.Size != "512" || s.analyzer == nil || s.analyzer.Size() != 512 {
		t.Fatalf("FFT dropdown did not auto-apply: Size=%q size=%d analyzer=%v", s.Size, s.size, s.analyzer != nil)
	}
}

func TestSpectrumDBDefaultsToAutomaticAndManualStaysForced(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	if s.DBMin != "" || s.DBMax != "" {
		t.Fatalf("default dB bounds = %q/%q, want automatic (empty)", s.DBMin, s.DBMax)
	}
	s.Size, s.Rate, s.Scale = "64", "64", "dB"
	m.spectrumApply()
	for i := 0; i < 64; i++ {
		v := math.Sin(2*math.Pi*4*float64(i)/64) + 0.01*math.Sin(2*math.Pi*8*float64(i)/64)
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{v}}, time.Now())
	}
	m.spectrumDisplay()
	if s.DisplayError != "" || !s.plot.AutoDecibels() {
		t.Fatalf("default dB did not use auto range: err=%q auto=%v", s.DisplayError, s.plot.AutoDecibels())
	}
	lo, hi := s.plot.ResolvedDBLimits()
	if !(hi > lo) {
		t.Fatalf("auto dB bounds invalid: %g..%g", lo, hi)
	}
	s.DBMin, s.DBMax = "-40", "0"
	m.spectrumDisplay()
	if s.DisplayError != "" || s.plot.AutoDecibels() {
		t.Fatalf("manual dB bounds rejected: err=%q auto=%v", s.DisplayError, s.plot.AutoDecibels())
	}
	if lo, hi := s.plot.ResolvedDBLimits(); lo != -40 || hi != 0 {
		t.Fatalf("manual dB bounds not forced: %g..%g", lo, hi)
	}
	s.DBMin, s.DBMax = "-40", ""
	m.spectrumDisplay()
	if !strings.Contains(s.DisplayError, "dB") {
		t.Fatalf("one-sided dB bounds must be rejected: %q", s.DisplayError)
	}
}
