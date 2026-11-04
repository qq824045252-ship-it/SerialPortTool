package app

import (
	"testing"
	"time"

	"github.com/servi/SerialPortTool/internal/serial"
)

func TestScopePauseResumePreservesArmedTrigger(t *testing.T) {
	for _, afterCrossing := range []bool{false, true} {
		t.Run(map[bool]string{false: "waiting", true: "post-trigger"}[afterCrossing], func(t *testing.T) {
			m, _ := newTestModel(t)
			m.ScopePre, m.ScopePost = "1", "1"
			m.ScopeArm()
			m.HandleRX([]byte("-1\n"))
			if afterCrossing {
				m.HandleRX([]byte("1\n"))
			}
			m.ScopeTogglePause()
			m.HandleRX([]byte("99\n"))
			m.ScopeTogglePause()
			if !m.Scope.Armed() || m.Scope.TriggerIndex() != -1 || len(m.Scope.Frames()) != 0 {
				t.Fatal("resume did not restart armed capture")
			}
			m.HandleRX([]byte("1\n"))
			if m.Scope.TriggerIndex() != -1 {
				t.Fatal("trigger used samples from before pause")
			}
			m.HandleRX([]byte("-1\n1\n2\n"))
			if !m.Scope.Triggered() || m.Scope.TriggerIndex() != 1 || len(m.Scope.Frames()) != 3 {
				t.Fatal("resumed trigger capture failed")
			}
		})
	}
}

func TestScopeClearRebasesFixedClock(t *testing.T) {
	o, _ := NewOscilloscope(8)
	if err := o.SetTiming(time.Unix(1, 0), time.Second); err != nil {
		t.Fatal(err)
	}
	o.Add(OscilloscopeSample{Value: 1})
	before := time.Now()
	o.Clear()
	after := time.Now()
	o.Add(OscilloscopeSample{Value: 2})
	o.Add(OscilloscopeSample{Value: 3})
	frames := o.Frames()
	if frames[0].Time.Before(before) || frames[0].Time.After(after) || frames[1].Time.Sub(frames[0].Time) != time.Second {
		t.Fatalf("wrong rebased timing: %+v", frames)
	}
}

func TestScopeVirtualToRealResetsTiming(t *testing.T) {
	updates := make(chan func(), 64)
	m := New(serial.NewMockBackend(serial.PortInfo{Name: serial.VirtualIOTPortName}, serial.PortInfo{Name: "COM9"}), func(fn func()) { updates <- fn })
	wait := func(state serial.State) {
		t.Helper()
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		for m.State != state {
			select {
			case fn := <-updates:
				fn()
			case <-timer.C:
				t.Fatalf("timeout waiting for %v", state)
			}
		}
	}
	m.SelectedPort = serial.VirtualIOTPortName
	// An invalid spectrum form must not prevent virtual scope timing provenance.
	m.spectrum.Size = "7"
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	wait(serial.StateConnected)
	if !m.Scope.virtualTiming || m.Scope.interval == 0 {
		t.Fatal("virtual timing not applied")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	wait(serial.StateDisconnected)
	m.SelectedPort = "COM9"
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	wait(serial.StateConnected)
	defer m.Close()
	if m.Scope.interval != 0 || m.ScopeTiming != "接收时间" {
		t.Fatal("virtual timing retained for real device")
	}
	at := time.Unix(100, 0)
	m.handleRXAt([]byte("42\n"), at)
	if got := m.Scope.Frames(); len(got) != 1 || !got[0].Time.Equal(at) {
		t.Fatalf("real timestamps: %+v", got)
	}
}
