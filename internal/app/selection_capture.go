package app

import "time"

// selectionCaptureCapacity bounds the samples retained for 选区 analysis. At the
// slowest spectrum rates this covers hours; at the fastest it covers the last
// few seconds, which is what a selected FFT frame needs.
const selectionCaptureCapacity = 15001

// selectionCaptureFrame is one retained sample. The spectrum analyzes a single
// channel at a time, so the frame stores that channel's value on the same
// uniform grid the analyzer runs on.
type selectionCaptureFrame struct {
	Time  time.Time
	Value float64
}

// selectionCapture is a bounded ring of the most recent spectrum samples. The
// 选区 start/end indexes refer to this ring, and its timestamps are the
// analyzer's grid times, so a selected range is uniformly spaced by
// construction. It is UI-thread owned and holds no lock.
type selectionCapture struct {
	frames       []selectionCaptureFrame
	start, count int
}

func newSelectionCapture(capacity int) *selectionCapture {
	if capacity <= 0 {
		capacity = selectionCaptureCapacity
	}
	return &selectionCapture{frames: make([]selectionCaptureFrame, capacity)}
}

// Push appends one sample. A zero or earlier timestamp is rejected: samples
// keep arrival order even when two lines share one read's timestamp.
func (c *selectionCapture) Push(at time.Time, value float64) bool {
	if at.IsZero() {
		return false
	}
	if c.count > 0 && at.Before(c.frames[(c.start+c.count-1)%len(c.frames)].Time) {
		return false
	}
	c.frames[(c.start+c.count)%len(c.frames)] = selectionCaptureFrame{Time: at, Value: value}
	if c.count < len(c.frames) {
		c.count++
	} else {
		c.start = (c.start + 1) % len(c.frames)
	}
	return true
}

// Count returns the number of retained samples.
func (c *selectionCapture) Count() int { return c.count }

// At returns the i-th retained sample in arrival order.
func (c *selectionCapture) At(i int) (selectionCaptureFrame, bool) {
	if i < 0 || i >= c.count {
		return selectionCaptureFrame{}, false
	}
	return c.frames[(c.start+i)%len(c.frames)], true
}

// Last returns the most recent retained sample.
func (c *selectionCapture) Last() (selectionCaptureFrame, bool) {
	return c.At(c.count - 1)
}

// Frames copies the retained samples in arrival order.
func (c *selectionCapture) Frames() []selectionCaptureFrame {
	frames := make([]selectionCaptureFrame, c.count)
	for i := range frames {
		frames[i], _ = c.At(i)
	}
	return frames
}

// Clear drops every retained sample.
func (c *selectionCapture) Clear() { c.start, c.count = 0, 0 }
