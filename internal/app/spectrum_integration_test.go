package app

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/servi/SerialPortTool/internal/serial"
)

func TestSpectrumGraphSelectionClicks(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Window = "8", "64", "矩形"
	m.ScopeTiming, m.ScopeRate = "固定采样率", s.Rate
	m.ScopeApplyTiming()
	m.spectrumApply()
	for i := 0; i < 16; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8)}}, time.Now())
	}
	m.ScopeTogglePause()
	tt := ui.NewTester(func(c *ui.Context) { m.renderSpectrumTab(c) }, 1120, 760)
	tt.Frame()
	r, ok := tt.Find("Oscilloscope plot")
	if !ok {
		t.Fatal("waveform plot missing")
	}
	click := func(fraction float32) {
		t.Helper()
		tt.ClickAt(r.X+r.W*fraction, r.Y+r.H/2)
		tt.Frame()
	}
	// The displayed eight samples occupy the last 7/8 of the window.
	click(.999)
	click(.126)
	if s.Start != "8" || s.End != "15" || !strings.HasPrefix(s.Message, "CH") {
		t.Fatalf("reverse selection = %s–%s: %s", s.Start, s.End, s.Message)
	}
	click(.5)
	click(.5)
	if s.Start != s.End || !strings.Contains(s.Message, "至少包含") {
		t.Fatalf("same point must produce a one-sample selection: %s–%s: %s", s.Start, s.End, s.Message)
	}
	click(0)
	click(.999)
	// The waveform window starts at capture index 7, which is retained even
	// though only the latest eight samples are drawn.
	if s.Start != "7" || s.End != "15" || !strings.HasPrefix(s.Message, "CH") {
		t.Fatalf("boundary selection = %s–%s: %s", s.Start, s.End, s.Message)
	}
}

func TestSpectrumGraphSelectionOutsideCapture(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate = "8", "64"
	m.spectrumApply()
	for i := 0; i < 8; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	m.ScopeTogglePause()
	tt := ui.NewTester(func(c *ui.Context) { m.renderSpectrumTab(c) }, 1120, 760)
	tt.Frame()
	r, ok := tt.Find("Oscilloscope plot")
	if !ok {
		t.Fatal("waveform plot missing")
	}
	for _, x := range []float32{0, .999} {
		tt.ClickAt(r.X+r.W*x, r.Y+r.H/2)
		tt.Frame()
	}
	if !strings.Contains(s.Message, "超出保留样本范围") {
		t.Fatalf("out-of-range cursor accepted: %s", s.Message)
	}
}

func TestSpectrumGraphSelectionDuplicateTimes(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate = "8", "64"
	m.ScopeTiming, m.ScopeRate = "固定采样率", s.Rate
	m.ScopeApplyTiming()
	m.spectrumApply()
	for i := 0; i < 8; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	// Duplicate timestamps map to the earliest retained frame, as scope cursors do.
	frames := m.Scope.frames
	first := m.Scope.start
	frames[(first+4)%len(frames)].Time = frames[(first+3)%len(frames)].Time
	m.ScopeTogglePause()
	tt := ui.NewTester(func(c *ui.Context) { m.renderSpectrumTab(c) }, 1120, 760)
	tt.Frame()
	r, ok := tt.Find("Oscilloscope plot")
	if !ok {
		t.Fatal("waveform plot missing")
	}
	for i := 0; i < 2; i++ {
		tt.ClickAt(r.X+r.W*.5, r.Y+r.H/2)
		tt.Frame()
	}
	if s.Start != "3" || s.End != "3" {
		t.Fatalf("duplicate timestamp mapped to %s–%s, want 3–3", s.Start, s.End)
	}
}

func TestSpectrumCaptureOverlapIntegration(t *testing.T) {
	for _, tc := range []struct {
		overlap string
		hop     int
	}{{"0", 8}, {"75", 2}} {
		t.Run(tc.overlap, func(t *testing.T) {
			m := New(nil, nil)
			s := &m.spectrum
			s.Size, s.Rate, s.Overlap, s.Window = "8", "64", tc.overlap, "矩形"
			m.ScopeTiming, m.ScopeRate = "固定采样率", s.Rate
			m.ScopeApplyTiming()
			m.spectrumApply()
			for i := 0; i < 8+2*tc.hop; i++ {
				m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8)}}, time.Now())
			}
			if len(s.history) != 3 {
				t.Fatalf("live windows = %d, want 3", len(s.history))
			}
			m.ScopeTogglePause()
			s.Start, s.End = "0", strconv.Itoa(7+2*tc.hop)
			m.spectrumSelection()
			if s.Mode != "时频图" || len(s.history) != 3 {
				t.Fatalf("selection: mode %s, windows %d: %s", s.Mode, len(s.history), s.Message)
			}
			for i, row := range s.history {
				if math.Abs(row[1]-1) > 1e-9 {
					t.Fatalf("window %d bin 1 = %g", i, row[1])
				}
			}
		})
	}
}

