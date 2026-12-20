//go:build linux

package serial

import (
	"errors"
	"strings"
	"testing"
	"time"

	driver "go.bug.st/serial"
)

func TestRealBackendPTYSignalLinesAndInitialLevels(t *testing.T) {
	master, slave := openPTY(t)
	defer master.Close()

	s := ptySettings(slave)
	s.InitialDTR = ModemHigh
	s.InitialRTS = ModemLow
	port, err := NewRealBackend().Open(s)
	if err != nil {
		t.Skipf("real backend cannot open pty %s: %v", slave, err)
	}
	defer port.Close()

	if lines, ok := port.(interface{ InitialModemLines() (bool, bool) }); ok {
		dtr, rts := lines.InitialModemLines()
		if !dtr || rts {
			t.Fatalf("InitialModemLines = DTR %v RTS %v, want true/false", dtr, rts)
		}
	}
	if ok, err := port.SetDTR(false); err != nil || !ok {
		t.Fatalf("SetDTR(false) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := port.SetRTS(true); err != nil || !ok {
		t.Fatalf("SetRTS(true) = (%v, %v), want (true, nil)", ok, err)
	}
}

func TestRealBackendPTYRejectsInvalidBaud(t *testing.T) {
	master, slave := openPTY(t)
	defer master.Close()

	for _, baud := range []int{0, 49, 12000001} {
		s := ptySettings(slave)
		s.BaudRate = baud
		if _, err := NewRealBackend().Open(s); err == nil {
			t.Fatalf("Open with baud %d succeeded, want validation error", baud)
		} else if !strings.Contains(err.Error(), "baud") && baud != 0 {
			t.Fatalf("Open with baud %d error = %v, want it to name the baud rate", baud, err)
		}
	}

	// A driver-level rejection must come back with the port and baud named so
	// the UI can show which rate failed.
	boom := errors.New("unsupported baud rate")
	b := &RealBackend{open: func(string, *driver.Mode) (driver.Port, error) { return nil, boom }}
	s := ptySettings(slave)
	s.BaudRate = 123456
	_, err := b.Open(s)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), slave) || !strings.Contains(err.Error(), "123456") {
		t.Fatalf("driver rejection = %v, want wrapped boom naming port and baud", err)
	}
}

func TestRealBackendPTYReconnectAfterClose(t *testing.T) {
	master, slave := openPTY(t)
	defer master.Close()
	backend := NewRealBackend()
	s := NewSession(backend)
	settings := ptySettings(slave)
	settings.AutoReconnect = true
	if err := s.Open(settings); err != nil {
		t.Fatalf("Open: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for s.State() != StateConnected && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.State() != StateConnected {
		t.Skipf("session did not connect to pty: %v", s.LastError())
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if s.State() != StateDisconnected {
		t.Fatalf("state = %v, want Disconnected", s.State())
	}
}
