//go:build linux || darwin

package perf

import "syscall"

// cpuSeconds is the process CPU time (user+kernel, all threads) from
// getrusage(RUSAGE_SELF).
func cpuSeconds() float64 {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0
	}
	usec := func(tv syscall.Timeval) float64 {
		return float64(tv.Sec) + float64(tv.Usec)/1e6
	}
	return usec(ru.Utime) + usec(ru.Stime)
}
