package app

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

func TestSpectrumCaptureOverlapIntegration(t *testing.T) {
	for _, tc := range []struct {
		overlap string
		hop     int
	}{{"0", 8}, {"75", 2}} {
		t.Run(tc.overlap, func(t *testing.T) {
			m := New(nil, nil)
			s := &m.spectrum
			s.Size, s.Rate, s.Overlap, s.Window = "8", "64", tc.overlap, "矩形"
			m.spectrumApply()
			for i := 0; i < 8+2*tc.hop; i++ {
				m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8)}}, time.Now())
			}
			if len(s.history) != 3 {
				t.Fatalf("live windows = %d, want 3", len(s.history))
			}
			m.SpectrumTogglePause()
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
	m.spectrumApply()
	for i := 0; i < 10; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	m.SpectrumTogglePause()
	frames := m.selection.Frames()
	frames[len(frames)-1].Time = frames[len(frames)-1].Time.Add(time.Millisecond)
	m.spectrumAnalyze(frames[len(frames)-8:], false)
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

func TestSpectrumStatusReadings(t *testing.T) {
	for _, tc := range []struct {
		name   string
		sample func(int) float64
		want   string
	}{
		{"highest peak", func(i int) float64 {
			return 0.5*math.Sin(2*math.Pi*float64(i)/16) + 2*math.Sin(2*math.Pi*3*float64(i)/16)
		}, "频带峰值 12 Hz · 2 输入单位"},
		{"zero", func(int) float64 { return 0 }, "频带内无可靠谱峰"},
		{"constant", func(int) float64 { return 0.1 }, "频带内无可靠谱峰"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(nil, nil)
			m.spectrum.Size, m.spectrum.Rate = "16", "64"
			m.spectrumApply()
			for i := 0; i < 16; i++ {
				m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{tc.sample(i)}}, time.Now())
			}
			check := func() {
				t.Helper()
				// The reading is one line; the parameters are one line.
				if !strings.Contains(m.spectrum.Measurement, tc.want) {
					t.Errorf("measurement %q does not contain %q", m.spectrum.Measurement, tc.want)
				}
				for _, text := range []string{"CH1", "采样率 64 Hz", "频点间隔 4 Hz", "Hann"} {
					if !strings.Contains(m.spectrumParamText(), text) {
						t.Errorf("parameters %q do not contain %q", m.spectrumParamText(), text)
					}
				}
				if strings.Contains(m.spectrum.Message, "频点间隔") {
					t.Errorf("status line repeats parameters: %s", m.spectrum.Message)
				}
				if strings.Contains(m.spectrum.Measurement, "基频") {
					t.Errorf("peak mislabeled as fundamental: %s", m.spectrum.Measurement)
				}
			}
			check()
			m.SpectrumTogglePause()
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
		{"off-bin", func(i int) float64 { return math.Sin(2 * math.Pi * 0.6 * float64(i) / 50) }, "频带峰值 0.585938 Hz", true},
		{"dc", func(int) float64 { return 1 }, "频带峰值 0 Hz", false},
		{"nyquist", func(i int) float64 {
			if i%2 == 0 {
				return 1
			}
			return -1
		}, "频带峰值 25 Hz", false},
		{"weak residual", func(i int) float64 { return 1 + 1e-14*math.Sin(2*math.Pi*0.6*float64(i)/50) }, "频带内无可靠谱峰", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(nil, nil)
			m.spectrum.Size, m.spectrum.Rate, m.spectrum.Interpolate = "256", "50", tc.interpolate
			if tc.name == "dc" {
				m.spectrum.RemoveDC = false
			}
			m.spectrumApply()
			frames := make([]selectionCaptureFrame, 256)
			start := time.Now()
			for i := range frames {
				frames[i] = selectionCaptureFrame{Time: start.Add(time.Duration(i) * 20 * time.Millisecond), Value: tc.sample(i)}
			}
			m.spectrumAnalyze(frames, false)
			measurement := m.spectrum.Measurement
			if !strings.Contains(measurement, tc.bin) {
				t.Fatalf("missing bin: %s", measurement)
			}
			if strings.Contains(measurement, "三点插值") != tc.interpolate {
				t.Fatalf("unexpected interpolation: %s", measurement)
			}
			if tc.interpolate {
				peak, estimate, err := m.spectrum.last.InterpolatedPeak(0, 25)
				if err != nil || math.Abs(estimate-0.6) >= math.Abs(peak.Frequency-0.6) || !strings.Contains(measurement, fmt.Sprintf("三点插值 %.6g Hz", estimate)) {
					t.Fatalf("estimate=%g peak=%+v err=%v measurement=%s", estimate, peak, err, measurement)
				}
			}
		})
	}
}

