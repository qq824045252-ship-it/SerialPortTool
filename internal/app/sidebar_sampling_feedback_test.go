package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

func TestSidebarCustomSamplingRateFeedback(t *testing.T) {
	m, _ := newTestModel(t)
	m.SelectedPort = serial.VirtualIOTPortName
	m.SetStreamingRate("500 Hz (2 ms - 超高速)")
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	m.CustomStreamingRate = "5000"
	tt.Frame()
	for _, text := range []string{"无效输入：请输入 1–1000 Hz", "连接后使用：500 Hz"} {
		r, ok := tt.Find(text)
		if !ok || r.X < 0 || r.X+r.W > 236 || r.Y < 0 || r.Y+r.H > 760 {
			t.Fatalf("feedback %q missing or clipped: %+v, found %v", text, r, ok)
		}
	}
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if m.SelectedRate != "500 Hz (2 ms - 超高速)" {
		t.Fatalf("invalid input changed rate: %q", m.SelectedRate)
	}
	m.CustomStreamingRate = "125"
	tt.Frame()
	if tt.HasText("无效输入：请输入 1–1000 Hz") {
		t.Fatal("error remained after correcting input")
	}
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("连接后使用：125 Hz") {
		t.Fatalf("applied rate missing: %q", tt.Texts())
	}
}
