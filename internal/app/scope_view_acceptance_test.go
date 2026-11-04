package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestScopePulseViewAcceptance(t *testing.T) {
	m, _ := newTestModel(t)
	m.Tab, m.ScopeSettingsOpen = 4, true
	m.cursor.triggerKind, m.cursor.pulseMin, m.cursor.pulseMax = "脉宽", "1ms", "4ms"
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()
	for _, label := range []string{"触发类型", "最小脉宽", "最大脉宽", "Oscilloscope plot", "单次捕获"} {
		r, ok := tt.Find(label)
		if !ok || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > 1120 || r.Y+r.H > 760 {
			t.Errorf("%s outside window or missing: %+v", label, r)
		}
	}
	m.ScopeArm()
	if m.Scope.Armed() || m.ScopeMessage == "" {
		t.Fatal("pulse trigger must reject batch reception timestamps")
	}
	m.ScopeTiming, m.ScopeRate = "固定采样率", "1000"
	m.ScopeApplyTiming()
	m.ScopeArm()
	if !m.Scope.Armed() || m.Scope.pulse == nil {
		t.Fatalf("pulse arm: %s", m.ScopeMessage)
	}
	m.cursor.pulseMin = "invalid"
	m.ScopeArm()
	if m.ScopeMessage == "" {
		t.Fatal("missing validation error")
	}
}

func TestScopeLegendSelectsStatisticsChannel(t *testing.T) {
	m, _ := newTestModel(t)
	m.Tab = 4
	m.handleRXAt([]byte("temp:1,pressure:10\ntemp:3,pressure:20\n"), time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()
	for _, step := range []struct {
		name, channel, reading string
		visible                bool
	}{
		{"pressure", "2", "CH2 · N 2 · 最小 10 · 最大 20 · 均值 15 · RMS 15.81 · 峰峰 10 · 频率 -- · 占空比 --", true},
		{"pressure", "2", "CH2 · N 2 · 最小 10 · 最大 20 · 均值 15 · RMS 15.81 · 峰峰 10 · 频率 -- · 占空比 --", false},
		{"temp", "1", "CH1 · N 2 · 最小 1 · 最大 3 · 均值 2 · RMS 2.236 · 峰峰 2 · 频率 -- · 占空比 --", false},
	} {
		if err := tt.Click(step.name); err != nil {
			t.Fatal(err)
		}
		if m.ScopeChannel != step.channel || !tt.HasText(step.reading) {
			t.Fatalf("click %s: channel=%s texts=%q", step.name, m.ScopeChannel, tt.Texts())
		}
		index := int(step.channel[0] - '1')
		if m.ScopePlot.Visible(index) != step.visible {
			t.Fatalf("click %s: unexpected visibility", step.name)
		}
	}
	if m.ScopePlot.Visible(1) {
		t.Fatal("selecting another channel changed its visibility")
	}
}

func TestScopeViewAcceptance(t *testing.T) {
	m, _ := newTestModel(t)
	m.Tab = 4
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()

	checkBounds := func(labels ...string) {
		t.Helper()
		for _, label := range labels {
			r, ok := tt.Find(label)
			if !ok {
				t.Errorf("%q missing; texts: %q", label, tt.Texts())
				continue
			}
			if r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > 1120 || r.Y+r.H > 760 {
				t.Errorf("%q outside window or empty: %+v", label, r)
			}
		}
	}
	checkBounds("Oscilloscope plot", "暂停", "清空", "单次捕获", "设置 ▾", "显示窗口 10s")
	if err := tt.Click("设置 ▾"); err != nil {
		t.Fatal(err)
	}
	if !m.ScopeSettingsOpen {
		t.Fatal("settings did not open")
	}
	checkBounds("设置 ▴", "应用采集", "Oscilloscope plot")
	if !tt.HasText("采样率 Hz") || !tt.HasText("前帧") || !tt.HasText("后帧") {
		t.Fatalf("settings controls missing: %q", tt.Texts())
	}
	if err := tt.Click("设置 ▴"); err != nil {
		t.Fatal(err)
	}
	if m.ScopeSettingsOpen {
		t.Fatal("settings did not close")
	}

	m.handleRXAt([]byte("temp:1\ntemp:2\n"), time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
	tt.Frame()
	if !tt.HasText("temp") || !tt.HasText("CH1 · N 2 · 最小 1 · 最大 2 · 均值 1.5 · RMS 1.581 · 峰峰 1 · 频率 -- · 占空比 --") {
		t.Fatalf("received telemetry not reflected in scope: %q", tt.Texts())
	}
	if err := tt.Click("暂停"); err != nil {
		t.Fatal(err)
	}
	if !m.ScopePaused || !tt.HasText("继续") {
		t.Fatal("pause did not update scope and toolbar")
	}
	if err := tt.Click("继续"); err != nil {
		t.Fatal(err)
	}
	if m.ScopePaused {
		t.Fatal("scope did not resume")
	}
	if err := tt.Click("清空"); err != nil {
		t.Fatal(err)
	}
	if len(m.Scope.Frames()) != 0 || !tt.HasText("统计（显示窗口）: 暂无数据") {
		t.Fatal("clear did not reset scope")
	}
	if err := tt.Click("单次捕获"); err != nil {
		t.Fatal(err)
	}
	if !m.Scope.Armed() || !tt.HasText("等待触发 / 采集中") {
		t.Fatalf("single capture did not arm: %s", m.ScopeMessage)
	}
}
