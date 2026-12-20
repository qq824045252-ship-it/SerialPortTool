//go:build linux

package serial

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStableIDPrefersByIDThenSysPath(t *testing.T) {
	oldByID, oldSys := devSerialByID, sysClassTTY
	defer func() { devSerialByID, sysClassTTY = oldByID, oldSys }()

	tmp := t.TempDir()
	byID := filepath.Join(tmp, "by-id")
	if err := os.MkdirAll(byID, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(byID, "usb-Vendor_Serial_1234-if00")
	if err := os.Symlink("/dev/null", link); err != nil {
		t.Fatal(err)
	}

	sys := filepath.Join(tmp, "tty")
	deviceTarget := filepath.Join(tmp, "pci-0000:00:14.0-usb-0:1:1.0")
	if err := os.MkdirAll(filepath.Join(sys, "null"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(deviceTarget, filepath.Join(sys, "null", "device")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(deviceTarget, 0o755); err != nil {
		t.Fatal(err)
	}

	devSerialByID, sysClassTTY = byID, sys
	if got := stableIDForPort("/dev/null"); got != link {
		t.Fatalf("stableIDForPort(/dev/null) = %q, want the by-id link %q", got, link)
	}

	// Remove the by-id entry: the resolved /sys path is the fallback.
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	resolvedTarget, err := filepath.EvalSymlinks(deviceTarget)
	if err != nil {
		t.Fatal(err)
	}
	if got := stableIDForPort("/dev/null"); got != resolvedTarget {
		t.Fatalf("stableIDForPort fallback = %q, want %q", got, resolvedTarget)
	}

	// A port with neither source keeps an empty stable ID.
	if got := stableIDForPort("/dev/definitely-missing-port"); got != "" {
		t.Fatalf("stableIDForPort(missing) = %q, want empty", got)
	}
	// Non-/dev names never resolve.
	if got := stableIDForPort("COM3"); got != "" {
		t.Fatalf("stableIDForPort(COM3) = %q, want empty", got)
	}
}
