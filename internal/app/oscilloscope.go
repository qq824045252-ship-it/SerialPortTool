package app

import (
	"errors"
	"math"
	"time"
)

const scopeFrameCapacity = 15001

// OscilloscopeSample is one measured value at the caller-supplied time.
type OscilloscopeSample struct {
	Time  time.Time
	Value float64
}
type TriggerEdge uint8

type TriggerMode uint8

const (
	TriggerSingle TriggerMode = iota
	TriggerNormal
	TriggerAuto
)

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
	Count                                  int
	Min, Max, Mean, RMS, PeakToPeak        float64
	FrequencyHz, DutyCyclePercent          float64
	FrequencyAvailable, DutyCycleAvailable bool
}

// Oscilloscope is a bounded, arrival-ordered capture. Callers must serialize access.
type Oscilloscope struct {
	frames                                             []ScopeFrame
	start, count, channels                             int
	armed, triggered, paused, crossing                 bool
	edge                                               TriggerEdge
	level, previous, hysteresis                        float64
	hasPrevious, qualified                             bool
	triggerChannel, pre, post, remaining, triggerIndex int
	interval                                           time.Duration
	epoch                                              time.Time
	next                                               uint64
	lastArrival                                        time.Time
	virtualTiming                                      bool
	mode                                               TriggerMode
	waitFrames                                         int
	captureReady, autoRefresh                          bool
	displayed                                          *Oscilloscope
	pulse                                              *PulseWidthDetector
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
// In fixed mode one accepted frame advances the clock, including before trigger,
// unless the frame's own arrival time proves that samples were missed: a real
// gap starts a new segment at the arrival time instead of being tiled over.
func (o *Oscilloscope) SetTiming(epoch time.Time, interval time.Duration) error {
	if interval < 0 {
		return errors.New("invalid sampling timing")
	}
	o.Clear()
	o.epoch, o.interval, o.virtualTiming = epoch, interval, false
	return nil
}

// Interval returns the fixed-rate grid step, or zero for reception timestamps.
func (o *Oscilloscope) Interval() time.Duration { return o.interval }

// RescaleSampleInterval moves the fixed-rate grid to a measured interval. Frames
// already captured were stamped with the old step, so the capture restarts on the
// new time base (trigger arming is preserved) rather than mixing two grids in one
// measurement window. It reports whether the grid changed.
func (o *Oscilloscope) RescaleSampleInterval(interval time.Duration) bool {
	if interval <= 0 || o.interval <= 0 || o.interval == interval {
		return false
	}
	armed, mode, pulse := o.armed, o.mode, o.pulse
	o.Clear()
	o.interval = interval
	o.armed, o.mode, o.pulse = armed, mode, pulse
	return true
}

// ArmSingle preserves the legacy immediate-freeze behavior on channel zero.
func (o *Oscilloscope) ArmSingle(edge TriggerEdge, level float64) error {
	return o.ArmCapture(0, edge, level, len(o.frames)-1, 0)
}

// ArmCapture retains up to pre frames before the crossing, the crossing frame,
// and exactly post frames afterward. A crossing can occur before pre frames exist.
func (o *Oscilloscope) ArmCapture(channel int, edge TriggerEdge, level float64, pre, post int) error {
	return o.ArmCaptureHysteresis(channel, edge, level, 0, pre, post)
}

// ArmCaptureHysteresis qualifies a rising edge at or below level-hysteresis,
// or a falling edge at or above level+hysteresis, then triggers at level.
// A missing trigger-channel value resets qualification. Zero preserves the
// adjacent-sample crossing behavior of ArmCapture.
func (o *Oscilloscope) ArmCaptureHysteresis(channel int, edge TriggerEdge, level, hysteresis float64, pre, post int) error {
	return o.ArmMode(TriggerSingle, channel, edge, level, hysteresis, pre, post)
}

// ArmMode starts a new capture. Normal rearms after each complete edge capture;
// Auto additionally publishes a rolling capture every pre+post+1 frames while
// waiting for an edge. Single freezes until explicitly cleared or rearmed.
func (o *Oscilloscope) ArmMode(mode TriggerMode, channel int, edge TriggerEdge, level, hysteresis float64, pre, post int) error {
	if mode > TriggerAuto || channel < 0 || channel >= o.channels || (edge != RisingEdge && edge != FallingEdge) || math.IsNaN(level) || math.IsInf(level, 0) || math.IsNaN(hysteresis) || math.IsInf(hysteresis, 0) || hysteresis < 0 || math.IsInf(level-hysteresis, 0) || math.IsInf(level+hysteresis, 0) || pre < 0 || post < 0 || pre >= len(o.frames) || post > len(o.frames)-1-pre {
		return errors.New("invalid trigger configuration")
	}
	// Keep an explicitly selected epoch when arming an empty capture.
	epoch, empty := o.epoch, o.next == 0
	o.Clear()
	o.pulse = nil
	if empty {
		o.epoch = epoch
	}
	o.triggerChannel, o.edge, o.level, o.hysteresis, o.pre, o.post, o.armed = channel, edge, level, hysteresis, pre, post, true
	o.mode = mode
	return nil
}

// ArmPulseMode captures the closing edge of a pulse within the inclusive bounds.
func (o *Oscilloscope) ArmPulseMode(mode TriggerMode, channel int, config PulseWidthConfig, pre, post int) error {
	detector, err := NewPulseWidthDetector(config)
	if err != nil {
		return err
	}
	if err := o.ArmMode(mode, channel, config.Edge, config.Level, config.Hysteresis, pre, post); err != nil {
		return err
	}
	o.pulse = detector
	return nil
}

// ResetContinuity discards unfinished pulse state after a known acquisition gap.
func (o *Oscilloscope) ResetContinuity() {
	if o.pulse != nil {
		o.pulse.Reset()
	}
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
			o.ResetContinuity()
			return false
		}
	}
	arrival := frame.Time
	if o.interval > 0 {
		// Reject timestamps that cannot be represented as a duration.
		if o.next > uint64(math.MaxInt64/int64(o.interval)) {
			return false
		}
		// The first frame of a capture anchors the grid at its real arrival: an
		// epoch chosen when the port opened describes no sample that exists.
		if o.next == 0 && !arrival.IsZero() {
			o.epoch = arrival
		}
		frame.Time = o.epoch.Add(time.Duration(o.next) * o.interval)
		// The caller's timestamp is the real arrival. A frame that arrives more
		// than one and a half grid steps after the grid predicted it means
		// samples were missed: start a new segment at the arrival instead of
		// tiling the gap with invented samples. An earlier arrival is a grid
		// step that is too coarse, which RescaleSampleInterval corrects from the
		// measured cadence; it must not discard the grid. A zero arrival carries
		// no timing information, so the grid is left alone.
		if !arrival.IsZero() {
			if lag := arrival.Sub(frame.Time); !o.lastArrival.IsZero() && lag > 3*o.interval/2 {
				o.epoch, o.next = arrival, 0
				frame.Time = arrival
			}
			o.lastArrival = arrival
		}
	}
	if o.captureReady {
		o.captureReady = false
		o.triggerIndex = -1
		o.crossing = false
	}
	o.autoRefresh = false
	o.next++
	frame.Values = append([]float64(nil), frame.Values...)
	value := frame.Values[o.triggerChannel]
	crossed := false
	pulseMatch := false
	if o.armed && o.pulse != nil {
		pulseMatch, _ = o.pulse.Add(frame.Time, value)
	}
	if o.armed && !o.crossing && o.pulse != nil {
		crossed = pulseMatch
	} else if o.armed && !o.crossing {
		if o.hysteresis == 0 {
			crossed = o.hasPrevious && ((o.edge == RisingEdge && o.previous < o.level && value >= o.level) || (o.edge == FallingEdge && o.previous > o.level && value <= o.level))
		} else if math.IsNaN(value) {
			o.qualified = false
		} else if o.qualified && ((o.edge == RisingEdge && value >= o.level) || (o.edge == FallingEdge && value <= o.level)) {
			crossed = true
		} else if (o.edge == RisingEdge && value <= o.level-o.hysteresis) || (o.edge == FallingEdge && value >= o.level+o.hysteresis) {
			o.qualified = true
		}
	}
	if o.armed && !o.crossing && o.mode != TriggerAuto {
		for o.count > o.pre {
			o.start = (o.start + 1) % len(o.frames)
			o.count--
		}
	}
	if o.armed && !o.crossing && o.mode == TriggerAuto {
		for o.count > o.pre+o.post {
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
		o.qualified = false
		// Auto retains a larger rolling window while waiting; trim it to pre.
		for o.count > o.pre+1 {
			o.start = (o.start + 1) % len(o.frames)
			o.count--
		}
		o.waitFrames = 0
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
	if o.triggered && o.mode != TriggerSingle {
		o.triggered, o.armed, o.captureReady = false, true, true
	}
	if o.armed && !o.crossing && o.mode == TriggerAuto {
		o.waitFrames++
		if o.waitFrames >= o.pre+o.post+1 {
			o.waitFrames, o.autoRefresh = 0, true
		}
	}
	if o.crossing && !crossed && o.hysteresis > 0 {
		if math.IsNaN(value) {
			o.qualified = false
		} else if o.qualified && ((o.edge == RisingEdge && value >= o.level) || (o.edge == FallingEdge && value <= o.level)) {
			o.qualified = false
		} else if (o.edge == RisingEdge && value <= o.level-o.hysteresis) || (o.edge == FallingEdge && value >= o.level+o.hysteresis) {
			o.qualified = true
		}
	}
	if o.captureReady || o.autoRefresh {
		frames := o.Frames()
		o.displayed = &Oscilloscope{frames: frames, count: len(frames), channels: o.channels}
	}
	o.previous, o.hasPrevious = value, !math.IsNaN(value)
	return true
}

// DisplayFrames returns the last published continuous capture, or the current
// capture in single and free-running modes.
func (o *Oscilloscope) DisplayFrames() []ScopeFrame {
	if o.armed && o.mode != TriggerSingle {
		if o.displayed == nil {
			return nil
		}
		return o.displayed.Frames()
	}
	return o.Frames()
}

// DisplayMeasurements measures the same capture shown by the continuous plot.
func (o *Oscilloscope) DisplayMeasurements(channel int) (ScopeMeasurements, bool) {
	if o.armed && o.mode != TriggerSingle {
		if o.displayed == nil {
			return ScopeMeasurements{}, false
		}
		return o.displayed.Measurements(channel)
	}
	return o.Measurements(channel)
}

// DisplayWindowMeasurements measures only frames inside the plotted time window.
func (o *Oscilloscope) DisplayWindowMeasurements(channel int, window time.Duration) (ScopeMeasurements, bool) {
	if o.armed && o.mode != TriggerSingle {
		if o.displayed == nil {
			return ScopeMeasurements{}, false
		}
		o = o.displayed
	}
	view := *o
	if view.count > 0 {
		end := view.frames[(view.start+view.count-1)%len(view.frames)].Time
		start := end.Add(-window)
		for view.count > 0 && view.frames[view.start].Time.Before(start) {
			view.start = (view.start + 1) % len(view.frames)
			view.count--
		}
	}
	return view.Measurements(channel)
}

// Frames returns a deep copy ordered by arrival.
func (o *Oscilloscope) Frames() []ScopeFrame {
	result := make([]ScopeFrame, o.count)
	values := make([]float64, o.count*o.channels)
	for i := range result {
		f := o.frames[(o.start+i)%len(o.frames)]
		start := i * o.channels
		frameValues := values[start : start+o.channels : start+o.channels]
		copy(frameValues, f.Values)
		result[i] = ScopeFrame{Time: f.Time, Values: frameValues}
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
	if m.FrequencyAvailable {
		m.DutyCyclePercent, m.DutyCycleAvailable = o.dutyCycle(channel, m.Min, m.Max)
	}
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

// dutyCycle reports the percentage of time above the midpoint of the observed
// minimum and maximum, averaged over complete rising-to-rising cycles. Crossings
// are linearly interpolated; 10% of the range on either side of the midpoint
// qualifies each edge. Frequency must first validate the timestamps and periods.
// At least three cycles with exactly one qualified falling edge are required.
func (o *Oscilloscope) dutyCycle(channel int, min, max float64) (float64, bool) {
	span := max - min
	mid := min + span/2
	low, high := mid-span*0.1, mid+span*0.1
	base := o.frames[o.start].Time
	var prev, pendingTime, rise, fall, totalHigh, totalPeriod float64
	var cycles int
	state := 0 // 0: seek low, 1: seek rising edge, 2: seek high, 3: seek falling edge, 4: seek low
	haveRise, haveFall := false, false
	for i := 0; i < o.count; i++ {
		f := o.frames[(o.start+i)%len(o.frames)]
		v := f.Values[channel]
		t := f.Time.Sub(base).Seconds()
		if i > 0 && (((state == 1 || state == 2) && prev < mid && v >= mid) || ((state == 3 || state == 4) && prev > mid && v <= mid)) {
			pt := o.frames[(o.start+i-1)%len(o.frames)].Time.Sub(base).Seconds()
			pendingTime = pt + (t-pt)*(mid-prev)/(v-prev)
			if state == 1 || state == 2 {
				state = 2
			} else {
				state = 4
			}
		}
		switch state {
		case 0:
			if v <= low {
				state = 1
			}
		case 2:
			if v <= low {
				state = 1
			} else if v >= high {
				if haveRise {
					period := pendingTime - rise
					if !haveFall || fall <= rise || fall >= pendingTime || period <= 0 {
						return 0, false
					}
					totalHigh += fall - rise
					totalPeriod += period
					cycles++
				}
				rise, haveRise, haveFall, state = pendingTime, true, false, 3
			}
		case 4:
			if v >= high {
				state = 3
			} else if v <= low {
				fall, haveFall, state = pendingTime, true, 1
			}
		}
		prev = v
	}
	if cycles < 3 || totalPeriod <= 0 {
		return 0, false
	}
	return 100 * totalHigh / totalPeriod, true
}

// TriggerIndex identifies the crossing in Frames, or -1 before a crossing.
func (o *Oscilloscope) TriggerIndex() int { return o.triggerIndex }
func (o *Oscilloscope) Triggered() bool   { return o.triggered }
func (o *Oscilloscope) Armed() bool       { return o.armed }
func (o *Oscilloscope) Paused() bool      { return o.paused }

// SetPaused suspends acceptance without changing capture or timing state.
func (o *Oscilloscope) SetPaused(paused bool) {
	if o.paused != paused {
		o.ResetContinuity()
	}
	o.paused = paused
}

// Clear discards samples, disarms, unpauses, and restarts the fixed-rate clock.
func (o *Oscilloscope) Clear() {
	o.ResetContinuity()
	for i := range o.frames {
		o.frames[i] = ScopeFrame{}
	}
	o.start, o.count, o.next = 0, 0, 0
	o.lastArrival = time.Time{}
	if o.interval > 0 {
		o.epoch = time.Now()
	}
	o.armed, o.triggered, o.paused, o.crossing, o.hasPrevious, o.qualified = false, false, false, false, false, false
	o.triggerIndex, o.remaining = -1, 0
	o.mode, o.waitFrames, o.captureReady, o.autoRefresh = TriggerSingle, 0, false, false
	o.displayed = nil
}
