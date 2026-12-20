//go:build windows

package perf

import "golang.org/x/sys/windows"

// cpuSeconds is the process CPU time (user+kernel, all threads) from
// GetProcessTimes. The Go runtime's /cpu/classes metric reads 0 on this
// Windows build and was not used: a wrong CPU number is worse than none.
func cpuSeconds() float64 {
	h, err := windows.GetCurrentProcess()
	if err != nil {
		return 0
	}
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return 0
	}
	return float64(kernel.Nanoseconds()+user.Nanoseconds()) / 1e9
}
