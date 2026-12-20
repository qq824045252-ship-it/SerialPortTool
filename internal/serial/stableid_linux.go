//go:build linux

package serial

import (
	"os"
	"path/filepath"
	"strings"
)

// These are package variables rather than literals so tests can point the
// resolver at a temporary directory tree; production never changes them.
var (
	devSerialByID = "/dev/serial/by-id"
	sysClassTTY   = "/sys/class/tty"
)

// stableIDForPort resolves a Linux port name to an identifier that survives
// ttyUSB0 -> ttyUSB1 renumbering: first the /dev/serial/by-id symlink pointing
// at the device, then the resolved /sys/class/tty/<name>/device path. An empty
// result means neither source is available.
func stableIDForPort(name string) string {
	if !strings.HasPrefix(name, "/dev/") {
		return ""
	}
	clean := filepath.Clean(name)
	if entries, err := os.ReadDir(devSerialByID); err == nil {
		for _, entry := range entries {
			link := filepath.Join(devSerialByID, entry.Name())
			target, err := filepath.EvalSymlinks(link)
			if err == nil && target == clean {
				return link
			}
		}
	}
	base := filepath.Base(clean)
	if resolved, err := filepath.EvalSymlinks(filepath.Join(sysClassTTY, base, "device")); err == nil {
		return resolved
	}
	return ""
}
