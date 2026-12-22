package serial

import (
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	driver "go.bug.st/serial"
)

func TestRealBackendInitialDTRRTSLevels(t *testing.T) {
	tests := []struct {
		name    string
		dtr     ModemLineInitial
		rts     ModemLineInitial
		wantDTR bool
		wantRTS bool
		calls   int
	}{
		{"keep", ModemKeep, ModemKeep, false, false, 0},
		{"low/high", ModemLow, ModemHigh, false, true, 1},
		{"high/low", ModemHigh, ModemLow, true, false, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeDriverPort{}
			b := &RealBackend{open: func(string, *driver.Mode) (driver.Port, error) { return fake, nil }}
			p, err := b.Open(Settings{
				Port: "COM3", BaudRate: 9600, DataBits: 8, StopBits: 1,
				InitialDTR: tc.dtr, InitialRTS: tc.rts,
			})
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer p.Close()
			if fake.dtr != tc.wantDTR || fake.rts != tc.wantRTS {
				t.Fatalf("lines = DTR %v RTS %v, want %v/%v", fake.dtr, fake.rts, tc.wantDTR, tc.wantRTS)
			}
			if fake.dtrCalls != tc.calls || fake.rtsCalls != tc.calls {
				t.Fatalf("calls = DTR %d RTS %d, want %d", fake.dtrCalls, fake.rtsCalls, tc.calls)
			}
			if got, ok := p.(interface{ InitialModemLines() (bool, bool) }); ok {
				// The go.bug.st/serial Windows backend asserts DTR and RTS on
				// open, so Keep reports that asserted startup state there even
				// though the fake driver records no SetDTR/SetRTS call.
				wantDTR, wantRTS := tc.wantDTR, tc.wantRTS
				if tc.dtr == ModemKeep && runtime.GOOS == "windows" {
					wantDTR = true
				}
				if tc.rts == ModemKeep && runtime.GOOS == "windows" {
					wantRTS = true
				}
				dtr, rts := got.InitialModemLines()
				if dtr != wantDTR || rts != wantRTS {
					t.Fatalf("InitialModemLines = %v/%v, want %v/%v", dtr, rts, wantDTR, wantRTS)
				}
			}
		})
	}
}

func TestRealBackendInitialLineFailureClosesPort(t *testing.T) {
	fake := &fakeDriverPort{dtrErr: errors.New("dtr refused")}
	b := &RealBackend{open: func(string, *driver.Mode) (driver.Port, error) { return fake, nil }}
	_, err := b.Open(Settings{
		Port: "COM3", BaudRate: 9600, DataBits: 8, StopBits: 1, InitialDTR: ModemHigh,
	})
	if err == nil || !strings.Contains(err.Error(), "initial DTR") {
		t.Fatalf("Open error = %v, want initial DTR failure", err)
	}
	closed, _, _, _, _, _ := fake.state()
	if !closed {
		t.Fatal("port left open after initial line failure")
	}
}

func TestSettingsValidateBaudRange(t *testing.T) {
	base := Settings{Port: "COM1", DataBits: 8, StopBits: 1}
	for _, baud := range []int{50, 9600, 250000, 12000000} {
		s := base
		s.BaudRate = baud
		if err := s.Validate(); err != nil {
			t.Errorf("baud %d rejected: %v", baud, err)
		}
	}
	for _, baud := range []int{49, -2, 12000001} {
		s := base
		s.BaudRate = baud
		if err := s.Validate(); err == nil {
			t.Errorf("baud %d accepted", baud)
		}
	}
}

