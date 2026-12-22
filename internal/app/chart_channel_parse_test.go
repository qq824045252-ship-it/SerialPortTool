package app

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestChartFollowsParsedChannelNamesAndResetsOnSessionBoundary(t *testing.T) {
	m, _ := newTestModel(t)
	m.HandleRX([]byte("温度:25.5, 湿度:60.2\n"))
	if got := m.Chart.Channel(0).Name(); got != "温度" {
		t.Fatalf("channel 0 = %q, want 温度", got)
	}

	// A new connection starts a new capture; old device labels and samples
	// must not linger in the chart, and the chart waits with one placeholder
	// channel instead of keeping the previous device's channel set.
	m.resetCapture()
	if m.Chart.ChannelCount() != 1 || m.Chart.Channel(0).Name() != "CH1" {
		t.Fatalf("chart after reset = %d channels, first %q", m.Chart.ChannelCount(), m.Chart.Channel(0).Name())
	}
	if m.Chart.Samples() != 0 {
		t.Fatalf("chart kept %d samples across a session boundary", m.Chart.Samples())
	}

	m.HandleRX([]byte("SetVoltage: CH=1, V=, Range=[, ], Ratio=, DAC=0x0E14\r\n" +
		"DAC8563 TX: CMD=0x18, DATA=0x0E14, STATUS=0\r\n"))
	want := []string{"CH", "V", "Range", "CH4", "Ratio", "DAC", "CMD", "DATA", "STATUS"}
	if m.Chart.ChannelCount() != len(want) {
		t.Fatalf("chart channels = %d, want exactly %d parsed channels", m.Chart.ChannelCount(), len(want))
	}
	for i, name := range want {
		if got := m.Chart.Channel(i).Name(); got != name {
			t.Fatalf("channel %d = %q, want %q", i, got, name)
		}
	}
	if m.Chart.Samples() != 2 {
		t.Fatalf("samples = %d, want 2", m.Chart.Samples())
	}

	// An applied custom rename wins over the parsed label.
	m.ChannelCustomNames[0], m.chartCustomNames[0] = "我的通道", "我的通道"
	m.Chart.Channel(0).SetName("我的通道")
	m.HandleRX([]byte("SetVoltage: CH=2, V=8, Range=[0,10], Ratio=1, DAC=0xFFFF\r\n"))
	if got := m.Chart.Channel(0).Name(); got != "我的通道" {
		t.Fatalf("custom name overwritten: %q", got)
	}
}

func TestSpectrumStartUsesMeasuredCadenceAndFallback(t *testing.T) {
	m := New(nil, nil)
	for i := 0; i < cadenceLockFrames; i++ {
		m.arrival.observe(20 * time.Millisecond)
	}
	m.spectrumStart()
	s := &m.spectrum
	if s.analyzer == nil {
		t.Fatalf("spectrum did not start: %s", s.Message)
	}
	if got := s.analyzer.SampleRate(); math.Abs(got-50) > 1e-6 {
		t.Fatalf("sample rate = %v, want 50 (measured)", got)
	}

	empty := New(nil, nil)
	empty.spectrumStart()
	if empty.spectrum.analyzer == nil || empty.spectrum.Rate != "100" {
		t.Fatalf("fallback start failed: analyzer=%v rate=%q msg=%q",
			empty.spectrum.analyzer != nil, empty.spectrum.Rate, empty.spectrum.Message)
	}
}

func TestSpectrumStartButtonUsesMeasuredRate(t *testing.T) {
	m := New(nil, nil)
	for i := 0; i < cadenceLockFrames; i++ {
		m.arrival.observe(20 * time.Millisecond)
	}
	tt := ui.NewTester(func(c *ui.Context) { m.renderSpectrumTab(c) }, 1120, 760)
	tt.Frame()
	if err := tt.Click("启动频谱分析"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.spectrum.analyzer == nil {
		t.Fatalf("start button did not start analysis: %s", m.spectrum.Message)
	}
	if got := m.spectrum.analyzer.SampleRate(); math.Abs(got-50) > 1e-6 {
		t.Fatalf("sample rate = %v, want 50", got)
	}
}

func TestSpectrumZoomButtonsFitLabels(t *testing.T) {
	m := New(nil, nil)
	tt := ui.NewTester(func(c *ui.Context) { m.renderSpectrumTab(c) }, 1120, 760)
	tt.Frame()
	for _, label := range []string{"缩小", "放大"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%q button missing; texts: %v", label, tt.Texts())
		}
		if r.W < 64 {
			t.Errorf("%q button width %v too narrow for its label", label, r.W)
		}
	}
}

