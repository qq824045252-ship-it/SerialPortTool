package uikit

import (
	"math"
	"testing"
)

func TestChartFixedXAxisClipsAndLabels(t *testing.T) {
	c := NewChart(1, 100)
	for i := 0; i < 20; i++ {
		c.Push(float64(i))
	}
	c.SetXFixedRange(-5, 0)
	c.SetXAutoScale(false)
	c.sync()
	if c.XAutoScale() {
		t.Fatal("x axis stayed automatic")
	}
	if lo, hi := c.FixedXRange(); lo != -5 || hi != 0 {
		t.Fatalf("fixed x range = [%v, %v]", lo, hi)
	}
	// The newest sample sits at offset 0 (right edge), the sample five back
	// at the left edge; older samples outside the window become gaps.
	if math.Abs(float64(c.xs[c.laid-1])-1) > 1e-6 {
		t.Fatalf("newest sample x = %v, want 1", c.xs[c.laid-1])
	}
	if math.Abs(float64(c.xs[c.laid-6])) > 1e-6 {
		t.Fatalf("sample five back x = %v, want 0", c.xs[c.laid-6])
	}
	if !math.IsNaN(float64(c.ys[0][0])) {
		t.Fatalf("sample outside fixed x window was not masked: %v", c.ys[0][0])
	}
	if math.IsNaN(float64(c.ys[0][c.laid-1])) {
		t.Fatal("in-range sample was masked")
	}
	ticks := c.bottomTicks()
	if ticks[0].Label != "-5" || ticks[len(ticks)-1].Label != "0" {
		t.Fatalf("fixed x ticks = %v", ticks)
	}
	c.SetXAutoScale(true)
	c.sync()
	if c.XAutoScale() == false {
		t.Fatal("x axis did not return to automatic")
	}
}

func TestSpectrumLogTicksCoverSmallRange(t *testing.T) {
	ticks := spectrumLogTicks(1.953125, 30)
	if len(ticks) < 4 {
		t.Fatalf("log ticks for 1.95..30 Hz = %v, want 2/5/10/20", ticks)
	}
}

func TestSpectrumLinearValueRange(t *testing.T) {
	s := NewSpectrumPlot()
	s.SetSpectrum([]float64{0, 1, 0, 2, 0}, 32)
	if lo, hi := s.lineBounds(); lo != 0 || hi <= 2 {
		t.Fatalf("automatic linear bounds = %v..%v", lo, hi)
	}
	if !s.SetLinearRange(0.5, 3, true) {
		t.Fatal("valid linear range refused")
	}
	if lo, hi := s.lineBounds(); lo != 0.5 || hi != 3 {
		t.Fatalf("fixed linear bounds = %v..%v", lo, hi)
	}
	if s.SetLinearRange(2, 1, true) {
		t.Fatal("invalid linear range accepted")
	}
	if lo, hi := s.lineBounds(); lo != 0.5 || hi != 3 {
		t.Fatalf("invalid range changed bounds to %v..%v", lo, hi)
	}
	s.SetLinearRange(0, 0, false)
	if lo, hi := s.lineBounds(); lo != 0 || hi <= 2 {
		t.Fatalf("cleared linear bounds = %v..%v", lo, hi)
	}
}