// The reconnect tests below drive a real Session over MockBackend so the
// StableID matching, rename recovery, cancellation and race paths are all
// exercised without hardware.
func TestSessionReconnectMatchesStableIDAfterRename(t *testing.T) {
	backend := NewMockBackend(PortInfo{Name: "/dev/ttyUSB0", StableID: "usb-A"})
	s := NewSession(backend)
	settings := testSettings
	settings.Port = "/dev/ttyUSB0"
	settings.AutoReconnect = true
	settings.ReadTimeout = 20 * time.Millisecond
	if err := s.Open(settings); err != nil {
		t.Fatal(err)
	}
	waitForState(t, s, StateConnected)
	first := backend.LastPort()
	gen1 := s.Generation()

	first.Disconnect()
	waitForState(t, s, StateReconnecting)

	// The kernel renumbers ttyUSB0 -> ttyUSB1; the stable ID stays the same.
	backend.SetPorts(PortInfo{Name: "/dev/ttyUSB1", StableID: "usb-A"})
	waitForState(t, s, StateConnected)
	if s.Settings().Port != "/dev/ttyUSB1" {
		t.Fatalf("settings port = %q, want /dev/ttyUSB1", s.Settings().Port)
	}
	if s.Generation() <= gen1 {
		t.Fatalf("generation = %d, want > %d", s.Generation(), gen1)
	}
	second := backend.LastPort()
	if second == first {
		t.Fatal("reconnect reused the disconnected port")
	}
	if _, err := s.Write([]byte("ping")); err != nil {
		t.Fatalf("write after reconnect: %v", err)
	}
	if got := second.WrittenString(); got != "ping" {
		t.Fatalf("new port got %q, want ping", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSessionReconnectRefusesNameFallbackWhenStableIDKnown(t *testing.T) {
	backend := NewMockBackend(PortInfo{Name: "/dev/ttyUSB0", StableID: "usb-A"})
	s := NewSession(backend)
	settings := testSettings
	settings.Port = "/dev/ttyUSB0"
	settings.AutoReconnect = true
	settings.ReadTimeout = 20 * time.Millisecond
	if err := s.Open(settings); err != nil {
		t.Fatal(err)
	}
	waitForState(t, s, StateConnected)
	backend.LastPort().Disconnect()
	waitForState(t, s, StateReconnecting)

	// A different device now owns the old name; it must not be opened.
	backend.SetPorts(PortInfo{Name: "/dev/ttyUSB0", StableID: "usb-B"})
	time.Sleep(700 * time.Millisecond)
	if got := s.State(); got != StateReconnecting {
		t.Fatalf("state = %v, want Reconnecting (name fallback opened the wrong device)", got)
	}
	if len(backend.Opens()) != 1 {
		t.Fatalf("opened %d ports, want only the original", len(backend.Opens()))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSessionReconnectCancel(t *testing.T) {
	backend := NewMockBackend(PortInfo{Name: "/dev/ttyUSB0", StableID: "usb-A"})
	s := NewSession(backend)
	settings := testSettings
	settings.Port = "/dev/ttyUSB0"
	settings.AutoReconnect = true
	settings.ReadTimeout = 20 * time.Millisecond
	if err := s.Open(settings); err != nil {
		t.Fatal(err)
	}
	waitForState(t, s, StateConnected)
	backend.LastPort().Disconnect()
	waitForState(t, s, StateReconnecting)

	done := make(chan error, 1)
	go func() { done <- s.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not return while reconnecting")
	}
	if got := s.State(); got != StateDisconnected {
		t.Fatalf("state = %v, want Disconnected", got)
	}
	if err := s.LastError(); err != nil {
		t.Fatalf("LastError after cancel = %v, want nil", err)
	}
	// Make sure the reconnect goroutine really stopped before it could open
	// the device again on a later backoff tick.
	backend.SetPorts(PortInfo{Name: "/dev/ttyUSB0", StableID: "usb-A"})
	time.Sleep(700 * time.Millisecond)
	if len(backend.Opens()) != 1 {
		t.Fatalf("reconnect opened a port after cancellation: %d opens", len(backend.Opens()))
	}
}

func TestSessionReconnectCloseRace(t *testing.T) {
	for i := 0; i < 10; i++ {
		backend := NewMockBackend(PortInfo{Name: "/dev/ttyUSB0", StableID: "usb-A"})
		s := NewSession(backend)
		settings := testSettings
		settings.Port = "/dev/ttyUSB0"
		settings.AutoReconnect = true
		settings.ReadTimeout = 20 * time.Millisecond
		if err := s.Open(settings); err != nil {
			t.Fatal(err)
		}
		waitForState(t, s, StateConnected)
		backend.LastPort().Disconnect()
		waitForState(t, s, StateReconnecting)
		go func() { _ = s.Close() }()
		go func() { _ = s.Close() }()
		backend.SetPorts(PortInfo{Name: "/dev/ttyUSB1", StableID: "usb-A"})
		deadline := time.Now().Add(2 * time.Second)
		for s.State() != StateDisconnected && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if s.State() != StateDisconnected {
			t.Fatalf("run %d: state = %v after concurrent close", i, s.State())
		}
	}
}

func TestSessionReconnectRetriesFailedOpen(t *testing.T) {
	backend := NewMockBackend(PortInfo{Name: "/dev/ttyUSB0", StableID: "usb-A"})
	s := NewSession(backend)
	settings := testSettings
	settings.Port = "/dev/ttyUSB0"
	settings.AutoReconnect = true
	settings.ReadTimeout = 20 * time.Millisecond
	if err := s.Open(settings); err != nil {
		t.Fatal(err)
	}
	waitForState(t, s, StateConnected)
	backend.LastPort().Disconnect()
	waitForState(t, s, StateReconnecting)

	backend.FailOpen(errors.New("busy"))
	backend.SetPorts(PortInfo{Name: "/dev/ttyUSB1", StableID: "usb-A"})
	time.Sleep(650 * time.Millisecond)
	if s.State() != StateReconnecting {
		t.Fatalf("state = %v while open fails, want Reconnecting", s.State())
	}
	if err := s.LastError(); err == nil || !strings.Contains(err.Error(), "reconnect") {
		t.Fatalf("LastError = %v, want reconnect failure context", err)
	}
	backend.FailOpen(nil)
	waitForState(t, s, StateConnected)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}