func TestSpectrumSelectionRejectsTrailingDiscontinuity(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Overlap = "8", "64", "0"
	m.ScopeTiming, m.ScopeRate = "固定采样率", s.Rate
	m.ScopeApplyTiming()
	m.spectrumApply()
	for i := 0; i < 10; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	m.ScopeTogglePause()
	s.Start, s.End = "0", "9"
	index := (m.Scope.start + 9) % len(m.Scope.frames)
	m.Scope.frames[index].Time = m.Scope.frames[index].Time.Add(time.Millisecond)
	m.spectrumSelection()
	if len(s.history) != 0 || !strings.Contains(s.Message, "时间不连续") {
		t.Fatalf("invalid trailing sample accepted: %s", s.Message)
	}
}

func TestSpectrumOverlapControlAndValidation(t *testing.T) {
	m := New(nil, nil)
	m.spectrum.Advanced = true
	tt := ui.NewTester(func(c *ui.Context) { m.renderSpectrumTab(c) }, 1120, 760)
	if !tt.HasText("重叠 %") {
		t.Fatal("spectrum selection controls missing")
	}
	m.spectrum.Size, m.spectrum.Rate, m.spectrum.Overlap = "8", "64", "100"
	m.spectrumApply()
	if m.spectrum.analyzer != nil || !strings.Contains(m.spectrum.Message, "重叠率") {
		t.Fatalf("invalid overlap accepted: %s", m.spectrum.Message)
	}
}

func TestSpectrumTriggerWaitUsesRetainedContinuousWindow(t *testing.T) {
	for _, pre := range []int{0, 2} {
		t.Run(fmt.Sprintf("pre=%d", pre), func(t *testing.T) {
			m := New(nil, nil)
			m.spectrum.Size, m.spectrum.Rate = "8", "64"
			m.spectrumApply()
			m.ScopeChannel, m.ScopeLevel, m.ScopeEdge = "1", "100", "上升沿"
			m.ScopePre, m.ScopePost = strconv.Itoa(pre), "2"
			m.ScopeArm()
			for i := 0; i < 12; i++ {
				m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8)}}, time.Now())
			}
			if len(m.spectrum.history) != 2 || math.Abs(m.spectrum.history[0][1]-1) > 1e-9 {
				t.Fatalf("continuous spectrum during trigger wait: %v", m.spectrum.history)
			}
			if m.Scope.count > pre+1 {
				t.Fatalf("scope retained %d frames, pre=%d", m.Scope.count, pre)
			}
		})
	}
}

func TestSpectrumStatusReadings(t *testing.T) {
	for _, tc := range []struct {
		name   string
		sample func(int) float64
		want   string
	}{
		{"highest peak", func(i int) float64 {
			return 0.5*math.Sin(2*math.Pi*float64(i)/16) + 2*math.Sin(2*math.Pi*3*float64(i)/16)
		}, "最高谱峰频点 12 Hz · 线性幅度 2"},
		{"zero", func(int) float64 { return 0 }, "无有效谱峰"},
		{"constant", func(int) float64 { return 0.1 }, "无有效谱峰"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(nil, nil)
			m.ScopeTiming, m.ScopeRate = "固定采样率", "64"
			m.ScopeApplyTiming()
			m.spectrum.Size, m.spectrum.Rate = "16", "64"
			m.spectrumApply()
			for i := 0; i < 16; i++ {
				m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{tc.sample(i)}}, time.Now())
			}
			check := func() {
				t.Helper()
				for _, text := range []string{tc.want, "频点间隔 4 Hz", "频率上限 32 Hz"} {
					if !strings.Contains(m.spectrum.Message, text) {
						t.Errorf("status %q does not contain %q", m.spectrum.Message, text)
					}
				}
				if strings.Contains(m.spectrum.Message, "基频") {
					t.Errorf("peak mislabeled as fundamental: %s", m.spectrum.Message)
				}
			}
			check()
			m.ScopeTogglePause()
			m.spectrum.Start, m.spectrum.End = "0", "15"
			m.spectrumSelection()
			check()
		})
	}
}

