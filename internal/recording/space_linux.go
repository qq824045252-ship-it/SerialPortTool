//go:build linux

package recording

import "golang.org/x/sys/unix"

// FreeBytes reports the free space available to the caller on the filesystem
// holding dir. It is used before a recording starts to warn about a disk that
// cannot hold a long capture.
func FreeBytes(dir string) (uint64, error) {
	if dir == "" {
		dir = "."
	}
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}
