package app

import (
	"math"
	"testing"
	"time"
)

func TestOscilloscopeMultiChannelCapture(t *testing.T) {
	o, err := NewMultiChannelOscilloscope(5, 2)
	if err != nil {
		t.Fatal(err)
	}
	epoch := time.Unix(10, 0)
	if err := o.SetTiming(epoch, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := o.ArmCapture(1, RisingEdge, 0, 2, 2); err != nil {
		t.Fatal(err)
	}
	for i, v := range []float64{-3, -2, -1, 1, 2, 3} {
		values := []float64{float64(i), v}
		if !o.AddFrame(ScopeFrame{Values: values}) {
			t.Fatalf("frame %d rejected", i)
		}
		values[0] = 999
		if o.Triggered() != (i == 5) {
			t.Fatalf("completion at frame %d", i)
		}
	}
	frames := o.Frames()
	if len(frames) != 5 || o.TriggerIndex() != 2 || frames[0].Values[0] != 1 || !frames[0].Time.Equal(epoch.Add(time.Millisecond)) || !frames[4].Time.Equal(epoch.Add(5*time.Millisecond)) {
		t.Fatalf("capture: %+v, trigger %d", frames, o.TriggerIndex())
	}
	frames[0].Values[0] = 100
	if o.Frames()[0].Values[0] != 1 || o.AddFrame(ScopeFrame{Values: []float64{1, 1}}) {
		t.Fatal("snapshot alias or capture not frozen")
	}
	m, ok := o.Measurements(0)
	if !ok || m.Count != 5 || m.Min != 1 || m.Max != 5 || m.Mean != 3 || m.PeakToPeak != 4 || math.Abs(m.RMS-math.Sqrt(11)) > 1e-12 {
		t.Fatalf("measurements: %+v", m)
	}
}

func TestOscilloscopePauseAndEarlyTrigger(t *testing.T) {
	o, _ := NewMultiChannelOscilloscope(4, 2)
	if err := o.ArmCapture(1, FallingEdge, 0, 2, 1); err != nil {
		t.Fatal(err)
	}
	o.AddFrame(ScopeFrame{Values: []float64{1, 1}})
	o.SetPaused(true)
	if o.AddFrame(ScopeFrame{Values: []float64{2, -1}}) || !o.Paused() {
		t.Fatal("pause failed")
	}
	o.SetPaused(false)
	if o.AddFrame(ScopeFrame{Values: []float64{2}}) {
		t.Fatal("partial frame accepted")
	}
	o.AddFrame(ScopeFrame{Values: []float64{2, -1}})
	if o.TriggerIndex() != 1 || !o.Armed() || o.Triggered() {
		t.Fatal("early crossing state")
	}
	o.AddFrame(ScopeFrame{Values: []float64{3, -2}})
	if !o.Triggered() || len(o.Frames()) != 3 {
		t.Fatal("post-trigger capture failed")
	}
	o.Clear()
	if o.Paused() || o.Triggered() || o.TriggerIndex() != -1 || len(o.Frames()) != 0 {
		t.Fatal("clear failed")
	}
}

func TestOscilloscopeBoundedSnapshot(t *testing.T) {
	if _, err := NewOscilloscope(0); err == nil {
		t.Fatal("zero capacity accepted")
	}
	o, err := NewOscilloscope(2)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Unix(100, 123)
	for i := 0; i < 3; i++ {
		if !o.Add(OscilloscopeSample{Time: base.Add(time.Duration(i) * time.Second), Value: float64(i)}) {
			t.Fatal("sample rejected")
		}
	}
	got := o.Samples()
	if len(got) != 2 || got[0].Value != 1 || got[1].Value != 2 || !got[0].Time.Equal(base.Add(time.Second)) || !got[1].Time.Equal(base.Add(2*time.Second)) {
		t.Fatalf("unexpected snapshot: %+v", got)
	}
	got[0].Value = 99
	if o.Samples()[0].Value != 1 {
		t.Fatal("snapshot aliases capture")
	}
}

func TestOscilloscopeSingleEdges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		edge   TriggerEdge
		values []float64
	}{
		{"rising", RisingEdge, []float64{1, 0, -1, 0}},
		{"falling", FallingEdge, []float64{-1, 0, 1, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, _ := NewOscilloscope(3)
			if err := o.ArmSingle(tc.edge, 0); err != nil {
				t.Fatal(err)
			}
			for i, value := range tc.values {
				if !o.Add(OscilloscopeSample{Value: value}) {
					t.Fatal("sample rejected")
				}
				if o.Triggered() != (i == len(tc.values)-1) {
					t.Fatalf("triggered at sample %d", i)
				}
			}
			if o.Armed() || o.Add(OscilloscopeSample{Value: 42}) {
				t.Fatal("triggered capture did not freeze")
			}
			if got := o.Samples(); len(got) != 3 || got[2].Value != 0 {
				t.Fatalf("crossing missing: %+v", got)
			}
			if err := o.ArmSingle(tc.edge, 0); err != nil {
				t.Fatal(err)
			}
			if !o.Armed() || o.Triggered() || len(o.Samples()) != 0 {
				t.Fatal("rearm did not reset capture")
			}
			o.Clear()
			if o.Armed() || o.Triggered() || !o.Add(OscilloscopeSample{Value: 1}) {
				t.Fatal("clear did not resume capture")
			}
		})
	}
}

