package app

import (
	"math"
	"testing"
	"time"
)

func TestPulseWidthDetectorBoundsAndPolarities(t *testing.T) {
	for _, edge := range []TriggerEdge{RisingEdge, FallingEdge} {
		for _, tc := range []struct {
			width time.Duration
			want  bool
		}{{time.Millisecond, false}, {2 * time.Millisecond, true}, {3 * time.Millisecond, true}, {4 * time.Millisecond, true}, {5 * time.Millisecond, false}} {
			d, err := NewPulseWidthDetector(PulseWidthConfig{Edge: edge, MinWidth: 2 * time.Millisecond, MaxWidth: 4 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			base := time.Unix(1, 0)
			sign := 1.0
			if edge == FallingEdge {
				sign = -1
			}
			d.Add(base, -sign)
			d.Add(base.Add(time.Millisecond), sign)
			got, width := d.Add(base.Add(time.Millisecond+tc.width), -sign)
			if got != tc.want || (got && width != tc.width) {
				t.Fatalf("edge %v width %v: %v %v", edge, tc.width, got, width)
			}
		}
	}
}

func TestPulseWidthHysteresisAndRearm(t *testing.T) {
	d, _ := NewPulseWidthDetector(PulseWidthConfig{Hysteresis: 1, MaxWidth: time.Second})
	base := time.Unix(1, 0)
	values := []float64{-1, -.1, .1, -1, .1, 1, .1, -.1, -1, 1, 1, -1}
	matches := 0
	for i, v := range values {
		ok, _ := d.Add(base.Add(time.Duration(i)*time.Millisecond), v)
		if ok {
			matches++
			if i != 7 && i != 11 {
				t.Fatalf("premature match at %d", i)
			}
		}
	}
	if matches != 2 {
		t.Fatalf("matches = %d", matches)
	}
}

func TestPulseWidthBreaksContinuity(t *testing.T) {
	for _, invalid := range []struct {
		timeOffset time.Duration
		value      float64
	}{{2 * time.Millisecond, math.NaN()}, {2 * time.Millisecond, math.Inf(1)}, {time.Millisecond, 1}, {0, 1}} {
		d, _ := NewPulseWidthDetector(PulseWidthConfig{MaxWidth: time.Second})
		base := time.Unix(1, 0)
		d.Add(base, -1)
		d.Add(base.Add(time.Millisecond), 1)
		d.Add(base.Add(invalid.timeOffset), invalid.value)
		if ok, _ := d.Add(base.Add(3*time.Millisecond), -1); ok {
			t.Fatal("matched across discontinuity")
		}
		d.Add(base.Add(4*time.Millisecond), 1)
		if ok, _ := d.Add(base.Add(5*time.Millisecond), -1); !ok {
			t.Fatal("did not recover")
		}
	}
	d, _ := NewPulseWidthDetector(PulseWidthConfig{MaxWidth: time.Second})
	d.Add(time.Unix(1, 0), -1)
	d.Add(time.Unix(2, 0), 1)
	d.Reset()
	if ok, _ := d.Add(time.Unix(3, 0), -1); ok {
		t.Fatal("matched across reset")
	}
}

func TestPulseThresholdAndRejectedCandidate(t *testing.T) {
	base := time.Unix(1, 0)
	for _, edge := range []TriggerEdge{RisingEdge, FallingEdge} {
		sign := 1.0
		if edge == FallingEdge {
			sign = -1
		}
		for _, tc := range []struct {
			name       string
			hysteresis float64
			values     []float64
			want       time.Duration
		}{
			{"exact opening threshold", 0, []float64{-1, 0, -1}, time.Millisecond},
			{"exact closing threshold", 0, []float64{-1, 1, 0}, time.Millisecond},
			{"rejected opening", 1, []float64{-1, .2, -1, .2, 1, -1}, 2 * time.Millisecond},
		} {
			t.Run(tc.name+map[TriggerEdge]string{RisingEdge: " high", FallingEdge: " low"}[edge], func(t *testing.T) {
				d, _ := NewPulseWidthDetector(PulseWidthConfig{Edge: edge, Hysteresis: tc.hysteresis, MaxWidth: time.Second})
				for i, value := range tc.values {
					ok, width := d.Add(base.Add(time.Duration(i)*time.Millisecond), value*sign)
					if ok != (i == len(tc.values)-1) || ok && width != tc.want {
						t.Fatalf("sample %d: match=%v width=%v", i, ok, width)
					}
				}
			})
		}
	}
}

func TestPulseWidthConfigValidation(t *testing.T) {
	for _, c := range []PulseWidthConfig{{Edge: 9}, {Level: math.NaN()}, {Level: math.Inf(1)}, {Hysteresis: -1}, {Hysteresis: math.NaN()}, {Level: math.MaxFloat64, Hysteresis: math.MaxFloat64}, {MinWidth: -1}, {MinWidth: 2, MaxWidth: 1}} {
		if _, err := NewPulseWidthDetector(c); err == nil {
			t.Fatalf("accepted %+v", c)
		}
	}
}
