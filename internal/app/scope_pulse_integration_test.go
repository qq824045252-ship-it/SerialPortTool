package app

import (
	"math"
	"testing"
	"time"
)

func TestScopePulseCaptureAndContinuity(t *testing.T) {
	base := time.Unix(10, 0)
	config := PulseWidthConfig{MinWidth: 2 * time.Millisecond, MaxWidth: 2 * time.Millisecond}
	for _, mode := range []TriggerMode{TriggerSingle, TriggerNormal, TriggerAuto} {
		t.Run(string(rune('0'+mode)), func(t *testing.T) {
			o, _ := NewOscilloscope(8)
			if err := o.SetTiming(base, time.Millisecond); err != nil {
				t.Fatal(err)
			}
			if err := o.ArmPulseMode(mode, 0, config, 2, 1); err != nil {
				t.Fatal(err)
			}
			for _, v := range []float64{-1, 1, 1, -1, -1} {
				o.Add(OscilloscopeSample{Value: v})
			}
			if mode == TriggerSingle && !o.Triggered() {
				t.Fatal("single did not trigger")
			}
			if mode != TriggerSingle && !o.captureReady {
				t.Fatal("continuous capture not published")
			}
			frames := o.DisplayFrames()
			if len(frames) != 4 || frames[2].Values[0] != -1 || !frames[2].Time.Equal(base.Add(3*time.Millisecond)) {
				t.Fatalf("closing frame capture: %+v", frames)
			}
		})
	}
	for _, gap := range []string{"missing", "explicit", "pause", "timestamp"} {
		t.Run(gap, func(t *testing.T) {
			o, _ := NewOscilloscope(8)
			if err := o.ArmPulseMode(TriggerSingle, 0, PulseWidthConfig{MaxWidth: time.Second}, 1, 0); err != nil {
				t.Fatal(err)
			}
			add := func(ms int, v float64) {
				o.Add(OscilloscopeSample{Time: base.Add(time.Duration(ms) * time.Millisecond), Value: v})
			}
			add(0, -1)
			add(1, 1)
			switch gap {
			case "missing":
				add(2, math.NaN())
			case "explicit":
				o.ResetContinuity()
			case "pause":
				o.SetPaused(true)
				o.SetPaused(false)
			case "timestamp":
				add(1, 1)
			}
			add(3, -1)
			if o.Triggered() {
				t.Fatal("matched across discontinuity")
			}
			add(4, 1)
			add(5, -1)
			if !o.Triggered() {
				t.Fatal("failed to recover")
			}
		})
	}
}

func TestScopePulseAutoAndModeSwitch(t *testing.T) {
	o, _ := NewOscilloscope(8)
	base := time.Unix(10, 0)
	if err := o.ArmPulseMode(TriggerAuto, 0, PulseWidthConfig{MaxWidth: time.Second}, 1, 1); err != nil {
		t.Fatal(err)
	}
	for i, v := range []float64{-1, 1, 1} {
		o.Add(OscilloscopeSample{Time: base.Add(time.Duration(i) * time.Millisecond), Value: v})
	}
	if !o.autoRefresh || len(o.DisplayFrames()) != 3 {
		t.Fatal("auto timeout did not publish")
	}
	o.Add(OscilloscopeSample{Time: base.Add(3 * time.Millisecond), Value: -1})
	o.Add(OscilloscopeSample{Time: base.Add(4 * time.Millisecond), Value: -1})
	if !o.captureReady {
		t.Fatal("pulse lost across auto refresh")
	}
	if err := o.ArmMode(TriggerSingle, 0, RisingEdge, 0, 0, 1, 0); err != nil {
		t.Fatal(err)
	}
	o.Add(OscilloscopeSample{Value: -1})
	o.Add(OscilloscopeSample{Value: 1})
	if !o.Triggered() || o.pulse != nil {
		t.Fatal("edge mode was not restored")
	}
}
