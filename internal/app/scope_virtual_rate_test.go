package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/servi/SerialPortTool/internal/serial"
)

func TestScopeVirtualRateControlsDevice(t *testing.T) {
	q := &queuedUpdater{}
	m := New(serial.NewAppBackend(nil), q.update)
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	deadline := time.Now().Add(2 * time.Second)
	for m.CurrentState() != serial.StateConnected && time.Now().Before(deadline) {
		q.drain()
		time.Sleep(time.Millisecond)
	}
	q.drain()
	vp, ok := m.Session.Port().(*serial.VirtualPort)
	if !ok {
		t.Fatal("virtual port did not connect")
	}
	m.spectrumApply()
	m.Tab, m.ScopeSettingsOpen = 4, true
	m.CustomStreamingRate = "125"
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	if vp.Interval() != 8*time.Millisecond || m.Scope.interval != 8*time.Millisecond || m.spectrum.interval != 8*time.Millisecond {
		t.Fatal("sidebar custom rate did not synchronize device and analysis")
	}
	if _, ok := tt.Find("采样率 Hz"); ok {
		t.Fatal("virtual rate input should only be in sidebar")
	}
	for _, tc := range []struct {
		input    string
		interval time.Duration
	}{{"100", 10 * time.Millisecond}, {"125", 8 * time.Millisecond}, {"500", 2 * time.Millisecond}, {"50", 20 * time.Millisecond}} {
		m.SetStreamingRate(tc.input + " Hz (自定义)")
		if vp.Interval() != tc.interval || streamingInterval(m.SelectedRate) != tc.interval || m.Scope.interval != tc.interval || m.spectrum.analyzer == nil || m.spectrum.interval != tc.interval {
			t.Fatalf("%s: device=%v selected=%s scope=%v spectrum=%v message=%s", tc.input, vp.Interval(), m.SelectedRate, m.Scope.interval, m.spectrum.interval, m.spectrum.Message)
		}
	}
	m.ScopeRate = "1001"
	m.ScopeApplyTiming()
	if vp.Interval() != 20*time.Millisecond || m.ScopeRate != "50" {
		t.Fatalf("scope changed virtual rate: %s", m.ScopeMessage)
	}
	m.Tab = 5
	tt.Frame()
	if !tt.HasText("采样率 50 Hz · 来源：左侧虚拟设备配置 · 可分析频率上限 25 Hz · " + m.samplingQualityText()) {
		t.Fatalf("missing frequency limit: %q", tt.Texts())
	}
}