func TestSpectrumSharedCaptureAndSelection(t *testing.T) {
	m := New(nil, nil)
	m.spectrum.Size, m.spectrum.Rate = "8", "64"
	m.spectrumApply()
	for i := 0; i < 12; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8)}}, time.Now())
	}
	if got := len(m.spectrum.history); got != 2 {
		t.Fatalf("50%% overlap: got %d windows", got)
	}
	frames := m.selection.Frames()
	if len(frames) != 12 || math.Abs(m.spectrum.history[0][1]-1) > 1e-9 {
		t.Fatalf("unexpected capture or spectrum: %d %v", len(frames), m.spectrum.history)
	}
	m.SpectrumTogglePause()
	m.spectrum.Start, m.spectrum.End = "0", "7"
	m.spectrumSelection()
	if len(m.spectrum.history) != 0 || m.spectrum.Mode != "频谱" {
		t.Fatal("selection should replace live history")
	}
	if m.spectrum.Message == "请先暂停频谱采样再分析选区" {
		t.Fatal(m.spectrum.Message)
	}
	// Resuming clears the retained ring, so a selection without samples is
	// rejected before auto-pausing.
	m.SpectrumTogglePause()
	m.spectrumSelection()
	if m.spectrum.paused || !strings.Contains(m.spectrum.SelectionMessage, "暂无保留样本") {
		t.Fatalf("empty selection: paused=%v message=%q", m.spectrum.paused, m.spectrum.SelectionMessage)
	}
	// Once samples are retained, analyzing a selection auto-pauses and runs.
	for i := 0; i < 8; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8)}}, time.Now())
	}
	m.spectrumSelection()
	if !m.spectrum.paused || m.spectrum.SelectionMessage != "" {
		t.Fatalf("auto-pause selection failed: paused=%v message=%q", m.spectrum.paused, m.spectrum.SelectionMessage)
	}
}