func TestAlternatingLogLinesGroupIntoOneSamplePerCycle(t *testing.T) {
	m := New(nil, nil)
	setLine := "SetVoltage: CH=1, V=, Range=[, ], Ratio=, DAC=0x0E14\r\n"
	dacLine := "DAC8563 TX: CMD=0x18, DATA=0x0E14, STATUS=0\r\n"
	t0 := time.Unix(100, 0)
	m.decodeAndPlot([]byte(setLine+dacLine), t0)
	if !m.mergeMode {
		t.Fatal("alternating line schemas were not detected")
	}
	if m.Chart.Samples() != 2 {
		t.Fatalf("startup samples = %d, want 2", m.Chart.Samples())
	}

	// Cycle 2 is held until the next cycle's first line proves it complete.
	m.decodeAndPlot([]byte(setLine), t0.Add(100*time.Millisecond))
	m.decodeAndPlot([]byte(dacLine), t0.Add(105*time.Millisecond))
	if m.Chart.Samples() != 2 {
		t.Fatalf("pending cycle emitted early: %d samples", m.Chart.Samples())
	}
	m.decodeAndPlot([]byte("SetVoltage: CH=1, V=1, Range=[0,1], Ratio=2, DAC=0xF332\r\n"), t0.Add(200*time.Millisecond))
	if m.Chart.Samples() != 3 {
		t.Fatalf("merged cycle samples = %d, want 3", m.Chart.Samples())
	}
	want := map[string]float64{"CH": 1, "DAC": 0x0E14, "CMD": 0x18, "DATA": 0x0E14, "STATUS": 0}
	for name, wantValue := range want {
		index, ok := m.captureNames[name]
		if !ok || m.captureValues[index] != wantValue {
			t.Fatalf("%s = %v at %d (ok=%v), want %v", name, m.captureValues[index], index, ok, wantValue)
		}
	}

	m.decodeAndPlot([]byte("DAC8563 TX: CMD=0x19, DATA=0xFFFF, STATUS=0\r\n"), t0.Add(205*time.Millisecond))
	m.decodeAndPlot([]byte("SetVoltage: CH=0, V=2, Range=[0,2], Ratio=3, DAC=0xFFFF\r\n"), t0.Add(300*time.Millisecond))
	if m.Chart.Samples() != 4 {
		t.Fatalf("second merged cycle samples = %d, want 4", m.Chart.Samples())
	}
	if got := m.arrival.rate(); math.Abs(got-10) > 0.5 {
		t.Fatalf("merged cadence rate = %v, want ~10 Hz", got)
	}
	m.spectrum.Size = "8"
	m.spectrumStart()
	if m.spectrum.analyzer == nil {
		t.Fatalf("spectrum did not start: %s", m.spectrum.Message)
	}
	if got := m.spectrum.analyzer.SampleRate(); math.Abs(got-10) > 0.5 {
		t.Fatalf("spectrum sample rate = %v, want ~10 Hz", got)
	}
}

func TestSpectrumChannelPickerFollowsParsedChannels(t *testing.T) {
	m := New(nil, nil)
	m.HandleRX([]byte("温度:1, 湿度:2\n"))
	options := m.spectrumChannelOptions()
	if len(options) != 2 || options[0] != "1 · 温度" || options[1] != "2 · 湿度" {
		t.Fatalf("channel options = %v", options)
	}
	s := &m.spectrum
	s.Size, s.Rate = "8", "64"
	s.Channel = "2 · 湿度"
	m.spectrumApply()
	if s.analyzer == nil || s.channel != 1 {
		t.Fatalf("picker label apply: analyzer=%v channel=%d msg=%q", s.analyzer != nil, s.channel, s.Message)
	}
	if got := m.spectrumParamText(); !strings.Contains(got, "CH2 · 湿度") {
		t.Fatalf("parameter text = %q, want parsed channel name", got)
	}
	s.Channel = "1"
	m.spectrumApply()
	if s.analyzer == nil || s.channel != 0 {
		t.Fatalf("legacy numeric channel apply failed: channel=%d msg=%q", s.channel, s.Message)
	}

	s.Channel = "2"
	s.Advanced = true
	tt := ui.NewTester(func(c *ui.Context) { m.renderSpectrumTab(c) }, 1120, 760)
	tt.Frame()
	if s.Channel != "2 · 湿度" {
		t.Fatalf("rendered channel value = %q, want picker label", s.Channel)
	}
	if !tt.HasText("2 · 湿度") {
		t.Fatalf("channel label missing from picker: %v", tt.Texts())
	}
}

