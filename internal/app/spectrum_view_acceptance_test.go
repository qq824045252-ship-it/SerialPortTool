package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSpectrumFullViewReferenceAndLayout(t *testing.T) {
	m, _ := newTestModel(t)
	m.Tab = 5
	s := &m.spectrum
	s.Size, s.Rate = "8", "64"
	m.spectrumApply()
	for i := 0; i < 8; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()
	plot, ok := tt.Find("One-sided spectrum")
	if !ok || plot.W < 600 || plot.H < 250 || plot.X+plot.W > 1108 || plot.Y+plot.H > 744 {
		t.Fatalf("spectrum bounds: %+v found=%v", plot, ok)
	}
	wave, ok := tt.Find("Oscilloscope plot")
	if !ok || wave.W < 600 || wave.H < 60 || wave.Y+wave.H > 744 || wave.H >= plot.H {
		t.Fatalf("waveform bounds: %+v found=%v", wave, ok)
	}
	if tt.HasText("分析选区") || tt.HasText("保存参考") {
		t.Fatal("settings should initially be closed")
	}
	if err := tt.Click("设置与工具 ▾"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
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
	if !tt.HasText("● Reference (frozen)") {
		t.Fatal("reference missing")
	}
	tt.Scroll(1000, 500, 0, -500)
	tt.Frame()
	s.Rate = "bad"
	if err := tt.Click("应用频谱设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("● Reference (frozen)") {
		t.Fatal("invalid settings cleared reference")
	}
	s.Rate = "32"
	if err := tt.Click("应用频谱设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("● Reference (frozen)") {
		t.Fatal("successful apply retained reference")
	}
}

func TestSpectrumAdvancedControlsAndPlotSpace(t *testing.T) {
	m, _ := newTestModel(t)
	m.Tab = 5
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()
	if err := tt.Click("设置与工具 ▾"); err != nil {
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
	if err := tt.Click("关闭设置 ▴"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.spectrum.Average != "7" || tt.HasText("频谱窗函数") {
		t.Fatal("settings lost or panel remains visible")
	}
}