func TestOscilloscopeMissingValues(t *testing.T) {
	for _, tc := range []struct {
		name          string
		edge          TriggerEdge
		before, after float64
	}{
		{"rising", RisingEdge, -1, 1},
		{"falling", FallingEdge, 1, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, _ := NewMultiChannelOscilloscope(6, 2)
			if err := o.ArmCapture(0, tc.edge, 0, 3, 1); err != nil {
				t.Fatal(err)
			}
			for _, v := range []float64{tc.before, math.NaN(), tc.after} {
				if !o.AddFrame(ScopeFrame{Values: []float64{v, math.NaN()}}) {
					t.Fatal("missing value rejected")
				}
			}
			if o.TriggerIndex() != -1 {
				t.Fatal("trigger crossed a gap")
			}
			o.AddFrame(ScopeFrame{Values: []float64{tc.before, math.NaN()}})
			o.AddFrame(ScopeFrame{Values: []float64{tc.after, math.NaN()}})
			if o.TriggerIndex() != 3 {
				t.Fatalf("trigger index %d", o.TriggerIndex())
			}
			o.AddFrame(ScopeFrame{Values: []float64{math.NaN(), math.NaN()}})
			if !o.Triggered() {
				t.Fatal("missing post-trigger frame did not complete capture")
			}
			m, ok := o.Measurements(0)
			if !ok || m.Count != 3 || m.Min != -1 || m.Max != 1 || math.Abs(m.RMS-1) > 1e-12 {
				t.Fatalf("measurements: %+v, %v", m, ok)
			}
			if _, ok := o.Measurements(1); ok {
				t.Fatal("all-missing channel has measurements")
			}
		})
	}
}

func TestOscilloscopeTriggerHysteresis(t *testing.T) {
	for _, tc := range []struct {
		name string
		edge TriggerEdge
		sign float64
	}{{"rising", RisingEdge, 1}, {"falling", FallingEdge, -1}} {
		t.Run(tc.name, func(t *testing.T) {
			o, _ := NewOscilloscope(8)
			if err := o.ArmCaptureHysteresis(0, tc.edge, 0, 1, 3, 1); err != nil {
				t.Fatal(err)
			}
			// Threshold noise cannot qualify; a gap cancels prior qualification.
			for _, v := range []float64{-.5, .2, -1, math.NaN(), .2, -.9, .2, -1, -.2} {
				o.Add(OscilloscopeSample{Value: v * tc.sign})
				if o.TriggerIndex() != -1 {
					t.Fatal("triggered before qualified crossing")
				}
			}
			o.Add(OscilloscopeSample{Value: 0})
			if o.TriggerIndex() != 3 || o.Triggered() {
				t.Fatal("crossing or post-trigger state incorrect")
			}
			o.Add(OscilloscopeSample{Value: 1})
			if !o.Triggered() || len(o.Frames()) != 5 {
				t.Fatal("capture did not complete")
			}
		})
	}
	o, _ := NewOscilloscope(4)
	for _, h := range []float64{-1, math.NaN(), math.Inf(1)} {
		if o.ArmCaptureHysteresis(0, RisingEdge, 0, h, 1, 0) == nil {
			t.Fatalf("accepted hysteresis %v", h)
		}
	}
	if o.ArmCaptureHysteresis(0, RisingEdge, math.MaxFloat64, math.MaxFloat64, 1, 0) == nil {
		t.Fatal("accepted overflowing threshold")
	}
}

