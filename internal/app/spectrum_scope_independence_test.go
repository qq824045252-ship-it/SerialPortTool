package app

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/servi/SerialPortTool/internal/serial"
)

func TestSpectrumVirtualRateMatchesScopeTiming(t *testing.T) {
	updates := make(chan func(), 64)
	m := New(serial.NewMockBackend(serial.PortInfo{Name: serial.VirtualIOTPortName}), func(fn func()) { updates <- fn })
	m.SelectedRate, m.spectrum.Size = "500 Hz", "8"
	m.spectrum.Window = "矩形"
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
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
	m.spectrumApply()
	m.ScopeTiming, m.ScopeRate = "固定采样率", "5000"
	m.ScopeApplyTiming()
	if m.Scope.interval != 2*time.Millisecond || m.spectrum.interval != 2*time.Millisecond || m.ScopeRate != "500" {
		t.Fatal("scope changed virtual device rate")
	}
	for i := 0; i < 8; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{math.Sin(2 * math.Pi * float64(i) / 8)}}, time.Now())
	}
	s := &m.spectrum
	if len(s.last.Frequencies) != 5 || s.last.Frequencies[1] != 62.5 || math.Abs(s.last.Amplitudes[1]-1) > 1e-9 {
		t.Fatalf("incorrect 500 Hz spectrum: %+v; %s", s.last, s.Message)
	}
	m.ScopeTogglePause()
	s.Start, s.End = "0", "7"
	m.spectrumSelection()
	if strings.Contains(s.Message, "不一致") || len(s.last.Frequencies) != 5 || s.last.Frequencies[1] != 62.5 {
		t.Fatalf("matching selection failed: %s", s.Message)
	}
	for _, tc := range []struct {
		label    string
		interval time.Duration
	}{{"50 Hz", 20 * time.Millisecond}, {"100 Hz", 10 * time.Millisecond}} {
		m.SetStreamingRate(tc.label)
		for i := 0; i < 2; i++ {
			m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
		}
		frames := m.Scope.Frames()
		if len(frames) != 2 || frames[1].Time.Sub(frames[0].Time) != tc.interval {
			t.Fatalf("rate %s: frames=%+v", tc.label, frames)
		}
	}
}

func TestSpectrumRefusesClockGoingBackwards(t *testing.T) {
	m := New(nil, nil)
	m.spectrum.Size, m.spectrum.Rate = "8", "500"
	m.spectrumApply()
	now := time.Now()
	for i := 0; i < 8; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, now.Add(-time.Duration(i)*time.Second))
	}
	// The scope rejects host times that go backwards; the spectrum keeps its own
	// grid but must not fold a backwards jump into a full-length window either.
	if len(m.spectrum.last.Frequencies) != 0 || m.Scope.count != 1 {
		t.Fatalf("spectrum or scope accepted a backwards clock: spectrum=%d scope=%d", len(m.spectrum.last.Frequencies), m.Scope.count)
	}
	if !strings.Contains(m.spectrum.Message, "重新采集") {
		t.Fatalf("missing interruption report: %s", m.spectrum.Message)
	}
	// A steady arrival cadence still fills the window on the spectrum's own grid.
	for i := 0; i < 8; i++ {
		m.scopeReceive(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, now.Add(time.Duration(i)*2*time.Millisecond))
	}
	if len(m.spectrum.last.Frequencies) != 5 {
		t.Fatalf("spectrum did not recover after the interruption: %s", m.spectrum.Message)
	}
}
