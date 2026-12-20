package app

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

func TestFriendlySerialErrorHints(t *testing.T) {
	perm := friendlySerialError(os.ErrPermission)
	if !strings.Contains(perm.Error(), "dialout") || !strings.Contains(perm.Error(), "uucp") {
		t.Fatalf("permission hint = %q, want dialout and uucp guidance", perm)
	}
	if !errors.Is(perm, os.ErrPermission) {
		t.Fatalf("permission hint lost the original error: %v", perm)
	}
	busy := friendlySerialError(syscall.EBUSY)
	if !strings.Contains(busy.Error(), "占用") || !strings.Contains(busy.Error(), "minicom") {
		t.Fatalf("busy hint = %q, want occupied-port guidance", busy)
	}
	plain := errors.New("boom")
	if got := friendlySerialError(plain); got != plain {
		t.Fatalf("unrelated error was rewritten: %v", got)
	}
	if friendlySerialError(nil) != nil {
		t.Fatal("nil error should stay nil")
	}
}

func TestOpenPermissionFailureShowsGroupHint(t *testing.T) {
	mb := serial.NewMockBackend(serial.PortInfo{Name: "COM1", Description: "Test"})
	mb.FailOpen(os.ErrPermission)
	m, updates := queuedModel(mb)
	if err := m.Open(); err != nil {
		t.Fatalf("Open returned %v, want async open", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		drainUpdates(updates)
		if m.StatusIsError && strings.Contains(m.StatusMessage, "dialout") {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !m.StatusIsError || !strings.Contains(m.StatusMessage, "dialout") || !strings.Contains(m.StatusMessage, "uucp") {
		t.Fatalf("status = %q (error=%v), want actionable permission hint", m.StatusMessage, m.StatusIsError)
	}
}

func TestCLIParseAndApply(t *testing.T) {
	opts, err := ParseCLI([]string{"--port", "/dev/ttyUSB1", "--baud", "250000", "--connect"}, nil)
	if err != nil {
		t.Fatalf("ParseCLI: %v", err)
	}
	if opts.Port != "/dev/ttyUSB1" || opts.Baud != 250000 || !opts.Connect {
		t.Fatalf("opts = %+v", opts)
	}
	if _, err := ParseCLI([]string{"--baud", "12"}, nil); err == nil {
		t.Fatal("ParseCLI accepted out-of-range baud 12")
	}
	if _, err := ParseCLI([]string{"--baud", "12000001"}, nil); err == nil {
		t.Fatal("ParseCLI accepted out-of-range baud 12000001")
	}
	if _, err := ParseCLI([]string{"-h"}, nil); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("ParseCLI(-h) error = %v, want flag.ErrHelp", err)
	}
	if _, err := ParseCLI([]string{"--help"}, nil); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("ParseCLI(--help) error = %v, want flag.ErrHelp", err)
	}
	if _, err := ParseCLI([]string{"extra"}, nil); err == nil {
		t.Fatal("ParseCLI accepted a positional argument")
	}
	if _, err := ParseCLI([]string{"--baud", "-5"}, nil); err == nil {
		t.Fatal("ParseCLI accepted a negative baud")
	}

	m, _ := newTestModel(t)
	if err := m.ApplyCLI(opts); err != nil {
		t.Fatalf("ApplyCLI: %v", err)
	}
	if m.SelectedPort != "/dev/ttyUSB1" {
		t.Fatalf("SelectedPort = %q", m.SelectedPort)
	}
	found := false
	for _, name := range m.PortNames {
		if name == "/dev/ttyUSB1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("--port was not added to the dropdown: %v", m.PortNames)
	}
	if m.SelectedBaud != "自定义" || m.CustomBaud != "250000" {
		t.Fatalf("baud = %q / %q, want custom 250000", m.SelectedBaud, m.CustomBaud)
	}
	s, err := m.BuildSettings()
	if err != nil || s.BaudRate != 250000 {
		t.Fatalf("BuildSettings = %+v, %v", s, err)
	}
}

func TestInitialDTRRTSConfigRoundTrip(t *testing.T) {
	m, _ := newTestModel(t)
	m.SelectedInitialDTR, m.SelectedInitialRTS = "高", "低"
	data, err := m.ExportConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"initial_dtr": "高"`) || !strings.Contains(string(data), `"initial_rts": "低"`) {
		t.Fatalf("config lacks initial DTR/RTS:\n%s", data)
	}
	m2, _ := newTestModel(t)
	if err := m2.ImportConfig(data); err != nil {
		t.Fatal(err)
	}
	if m2.SelectedInitialDTR != "高" || m2.SelectedInitialRTS != "低" {
		t.Fatalf("restored lines = %q/%q", m2.SelectedInitialDTR, m2.SelectedInitialRTS)
	}
	if err := m2.ImportConfig([]byte(`{"initial_dtr":"bogus"}`)); err == nil {
		t.Fatal("invalid initial_dtr accepted")
	}
}

func TestCLIConfigThenFlagsOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profile.json")
	if err := os.WriteFile(path, []byte(`{"port":"COM2","baud_rate":"9600"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	opts, err := ParseCLI([]string{"--config", path, "--port", "COM1", "--baud", "115200"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := newTestModel(t)
	if err := m.ApplyCLI(opts); err != nil {
		t.Fatalf("ApplyCLI: %v", err)
	}
	if m.SelectedPort != "COM1" || m.SelectedBaud != "115200" {
		t.Fatalf("flags did not override config: port=%q baud=%q", m.SelectedPort, m.SelectedBaud)
	}

	opts, err = ParseCLI([]string{"--config", filepath.Join(dir, "missing.json")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyCLI(opts); err == nil || !strings.Contains(err.Error(), "读取配置失败") {
		t.Fatalf("missing config error = %v", err)
	}
}

func TestShowAllPortsFiltersGhostTTY(t *testing.T) {
	mb := serial.NewMockBackend(
		serial.PortInfo{Name: "/dev/ttyS0"},
		serial.PortInfo{Name: "/dev/ttyS1", StableID: "/sys/devices/real"},
		serial.PortInfo{Name: "/dev/ttyUSB0", StableID: "/dev/serial/by-id/usb-1"},
	)
	m := New(mb, func(fn func()) { fn() })
	if len(m.Ports) != 2 {
		t.Fatalf("default port list = %+v, want ghost ttyS0 hidden", m.Ports)
	}
	if m.Ports[0].Name != "/dev/ttyS1" || m.Ports[1].Name != "/dev/ttyUSB0" {
		t.Fatalf("filtered ports = %+v", m.Ports)
	}
	m.ShowAllPorts = true
	m.RefreshPorts()
	if len(m.Ports) != 3 {
		t.Fatalf("ShowAllPorts list = %+v, want all 3", m.Ports)
	}
}

func TestStartPortWatcherPicksUpNewPort(t *testing.T) {
	mb := serial.NewMockBackend(serial.PortInfo{Name: "COM1"})
	m, updates := queuedModel(mb)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.StartPortWatcher(ctx)

	mb.SetPorts(serial.PortInfo{Name: "COM1"}, serial.PortInfo{Name: "COM2", Description: "New"})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		drainUpdates(updates)
		if len(m.PortNames) == 2 {
			cancel()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("watcher did not pick up COM2; ports=%v", m.PortNames)
}

func TestBuildSettingsInitialModemLines(t *testing.T) {
	m, mb := newTestModel(t)
	m.SelectedInitialDTR, m.SelectedInitialRTS = "高", "低"
	s, err := m.BuildSettings()
	if err != nil {
		t.Fatal(err)
	}
	if s.InitialDTR != serial.ModemHigh || s.InitialRTS != serial.ModemLow {
		t.Fatalf("settings lines = %v/%v, want High/Low", s.InitialDTR, s.InitialRTS)
	}
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for m.CurrentState() != serial.StateConnected && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	port := mb.LastPort()
	if port == nil {
		t.Fatal("port was not opened")
	}
	dtr, rts := port.Lines()
	if !dtr || rts {
		t.Fatalf("mock lines = %v/%v, want DTR high, RTS low", dtr, rts)
	}
	_ = m.Close()
}