func TestSpectrumStatusOffBinAndBoundary(t *testing.T) {
	for _, tc := range []struct {
		name        string
		sample      func(int) float64
		bin         string
		interpolate bool
	}{
		{"off-bin", func(i int) float64 { return math.Sin(2 * math.Pi * 0.6 * float64(i) / 50) }, "最高谱峰频点 0.585938 Hz", true},
		{"dc", func(int) float64 { return 1 }, "最高谱峰频点 0 Hz", false},
		{"nyquist", func(i int) float64 {
			if i%2 == 0 {
				return 1
			}
			return -1
		}, "最高谱峰频点 25 Hz", false},
		{"weak residual", func(i int) float64 { return 1 + 1e-14*math.Sin(2*math.Pi*0.6*float64(i)/50) }, "最高谱峰频点", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(nil, nil)
			m.spectrum.Size, m.spectrum.Rate = "256", "50"
			if tc.name == "dc" {
				m.spectrum.RemoveDC = false
			}
			m.spectrumApply()
			frames := make([]ScopeFrame, 256)
			start := time.Now()
			for i := range frames {
				frames[i] = ScopeFrame{Time: start.Add(time.Duration(i) * 20 * time.Millisecond), Values: []float64{tc.sample(i)}}
			}
			m.spectrumAnalyze(frames, false)
			message := m.spectrum.Message
			if !strings.Contains(message, tc.bin) {
				t.Fatalf("missing bin: %s", message)
			}
			if strings.Contains(message, "三点插值频率估计") != tc.interpolate {
				t.Fatalf("unexpected interpolation: %s", message)
			}
			if tc.interpolate {
				peak, estimate, err := m.spectrum.last.InterpolatedPeak(0, 25)
				if err != nil || math.Abs(estimate-0.6) >= math.Abs(peak.Frequency-0.6) || !strings.Contains(message, fmt.Sprintf("三点插值频率估计 %.6g Hz", estimate)) {
					t.Fatalf("estimate=%g peak=%+v err=%v message=%s", estimate, peak, err, message)
				}
			}
		})
	}
}

func TestSpectrumSharedCaptureAndSelection(t *testing.T) {
	m := New(nil, nil)
	m.ScopeTiming, m.ScopeRate = "固定采样率", "64"
	m.ScopeApplyTiming()
	m.spectrum.Size, m.spectrum.Rate = "8", "64"
	m.spectrumApply()
	for i := 0; i < 12; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8)}}, time.Now())
	}
	if got := len(m.spectrum.history); got != 2 {
		t.Fatalf("50%% overlap: got %d windows", got)
	}
	frames := m.Scope.Frames()
	if len(frames) != 12 || math.Abs(m.spectrum.history[0][1]-1) > 1e-9 {
		t.Fatalf("unexpected capture or spectrum: %d %v", len(frames), m.spectrum.history)
	}
	m.ScopeTogglePause()
	m.spectrum.Start, m.spectrum.End = "0", "7"
	m.spectrumSelection()
	if len(m.spectrum.history) != 0 || m.spectrum.Mode != "频谱" {
		t.Fatal("selection should replace live history")
	}
	if m.spectrum.Message == "请先暂停示波器捕获" {
		t.Fatal(m.spectrum.Message)
	}
	m.ScopeTogglePause()
	m.spectrumSelection()
	if m.spectrum.Message != "请先暂停示波器捕获" {
		t.Fatal(m.spectrum.Message)
	}
}

