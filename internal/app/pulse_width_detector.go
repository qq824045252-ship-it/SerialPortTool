package app

import (
	"errors"
	"math"
	"time"
)

// PulseWidthConfig describes a high (RisingEdge) or low (FallingEdge) pulse.
// Width bounds are inclusive and measured between the timestamps of the first
// samples crossing level on each edge; no interpolation is performed.
type PulseWidthConfig struct {
	Edge               TriggerEdge
	Level, Hysteresis  float64
	MinWidth, MaxWidth time.Duration
}

// PulseWidthDetector observes a single, continuous channel. Serialize access.
// A pulse begins after qualification on the inactive side and ends on the
// opposite level crossing after qualification on the active side.
type PulseWidthDetector struct {
	config                         PulseWidthConfig
	previous                       float64
	lastTime, start                time.Time
	hasPrevious, qualified, active bool
}

func NewPulseWidthDetector(c PulseWidthConfig) (*PulseWidthDetector, error) {
	if (c.Edge != RisingEdge && c.Edge != FallingEdge) || math.IsNaN(c.Level) || math.IsInf(c.Level, 0) || math.IsNaN(c.Hysteresis) || math.IsInf(c.Hysteresis, 0) || c.Hysteresis < 0 || math.IsInf(c.Level-c.Hysteresis, 0) || math.IsInf(c.Level+c.Hysteresis, 0) || c.MinWidth < 0 || c.MaxWidth < c.MinWidth {
		return nil, errors.New("invalid pulse width configuration")
	}
	return &PulseWidthDetector{config: c}, nil
}

// Reset discards all edge and timing state, including any unfinished pulse.
func (d *PulseWidthDetector) Reset() {
	d.previous, d.lastTime, d.start = 0, time.Time{}, time.Time{}
	d.hasPrevious, d.qualified, d.active = false, false, false
}

// Add returns true and the measured width only on the closing sample of a
// matching pulse. Nonfinite values, zero timestamps and non-increasing times
// break continuity; a valid sample after a timestamp break seeds a new segment.
// Call Reset explicitly for a known gap, pause, reconnect, or timing change.
func (d *PulseWidthDetector) Add(t time.Time, value float64) (bool, time.Duration) {
	if t.IsZero() || math.IsNaN(value) || math.IsInf(value, 0) {
		d.Reset()
		return false, 0
	}
	if d.hasPrevious && !t.After(d.lastTime) {
		d.Reset()
	}
	c := d.config
	// Normalize low pulses so both polarities use the same state machine.
	v, prev, level := value, d.previous, c.Level
	if c.Edge == FallingEdge {
		v, prev, level = -v, -prev, -level
	}
	matched, width := false, time.Duration(0)
	if c.Hysteresis == 0 {
		if d.hasPrevious && !d.active && prev < level && v >= level {
			d.active, d.start = true, t
		} else if d.hasPrevious && d.active && ((prev > level && v <= level) || (prev == level && v < level)) {
			width = t.Sub(d.start)
			matched = width >= c.MinWidth && width <= c.MaxWidth
			d.active = false
		}
	} else if !d.active {
		if d.qualified && v >= level {
			d.active, d.qualified, d.start = true, v >= level+c.Hysteresis, t
		} else if v <= level-c.Hysteresis {
			d.qualified = true
		}
	} else {
		if !d.qualified && v < level {
			// The opening crossing never reached the active qualification band.
			// Discard it so a later crossing starts a fresh pulse.
			d.active, d.qualified = false, v <= level-c.Hysteresis
		} else if d.qualified && v <= level {
			width = t.Sub(d.start)
			matched = width >= c.MinWidth && width <= c.MaxWidth
			d.active, d.qualified = false, v <= level-c.Hysteresis
		} else if v >= level+c.Hysteresis {
			d.qualified = true
		}
	}
	d.previous, d.lastTime, d.hasPrevious = value, t, true
	if !matched {
		return false, 0
	}
	return true, width
}