func TestSpectrumContinuityAcrossPauseAndReconnect(t *testing.T) {
	updates := make(chan func(), 32)
	backend := serial.NewMockBackend(serial.PortInfo{Name: "COM1"})
	m := New(backend, func(fn func()) { updates <- fn })
	m.spectrum.Size, m.spectrum.Rate = "8", "64"
	m.spectrumApply()
	feed := func(n int) {
		for i := 0; i < n; i++ {
			m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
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
	m.SpectrumTogglePause()
	m.spectrum.Start, m.spectrum.End = "0", "7"
	m.spectrumSelection()
	if msg := m.spectrum.Message; strings.Contains(msg, "请先暂停") || strings.Contains(msg, "选区须") || strings.Contains(msg, "时间不连续") {
		t.Fatalf("frozen selection failed: %s", msg)
	}
	m.SpectrumTogglePause()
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
	m.spectrum.Rate = "100"
	m.spectrumApply()
	for i := 0; i < 4; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	if len(m.spectrum.history) != 1 {
		t.Fatal("missing first spectrum")
	}
	m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"other"}, Values: []float64{1}}, time.Now())
	m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{1}}, time.Now())
	if len(m.spectrum.history) != 0 {
		t.Fatal("missing value retained history")
	}
	if m.spectrum.analyzer == nil || m.spectrum.interval != 10*time.Millisecond {
		t.Fatal("spectrum timing change invalidated the independent analyzer")
	}
	for i := 0; i < 4; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	if len(m.spectrum.history) == 0 {
		t.Fatal("spectrum did not continue after the time base reset")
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
			m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
		}
	}
	feed(8)
	if len(m.spectrum.history) != 1 {
		t.Fatal("no initial spectrum")
	}
	m.SetStreamingRate("100 Hz (10 ms - 快速)")
	if m.spectrum.interval != 10*time.Millisecond || m.selection.Count() != 0 || len(m.spectrum.history) != 0 {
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
		{"size", func(s *spectrumState) { s.Size = "3" }, func(s *spectrumState) { s.Size = "8" }, "点数"},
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
					m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
				}
			}
			feed(8)
			if len(m.spectrum.history) != 1 {
				t.Fatal("initial spectrum missing")
			}
			tc.invalidate(&m.spectrum)
			m.SetStreamingRate("100 Hz")
			if m.spectrum.analyzer == nil || m.spectrum.interval != 10*time.Millisecond || m.selection.Count() != 0 || len(m.spectrum.history) != 0 {
				t.Fatalf("rate change: analyzer=%v interval=%v count=%d history=%d message=%q", m.spectrum.analyzer != nil, m.spectrum.interval, m.selection.Count(), len(m.spectrum.history), m.spectrum.Message)
			}
			feed(8)
			if len(m.spectrum.history) != 1 || m.spectrum.size != 8 {
				t.Fatal("applied analyzer did not process new samples")
			}
			frames := m.selection.Frames()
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
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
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
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{v}}, time.Now())
	}
	if !strings.Contains(s.Measurement, "THD 10%") || !strings.Contains(s.Measurement, "均方 0.505") {
		t.Fatalf("measurement: %s", s.Measurement)
	}
	if math.Abs(s.history[0][4]-0.5) > 1e-9 {
		t.Fatalf("PSD dB input: %v", s.history[0][4])
	}
	s.Quantity = "RMS" // pending settings must not alter an active capture
	for i := 0; i < 32; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{0}}, time.Now())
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
		{"size", func(s *spectrumState) { s.Size = "3" }},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			m := New(nil, nil)
			s := &m.spectrum
			s.Size, s.Rate, s.Window = "8", "64", "矩形"
			m.spectrumApply()
			for i := 0; i < 8; i++ {
				m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
			}
			analyzer, count, interval := s.analyzer, m.selection.Count(), m.spectrum.interval
			before := append([]float64(nil), s.history[0]...)
			invalid.set(s)
			m.spectrumApply()
			if s.analyzer != analyzer || m.selection.Count() != count || m.spectrum.interval != interval || len(s.history) != 1 {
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

func TestSpectrumDisplayClampsToNyquistWithoutRestart(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Window = "8", "64", "矩形"
	s.FreqLow, s.FreqHigh = "1", "40"
	m.spectrumApply()
	analyzer := s.analyzer
	if analyzer == nil {
		t.Fatal(s.Message)
	}
	// A frequency limit above Nyquist is a drawing limit, not an acquisition
	// error: the axis is clamped and the analyzer keeps running.
	m.spectrumDisplay()
	if _, high := s.plot.FrequencyLimits(); s.analyzer != analyzer || !strings.Contains(s.DisplayError, "奈奎斯特") || high != 32 {
		t.Fatalf("display clamp: analyzer=%v error=%q high=%g", s.analyzer == analyzer, s.DisplayError, high)
	}
}

// TestSpectrumFrequencyRangeDrawsTypedAxis pins the promise behind 显示: a typed
// frequency window is the axis that gets drawn, live, without restarting the
// analyzer or dropping the history already collected.
func TestSpectrumFrequencyRangeDrawsTypedAxis(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Window = "8", "64", "矩形"
	m.spectrumApply()
	for i := 0; i < 16; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8)}}, time.Now())
	}
	analyzer, windows := s.analyzer, len(s.history)
	if analyzer == nil || windows == 0 {
		t.Fatalf("setup produced no history: %s", s.Message)
	}
	s.FreqLow, s.FreqHigh = "8", "16"
	tt := ui.NewTester(func(c *ui.Context) { m.renderSpectrumTab(c) }, 1120, 760)
	tt.Frame()
	exact := func(want string) bool {
		for _, text := range tt.Texts() {
			if text == want {
				return true
			}
		}
		return false
	}
	// Ticks carry the unit their magnitude calls for, so a zoomed window reads
	// like a dial instead of five bare decimal numbers.
	for _, want := range []string{"10 Hz", "12 Hz", "14 Hz"} {
		if !exact(want) {
			t.Fatalf("tick %q missing from drawn axis: %v", want, tt.Texts())
		}
	}
	if exact("32 Hz") || !exact("16 Hz") {
		t.Fatalf("axis does not match the typed 8–16 Hz window: %v", tt.Texts())
	}
	if !tt.HasText("频率（Hz，线性）") {
		t.Fatalf("frequency axis label missing: %v", tt.Texts())
	}
	if s.analyzer != analyzer || len(s.history) != windows || s.DisplayError != "" {
		t.Fatalf("display range disturbed capture: error=%q", s.DisplayError)
	}
	// A lower limit that leaves nothing to draw falls back to the automatic
	// range and says so, instead of silently ignoring the typed number.
	s.FreqLow, s.FreqHigh = "40", "0"
	tt.Frame()
	if !strings.Contains(s.DisplayError, "奈奎斯特") || s.analyzer != analyzer {
		t.Fatalf("lower clamp missing: error=%q", s.DisplayError)
	}
	// The clamp is stated above the plot, not only inside the settings rail, so a
	// typed limit is never silently ignored.
	if !tt.HasText("奈奎斯特") {
		t.Fatalf("clamp note not drawn: %v", tt.Texts())
	}
}

