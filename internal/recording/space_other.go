//go:build !linux

package recording

// FreeBytes is not implemented on this platform; the caller treats zero as
// "unknown" and skips the free-space warning.
func FreeBytes(dir string) (uint64, error) { return 0, nil }
