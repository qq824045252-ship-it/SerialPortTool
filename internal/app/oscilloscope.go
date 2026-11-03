package app

import (
	"errors"
	"math"
	"time"
)

// OscilloscopeSample is one measured value at the caller-supplied time.
type OscilloscopeSample struct {
	Time  time.Time
	Value float64
}
type TriggerEdge uint8

const (
	RisingEdge TriggerEdge = iota
	FallingEdge
)

// ScopeFrame contains simultaneous values indexed by channel. Values is copied
// on input and output; channel positions never change during a capture.
type ScopeFrame struct {
	Time   time.Time
	Values []float64
}

// ScopeMeasurements describes the finite samples of one channel.
type ScopeMeasurements struct {
	Count                           int
	Min, Max, Mean, RMS, PeakToPeak float64
	FrequencyHz                     float64
	FrequencyAvailable              bool
}

// Oscilloscope is a bounded, arrival-ordered capture. Callers must serialize access.
type Oscilloscope struct {
	frames                                             []ScopeFrame
	start, count, channels                             int
	armed, triggered, paused, crossing                 bool
	edge                                               TriggerEdge
	level, previous                                    float64
	hasPrevious                                        bool
	triggerChannel, pre, post, remaining, triggerIndex int
	interval                                           time.Duration
	epoch                                              time.Time
	next                                               uint64
}

func NewOscilloscope(capacity int) (*Oscilloscope, error) {
	return NewMultiChannelOscilloscope(capacity, 1)
}

// NewMultiChannelOscilloscope fixes both capacity and channel count for its lifetime.
func NewMultiChannelOscilloscope(capacity, channels int) (*Oscilloscope, error) {
	if capacity <= 0 || channels <= 0 {
		return nil, errors.New("capacity and channel count must be positive")
	}
	return &Oscilloscope{frames: make([]ScopeFrame, capacity), channels: channels, triggerIndex: -1}, nil
}

// SetTiming selects reception timestamps when interval is zero, or a fixed
// interval starting at epoch. Changing timing clears the current capture.
// In fixed mode one accepted frame advances the clock, including before trigger.
func (o *Oscilloscope) SetTiming(epoch time.Time, interval time.Duration) error {
	if interval < 0 || (interval > 0 && epoch.IsZero()) {
		return errors.New("invalid sampling timing")
	}
	o.Clear()
	o.epoch, o.interval = epoch, interval
	return nil
}

// ArmSingle preserves the legacy immediate-freeze behavior on channel zero.
func (o *Oscilloscope) ArmSingle(edge TriggerEdge, level float64) error {
	return o.ArmCapture(0, edge, level, len(o.frames)-1, 0)
}

// ArmCapture retains up to pre frames before the crossing, the crossing frame,
// and exactly post frames afterward. A crossing can occur before pre frames exist.
func (o *Oscilloscope) ArmCapture(channel int, edge TriggerEdge, level float64, pre, post int) error {
	if channel < 0 || channel >= o.channels || (edge != RisingEdge && edge != FallingEdge) || math.IsNaN(level) || math.IsInf(level, 0) || pre < 0 || post < 0 || pre >= len(o.frames) || post > len(o.frames)-1-pre {
		return errors.New("invalid trigger configuration")
	}
	o.Clear()
	o.triggerChannel, o.edge, o.level, o.pre, o.post, o.armed = channel, edge, level, pre, post, true
	return nil
}

// Add is the legacy single-channel input. Multi-channel captures use AddFrame.
func (o *Oscilloscope) Add(sample OscilloscopeSample) bool {
	return o.AddFrame(ScopeFrame{Time: sample.Time, Values: []float64{sample.Value}})
}