// TestSpectrumAxisGesturesWriteDisplayFields pins the two-way link between the
// plot and 显示: a wheel zoom is an axis edit, so the text fields must show the
// window the plot draws, the next frame must keep it instead of undoing it, and
// 全带宽 must restore both the automatic axis and the fields.
func TestSpectrumAxisGesturesWriteDisplayFields(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Window = "8", "64", "矩形"
	m.spectrumApply()
	for i := 0; i < 16; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8)}}, time.Now())
	}
	tt := ui.NewTester(func(c *ui.Context) { m.renderSpectrumTab(c) }, 1120, 760)
	tt.Frame()
	area, ok := tt.Find("One-sided spectrum")
	if !ok || area.W <= 0 || area.H <= 0 {
		t.Fatalf("plot area missing: %+v found=%v", area, ok)
	}

	tt.Scroll(area.X+area.W*0.5, area.Y+area.H*0.5, 0, -2)
	tt.Frame()
	lo, hi := s.plot.VisibleFrequencyBounds()
	if !(hi > lo) || !s.plot.Zoomed() {
		t.Fatalf("wheel did not zoom: %g, %g", lo, hi)
	}
	if s.FreqLow != spectrumFrequencyText(lo) || s.FreqHigh != spectrumFrequencyText(hi) {
		t.Fatalf("display fields %q/%q do not match the drawn window %g/%g", s.FreqLow, s.FreqHigh, lo, hi)
	}
	if !tt.HasText("显示 ") || !tt.HasText("双击恢复全带宽") {
		t.Fatalf("zoom readout missing: %v", tt.Texts())
	}

	// The form is now the source of truth: a rebuild applies the same window
	// rather than undoing the gesture on the next frame.
	tt.Frame()
	if nextLo, nextHi := s.plot.VisibleFrequencyBounds(); math.Abs(nextLo-lo) > 1e-6 || math.Abs(nextHi-hi) > 1e-6 {
		t.Fatalf("rebuild moved the window: %g, %g from %g, %g", nextLo, nextHi, lo, hi)
	}

	if err := tt.Click("全带宽"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if s.plot.Zoomed() || s.FreqLow != "0" || s.FreqHigh != "0" {
		t.Fatalf("全带宽 left %q/%q zoomed=%v", s.FreqLow, s.FreqHigh, s.plot.Zoomed())
	}
	if _, high := s.plot.VisibleFrequencyBounds(); high != 32 {
		t.Fatalf("full band high = %g, want the 32 Hz Nyquist limit", high)
	}
}

