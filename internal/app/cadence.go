package app

import (
	"math"
	"slices"
	"time"
)

// cadencePolicy bounds how much evidence the observed cadence needs before the
// instruments are allowed to replace an assumed sample rate with a measured one.
const (
	cadenceRing       = 128
	cadenceLockFrames = 16
	cadenceLockRatio  = 0.01
	// cadenceStableJitter is the median absolute deviation, as a fraction of the
	// median interval, below which the cadence is reported as steady.
	cadenceStableJitter = 0.10
)

// cadence estimates how often complete telemetry frames actually arrive.
// Intervals are measured between per-frame arrival times, never between the
// batches a serial read happens to deliver, so a device that sends twenty lines
// in one read still yields its real per-line cadence. Non-positive intervals
// carry no timing information and are ignored, which keeps equal timestamps
// from claiming an infinite rate.
type cadence struct {
	ring     [cadenceRing]int64
	n, head  int
	total    int
	gapCount int

	// sortScratch and deviationScratch keep median and jitter allocation-free.
	// Both are called several times per read (observe, packetTimes, lockCadence)
	// and once per frame by the instrument headers; a fresh 1 KiB slice per call
	// made these the largest allocator in the receive path.
	sortScratch      [cadenceRing]int64
	deviationScratch [cadenceRing]int64
}

// reset forgets every observation, e.g. after a reconnect or a new capture.
func (c *cadence) reset() { *c = cadence{} }

// observe records one positive inter-frame interval. An interval far longer
// than the current median is a real interruption (a stalled device or lost
// frames), never a slow sample, so it is counted separately and must not move
// the estimate.
func (c *cadence) observe(dt time.Duration) {
	if dt <= 0 {
		return
	}
	if median := c.median(); c.n >= cadenceLockFrames && median > 0 && dt > 3*median/2 {
		c.gapCount++
	}
	c.ring[c.head] = int64(dt)
	c.head = (c.head + 1) % cadenceRing
	if c.n < cadenceRing {
		c.n++
	}
	c.total++
}

// gaps returns how many interruptions were observed at the current cadence.
func (c *cadence) gaps() int { return c.gapCount }

// samples reports how many intervals the current estimate is based on.
func (c *cadence) samples() int { return c.n }

// median returns the middle observed interval, or zero without observations.
// The median, not the mean, is what a frequency axis may be built from: one
// long stall must not rescale every past sample.
func (c *cadence) median() time.Duration {
	if c.n == 0 {
		return 0
	}
	values := c.sortScratch[:c.n]
	copy(values, c.ring[:c.n])
	slices.Sort(values)
	return time.Duration(values[len(values)/2])
}

// jitter returns the median absolute deviation divided by the median interval.
// An unknown cadence reports +Inf so callers treat it as unsteady.
func (c *cadence) jitter() float64 {
	median := c.median()
	if median <= 0 || c.n < 2 {
		return math.Inf(1)
	}
	deviation := c.deviationScratch[:c.n]
	for i := 0; i < c.n; i++ {
		d := time.Duration(c.ring[i]) - median
		if d < 0 {
			d = -d
		}
		deviation[i] = int64(d)
	}
	slices.Sort(deviation)
	return float64(deviation[c.n/2]) / float64(median)
}

// rate returns the observed frames per second, or zero when unknown.
func (c *cadence) rate() float64 {
	median := c.median()
	if median <= 0 {
		return 0
	}
	return 1 / median.Seconds()
}

// steady reports whether the cadence is measured well enough to be quoted.
func (c *cadence) steady() bool {
	return c.n >= cadenceLockFrames && c.jitter() <= cadenceStableJitter
}

// locked reports whether a measured cadence may replace the assumed interval.
func (c *cadence) locked() bool { return c.n >= cadenceLockFrames && c.median() > 0 }

// ratioOf reports how far want is from have, relative to have.
func ratioOf(want, have time.Duration) float64 {
	if want <= 0 || have <= 0 {
		return 0
	}
	delta := want - have
	if delta < 0 {
		delta = -delta
	}
	return float64(delta) / float64(have)
}

// differs reports whether want disagrees with have by more than cadenceLockRatio.
func differs(want, have time.Duration) bool {
	return ratioOf(want, have) > cadenceLockRatio
}

// worthLocking reports whether a measured interval should replace the assumed
// one. A steady cadence is trusted at the ordinary tolerance; a jittery line has
// to disagree by a wide margin before the capture is restarted on it.
func (c *cadence) worthLocking(interval time.Duration) bool {
	if interval <= 0 || !c.locked() {
		return false
	}
	difference := ratioOf(c.median(), interval)
	return difference > cadenceLockRatio && (c.steady() || difference > 0.05)
}