func TestSpectrumContinuityAcrossPauseAndReconnect(t *testing.T) {
	updates := make(chan func(), 32)
	backend := serial.NewMockBackend(serial.PortInfo{Name: "COM1"})
	m := New(backend, func(fn func()) { updates <- fn })
	m.ScopeTiming, m.ScopeRate = "固定采样率", "64"
	m.ScopeApplyTiming()
	m.spectrum.Size, m.spectrum.Rate = "8", "64"
	m.spectrumApply()
	feed := func(n int) {
		for i := 0; i < n; i++ {
			m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
		}
	}
	checkFreshWindow := func() {
		t.Helper()
		feed(7)
		if len(m.spectrum.history) != 0 {
			t.Fatal("old frames mixed into a new spectrum")
		}
		feed(1)
		if len(m.spectrum.history) != 1 {
			t.Fatal("fresh full window did not produce a spectrum")
		}
		feed(4)
		if len(m.spectrum.history) != 2 {
			t.Fatal("50% overlap did not resume")
		}
	}
	waitState := func(want serial.State) {
		t.Helper()
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		for m.State != want {
			select {
			case fn := <-updates:
				fn()
			case <-timer.C:
				t.Fatalf("state = %v, want %v", m.State, want)
			}
		}
	}
	feed(8)
	m.ScopeTogglePause()
	m.spectrum.Start, m.spectrum.End = "0", "7"
	m.spectrumSelection()
	if !strings.HasPrefix(m.spectrum.Message, "CH") {
		t.Fatalf("frozen selection failed: %s", m.spectrum.Message)
	}
	m.ScopeTogglePause()
	checkFreshWindow()
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	waitState(serial.StateConnected)
	checkFreshWindow()
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	waitState(serial.StateDisconnected)
	if len(m.spectrum.history) != 0 {
		t.Fatal("disconnect retained spectrum history")
	}
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	waitState(serial.StateConnected)
	checkFreshWindow()
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	waitState(serial.StateDisconnected)
}

func TestSpectrumRejectsMissingAndTimingChange(t *testing.T) {
	m := New(nil, nil)
	m.spectrum.Size = "4"
	m.spectrumApply()
	if m.spectrum.analyzer != nil {
		t.Fatal("reception timing accepted")
	}
	m.ScopeTiming, m.ScopeRate = "固定采样率", "100"
	m.ScopeApplyTiming()
	m.spectrum.Rate = "100"
	m.spectrumApply()
	for i := 0; i < 4; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	if len(m.spectrum.history) != 1 {
		t.Fatal("missing first spectrum")
	}
	m.scopeReceive(TelemetryPacket{Names: []string{"other"}, Values: []float64{1}}, time.Now())
	m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{1}}, time.Now())
	if len(m.spectrum.history) != 0 {
		t.Fatal("missing value retained history")
	}
	m.ScopeTiming = "接收时间"
	m.ScopeApplyTiming()
	if m.spectrum.analyzer == nil || m.spectrum.interval != 10*time.Millisecond {
		t.Fatal("scope timing change invalidated independent spectrum")
	}
	for i := 0; i < 4; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	if len(m.spectrum.history) == 0 {
		t.Fatal("spectrum did not continue after scope timing change")
	}
}

func TestSpectrumVirtualRateChangesStartFreshCapture(t *testing.T) {
	updates := make(chan func(), 64)
	m := New(serial.NewMockBackend(serial.PortInfo{Name: serial.VirtualIOTPortName}), func(fn func()) { updates <- fn })
	m.SelectedRate = "500 Hz (2 ms - 超高速)"
	m.spectrum.Size = "8"
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for m.State != serial.StateConnected {
		select {
		case fn := <-updates:
			fn()
		case <-timer.C:
			t.Fatal("connection timeout")
		}
	}
	defer m.Close()
	m.spectrumApply()
	if m.spectrum.analyzer == nil || m.spectrum.interval != 2*time.Millisecond {
		t.Fatalf("virtual timing: %v", m.spectrum.interval)
	}
	feed := func(n int) {
		for i := 0; i < n; i++ {
			m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
		}
	}
	feed(8)
	if len(m.spectrum.history) != 1 {
		t.Fatal("no initial spectrum")
	}
	m.SetStreamingRate("100 Hz (10 ms - 快速)")
	if m.spectrum.interval != 10*time.Millisecond || m.Scope.count != 0 || len(m.spectrum.history) != 0 {
		t.Fatal("rate change did not reset capture")
	}
	feed(7)
	if len(m.spectrum.history) != 0 {
		t.Fatal("mixed windows across rate change")
	}
	feed(1)
	if len(m.spectrum.history) != 1 {
		t.Fatal("new window missing")
	}
}

