package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/servi/SerialPortTool/internal/serial"
)

func TestScopeSettingsPreservePlotAndFeedback(t *testing.T) {
	m, _ := newTestModel(t)
	m.Tab, m.ScopeSettingsOpen = 4, true
	m.SelectedPort = serial.VirtualIOTPortName
	m.ScopeMessage = "时间窗口须在 0.001–3600 秒之间"
	m.recording.Message = "导入错误：文件不存在"
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()
	plot, ok := tt.Find("Oscilloscope plot")
	if !ok || plot.H < 200 {
		t.Fatalf("settings squeezed plot: %+v, found %v", plot, ok)
	}
	for _, text := range []string{m.ScopeMessage, m.recording.Message, "时间基准"} {
		r, found := tt.Find(text)
		if !found || r.W <= 0 || r.H <= 0 || r.Y < 0 || r.Y+r.H > 760 {
			t.Errorf("feedback/control %q missing or clipped: %+v", text, r)
		}
	}
	for _, text := range []string{"暂停回放", "继续回放", "停止回放", "跳转样本序号", "当前虚拟设备采样率"} {
		if tt.HasText(text) {
			t.Errorf("unexpected inactive control or applied rate: %s", text)
		}
	}
	if err := tt.Click("设置 ▴"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(m.ScopeMessage) || !tt.HasText(m.recording.Message) {
		t.Fatal("feedback disappeared when settings closed")
	}
}
