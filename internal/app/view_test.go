package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

func queuedModel(mb serial.Backend) (*Model, chan func()) {
	updates := make(chan func(), 256)
	return New(mb, func(fn func()) { updates <- fn }), updates
}

// drainUpdates runs every pending UI update on the test goroutine, which is
// the thread that builds the view; the synchronous updater used elsewhere in
// these tests runs the callback on the session goroutine instead and races
// with Frame.
func drainUpdates(updates chan func()) {
	for {
		select {
		case fn := <-updates:
			fn()
		default:
			return
		}
	}
}

func waitForState(t *testing.T, m *Model, updates chan func(), want serial.State) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		drainUpdates(updates)
		if m.CurrentState() == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("state = %v, want %v", m.CurrentState(), want)
}

func TestAppViewHeadlessRender(t *testing.T) {
	mb := serial.NewMockBackend(
		serial.PortInfo{Name: "COM1", Description: "Test Port 1"},
	)
	m, updates := queuedModel(mb)

	tt := ui.NewTester(func(c *ui.Context) {
		m.View(c)
	}, 1120, 760)

	// Verify Header and basic structure
	if !tt.HasText("串口助手 (Serial Assistant)") {
		t.Error("expected title '串口助手 (Serial Assistant)' in view")
	}
	if !tt.HasText("串口配置 (Settings)") {
		t.Error("expected sidebar label '串口配置 (Settings)'")
	}
	if !tt.HasText("○ 未连接") {
		t.Error("expected initial status '○ 未连接'")
	}

	// Verify Tab 0 (Terminal) elements
	if !tt.HasText("自动滚屏") {
		t.Error("expected '自动滚屏' in terminal toolbar")
	}
	if !tt.HasText("清空终端") {
		t.Error("expected '清空终端' button")
	}
	sendRect, hasSend := tt.Find("发送 (Send)")
	if !hasSend {
		t.Error("expected '发送 (Send)' button in view")
	}
	if sendRect.Y > 750 || sendRect.Y < 450 {
		t.Errorf("expected '发送 (Send)' button on-screen in input card, got rect: %+v", sendRect)
	}

	// Connect
	if err := m.Open(); err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	// Advance time to allow open goroutine to complete
	waitForState(t, m, updates, serial.StateConnected)

	tt.Frame()

	// Verify connected state in UI
	if !tt.HasText("已连接") {
		t.Errorf("expected '已连接' status after open, texts: %v", tt.Texts())
	}

	// Switch to Tab 1 (Chart)
	m.Tab = 1
	tt.Frame()
	if !tt.HasText("遥测样本") {
		t.Error("expected '遥测样本' in Chart tab toolbar")
	}
	if !tt.HasText("清空图表") {
		t.Error("expected '清空图表' button in Chart tab")
	}
	if !tt.HasText("设置") {
		t.Error("expected '设置' button in Chart tab toolbar")
	}

	// Switch to Tab 3 (File Transfer)
	m.Tab = 3
	tt.Frame()
	if !tt.HasText("文件分包发送 (File Transfer)") {
		t.Error("expected '文件分包发送 (File Transfer)' in File tab")
	}

	// Switch to Tab 4 (Configuration)
	m.Tab = 4
	tt.Frame()
	if !tt.HasText("配置管理与诊断信息 (Configuration)") {
		t.Error("expected '配置管理与诊断信息 (Configuration)' in Config tab")
	}

	// Close connection
	_ = m.Close()
	waitForState(t, m, updates, serial.StateDisconnected)
	tt.Frame()
}