func TestSpectrumVirtualRatePendingInvalidFormDoesNotStopAnalyzer(t *testing.T) {
	for _, tc := range []struct {
		name       string
		invalidate func(*spectrumState)
		fix        func(*spectrumState)
		message    string
	}{
		{"size", func(s *spectrumState) { s.Size = "7" }, func(s *spectrumState) { s.Size = "8" }, "点数"},
		{"overlap", func(s *spectrumState) { s.Overlap = "100" }, func(s *spectrumState) { s.Overlap = "50" }, "重叠率"},
		{"nyquist", func(s *spectrumState) { s.FreqHigh = "100" }, func(s *spectrumState) { s.FreqHigh = "0" }, "奈奎斯特"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			updates := make(chan func(), 64)
			m := New(serial.NewMockBackend(serial.PortInfo{Name: serial.VirtualIOTPortName}), func(fn func()) { updates <- fn })
			m.SelectedRate, m.spectrum.Size = "500 Hz", "8"
			if err := m.Open(); err != nil {
				t.Fatal(err)
			}
			timer := time.NewTimer(2 * time.Second)
			defer timer.Stop()
			for m.State != serial.StateConnected {
				select {
				case fn := <-updates:
					fn()
				case <-timer.C:
					t.Fatal("connection timeout")
				}
			}
			defer m.Close()
			m.spectrumApply()
			feed := func(n int) {
				for i := 0; i < n; i++ {
					m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
				}
			}
			feed(8)
			if len(m.spectrum.history) != 1 {
				t.Fatal("initial spectrum missing")
			}
			tc.invalidate(&m.spectrum)
			m.SetStreamingRate("100 Hz")
			if m.spectrum.analyzer == nil || m.spectrum.interval != 10*time.Millisecond || m.Scope.interval != 10*time.Millisecond || m.Scope.count != 0 || len(m.spectrum.history) != 0 {
				t.Fatalf("rate change: analyzer=%v interval=%v count=%d history=%d message=%q", m.spectrum.analyzer != nil, m.Scope.interval, m.Scope.count, len(m.spectrum.history), m.spectrum.Message)
			}
			feed(8)
			if len(m.spectrum.history) != 1 || m.spectrum.size != 8 {
				t.Fatal("applied analyzer did not process new samples")
			}
			frames := m.Scope.Frames()
			if len(frames) != 8 || frames[1].Time.Sub(frames[0].Time) != 10*time.Millisecond {
				t.Fatal("capture retained old timing")
			}
			tc.fix(&m.spectrum)
			m.spectrumApply()
			if m.spectrum.analyzer == nil || m.spectrum.interval != 10*time.Millisecond {
				t.Fatal("corrected settings did not restore analyzer")
			}
			feed(8)
			if len(m.spectrum.history) != 1 {
				t.Fatal("corrected analyzer did not process a fresh window")
			}
		})
	}
}

func TestSpectrumRateAppliedDirectly(t *testing.T) {
	m := New(serial.NewMockBackend(serial.PortInfo{Name: "COM1"}), nil)
	m.spectrum.Size = "8"
	m.spectrumApply()
	if m.spectrum.analyzer != nil {
		t.Fatal("rate must be explicitly entered")
	}
	m.spectrum.Rate = "500"
	m.spectrumApply()
	if m.spectrum.analyzer == nil || m.spectrum.interval != 2*time.Millisecond {
		t.Fatal("spectrum rate not applied independently")
	}
	for i := 0; i < 8; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	if len(m.spectrum.history) != 1 {
		t.Fatal("spectrum missing")
	}
}

func TestSpectrumOptionsMeasurementAndAveraging(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Window, s.Quantity, s.Scale, s.Average = "64", "64", "矩形", "PSD", "dB", "2"
	s.RemoveDC, s.Hold = false, true
	s.BandLow, s.BandHigh, s.Fundamental, s.Harmonics, s.HalfWidth = "4", "12", "4", "2", "0"
	m.spectrumApply()
	for i := 0; i < 64; i++ {
		v := math.Sin(2*math.Pi*4*float64(i)/64) + 0.1*math.Sin(2*math.Pi*8*float64(i)/64)
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{v}}, time.Now())
	}
	if !strings.Contains(s.Measurement, "THD 10%") || !strings.Contains(s.Measurement, "均方 0.505") {
		t.Fatalf("measurement: %s", s.Measurement)
	}
	if math.Abs(s.history[0][4]-0.5) > 1e-9 {
		t.Fatalf("PSD dB input: %v", s.history[0][4])
	}
	s.Quantity = "RMS" // pending settings must not alter an active capture
	for i := 0; i < 32; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{0}}, time.Now())
	}
	if s.activeQuantity != "PSD" || len(s.history) != 2 {
		t.Fatalf("pending settings changed capture: %s", s.activeQuantity)
	}
	if s.history[1][4] >= s.history[0][4] {
		t.Fatal("heatmap retained the held peak")
	}
	_, held, ok := s.plot.AmplitudeAt(4)
	if !ok || math.Abs(held-0.5) > 1e-9 {
		t.Fatalf("line did not retain the peak: %g", held)
	}
}

