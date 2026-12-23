package spectrum

import (
	"math"
	"testing"
)

func TestDecimationPlan(t *testing.T) {
	for _, tc := range []struct {
		rate, span float64
		factor     int
		bandwidth  float64
	}{
		{500, 0, 1, 250},
		{500, 250, 1, 250},
		{500, 400, 1, 250},
		{500, 50, 5, 50},
		{500, 40, 6, 500.0 / 6 / 2},
		{500, 0.4, 625, 0.4},
	} {
		factor, bandwidth := DecimationPlan(tc.rate, tc.span)
		if factor != tc.factor || math.Abs(bandwidth-tc.bandwidth) > 1e-9 {
			t.Errorf("plan(%v, %v) = %d, %v; want %d, %v", tc.rate, tc.span, factor, bandwidth, tc.factor, tc.bandwidth)
		}
	}
}

func TestDecimatorDCGainOne(t *testing.T) {
	for _, factor := range []int{1, 2, 5, 17} {
		d, err := NewDecimator(factor)
		if err != nil {
			t.Fatal(err)
		}
		var sum float64
		n := 400 * factor
		outputs := 0
		for i := 0; i < n; i++ {
			if out, ok := d.Process(1.0); ok {
				if i > 300*factor {
					sum += out
					outputs++
				}
			}
		}
		if outputs == 0 || math.Abs(sum/float64(outputs)-1) > 1e-9 {
			t.Errorf("factor %d steady DC gain = %v over %d outputs", factor, sum/float64(outputs), outputs)
		}
	}
}

func TestDecimatorRejectsAliasAndPreservesPassband(t *testing.T) {
	const fs = 500.0
	const factor = 5
	d, err := NewDecimator(factor)
	if err != nil {
		t.Fatal(err)
	}
	// Only the 180 Hz tone: after 5x decimation it would alias to 20 Hz unless
	// the anti-alias filter removes it before downsampling.
	var maxOut, inRMS float64
	outCount := 0
	skip := 300 * factor
	for i := 0; i < 2000*factor; i++ {
		x := math.Sin(2 * math.Pi * 180 * float64(i) / fs)
		if i >= skip {
			inRMS += x * x
		}
		if out, ok := d.Process(x); ok && i >= skip {
			maxOut = math.Max(maxOut, math.Abs(out))
			outCount++
		}
	}
	inRMS = math.Sqrt(inRMS / float64(2000))
	attenuation := 20 * math.Log10(inRMS/math.Max(maxOut, 1e-30))
	if outCount == 0 || attenuation < 40 {
		t.Fatalf("180 Hz attenuation = %.1f dB (in RMS %.3g, out max %.3g)", attenuation, inRMS, maxOut)
	}
	// The 20 Hz passband tone survives at unity away from the transition band.
	d.Reset()
	var passSum float64
	passCount := 0
	for i := 0; i < 2000*factor; i++ {
		x := math.Sin(2 * math.Pi * 20 * float64(i) / fs)
		if out, ok := d.Process(x); ok && i >= skip {
			passSum += out * out
			passCount++
		}
	}
	passRMS := math.Sqrt(passSum / float64(passCount))
	if math.Abs(passRMS-math.Sqrt(0.5)) > 0.01 {
		t.Fatalf("20 Hz passband RMS = %.4f, want ~%.4f", passRMS, math.Sqrt(0.5))
	}
}