func TestAppViewInteractions(t *testing.T) {
	mb := serial.NewMockBackend(
		serial.PortInfo{Name: "COM1", Description: "Test Port 1"},
	)
	m, updates := queuedModel(mb)

	tt := ui.NewTester(func(c *ui.Context) {
		m.View(c)
	}, 1120, 760)

	// Open port by clicking Open button
	if err := tt.Click("打开串口 (Open)"); err != nil {
		t.Fatalf("click '打开串口 (Open)': %v", err)
	}
	tt.Frame()
	waitForState(t, m, updates, serial.StateConnected)
	tt.Frame()
	if !tt.HasText("已连接") {
		t.Errorf("expected '已连接' after clicking Open, texts=%v", tt.Texts())
	}

	// Append some terminal data and click Clear
	m.Term.Append([]byte("SOME TEST LINE\n"))
	if m.Term.LineCount() < 2 {
		t.Errorf("terminal should have lines before clear")
	}

	if err := tt.Click("清空终端"); err != nil {
		t.Fatalf("click '清空终端': %v", err)
	}
	tt.Frame()
	if m.Term.Text() != "" {
		t.Errorf("terminal text should be empty after clear, got %q", m.Term.Text())
	}

	// Switch to Chart tab and click Clear Chart
	m.Tab = 1
	m.Chart.Push(1.0, 2.0, 3.0)
	if m.Chart.Samples() == 0 {
		t.Errorf("chart should have samples before clear")
	}
	tt.Frame()
	if err := tt.Click("清空图表"); err != nil {
		t.Fatalf("click '清空图表': %v", err)
	}
	tt.Frame()
	if m.Chart.Samples() != 0 {
		t.Errorf("chart samples should be 0 after clear, got %d", m.Chart.Samples())
	}

	// One rail holds parsing, display and channels: opening it once must show
	// all three groups, and the toolbar toggle is the only close affordance.
	if !tt.HasText("设置 ▾") {
		t.Errorf("expected '设置 ▾' toggle on chart toolbar")
	}
	if err := tt.Click("设置 ▾"); err != nil {
		t.Fatalf("click '设置 ▾': %v", err)
	}
	tt.Frame()
	if !m.ChartSettingsOpen {
		t.Errorf("expected ChartSettingsOpen == true")
	}
	for _, label := range []string{"图表设置", "解析", "显示", "通道", "自动识别 JSON、分隔字段和键值对", "限制刷新率 (30 FPS)", "全选", "全不选", "CH1"} {
		if !tt.HasText(label) {
			t.Errorf("chart settings rail missing %q, got texts=%v", label, tt.Texts())
		}
	}
	if err := tt.Click("设置 ▴"); err != nil {
		t.Fatalf("click '设置 ▴': %v", err)
	}
	tt.Frame()
	if m.ChartSettingsOpen || tt.HasText("图表设置") {
		t.Errorf("expected the rail to close from the toolbar toggle")
	}

	// Close port by clicking Close button
	if err := tt.Click("断开连接 (Close)"); err != nil {
		t.Fatalf("click '断开连接 (Close)': %v", err)
	}
	waitForState(t, m, updates, serial.StateDisconnected)
	tt.Frame()
	if m.CurrentState() != serial.StateDisconnected {
		t.Errorf("expected StateDisconnected after clicking Close, got %v", m.CurrentState())
	}
}

func TestTabsReachableAtMinimumWindowSize(t *testing.T) {
	const spectrum = "频谱 (Spectrum)"
	m, _ := newTestModel(t)
	tt := ui.NewTester(m.View, 880, 600)
	tt.Frame()

	tt.Scroll(500, 70, 800, 0)
	tt.Frame()
	// The tab keeps its full fit-content width: a clipped label was the bug this
	// pins, and the label's own width shrinks with the shorter 频谱 wording.
	r, ok := tt.Find(spectrum)
	if !ok || r.W < 80 || r.X < 0 || r.X+r.W > 880 {
		t.Fatalf("expected the full spectrum tab to be inside the window after scrolling, got %+v (found %v)", r, ok)
	}
	if err := tt.Click(spectrum); err != nil {
		t.Fatalf("click the spectrum tab: %v", err)
	}
	tt.Frame()
	if m.Tab != 2 {
		t.Errorf("expected tab 2 after clicking the spectrum tab, got %d", m.Tab)
	}
}

func TestTerminalTabKeepsBottomMargin(t *testing.T) {
	// The send bar used to sit against the window's bottom edge, leaving
	// only the card's own border between the last control and the frame.
	// The page keeps a 16 px margin and the card an 8 px inset, so the send
	// button must end at least 24 px above the window bottom and the
	// terminal output must stay clear of it.
	m, _ := newTestModel(t)
	m.Tab = 0
	tt := ui.NewTester(func(c *ui.Context) {
		m.View(c)
	}, 1120, 760)
	tt.Frame()

	send, ok := tt.Find("发送 (Send)")
	if !ok {
		t.Fatalf("the send button is missing; texts %q", tt.Texts())
	}
	if gap := 760 - (send.Y + send.H); gap < 24 {
		t.Errorf("the send button leaves only %.1f px below it, want at least 24 (16 page + 8 card)", gap)
	}
	output, ok := tt.Find("Terminal output")
	if !ok {
		t.Fatal("the terminal output is missing")
	}
	if output.Y+output.H >= send.Y {
		t.Errorf("the terminal output runs into the send bar: output %+v, send %+v", output, send)
	}
	if right := 1120 - (send.X + send.W); right < 24 {
		t.Errorf("the send button leaves only %.1f px to the right edge, want at least 24", right)
	}
}

