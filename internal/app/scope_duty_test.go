package app

import (
	"math"
	"testing"
	"time"
)

func TestScopeDutyCycle(t *testing.T) {
	for _, highSamples := range []int{10, 25, 50, 75} {
		o, _ := NewOscilloscope(600)
		for i := 0; i < 600; i++ {
			v := -2.0
			if i%100 < highSamples {
				v = 6
			}
			o.Add(OscilloscopeSample{Time: time.Unix(100, 0).Add(time.Duration(i) * time.Millisecond), Value: v})
		}
		m, ok := o.Measurements(0)
		if !ok || m.PeakToPeak != 8 || !m.DutyCycleAvailable || math.Abs(m.DutyCyclePercent-float64(highSamples)) > 0.01 {
			t.Fatalf("high samples %d: %+v, %v", highSamples, m, ok)
		}
	}
}

func TestScopeDutyCycleUnavailable(t *testing.T) {
	for _, kind := range []string{"constant", "short", "missing", "duplicate"} {
		o, _ := NewOscilloscope(500)
		count := 500
		if kind == "short" {
			count = 200
		}
		for i := 0; i < count; i++ {
			v := math.Sin(2 * math.Pi * float64(i) / 100)
			at := time.Unix(100, 0).Add(time.Duration(i) * time.Millisecond)
			if kind == "constant" {
				v = 1
			}
			if kind == "missing" && i == 100 {
				v = math.NaN()
			}
			if kind == "duplicate" && i == 100 {
				at = at.Add(-time.Millisecond)
			}
			o.Add(OscilloscopeSample{Time: at, Value: v})
		}
		m, ok := o.Measurements(0)
		if !ok || m.DutyCycleAvailable {
			t.Fatalf("%s: %+v, %v", kind, m, ok)
		}
	}
}

func TestScopeDutyCycleMidpointChatter(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values []float64
		want   float64
	}{
		{"rising", []float64{-1, -0.05, 0.05, -0.05, 0.05, 1, 1, -1, -1, -1}, 30},
		{"falling", []float64{-1, 1, 1, 1, 0.05, -0.05, 0.05, -0.05, -1, -1}, 60},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, _ := NewOscilloscope(100)
			for i := 0; i < 100; i++ {
				o.Add(OscilloscopeSample{Time: time.Unix(100, 0).Add(time.Duration(i) * time.Millisecond), Value: tc.values[i%len(tc.values)]})
			}
			got, ok := o.dutyCycle(0, -1, 1)
			if !ok || math.Abs(got-tc.want) > 1e-9 {
				t.Fatalf("duty cycle = %g, %v; want %g", got, ok, tc.want)
			}
		})
	}
}