func TestSpectrumInvalidApplyPreservesCapture(t *testing.T) {
	for _, invalid := range []struct {
		name string
		set  func(*spectrumState)
	}{
		{"rate", func(s *spectrumState) { s.Rate = "bad" }},
		{"size", func(s *spectrumState) { s.Size = "7" }},
		{"nyquist", func(s *spectrumState) { s.FreqLow, s.FreqHigh = "1", "40" }},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			m := New(nil, nil)
			s := &m.spectrum
			s.Size, s.Rate, s.Window = "8", "64", "矩形"
			m.spectrumApply()
			for i := 0; i < 8; i++ {
				m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
			}
			analyzer, count, interval := s.analyzer, m.Scope.count, m.Scope.interval
			before := append([]float64(nil), s.history[0]...)
			invalid.set(s)
			m.spectrumApply()
			if s.analyzer != analyzer || m.Scope.count != count || m.Scope.interval != interval || len(s.history) != 1 {
				t.Fatal("invalid settings changed active capture")
			}
			for i, v := range before {
				if s.history[0][i] != v {
					t.Fatal("invalid settings changed history")
				}
			}
		})
	}
}

func TestSpectrumDBSettingsApplyAndValidation(t *testing.T) {
	for _, tc := range []struct{ quantity, unit, cursor, legend string }{
		{"峰值", "输入单位", "-6.021 dB", "Amplitude (dB): -40 → 10"},
		{"PSD", "输入单位²/Hz", "-3.01 dB", "Power (dB): -40 → 10"},
		{"ASD", "输入单位/√Hz", "-6.021 dB", "Amplitude (dB): -40 → 10"},
	} {
		t.Run(tc.quantity, func(t *testing.T) {
			m := New(nil, nil)
			s := &m.spectrum
			s.Size, s.Rate, s.Quantity, s.Scale = "8", "64", tc.quantity, "dB"
			s.DBReference, s.DBMin, s.DBMax = "2", "-40", "10"
			m.spectrumApply()
			if s.analyzer == nil {
				t.Fatal(s.Message)
			}
			s.plot.SetSpectrum([]float64{0, 1, 0, 0, 0}, 32)
			tt := ui.NewTester(func(c *ui.Context) { m.renderSpectrumTab(c) }, 1120, 760)
			tt.Frame()
			if !tt.HasText("dB 参考值单位：" + tc.unit + "；暂停后可点击波形两点选区。") {
				t.Fatalf("unit missing: %v", tt.Texts())
			}
			r, ok := tt.Find("One-sided spectrum")
			if !ok {
				t.Fatal("spectrum plot missing")
			}
			tt.ClickAt(r.X+r.W*.25, r.Y+r.H*.5)
			tt.Frame()
			if !strings.Contains(strings.Join(tt.Texts(), " "), tc.cursor) {
				t.Fatalf("cursor conversion: %v", tt.Texts())
			}
			s.Mode = "时频图"
			s.plot.SetHistory([][]float64{{0, 1, 0, 0, 0}}, 32, 1)
			tt.Frame()
			if !strings.Contains(strings.Join(tt.Texts(), " "), tc.legend) {
				t.Fatalf("legend: %v", tt.Texts())
			}
			previous := s.analyzer
			for _, values := range [][3]string{{"0", "-40", "10"}, {"NaN", "-40", "10"}, {"1", "Inf", "10"}, {"1", "10", "10"}, {"1", "11", "10"}, {"1", "-40", "bad"}} {
				s.DBReference, s.DBMin, s.DBMax = values[0], values[1], values[2]
				m.spectrumApply()
				if s.analyzer != previous || !strings.Contains(s.Message, "dB") {
					t.Fatalf("accepted %v: %s", values, s.Message)
				}
				tt.Frame()
				if !strings.Contains(strings.Join(tt.Texts(), " "), tc.legend) {
					t.Fatal("invalid settings changed plot")
				}
			}
		})
	}
}

func TestSpectrumConstantDCWithoutRemoval(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Window, s.RemoveDC = "16", "64", "矩形", false
	m.spectrumApply()
	for i := 0; i < 16; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{2}}, time.Now())
	}
	if !strings.Contains(s.Message, "最高谱峰频点 0 Hz · 线性幅度 2") {
		t.Fatalf("DC peak missing: %s", s.Message)
	}
}
