package app

import "testing"

func TestContinuousTriggerModes(t *testing.T) {
	for _, mode := range []TriggerMode{TriggerNormal, TriggerAuto} {
		o, _ := NewOscilloscope(8)
		if err := o.ArmMode(mode, 0, RisingEdge, 0, 0, 1, 1); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 3; i++ {
			o.Add(OscilloscopeSample{Value: -1})
		}
		if o.autoRefresh != (mode == TriggerAuto) || o.captureReady {
			t.Fatalf("mode %v: waiting refresh=%v", mode, o.autoRefresh)
		}
		o.Add(OscilloscopeSample{Value: 1})
		if o.captureReady || o.TriggerIndex() != 1 {
			t.Fatalf("mode %v: crossing index %d", mode, o.TriggerIndex())
		}
		o.Add(OscilloscopeSample{Value: 2})
		if !o.captureReady || o.Triggered() || !o.Armed() || len(o.Frames()) != 3 {
			t.Fatalf("mode %v: capture not ready", mode)
		}
		o.Add(OscilloscopeSample{Value: -1})
		o.Add(OscilloscopeSample{Value: 1})
		o.Add(OscilloscopeSample{Value: 2})
		if !o.captureReady {
			t.Fatalf("mode %v did not rearm", mode)
		}
	}
}

func TestContinuousTriggerRearmsWithPreviousFrame(t *testing.T) {
	for _, mode := range []TriggerMode{TriggerNormal, TriggerAuto} {
		for _, hysteresis := range []float64{0, 0.5} {
			o, _ := NewOscilloscope(8)
			if err := o.ArmMode(mode, 0, RisingEdge, 0, hysteresis, 1, 1); err != nil {
				t.Fatal(err)
			}
			for _, value := range []float64{-1, 1, -1} {
				o.Add(OscilloscopeSample{Value: value})
			}
			if !o.captureReady {
				t.Fatal("first capture was not published")
			}
			o.Add(OscilloscopeSample{Value: 1})
			o.Add(OscilloscopeSample{Value: 2})
			frames := o.Frames()
			if !o.captureReady || o.TriggerIndex() != 1 || len(frames) != 3 || frames[0].Values[0] != -1 || frames[1].Values[0] != 1 {
				t.Fatalf("mode %v hysteresis %v: missed immediate next capture: %+v", mode, hysteresis, frames)
			}
		}
	}
}

func TestTriggerModeValidationAndSwitch(t *testing.T) {
	o, _ := NewOscilloscope(4)
	if err := o.ArmMode(TriggerMode(99), 0, RisingEdge, 0, 0, 1, 1); err == nil {
		t.Fatal("invalid mode accepted")
	}
	if err := o.ArmMode(TriggerAuto, 0, RisingEdge, 0, 0, 1, 1); err != nil {
		t.Fatal(err)
	}
	o.Add(OscilloscopeSample{Value: -1})
	if err := o.ArmSingle(RisingEdge, 0); err != nil {
		t.Fatal(err)
	}
	o.Add(OscilloscopeSample{Value: 1})
	if o.Triggered() {
		t.Fatal("mode switch retained previous edge")
	}
	o.Add(OscilloscopeSample{Value: -1})
	o.Add(OscilloscopeSample{Value: 1})
	if !o.Triggered() || o.Add(OscilloscopeSample{Value: 2}) {
		t.Fatal("single did not freeze")
	}
}
