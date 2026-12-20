//go:build !linux

package serial

// stableIDForPort is only meaningful on Linux in this release; other platforms
// keep an empty StableID and callers fall back to the port name.
func stableIDForPort(string) string { return "" }
