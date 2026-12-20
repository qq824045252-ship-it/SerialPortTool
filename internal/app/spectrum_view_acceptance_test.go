package app

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSpectrumFullViewReferenceAndLayout(t *testing.T) {
	m, _ := newTestModel(t)
	m.Tab = 2
	s := &m.spectrum
	s.Size, s.Rate = "8", "64"
	m.spectrumApply()
	for i := 0; i < 8; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()
	plot, ok := tt.Find("One-sided spectrum")
	if !ok || plot.W < 600 || plot.H < 250 || plot.X+plot.W > 1108 || plot.Y+plot.H > 744 {
		t.Fatalf("spectrum bounds: %+v found=%v", plot, ok)
	}
	if tt.HasText("分析选区") || tt.HasText("保存参考") {
		t.Fatal("settings should initially be closed")
	}
	// The rate's evidence belongs to the drawer that explains it, not to the
	// header: the page keeps one parameter row and one notice row at most.
	if tt.HasText("频谱时间基准：") {
		t.Fatal("time base detail should not take a header row")
	}
	if err := tt.Click("设置 ▾"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("频谱时间基准：") {
		t.Fatal("time base diagnostics missing from settings")
	}
	if s.settingsScroll.MaxY <= 0 {
		t.Fatalf("settings are not scrollable: %+v", s.settingsScroll)
	}
	tt.Scroll(1000, 500, 0, 10000)
	tt.Frame()
	for _, label := range []string{"保存参考", "清除参考", "导出频谱 CSV"} {
		r, found := tt.Find(label)
		if !found || r.X < 236 || r.Y < 0 || r.X+r.W > 1108 || r.Y+r.H > 744 {
			t.Errorf("%s bounds %+v found=%v", label, r, found)
		}
	}
	if err := tt.Click("保存参考"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("● 参考（已冻结）") {
		t.Fatal("reference missing")
	}
	tt.Scroll(1000, 500, 0, -100000)
	tt.Frame()
	s.Rate = "bad"
	if err := tt.Click("应用频谱设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("● 参考（已冻结）") {
		t.Fatal("invalid settings cleared reference")
	}
	s.Rate = "32"
	if err := tt.Click("应用频谱设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("● 参考（已冻结）") {
		t.Fatal("successful apply retained reference")
	}
}

// TestSpectrumReadingAndNoticeStayWithThePlot pins the header's information
// budget: the parameters stay above the curve, the reading sits inside the chart
// card under it, and every condition the page has to report shares one row so
// the plot is not pushed down by a stack of separate lines.
func TestSpectrumReadingAndNoticeStayWithThePlot(t *testing.T) {
	m, _ := newTestModel(t)
	m.Tab = 2
	s := &m.spectrum
	s.Size, s.Rate = "8", "64"
	m.spectrumApply()
	if s.analyzer == nil {
		t.Fatal(s.Message)
	}
	for i := 0; i < 8; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8)}}, time.Now())
	}
	// Three conditions at once: a retained-sample report, a status phrase and a
	// display setting the plot refuses.
	m.selectionMsg = "采样率已按实测 500 Hz 锁定"
	s.Message = "等待连续样本"
	s.Scale, s.DBReference = "dB", "0"

	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()

	plot, ok := tt.Find("One-sided spectrum")
	if !ok {
		t.Fatal("spectrum plot missing")
	}
	params, found := tt.Find(m.spectrumParamText())
	if !found || params.Y >= plot.Y {
		t.Fatalf("parameters must stay above the plot: %+v plot=%+v", params, plot)
	}
	if s.Measurement == "" {
		t.Fatal("no reading to place")
	}
	reading, found := tt.Find(s.Measurement)
	if !found || reading.Y < plot.Y+plot.H || reading.Y+reading.H > 760 {
		t.Fatalf("reading %q must sit under the curve: %+v plot=%+v", s.Measurement, reading, plot)
	}

	notice, warning := m.spectrumNoticeText()
	if !warning {
		t.Fatalf("notice should read as a warning: %s", notice)
	}
	for _, part := range []string{m.selectionMsg, s.Message, s.DisplayError} {
		if part == "" || !strings.Contains(notice, part) {
			t.Fatalf("notice %q is missing %q", notice, part)
		}
	}
	if joined := strings.Count(notice, "；"); joined != 2 {
		t.Fatalf("three conditions must share one row: %q", notice)
	}
	if !tt.HasText(notice) {
		t.Fatalf("joined notice not drawn: %v", tt.Texts())
	}
	for _, part := range []string{s.Message, s.DisplayError} {
		for _, text := range tt.Texts() {
			if text == part {
				t.Fatalf("%q is drawn on its own row instead of the notice line", part)
			}
		}
	}
}

func TestSpectrumAdvancedControlsAndPlotSpace(t *testing.T) {
	m, _ := newTestModel(t)
	m.Tab = 2
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()
	if err := tt.Click("设置 ▾"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, label := range []string{"频谱通道", "频谱点数", "频谱重叠率百分比", "频谱采样率 Hz", "频谱窗函数", "频谱数值"} {
		r, ok := tt.Find(label)
		if !ok || r.W <= 0 || r.H <= 0 || r.X < 236 || r.X+r.W > 1108 || r.Y < 0 || r.Y+r.H > 744 {
			t.Errorf("%s bounds %+v found=%v", label, r, ok)
		}
	}
	m.spectrum.Average = "7"
	if err := tt.Click("设置 ▴"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.spectrum.Average != "7" || tt.HasText("频谱窗函数") {
		t.Fatal("settings lost or panel remains visible")
	}
}