func TestSidebarFitsAtDefaultWindowSize(t *testing.T) {
	// The sidebar was taller than the default window, so the traffic meter
	// and the statistics controls were cut off at the bottom edge. This is
	// the regression: with the demo history present, the whole column must
	// sit inside 1120x760 and the traffic row's label and readout must not
	// collide.
	m, _ := newTestModel(t)
	tt := ui.NewTester(func(c *ui.Context) {
		m.View(c)
	}, 1120, 760)
	tt.Frame()

	for _, label := range []string{"实时流量", "重置统计"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%q is not in the sidebar; texts %q", label, tt.Texts())
		}
		if r.Y+r.H > 760 {
			t.Errorf("%q is clipped by the window bottom: %+v", label, r)
		}
	}

	label, ok := tt.Find("实时流量")
	if !ok {
		t.Fatal("the traffic label is missing")
	}
	readout, ok := tt.Find("TX 0 B/s · RX 0 B/s")
	if !ok {
		t.Fatalf("the traffic readout is missing; texts %q", tt.Texts())
	}
	if label.Y == readout.Y && label.X+label.W > readout.X {
		t.Errorf("the traffic readout overlaps its label: label %+v, readout %+v", label, readout)
	}
	if readout.X+readout.W > 1120 {
		t.Errorf("the traffic readout runs off the window: %+v", readout)
	}
}

func TestSendHistoryNearInput(t *testing.T) {
	m, _ := newTestModel(t)
	tt := ui.NewTester(func(c *ui.Context) { m.View(c) }, 1120, 760)
	tt.Frame()
	history, ok := tt.Find("发送历史")
	if !ok {
		t.Fatal("send history is missing")
	}
	send, ok := tt.Find("发送 (Send)")
	if !ok || history.X < 236 || history.Y != send.Y {
		t.Fatalf("history is not beside send: history=%+v send=%+v", history, send)
	}
	if err := tt.Click("发送历史"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("AT+VERSION"); err != nil {
		t.Fatal(err)
	}
	if m.SendInput != "AT+VERSION" {
		t.Fatalf("history selection set input to %q", m.SendInput)
	}
	if err := tt.Click("发送历史"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("清空历史"); err != nil {
		t.Fatal(err)
	}
	if len(m.SendHistory) != 0 {
		t.Fatal("history was not cleared")
	}
}

func TestSamplingRateControlIsVirtualOnly(t *testing.T) {
	// The sampling rate is a property of the simulated device: a COM port's
	// byte rate follows its baud rate and traffic, so listing a control for
	// it there offered a setting that could never take effect. It must be
	// absent for COM1 and present (and still fitting) for VIRTUAL_IOT.
	m, _ := newTestModel(t)
	tt := ui.NewTester(func(c *ui.Context) {
		m.View(c)
	}, 1120, 760)
	tt.Frame()

	for _, label := range []string{"虚拟设备采样率", "数据传输/采样速率"} {
		if tt.HasText(label) {
			t.Errorf("a COM port still lists %q", label)
		}
	}

	m.SelectedPort = serial.VirtualIOTPortName
	m.PortNames = append(m.PortNames, serial.VirtualIOTPortName)
	tt.Frame()
	if !tt.HasText("虚拟设备采样率") {
		t.Fatalf("VIRTUAL_IOT lost its sampling rate control; texts %q", tt.Texts())
	}
	if tt.HasText("数据传输/采样速率") {
		t.Error("the old ambiguous rate label is still in the settings card")
	}
	for _, label := range []string{"重置统计"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("%q is missing with the virtual rate row present", label)
		}
		if r.Y+r.H > 760 {
			t.Errorf("%q is clipped once the virtual rate row is shown: %+v", label, r)
		}
	}
}
