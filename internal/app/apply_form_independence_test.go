package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestApplyButtonsKeepOtherFormPending(t *testing.T) {
	m, _ := newTestModel(t)
	m.ScopeTiming, m.ScopeRate, m.ScopeWindow = "固定采样率", "100", "1"
	m.ScopeApplyTiming()
	m.spectrum.Size, m.spectrum.Rate = "8", "100"
	m.spectrumApply()
	analyzer := m.spectrum.analyzer

	m.spectrum.Size, m.spectrum.Rate = "16", "200"
	m.ScopeRate = "50"
	m.Tab, m.ScopeSettingsOpen = 4, true
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()
	if err := tt.Click("应用采集"); err != nil {
		t.Fatal(err)
	}
	if m.Scope.interval != 20*time.Millisecond || m.spectrum.analyzer != analyzer || m.spectrum.interval != 10*time.Millisecond || m.spectrum.Size != "16" || m.spectrum.Rate != "200" {
		t.Fatalf("scope apply changed spectrum: interval=%v size=%s rate=%s", m.spectrum.interval, m.spectrum.Size, m.spectrum.Rate)
	}
	m.ScopeWindow, m.ScopeRate = "2", "25"
	m.Tab = 5
	tt.Frame()
	if err := tt.Click("设置 ▾"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	// The apply button of the first group is on screen without scrolling; the
	// rail exists so that a pending form never hides behind a drawer.
	if err := tt.Click("应用频谱设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.spectrum.interval != 5*time.Millisecond || m.Scope.interval != 20*time.Millisecond || m.ScopePlot.Window() != time.Second || m.ScopeWindow != "2" || m.ScopeRate != "25" {
		t.Fatalf("spectrum apply: spectrum=%v message=%s scope interval=%v window=%v pending=%s/%s", m.spectrum.interval, m.spectrum.Message, m.Scope.interval, m.ScopePlot.Window(), m.ScopeWindow, m.ScopeRate)
	}
	if !tt.HasText("示波器时间基准与频谱采样率不一致，无法分析示波器选区；" + m.spectrum.Message) {
		t.Fatal("missing visible time base warning")
	}
	m.spectrumSelection()
	if !strings.Contains(m.spectrum.Message, "时间基准与频谱采样率不一致") {
		t.Fatalf("missing mismatch warning: %s", m.spectrum.Message)
	}
}
