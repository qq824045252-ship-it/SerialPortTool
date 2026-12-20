//go:build !windows && !linux && !darwin

package perf

// cpuSeconds is unavailable on this platform; the runtime harness reports 0.
func cpuSeconds() float64 { return 0 }