func TestOscilloscopeLastFrame(t *testing.T) {
	o, _ := NewMultiChannelOscilloscope(2, 2)
	var dst ScopeFrame
	if o.LastFrame(&dst) || o.LastFrame(nil) {
		t.Fatal("empty capture has last frame")
	}
	for i := 0; i < 3; i++ {
		if !o.AddFrame(ScopeFrame{Time: time.Unix(int64(i), 0), Values: []float64{float64(i), math.NaN()}}) {
			t.Fatal("frame rejected")
		}
	}
	if !o.LastFrame(&dst) || dst.Values[0] != 2 || !math.IsNaN(dst.Values[1]) || !dst.Time.Equal(time.Unix(2, 0)) {
		t.Fatalf("last frame: %+v", dst)
	}
	ptr := &dst.Values[0]
	dst.Values[0] = 99
	if !o.LastFrame(&dst) || dst.Values[0] != 2 || ptr != &dst.Values[0] {
		t.Fatal("last frame aliases capture or fails to reuse buffer")
	}
	o.Clear()
	if o.LastFrame(&dst) {
		t.Fatal("cleared capture has last frame")
	}
}

func TestOscilloscopeFrequency(t *testing.T) {
	base := time.Unix(100, 0)
	build := func(kind string) *Oscilloscope {
		o, _ := NewOscilloscope(1000)
		state := uint32(12345)
		for i := 0; i < 500; i++ {
			state = state*1664525 + 1013904223
			noise := (float64(state)/float64(math.MaxUint32) - 0.5) * 0.08
			v := 2 + math.Sin(2*math.Pi*10*float64(i)/1000) + noise
			at := base.Add(time.Duration(i) * time.Millisecond)
			switch kind {
			case "noise":
				v = noise
			case "constant":
				v = 1
			case "missing":
				if i == 250 {
					v = math.NaN()
				}
			case "duplicate":
				if i == 250 {
					at = at.Add(-time.Millisecond)
				}
			case "backward":
				if i == 250 {
					at = at.Add(-2 * time.Millisecond)
				}
			case "zero time":
				if i == 250 {
					at = time.Time{}
				}
			}
			o.Add(OscilloscopeSample{Time: at, Value: v})
		}
		return o
	}
	o := build("sine")
	frequency, ok := o.Frequency(0)
	if !ok || math.Abs(frequency-10) > 0.2 {
		t.Fatalf("frequency = %g, available = %v", frequency, ok)
	}
	m, ok := o.Measurements(0)
	if !ok || !m.FrequencyAvailable || m.FrequencyHz != frequency {
		t.Fatalf("measurement frequency: %+v, %v", m, ok)
	}
	for _, kind := range []string{"noise", "constant", "missing", "duplicate", "backward", "zero time"} {
		t.Run(kind, func(t *testing.T) {
			o := build(kind)
			if frequency, ok := o.Frequency(0); ok {
				t.Fatalf("unexpected frequency %g", frequency)
			}
			if m, ok := o.Measurements(0); !ok || m.FrequencyAvailable {
				t.Fatalf("measurement availability: %+v, %v", m, ok)
			}
		})
	}
	if _, ok := o.Frequency(-1); ok {
		t.Fatal("invalid channel accepted")
	}
	short, _ := NewOscilloscope(20)
	for i := 0; i < 20; i++ {
		short.Add(OscilloscopeSample{Time: base.Add(time.Duration(i) * time.Millisecond), Value: math.Sin(float64(i))})
	}
	if _, ok := short.Frequency(0); ok {
		t.Fatal("insufficient cycles accepted")
	}
}

func TestOscilloscopeRejectsInvalidInput(t *testing.T) {
	o, _ := NewOscilloscope(1)
	if err := o.ArmSingle(RisingEdge, 0); err != nil {
		t.Fatal(err)
	}
	if err := o.ArmSingle(TriggerEdge(99), 0); err == nil {
		t.Fatal("invalid edge accepted")
	}
	if err := o.ArmSingle(RisingEdge, math.NaN()); err == nil {
		t.Fatal("invalid level accepted")
	}
	if !o.Armed() {
		t.Fatal("invalid configuration changed state")
	}
	o.Add(OscilloscopeSample{Value: -1})
	if o.Add(OscilloscopeSample{Value: math.Inf(1)}) {
		t.Fatal("invalid sample accepted")
	}
	if !o.Add(OscilloscopeSample{Value: 1}) || !o.Triggered() {
		t.Fatal("invalid sample changed crossing history")
	}
}
