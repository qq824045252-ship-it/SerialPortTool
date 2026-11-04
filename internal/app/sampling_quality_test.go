package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSamplingQualityUsesAppliedTiming(t *testing.T) {
	m, _ := newTestModel(t)
	for _, tab := range []int{4, 5} {
		m.Tab = tab
		tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
		tt.Frame()
		want := "采样质量：主机接收时间（同批已按读取间隔分摊） · 实测节奏未知（样本不足） · 中断 0 次"
		if !tt.HasText(want) {
			t.Fatalf("tab %d missing %q: %q", tab, want, tt.Texts())
		}
	}
	m.ScopeTiming, m.ScopeRate = "固定采样率", "100"
	if got := m.samplingQualityText(); got != "采样质量：主机接收时间（同批已按读取间隔分摊） · 实测节奏未知（样本不足） · 中断 0 次" {
		t.Fatal(got)
	}
	m.ScopeApplyTiming()
	want := "采样质量：100 Hz · 按表单指定 · 实测节奏未知（样本不足） · 中断 0 次 · 缺帧数未知"
	for _, tab := range []int{4, 5} {
		m.Tab = tab
		tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
		tt.Frame()
		if !tt.HasText(want) {
			t.Fatalf("tab %d missing %q: %q", tab, want, tt.Texts())
		}
	}
}
