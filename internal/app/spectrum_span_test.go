package app

import (
	"math"
	"strings"
	"testing"
	"time"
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