// AddFrame accepts one complete frame. NaN denotes a missing channel value;
// infinities are rejected. In reception mode its timestamp is kept exactly as
// supplied, including zero, equal, and out-of-order timestamps.
func (o *Oscilloscope) AddFrame(frame ScopeFrame) bool {
	if o.paused || o.triggered || len(frame.Values) != o.channels {
		return false
	}
	for _, v := range frame.Values {
		if math.IsInf(v, 0) {
			return false
		}
	}
	if o.interval > 0 {
		// Reject timestamps that cannot be represented as a duration.
		if o.next > uint64(math.MaxInt64/int64(o.interval)) {
			return false
		}
		frame.Time = o.epoch.Add(time.Duration(o.next) * o.interval)
	}
	o.next++
	frame.Values = append([]float64(nil), frame.Values...)
	value := frame.Values[o.triggerChannel]
	crossed := o.armed && !o.crossing && o.hasPrevious && ((o.edge == RisingEdge && o.previous < o.level && value >= o.level) || (o.edge == FallingEdge && o.previous > o.level && value <= o.level))
	if o.armed && !o.crossing {
		for o.count > o.pre {
			o.start = (o.start + 1) % len(o.frames)
			o.count--
		}
	}
	if o.count < len(o.frames) {
		o.frames[(o.start+o.count)%len(o.frames)] = frame
		o.count++
	} else {
		o.frames[o.start] = frame
		o.start = (o.start + 1) % len(o.frames)
	}
	if crossed {
		o.crossing, o.triggerIndex, o.remaining = true, o.count-1, o.post
		if o.remaining == 0 {
			o.armed, o.triggered = false, true
		}
	} else if o.crossing && o.armed {
		o.remaining--
		if o.remaining == 0 {
			o.armed, o.triggered = false, true
		}
	}
	o.previous, o.hasPrevious = value, !math.IsNaN(value)
	return true
}

// Frames returns a deep copy ordered by arrival.
func (o *Oscilloscope) Frames() []ScopeFrame {
	result := make([]ScopeFrame, o.count)
	for i := range result {
		f := o.frames[(o.start+i)%len(o.frames)]
		result[i] = ScopeFrame{Time: f.Time, Values: append([]float64(nil), f.Values...)}
	}
	return result
}

// LastFrame copies the most recent frame into dst, reusing dst.Values when
// possible. It returns false for an empty capture. The result never aliases the
// capture; callers can retain and reuse it across UI updates.
func (o *Oscilloscope) LastFrame(dst *ScopeFrame) bool {
	if dst == nil || o.count == 0 {
		return false
	}
	f := o.frames[(o.start+o.count-1)%len(o.frames)]
	dst.Time = f.Time
	dst.Values = append(dst.Values[:0], f.Values...)
	return true
}

// Samples returns channel zero for compatibility with the original API.
func (o *Oscilloscope) Samples() []OscilloscopeSample {
	result := make([]OscilloscopeSample, o.count)
	for i := range result {
		f := o.frames[(o.start+i)%len(o.frames)]
		result[i] = OscilloscopeSample{Time: f.Time, Value: f.Values[0]}
	}
	return result
}

// Measurements returns statistics for finite values in a channel. It returns
// false for an invalid channel or a channel with no finite values.
func (o *Oscilloscope) Measurements(channel int) (ScopeMeasurements, bool) {
	var m ScopeMeasurements
	if channel < 0 || channel >= o.channels || o.count == 0 {
		return m, false
	}
	// Count first so missing values do not affect the denominators.
	for i := 0; i < o.count; i++ {
		if !math.IsNaN(o.frames[(o.start+i)%len(o.frames)].Values[channel]) {
			m.Count++
		}
	}
	if m.Count == 0 {
		return m, false
	}
	first := true
	for i := 0; i < o.count; i++ {
		v := o.frames[(o.start+i)%len(o.frames)].Values[channel]
		if math.IsNaN(v) {
			continue
		}
		if first || v < m.Min {
			m.Min = v
		}
		if first || v > m.Max {
			m.Max = v
		}
		first = false
		m.Mean += v / float64(m.Count)
		m.RMS = math.Hypot(m.RMS, v/math.Sqrt(float64(m.Count)))
	}
	m.PeakToPeak = m.Max - m.Min
	m.FrequencyHz, m.FrequencyAvailable = o.Frequency(channel)
	return m, true
}

