package app

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestChartFixedXAxisAppliesAndValidates(t *testing.T) {
	m, _ := newTestModel(t)
	m.ChartXAxisMode = "固定范围"
	m.ChartXMin, m.ChartXMax = "-10", "0"
	if err := m.applyChartDisplay(); err != nil {
		t.Fatalf("apply fixed x axis: %v", err)
	}
	if m.Chart.XAutoScale() {
		t.Fatal("chart x axis stayed automatic")
	}
	if lo, hi := m.Chart.FixedXRange(); lo != -10 || hi != 0 {
		t.Fatalf("fixed x range = [%v, %v], want [-10, 0]", lo, hi)
	}
	// Invalid bounds are reported instead of silently disabling the axis.
	m.ChartXMin, m.ChartXMax = "5", "1"
	if err := m.applyChartDisplay(); err == nil || !strings.Contains(err.Error(), "X 轴") {
		t.Fatalf("invalid x range error = %v", err)
	}
	m.ChartXAxisMode = "自动滚动"
	if err := m.applyChartDisplay(); err != nil {
		t.Fatalf("restore auto x axis: %v", err)
	}
	if !m.Chart.XAutoScale() {
		t.Fatal("chart x axis did not restore automatic scrolling")
	}
}

func TestChartSettingsExposeBothAxisRanges(t *testing.T) {
	m, _ := newTestModel(t)
	m.Tab = 1
	m.ChartSettingsOpen = true
	tt := ui.NewTester(m.View, 1120, 760)
	tt.Frame()
	for _, label := range []string{"X轴范围", "Y轴范围", "数据点数量"} {
		if !tt.HasText(label) {
			t.Fatalf("chart settings missing %q: %v", label, tt.Texts())
		}
	}
	if _, ok := tt.Find("应用显示设置"); !ok {
		t.Fatal("apply display button pushed out of the rail")
	}
}

func TestChartWindowHasNoFixedLimit(t *testing.T) {
	m, _ := newTestModel(t)
	m.ChartWindow = "123456"
	if err := m.applyChartDisplay(); err != nil {
		t.Fatalf("large chart window rejected: %v", err)
	}
	if m.Chart.Window() != 123456 {
		t.Fatalf("chart window = %d, want 123456", m.Chart.Window())
	}
	m.ChartWindow = "0"
	if err := m.applyChartDisplay(); err == nil {
		t.Fatal("zero chart window accepted")
	}
}

func TestSpectrumChannelMultiSelectDropdown(t *testing.T) {
	m := New(nil, nil)
	m.HandleRX([]byte("sig:0, ref:0\n"))
	s := &m.spectrum
	s.Size, s.Rate, s.Channel = "8", "100", "1"
	m.spectrumApply()
	if s.analyzer == nil {
		t.Fatal(s.Message)
	}
	m.Tab = 2
	s.Advanced = true
	tt := ui.NewTester(m.View, 1120, 760)
	tt.Frame()
	if err := tt.Click("频谱通道"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("2 · ref") {
		t.Fatalf("channel options missing from open dropdown: %v", tt.Texts())
	}
	if err := tt.Click("2 · ref"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(s.overlays) != 1 || s.overlays[0].channel != 1 {
		t.Fatalf("multi-select did not add the overlay: overlays=%+v", s.overlays)
	}
	if !s.channelMenu.Open {
		t.Fatal("dropdown closed after one pick instead of allowing multi-select")
	}
	if err := tt.Click("2 · ref"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(s.overlays) != 0 {
		t.Fatalf("multi-select did not remove the overlay: overlays=%+v", s.overlays)
	}
}

func TestSpectrumSelectAllTwentyChannelsDisplaysImmediately(t *testing.T) {
	m := New(nil, nil)
	names := make([]string, 20)
	values := make([]float64, 20)
	for i := range names {
		names[i] = fmt.Sprintf("p%d", i)
		values[i] = float64(i)
	}
	m.receiveTelemetryPacket(TelemetryPacket{Names: names, Values: values}, time.Unix(100, 0))
	s := &m.spectrum
	s.Size, s.Rate, s.Channel = "8", "64", "1"
	m.spectrumApply()
	base := time.Unix(100, 0)
	for i := 0; i < 8; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: names, Values: values}, base.Add(time.Duration(i+1)*time.Second/64))
	}
	if len(s.history) == 0 {
		t.Fatalf("no primary spectrum window: %s", s.Message)
	}
	for i := 1; i < 20; i++ {
		m.setSpectrumChannelSelected(i, true)
	}
	if len(s.overlays) != 19 {
		t.Fatalf("overlay count = %d, want 19", len(s.overlays))
	}
	for i := range s.overlays {
		if len(s.overlays[i].display) == 0 {
			t.Fatalf("overlay channel %d had no immediate display", s.overlays[i].channel)
		}
	}
	if s.plot.OverlayCount() != 19 {
		t.Fatalf("plot overlay count = %d, want 19", s.plot.OverlayCount())
	}
}