func TestSpectrumMultiChannelOverlayAnalysis(t *testing.T) {
	m := New(nil, nil)
	m.HandleRX([]byte("sig:0, ref:0\n"))
	s := &m.spectrum
	s.Size, s.Rate = "8", "100"
	s.Channel = "1"
	m.spectrumApply()
	if s.analyzer == nil {
		t.Fatalf("spectrum did not start: %s", s.Message)
	}
	m.setSpectrumOverlay(1, true)
	if len(s.overlays) != 1 || s.overlays[0].channel != 1 {
		t.Fatalf("overlays = %+v", s.overlays)
	}
	base := time.Unix(100, 0)
	for i := 0; i < 8; i++ {
		at := base.Add(time.Duration(i) * 10 * time.Millisecond)
		m.receiveTelemetryPacket(TelemetryPacket{
			Names:  []string{"sig", "ref"},
			Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8), math.Sin(2 * math.Pi * 2 * float64(i) / 8)},
		}, at)
	}
	ov := &s.overlays[0]
	if len(ov.last.Frequencies) != 5 || len(ov.display) != 5 {
		t.Fatalf("overlay result bins = %d/%d, want 5: %s", len(ov.last.Frequencies), len(ov.display), s.Message)
	}
	peak := 0
	for i := 1; i < len(ov.last.Amplitudes); i++ {
		if ov.last.Amplitudes[i] > ov.last.Amplitudes[peak] {
			peak = i
		}
	}
	if peak != 2 {
		t.Fatalf("overlay peak bin = %d, want 2 (25 Hz), amplitudes=%v", peak, ov.last.Amplitudes)
	}
	if s.plot.OverlayCount() != 1 {
		t.Fatalf("plot overlay count = %d, want 1", s.plot.OverlayCount())
	}
	if !strings.Contains(m.spectrumParamText(), "叠加 1 通道") {
		t.Fatalf("parameter text missing overlay count: %q", m.spectrumParamText())
	}
	if len(s.history) != 1 || len(ov.history) != 1 || len(ov.history[0]) != 5 {
		t.Fatalf("heat histories: primary=%d overlay=%d rows=%v", len(s.history), len(ov.history), ov.history)
	}
	if s.plot.HeatExtraCount() != 1 {
		t.Fatalf("plot heat extra count = %d, want 1", s.plot.HeatExtraCount())
	}

	s.Advanced = true
	m.Tab = 2
	tt := ui.NewTester(func(c *ui.Context) { m.renderSpectrumTab(c) }, 1120, 760)
	tt.Frame()
	if !tt.HasText("多通道叠加（可多选）") || !tt.HasText("2 · ref") {
		t.Fatalf("overlay controls missing: %v", tt.Texts())
	}
	s.Mode = "时频图"
	tt.Frame()
	if !tt.HasText("CH1 · sig") || !tt.HasText("CH2 · ref") {
		t.Fatalf("multi-channel heatmap panels missing: %v", tt.Texts())
	}
	m.setSpectrumOverlay(1, false)
	if len(s.overlays) != 0 || s.plot.OverlayCount() != 0 || s.plot.HeatExtraCount() != 0 {
		t.Fatalf("overlay removal left state: %d/%d/%d", len(s.overlays), s.plot.OverlayCount(), s.plot.HeatExtraCount())
	}
}

func TestSpectrumOverlaysAreNotCapped(t *testing.T) {
	m := New(nil, nil)
	m.HandleRX([]byte("a:1,b:2,c:3,d:4,e:5,f:6,g:7,h:8,i:9,j:10,k:11,l:12\n"))
	s := &m.spectrum
	s.Size, s.Rate = "8", "100"
	s.Channel = "1"
	m.spectrumApply()
	if s.analyzer == nil {
		t.Fatalf("spectrum did not start: %s", s.Message)
	}
	for i := 1; i < 12; i++ {
		m.setSpectrumOverlay(i, true)
	}
	if len(s.overlays) != 11 {
		t.Fatalf("overlay count = %d, want all 11 other channels", len(s.overlays))
	}
	if !strings.Contains(m.spectrumParamText(), "叠加 11 通道") {
		t.Fatalf("parameter text = %q, want 11 overlaid channels", m.spectrumParamText())
	}
}