// Frequency estimates cycles per second using rising midpoint crossings qualified
// by a 20% peak-to-peak hysteresis band. It requires three consistent complete
// periods, strictly increasing nonzero timestamps, and no missing values.
// Irregular periods (including typical broadband noise) are unavailable.
func (o *Oscilloscope) Frequency(channel int) (float64, bool) {
	if channel < 0 || channel >= o.channels || o.count < 8 {
		return 0, false
	}
	min, max := math.Inf(1), math.Inf(-1)
	var previousTime time.Time
	for i := 0; i < o.count; i++ {
		f := o.frames[(o.start+i)%len(o.frames)]
		v := f.Values[channel]
		if math.IsNaN(v) || math.IsInf(v, 0) || f.Time.IsZero() || (i > 0 && !f.Time.After(previousTime)) {
			return 0, false
		}
		if i > 0 && !o.frames[o.start].Time.Add(f.Time.Sub(o.frames[o.start].Time)).Equal(f.Time) {
			return 0, false
		}
		previousTime = f.Time
		min, max = math.Min(min, v), math.Max(max, v)
	}
	span := max - min
	if span <= 0 || math.IsInf(span, 0) {
		return 0, false
	}
	mid := min + span/2
	low, high := mid-span*0.1, mid+span*0.1
	var previousValue, crossing, lastCrossing, sum, minPeriod, maxPeriod float64
	var periods int
	armed, pending := false, false
	base := o.frames[o.start].Time
	for i := 0; i < o.count; i++ {
		f := o.frames[(o.start+i)%len(o.frames)]
		v := f.Values[channel]
		t := f.Time.Sub(base).Seconds()
		if i > 0 && armed && previousValue < mid && v >= mid {
			prev := o.frames[(o.start+i-1)%len(o.frames)]
			pt := prev.Time.Sub(base).Seconds()
			crossing = pt + (t-pt)*(mid-previousValue)/(v-previousValue)
			pending = true
		}
		if v <= low {
			armed, pending = true, false
		}
		if armed && pending && v >= high {
			if lastCrossing > 0 {
				period := crossing - lastCrossing
				if period <= 0 || math.IsNaN(period) || math.IsInf(period, 0) {
					return 0, false
				}
				if periods == 0 || period < minPeriod {
					minPeriod = period
				}
				if period > maxPeriod {
					maxPeriod = period
				}
				sum += period
				periods++
			}
			lastCrossing = crossing
			armed, pending = false, false
		}
		previousValue = v
	}
	if periods < 3 || maxPeriod > minPeriod*1.2 || sum <= 0 || math.IsInf(sum, 0) {
		return 0, false
	}
	frequency := float64(periods) / sum
	if math.IsNaN(frequency) || math.IsInf(frequency, 0) || frequency <= 0 {
		return 0, false
	}
	return frequency, true
}

// TriggerIndex identifies the crossing in Frames, or -1 before a crossing.
func (o *Oscilloscope) TriggerIndex() int { return o.triggerIndex }
func (o *Oscilloscope) Triggered() bool   { return o.triggered }
func (o *Oscilloscope) Armed() bool       { return o.armed }
func (o *Oscilloscope) Paused() bool      { return o.paused }

// SetPaused suspends acceptance without changing capture or timing state.
func (o *Oscilloscope) SetPaused(paused bool) { o.paused = paused }

// Clear discards samples, disarms, unpauses, and restarts the fixed-rate clock.
func (o *Oscilloscope) Clear() {
	for i := range o.frames {
		o.frames[i] = ScopeFrame{}
	}
	o.start, o.count, o.next = 0, 0, 0
	o.armed, o.triggered, o.paused, o.crossing, o.hasPrevious = false, false, false, false, false
	o.triggerIndex, o.remaining = -1, 0
}