func TestSpectrumReadoutPerSelectedChannel(t *testing.T) {
	m := New(nil, nil)
	m.HandleRX([]byte("a:0, b:0\n"))
	s := &m.spectrum
	s.Size, s.Rate, s.Channel = "8", "64", "1"
	m.spectrumApply()
	m.setSpectrumChannelSelected(1, true)
	base := time.Unix(100, 0)
	for i := 0; i < 8; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{
			Names: []string{"a", "b"},
			Values: []float64{
				math.Sin(2 * math.Pi * float64(i) / 8),
				math.Sin(2 * math.Pi * 2 * float64(i) / 8),
			},
		}, base.Add(time.Duration(i)*time.Second/64))
	}
	if len(s.ChannelReadouts) != 2 {
		t.Fatalf("readout count = %d, want 2: %+v", len(s.ChannelReadouts), s.ChannelReadouts)
	}
	if !strings.Contains(s.ChannelReadouts[0].Label, "a") || !strings.Contains(s.ChannelReadouts[0].Value, "8 Hz") {
		t.Fatalf("primary readout = %+v", s.ChannelReadouts[0])
	}
	if !strings.Contains(s.ChannelReadouts[1].Label, "b") || !strings.Contains(s.ChannelReadouts[1].Value, "16 Hz") {
		t.Fatalf("overlay readout = %+v", s.ChannelReadouts[1])
	}
	m.Tab = 2
	tt := ui.NewTester(m.View, 1120, 760)
	tt.Frame()
	for _, ro := range s.ChannelReadouts {
		if !tt.HasText(ro.Label + "  " + ro.Value) {
			t.Fatalf("readout %q not drawn: %v", ro.Label+"  "+ro.Value, tt.Texts())
		}
	}
}

func TestSpectrumChannelMultiSelectPromotesPrimary(t *testing.T) {
	m := New(nil, nil)
	m.HandleRX([]byte("sig:0, ref:0\n"))
	s := &m.spectrum
	s.Size, s.Rate, s.Channel = "8", "100", "1"
	m.spectrumApply()
	m.setSpectrumChannelSelected(1, true)
	if len(s.overlays) != 1 {
		t.Fatalf("overlay not selected: %+v", s.overlays)
	}
	m.setSpectrumChannelSelected(0, false)
	if s.channel != 1 || s.Channel != "2 · ref" {
		t.Fatalf("primary not promoted: channel=%d form=%q", s.channel, s.Channel)
	}
	// Turning off the only remaining channel is refused, keeping a primary.
	m.setSpectrumChannelSelected(1, false)
	if s.channel != 1 {
		t.Fatalf("last selected channel was cleared: channel=%d", s.channel)
	}
}

func TestSpectrumLogScaleWithZeroLowerBoundUsesFirstPositiveBin(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate = "8", "64"
	s.FrequencyScale, s.FreqLow, s.FreqHigh = "对数", "0", "20"
	m.spectrumApply()
	if s.analyzer == nil {
		t.Fatal(s.Message)
	}
	s.plot.SetSpectrum([]float64{0, 0, 1, 0, 0}, 32)
	m.spectrumDisplay()
	if s.DisplayError != "" {
		t.Fatalf("log scale with lower 0 rejected: %s", s.DisplayError)
	}
	if !s.plot.FrequencyLog() {
		t.Fatal("log scale was not applied to the plot")
	}
	lo, hi := s.plot.VisibleFrequencyBounds()
	if math.Abs(lo-8) > 1e-9 || math.Abs(hi-20) > 1e-9 {
		t.Fatalf("log bounds = %g..%g, want first bin 8..20", lo, hi)
	}
	// 0–0 remains the automatic full-band log axis.
	s.FreqLow, s.FreqHigh = "0", "0"
	m.spectrumDisplay()
	if lo, hi := s.plot.VisibleFrequencyBounds(); math.Abs(lo-8) > 1e-9 || math.Abs(hi-32) > 1e-9 {
		t.Fatalf("auto log bounds = %g..%g, want 8..32", lo, hi)
	}
}

