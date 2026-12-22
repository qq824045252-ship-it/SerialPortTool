package app

import (
	"strings"
	"testing"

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
