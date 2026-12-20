package spectrum

import "time"

// SelectionCaptureCapacity bounds the samples retained for 选区 analysis. At the
// slowest spectrum rates this covers hours; at the fastest it covers the last
// few seconds, which is what a selected FFT frame needs.
const SelectionCaptureCapacity = 15001

// SelectionFrame is one retained sample. The spectrum analyzes a single
// channel at a time, so the frame stores that channel's value on the same
// uniform grid the analyzer runs on.
type SelectionFrame struct {
	Time  time.Time
	Value float64
}

// SelectionCapture is a bounded ring of the most recent spectrum samples. The
// 选区 start/end indexes refer to this ring, and its timestamps are the
// analyzer's grid times, so a selected range is uniformly spaced by
// construction. It is UI-thread owned and holds no lock.
type SelectionCapture struct {
	frames       []SelectionFrame
	start, count int
}

func NewSelectionCapture(capacity int) *SelectionCapture {
	if capacity <= 0 {
		capacity = SelectionCaptureCapacity
	}
	return &SelectionCapture{frames: make([]SelectionFrame, capacity)}
}

// Push appends one sample. A zero or earlier timestamp is rejected: samples
// keep arrival order even when two lines share one read's timestamp.
func (c *SelectionCapture) Push(at time.Time, value float64) bool {
	if at.IsZero() {
		return false
	}
	if c.count > 0 && at.Before(c.frames[(c.start+c.count-1)%len(c.frames)].Time) {
		return false
	}
	c.frames[(c.start+c.count)%len(c.frames)] = SelectionFrame{Time: at, Value: value}
	if c.count < len(c.frames) {
		c.count++
	} else {
		c.start = (c.start + 1) % len(c.frames)
	}
	return true
}

// Count returns the number of retained samples.
func (c *SelectionCapture) Count() int { return c.count }

// At returns the i-th retained sample in arrival order.
func (c *SelectionCapture) At(i int) (SelectionFrame, bool) {
	if i < 0 || i >= c.count {
		return SelectionFrame{}, false
	}
	return c.frames[(c.start+i)%len(c.frames)], true
}

// Last returns the most recent retained sample.
func (c *SelectionCapture) Last() (SelectionFrame, bool) {
	return c.At(c.count - 1)
}

// Frames copies the retained samples in arrival order.
func (c *SelectionCapture) Frames() []SelectionFrame {
	frames := make([]SelectionFrame, c.count)
	for i := range frames {
		frames[i], _ = c.At(i)
	}
	return frames
}

// Clear drops every retained sample.
func (c *SelectionCapture) Clear() { c.start, c.count = 0, 0 }