func TestSpectrumWindowsAllApply(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.RemoveDC = "8", "64", true
	base := time.Unix(100, 0)
	for _, window := range []string{"矩形", "Hann", "Blackman-Harris", "Flat-top"} {
		s.Window = window
		m.spectrumApply()
		if s.analyzer == nil || s.activeWindow != window {
			t.Fatalf("window %q did not apply: analyzer=%v active=%q msg=%q", window, s.analyzer != nil, s.activeWindow, s.Message)
		}
		for i := 0; i < 8; i++ {
			at := base.Add(time.Duration(i) * time.Second / 64)
			m.receiveTelemetryPacket(TelemetryPacket{
				Names:  []string{"x"},
				Values: []float64{math.Sin(2 * math.Pi * 2 * float64(i) / 8)},
			}, at)
		}
		if len(s.last.Amplitudes) < 3 {
			t.Fatalf("window %q produced no spectrum: %s", window, s.Message)
		}
		if peak := s.last.Amplitudes[2]; math.Abs(peak-1) > 0.05 {
			t.Fatalf("window %q on-bin amplitude = %g, want ~1", window, peak)
		}
	}
}

func TestSpectrumWindowDropdownAppliesSelection(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate = "8", "64"
	m.spectrumApply()
	m.Tab = 2
	s.Advanced = true
	tt := ui.NewTester(m.View, 1120, 760)
	tt.Frame()
	if err := tt.Click("频谱窗函数"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Flat-top") {
		t.Fatalf("window options missing from dropdown: %v", tt.Texts())
	}
	if err := tt.Click("Flat-top"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.Window != "Flat-top" {
		t.Fatalf("window dropdown selected %q", s.Window)
	}
	if err := tt.Click("应用频谱设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.activeWindow != "Flat-top" || s.analyzer == nil {
		t.Fatalf("window apply failed: active=%q analyzer=%v msg=%q", s.activeWindow, s.analyzer != nil, s.Message)
	}
}

// TestSpectrumPowerAverageForAmplitudeQuantities verifies that averaging
// amplitude-like quantities (peak, RMS, ASD) happens in the power domain: two
// frames with amplitudes 1 and 3 average to sqrt(5), not 2. PSD is already a
// power quantity and stays linear.
func TestSpectrumPowerAverageForAmplitudeQuantities(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.activeQuantity, s.activeAverage = "峰值", 2
	freqs := []float64{0, 1, 2, 3, 4}
	first := Spectrum{Frequencies: freqs, Amplitudes: []float64{0, 1, 0, 0, 0}, PSD: []float64{0, 1, 0, 0, 0}}
	second := Spectrum{Frequencies: freqs, Amplitudes: []float64{0, 3, 0, 0, 0}, PSD: []float64{0, 9, 0, 0, 0}}
	m.spectrumUpdatePlot(first, true)
	m.spectrumUpdatePlot(second, true)
	if want := math.Sqrt(5); math.Abs(s.averaged[1]-want) > 1e-12 {
		t.Fatalf("peak power average = %g, want sqrt(5) = %g", s.averaged[1], want)
	}
	if math.Abs(s.display[1]-math.Sqrt(5)) > 1e-12 {
		t.Fatalf("peak display = %g, want sqrt(5)", s.display[1])
	}

	s.activeQuantity = "PSD"
	s.averaged, s.avgSq, s.averageCount = nil, nil, 0
	m.spectrumUpdatePlot(first, true)
	m.spectrumUpdatePlot(second, true)
	if math.Abs(s.averaged[1]-5) > 1e-12 {
		t.Fatalf("PSD average = %g, want linear 5", s.averaged[1])
	}

	// Overlay averaging follows the same rule.
	ov := &spectrumOverlayState{}
	s.activeQuantity, s.activeAverage = "峰值", 2
	m.updateOverlayDisplay(ov, first)
	m.updateOverlayDisplay(ov, second)
	if math.Abs(ov.display[1]-math.Sqrt(5)) > 1e-12 {
		t.Fatalf("overlay peak power average = %g, want sqrt(5)", ov.display[1])
	}
	s.activeQuantity = "PSD"
	ov.averaged, ov.avgSq, ov.count = nil, nil, 0
	m.updateOverlayDisplay(ov, first)
	m.updateOverlayDisplay(ov, second)
	if math.Abs(ov.display[1]-5) > 1e-12 {
		t.Fatalf("overlay PSD average = %g, want linear 5", ov.display[1])
	}
}

// TestSpectrumMeasureFlatTopSkipsInterpolation verifies that selecting
// three-point interpolation under a Flat-top window gives an explicit notice
// instead of a meaningless three-bin fit.
func TestSpectrumMeasureFlatTopSkipsInterpolation(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Window, s.Interpolate = "256", "256", "Flat-top", true
	m.spectrumApply()
	frames := make([]selectionCaptureFrame, 256)
	start := time.Unix(400, 0)
	for i := range frames {
		frames[i] = selectionCaptureFrame{Time: start.Add(time.Duration(i) * s.interval), Value: math.Sin(2 * math.Pi * 20.35 * float64(i) / 256)}
	}
	m.spectrumAnalyze(frames, false)
	if !strings.Contains(s.Measurement, "Flat-top 窗不适用三点频率插值") || strings.Contains(s.Measurement, "三点插值 ") {
		t.Fatalf("Flat-top interpolation notice missing: %q", s.Measurement)
	}
}

func TestSpectrumSmoothingStabilizesDisplay(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	if s.Smooth != "0" {
		t.Fatalf("default smoothing = %q, want 0", s.Smooth)
	}
	s.Smooth = "80"
	m.spectrumDisplay()
	if s.DisplayError != "" || math.Abs(s.smoothWeight-0.8) > 1e-12 {
		t.Fatalf("smooth setup: weight=%v err=%q", s.smoothWeight, s.DisplayError)
	}
	s.activeQuantity = "峰值"
	freqs := []float64{0, 1, 2, 3, 4}
	m.spectrumUpdatePlot(Spectrum{Frequencies: freqs, Amplitudes: []float64{0, 0, 1, 0, 0}, PSD: make([]float64, len(freqs))}, true)
	if math.Abs(s.display[2]-1) > 1e-12 {
		t.Fatalf("first smoothed frame = %v, want 1", s.display[2])
	}
	s.last = Spectrum{Frequencies: freqs, Amplitudes: []float64{0, 0, 5, 0, 0}, PSD: make([]float64, len(freqs))}
	m.spectrumUpdatePlot(s.last, true)
	if math.Abs(s.display[2]-1.8) > 1e-12 {
		t.Fatalf("smoothed frame = %v, want 0.8*1+0.2*5=1.8", s.display[2])
	}
	// The single-channel measurement quotes the smoothed displayed peak, while
	// band power and THD still come from the raw frame.
	m.spectrumMeasure()
	if !strings.Contains(s.Measurement, "2 Hz · 1.8 输入单位") {
		t.Fatalf("measurement did not follow the displayed curve: %q", s.Measurement)
	}
	s.Smooth = "bad"
	m.spectrumDisplay()
	if !strings.Contains(s.DisplayError, "平滑") {
		t.Fatalf("invalid smoothing not reported: %q", s.DisplayError)
	}
}

func TestSpectrumLiveFFTSizeUpTo16384(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate = "4096", "500"
	m.spectrumApply()
	if s.analyzer == nil || s.analyzer.Size() != 4096 || s.ConfigError != "" {
		t.Fatalf("4096-point live FFT rejected: analyzer=%v msg=%q config=%q", s.analyzer != nil, s.Message, s.ConfigError)
	}
	s.Size = "2560"
	m.spectrumApply()
	if s.analyzer == nil || s.analyzer.Size() != 4096 || s.size != 4096 || s.ConfigError != "" {
		t.Fatalf("non-power-of-two FFT not rounded up: analyzer=%v size=%d config=%q", s.analyzer != nil, s.size, s.ConfigError)
	}
	if s.Size != "4096" {
		t.Fatalf("requested point count not synced to the rounded size: %q", s.Size)
	}
	if !strings.Contains(s.Message, "取整") || !strings.Contains(s.Message, "4096") || !strings.Contains(s.Message, "Δf") {
		t.Fatalf("rounded FFT size not reported: %q", s.Message)
	}
	s.Size = "3"
	m.spectrumApply()
	if s.ConfigError == "" {
		t.Fatal("point count below four accepted")
	}
}

func TestSpectrumLinearAmplitudeRangeConfigurable(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Scale = "8", "64", "线性"
	m.spectrumApply()
	s.AmpMin, s.AmpMax = "0.5", "2.5"
	m.spectrumDisplay()
	if s.DisplayError != "" {
		t.Fatalf("linear amplitude range rejected: %s", s.DisplayError)
	}
	lo, hi, ok := s.plot.LinearRange()
	if !ok || lo != 0.5 || hi != 2.5 {
		t.Fatalf("linear range = %v..%v ok=%v", lo, hi, ok)
	}
	s.AmpMin, s.AmpMax = "3", "1"
	m.spectrumDisplay()
	if !strings.Contains(s.DisplayError, "幅度") {
		t.Fatalf("invalid amplitude range not reported: %q", s.DisplayError)
	}
	s.AmpMin, s.AmpMax = "", ""
	m.spectrumDisplay()
	if _, _, ok := s.plot.LinearRange(); ok || s.DisplayError != "" {
		t.Fatalf("clearing amplitude range failed: ok=%v err=%q", ok, s.DisplayError)
	}
}
