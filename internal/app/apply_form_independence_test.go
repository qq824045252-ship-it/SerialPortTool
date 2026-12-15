package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Opening a settings rail must not apply the pending spectrum form; only the
// group's own apply button may change the running analyzer.
func TestApplyButtonsKeepPendingFormValues(t *testing.T) {
	m, _ := newTestModel(t)
	m.spectrum.Size, m.spectrum.Rate = "8", "100"
	m.spectrumApply()
	analyzer := m.spectrum.analyzer

	m.spectrum.Size, m.spectrum.Rate = "16", "200"
	m.Tab = 2
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()
	if err := tt.Click("设置 ▾"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.spectrum.interval != 10*time.Millisecond || m.spectrum.analyzer != analyzer || m.spectrum.Size != "16" {
		t.Fatalf("opening the rail applied the pending form: interval=%v size=%s", m.spectrum.interval, m.spectrum.Size)
	}
	if err := tt.Click("应用频谱设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.spectrum.interval != 5*time.Millisecond || m.spectrum.analyzer == analyzer {
		t.Fatalf("spectrum apply: interval=%v message=%s", m.spectrum.interval, m.spectrum.Message)
	}
}