func TestSpectrumDBSettingsApplyAndValidation(t *testing.T) {
	for _, tc := range []struct{ quantity, axis, cursor, legend string }{
		{"峰值", "幅度（dB）", "-6.021 dB", "幅度 -40 → 10 dB"},
		{"PSD", "PSD（dB）", "-3.01 dB", "功率 -40 → 10 dB"},
		{"ASD", "ASD（dB）", "-6.021 dB", "幅度 -40 → 10 dB"},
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
			// The displayed quantity, its unit and its scale are the axis label, so
			// the chart states what it draws without a prose line repeating it.
			if !tt.HasText(tc.axis) {
				t.Fatalf("axis label missing: %v", tt.Texts())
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
			// Display fields are axis configuration: an invalid edit must leave the
			// drawn axis alone, and a valid edit must show without re-applying the
			// acquisition settings.
			for _, values := range [][3]string{{"0", "-40", "10"}, {"NaN", "-40", "10"}, {"1", "Inf", "10"}, {"1", "10", "10"}, {"1", "11", "10"}, {"1", "-40", "bad"}} {
				s.DBReference, s.DBMin, s.DBMax = values[0], values[1], values[2]
				tt.Frame()
				if !strings.Contains(s.DisplayError, "dB") {
					t.Fatalf("accepted %v: %q", values, s.DisplayError)
				}
				if !strings.Contains(strings.Join(tt.Texts(), " "), tc.legend) {
					t.Fatal("invalid settings changed plot")
				}
			}
			s.DBReference, s.DBMin, s.DBMax = "1", "-20", "0"
			tt.Frame()
			if s.DisplayError != "" {
				t.Fatal(s.DisplayError)
			}
			legend := strings.Replace(tc.legend, "-40 → 10", "-20 → 0", 1)
			if !strings.Contains(strings.Join(tt.Texts(), " "), legend) {
				t.Fatalf("live display edit ignored: %v", tt.Texts())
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
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{2}}, time.Now())
	}
	if !strings.Contains(s.Measurement, "频带峰值 0 Hz · 2 输入单位") {
		t.Fatalf("DC peak missing: %s", s.Message)
	}
}

func TestSpectrumSelectionMessageSurvivesLiveFrames(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate = "8", "64"
	m.spectrumApply()
	for i := 0; i < 8; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	// A short selection is reported on the selection rail and survives live
	// frames instead of being erased by the transient status line.
	s.Start, s.End = "0", "5"
	m.spectrumSelection()
	if !s.paused {
		t.Fatal("selection analysis did not auto-pause")
	}
	if !strings.Contains(s.SelectionMessage, "至少包含 8 个连续样本") || !strings.Contains(s.SelectionMessage, "当前只选了 6 个") {
		t.Fatalf("short selection not explained: %q", s.SelectionMessage)
	}
	for i := 0; i < 8; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	if !strings.Contains(s.SelectionMessage, "至少包含 8 个连续样本") {
		t.Fatalf("selection message lost: %q", s.SelectionMessage)
	}
}

func TestSpectrumSelectionAutoPausesAndTrimsWhitespace(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate = "8", "64"
	m.spectrumApply()
	for i := 0; i < 8; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8)}}, time.Now())
	}
	s.Start, s.End = " 0 ", " 7 "
	m.spectrumSelection()
	if !s.paused || s.SelectionMessage != "" {
		t.Fatalf("auto-pause selection failed: paused=%v message=%q", s.paused, s.SelectionMessage)
	}
	if len(s.last.Frequencies) != 5 || math.Abs(s.last.Amplitudes[1]-1) > 1e-9 {
		t.Fatalf("trimmed selection spectrum wrong: %v %s", s.last.Amplitudes, s.Message)
	}
	// Toggling pause clears a leftover selection message.
	m.SpectrumTogglePause()
	s.SelectionMessage = "old"
	m.SpectrumTogglePause()
	if s.SelectionMessage != "" {
		t.Fatalf("pause did not clear selection message: %q", s.SelectionMessage)
	}
}

func TestSpectrumSelectionPreviewAndSelectAll(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate = "8", "64"
	m.spectrumApply()
	for i := 0; i < 12; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	s.Start, s.End = "0", "5"
	if got := m.spectrumSelectionPreview(); !strings.Contains(got, "已选 6 个样本") || !strings.Contains(got, "至少需一窗 8") {
		t.Fatalf("preview of a 6-sample window: %q", got)
	}
	s.SelectionMode = "选区整体频谱"
	if got := m.spectrumSelectionPreview(); !strings.Contains(got, "8 点 FFT") || !strings.Contains(got, "Δf = 8 Hz") {
		t.Fatalf("whole-selection preview: %q", got)
	}
	m.spectrumSelectAll()
	if s.Start != "0" || s.End != "11" {
		t.Fatalf("select all = %q–%q, want 0–11", s.Start, s.End)
	}
	if got := m.spectrumSelectionPreview(); !strings.Contains(got, "已选 12 个样本 → 16 点 FFT") || !strings.Contains(got, "Δf = 4 Hz") {
		t.Fatalf("whole-selection preview after select all: %q", got)
	}
	s.SelectionMode = "分窗时频"
	if got := m.spectrumSelectionPreview(); !strings.Contains(got, "2 窗 × 8 点 FFT") {
		t.Fatalf("windowed preview: %q", got)
	}
}
