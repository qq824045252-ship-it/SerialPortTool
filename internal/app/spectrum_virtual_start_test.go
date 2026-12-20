package app

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

type virtualOnlyBackend struct{}

func (virtualOnlyBackend) Ports() ([]serial.PortInfo, error) {
	return []serial.PortInfo{serial.VirtualIOTPortInfo()}, nil
}

func (virtualOnlyBackend) Open(s serial.Settings) (serial.Port, error) {
	return serial.NewVirtualPort(s), nil
}

// A fresh virtual connection must not leave the spectrum tab blank until the
// user finds the apply button hidden behind 设置. The virtual cadence is known,
// so the form's defaults are started automatically and analysis accepts the
// stream immediately.
func TestVirtualConnectStartsSpectrumWithoutManualApply(t *testing.T) {
	updates := make(chan func(), 4096)
	m := New(virtualOnlyBackend{}, func(fn func()) { updates <- fn })
	m.SelectedPort = serial.VirtualIOTPortName
	m.SelectedFlow = "None"
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	// The driver reports StateConnected before the queued state callback runs,
	// so the loop must wait for the callback's effect rather than the raw state.
	deadline := time.Now().Add(2 * time.Second)
	for m.CurrentState() != serial.StateConnected || m.spectrum.analyzer == nil {
		if time.Now().After(deadline) {
			t.Fatalf("virtual port did not start the spectrum: state=%v message=%s", m.CurrentState(), m.spectrum.Message)
		}
		select {
		case fn := <-updates:
			fn()
		case <-time.After(5 * time.Millisecond):
		}
	}

	s := &m.spectrum
	if s.size != 256 || s.interval != 20*time.Millisecond || s.source != spectrumSourceVirtual {
		t.Fatalf("unexpected applied spectrum state: size=%d interval=%s source=%q", s.size, s.interval, s.source)
	}
	if !strings.Contains(s.Message, "自动启动") {
		t.Fatalf("missing auto-start note: %s", s.Message)
	}

	// Feed the same 50 Hz cadence directly so the test does not wait 5 seconds
	// for the first window. Queued live RX callbacks are deliberately not run.
	at := time.Now()
	for i := 0; i < 300; i++ {
		seconds := float64(i) * 0.02
		value := 24.5 + 2.45*math.Sin(0.8*seconds) + 0.73*math.Sin(3.7*seconds)
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"温度"}, Values: []float64{value}}, at.Add(time.Duration(i)*20*time.Millisecond))
	}
	if len(s.history) == 0 || len(s.last.Amplitudes) == 0 {
		t.Fatalf("no spectrum window was produced: history=%d bins=%d message=%s", len(s.history), len(s.last.Amplitudes), s.Message)
	}
}
