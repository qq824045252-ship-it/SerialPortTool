package uikit

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSpectrumPlotCopiesDataAndHandlesInvalidValues(t *testing.T) {
	s := NewSpectrumPlot()
	bins := []float64{1, 2, math.NaN(), -1}
	s.SetSpectrum(bins, 100)
	bins[0] = 99
	if s.amplitudes[0] != 1 || spectrumMax([][]float64{s.amplitudes}) != 2 {
		t.Fatal("spectrum copy or peak is wrong")
	}
	history := [][]float64{{1, 2}, {3, 4}}
	s.SetHistory(history, 100, .5)
	history[0][0] = 99
	if s.history[0][0] != 1 || s.interval != .5 {
		t.Fatal("history copy or interval is wrong")
	}
	s.SetHistory(nil, math.Inf(1), -1)
	if s.maxHz != 0 || s.interval != 0 {
		t.Fatal("invalid scales were retained")
	}
}

func TestSpectrumHeatCellGeometry(t *testing.T) {
	for _, tc := range []struct {
		index, count int
		lo, hi       float64
	}{
		{0, 1, 0, 1},
		{0, 2, 0, .5}, {1, 2, .5, 1},
		{0, 3, 0, .25}, {1, 3, .25, .75}, {2, 3, .75, 1},
	} {
		lo, hi := spectrumCellBounds(tc.index, tc.count)
		if lo != tc.lo || hi != tc.hi {
			t.Errorf("bounds(%d, %d) = %g, %g; want %g, %g", tc.index, tc.count, lo, hi, tc.lo, tc.hi)
		}
	}
	for _, tc := range []struct {
		lo, hi     float64
		count      int
		start, end int
	}{
		{0, 1, 0, 0, 0}, {0, 1, 1, 0, 1},
		{0, .25, 3, 0, 1}, {.25, .75, 3, 1, 2}, {.75, 1, 3, 2, 3},
		{0, .25, 5, 0, 2}, {.25, .75, 5, 1, 4}, {.75, 1, 5, 3, 5},
	} {
		start, end := spectrumCellRange(tc.lo, tc.hi, tc.count)
		if start != tc.start || end != tc.end {
			t.Errorf("range(%g, %g, %d) = %d, %d; want %d, %d", tc.lo, tc.hi, tc.count, start, end, tc.start, tc.end)
		}
	}
}

func TestSpectrumHeatEmptyAndSingleWindow(t *testing.T) {
	s := NewSpectrumPlot()
	s.SetMode(SpectrumHeatmap)
	tt := ui.NewTester(func(ctx *ui.Context) { s.View(ctx) }, 800, 500)
	for _, history := range [][][]float64{nil, {nil}, {{0}}, {{1, 2, 3}}} {
		s.SetHistory(history, 100, .5)
		tt.Frame()
		if !tt.HasText("Time-frequency heatmap") {
			t.Fatalf("missing heatmap for history %v", history)
		}
	}
}

func TestSpectrumScalingAndSelection(t *testing.T) {
	s := NewSpectrumPlot()
	s.SetSpectrum([]float64{0, .01, .1, 1, 2}, 1000)
	if !s.SetDecibels(true, -40, 0, 1) || s.SetDecibels(true, 0, -1, 1) {
		t.Fatal("invalid dB configuration accepted")
	}
	for _, tc := range []struct{ value, want float64 }{{0, 0}, {.01, 0}, {.1, .5}, {1, 1}, {2, 1}} {
		if got := s.level(tc.value, 2); math.Abs(got-tc.want) > 1e-12 {
			t.Fatalf("level(%g) = %g", tc.value, got)
		}
	}
	if s.SetFrequencyRange(0, 1000, true) || !s.SetFrequencyRange(10, 1000, true) {
		t.Fatal("frequency range validation failed")
	}
	if got := s.frequencyAt(.5); math.Abs(got-100) > 1e-9 {
		t.Fatalf("log midpoint = %g", got)
	}
	if got := s.frequencyPosition(100); math.Abs(got-.5) > 1e-9 {
		t.Fatalf("log position = %g", got)
	}
	if f, v, ok := s.AmplitudeAt(260); !ok || f != 250 || v != .01 {
		t.Fatalf("bin = %g %g %v", f, v, ok)
	}
	tt := ui.NewTester(func(ctx *ui.Context) { s.View(ctx) }, 800, 500)
	tt.Frame()
	if err := tt.Click("One-sided spectrum"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if hz, ok := s.SelectedFrequency(); !ok || hz < 10 || hz > 1000 {
		t.Fatalf("selection = %g %v", hz, ok)
	}
	if !tt.HasText("Amplitude (dB)") {
		t.Fatal("missing dB label")
	}
	s.ClearSelection()
	if _, ok := s.SelectedFrequency(); ok {
		t.Fatal("selection not cleared")
	}
	s.SetHistory([][]float64{{0, .1, 1}, {1, .1, 0}}, 1000, 1)
	s.SetMode(SpectrumHeatmap)
	tt.Frame()
	if !tt.HasText("Time (rows), oldest to newest   •   Amplitude (dB): -40 → 0") {
		t.Fatalf("missing dB legend: %q", tt.Texts())
	}
	if err := tt.Click("Time-frequency heatmap"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.SelectedFrequency(); !ok {
		t.Fatal("heatmap click did not select")
	}
}

func TestSpectrumPowerDecibelsAndCursor(t *testing.T) {
	s := NewSpectrumPlot()
	s.SetSpectrum([]float64{0, .01, 100}, 100)
	if !s.SetPowerDecibels(true, -10, 10, 1) {
		t.Fatal("power configuration rejected")
	}
	if got := s.level(.1, 100); math.Abs(got) > 1e-12 {
		t.Fatalf("power level = %g", got)
	}
	if got := s.level(10, 100); math.Abs(got-1) > 1e-12 {
		t.Fatalf("power level = %g", got)
	}
	if s.SetPowerDecibels(true, -10, 10, 0) || !s.powerDB || s.reference != 1 {
		t.Fatal("invalid configuration changed power mode")
	}
	s.selected, s.selectedHz = true, 50
	tt := ui.NewTester(func(ctx *ui.Context) { s.View(ctx) }, 800, 500)
	tt.Frame()
	if !tt.HasText("Selected: 50 Hz   •   Bin: 50 Hz, 0.01 (input units), -20 dB relative to 1 (input units)") || !tt.HasText("Power (dB)") {
		t.Fatalf("power cursor: %q", tt.Texts())
	}
	s.selectedHz = 0
	tt.Frame()
	if !tt.HasText("Selected: 0 Hz   •   Bin: 0 Hz, 0 (input units), -Inf dB relative to 1 (input units)") {
		t.Fatalf("zero cursor: %q", tt.Texts())
	}
	if !s.SetDecibels(true, -40, 0, 1) || s.powerDB {
		t.Fatal("amplitude mode not restored")
	}
	s.selectedHz = 50
	tt.Frame()
	if !tt.HasText("Selected: 50 Hz   •   Bin: 50 Hz, 0.01 (input units), -40 dB relative to 1 (input units)") {
		t.Fatalf("amplitude cursor: %q", tt.Texts())
	}
	s.SetHistory([][]float64{{.1, 1}}, 100, 1)
	s.SetMode(SpectrumHeatmap)
	s.SetPowerDecibels(true, -10, 10, 1)
	tt.Frame()
	if !tt.HasText("Time (rows), oldest to newest   •   Power (dB): -10 → 10") {
		t.Fatalf("power heatmap legend: %q", tt.Texts())
	}
}

func TestSpectrumReferenceSnapshot(t *testing.T) {
	s := NewSpectrumPlot()
	bins := []float64{1, 4, math.NaN()}
	s.SetReference(bins, 200)
	bins[1] = 99
	if s.referenceBins[1] != 4 || s.referenceMaxHz != 200 {
		t.Fatal("reference must own its bins and frequency scale")
	}
	s.SetSpectrum([]float64{0, 2, 1}, 100)
	s.CaptureReference()
	s.SetSpectrum([]float64{0, 1}, 300)
	if s.referenceBins[1] != 2 || s.referenceMaxHz != 100 {
		t.Fatal("captured spectrum changed with live data")
	}
	tt := ui.NewTester(func(ctx *ui.Context) { s.View(ctx) }, 800, 500)
	tt.Frame()
	if !tt.HasText("● Live") || !tt.HasText("● Reference (frozen)") {
		t.Fatalf("missing reference legend: %q", tt.Texts())
	}
	s.SetDecibels(true, -40, 10, 1)
	s.SetFrequencyRange(10, 200, true)
	tt.Frame()
	s.SetHistory([][]float64{{1, 2}}, 300, 1)
	s.SetMode(SpectrumHeatmap)
	tt.Frame()
	if tt.HasText("● Reference (frozen)") || s.referenceMaxHz != 100 {
		t.Fatal("heatmap must hide but preserve reference")
	}
	s.SetMode(SpectrumLine)
	s.ClearReference()
	tt.Frame()
	if tt.HasText("● Reference (frozen)") || len(s.referenceBins) != 0 {
		t.Fatal("reference was not cleared")
	}
	s.SetReference([]float64{1}, math.Inf(1))
	if len(s.referenceBins) != 0 {
		t.Fatal("invalid frequency scale accepted")
	}
}

func TestSpectrumVisibleBoundsAndDecibelGaps(t *testing.T) {
	s := NewSpectrumPlot()
	s.SetSpectrum([]float64{1000, 1, .001, 0, .01}, 400)
	s.SetReference([]float64{5000, 2, .1, 0, .01}, 400)
	s.SetFrequencyRange(100, 300, false)
	lo, hi := s.lineBounds()
	if lo != 0 || hi < 2 || hi > 2.2 {
		t.Fatalf("visible linear bounds = %g, %g", lo, hi)
	}
	// In dB the drawn axis is exactly the configured display range: a limit the
	// user typed must not be replaced by an auto-scale.
	s.SetDecibels(true, -40, 0, 1)
	lo, hi = s.lineBounds()
	if lo != -40 || hi != 0 {
		t.Fatalf("visible dB bounds = %g, %g", lo, hi)
	}
	indices := s.spectrumLineIndices(s.amplitudes, s.maxHz, 1)
	foundGap := false
	for _, i := range indices {
		if i == 3 {
			foundGap = true
		}
	}
	if !foundGap {
		t.Fatal("zero dB sample must break the line")
	}
}

func TestSpectrumPixelColumnsPreservePeaksAndGaps(t *testing.T) {
	s := NewSpectrumPlot()
	bins := make([]float64, 1000)
	bins[123], bins[124], bins[700] = 50, math.NaN(), 80
	s.SetSpectrum(bins, 999)
	indices := s.spectrumLineIndices(bins, 999, 10)
	found := map[int]bool{}
	for _, i := range indices {
		found[i] = true
	}
	if !found[123] || !found[124] || !found[700] || len(indices) > 60 {
		t.Fatalf("peak/gap reduction failed: %v", indices)
	}
}

func TestSpectrumLineRunsGapsClippingAndReferenceScale(t *testing.T) {
	s := NewSpectrumPlot()
	s.SetSpectrum([]float64{1, 2}, 100)
	s.SetFrequencyRange(25, 75, false)
	bins := []float64{1, 2, math.NaN(), 3, math.Inf(1), 4}
	var runs [][][2]float32
	s.spectrumLineRuns(ui.Rect{X: 10, Y: 20, W: 100, H: 100}, 0, 4, bins, 100, 100, func(points [][2]float32) {
		runs = append(runs, append([][2]float32(nil), points...))
	})
	if len(runs) != 3 || len(runs[0]) != 2 || len(runs[1]) != 1 || len(runs[2]) != 1 {
		t.Fatalf("unexpected runs: %v", runs)
	}
	if runs[0][0] != [2]float32{-40, 95} || runs[0][1] != [2]float32{0, 70} || runs[2][0][0] != 160 {
		t.Fatalf("crossing segments and reference scale must retain off-plot points: %v", runs)
	}
	s.SetDecibels(true, -40, 20, 1)
	runs = nil
	s.spectrumLineRuns(ui.Rect{W: 100, H: 100}, -40, 20, []float64{1, 0, 10}, 100, 100, func(points [][2]float32) {
		runs = append(runs, append([][2]float32(nil), points...))
	})
	if len(runs) != 2 || len(runs[0]) != 1 || len(runs[1]) != 1 {
		t.Fatalf("zero dB value must separate isolated points: %v", runs)
	}
}

func TestSpectrumLogHeatRejectsDC(t *testing.T) {
	s := NewSpectrumPlot()
	s.SetHistory([][]float64{{10000, 2, 3}}, 100, 1)
	s.SetMode(SpectrumHeatmap)
	s.SetFrequencyRange(1, 100, true)
	if got := s.spectrumHeatPeak(s.history[0], 1, 30); got != 2 {
		t.Fatalf("DC polluted log heatmap: %g", got)
	}
	s.SetFrequencyRange(0, 100, false)
	if got := s.spectrumHeatPeak(s.history[0], 0, 30); got != 10000 {
		t.Fatalf("linear heatmap lost DC: %g", got)
	}
}

func TestSpectrumSingleWindowTimeLabel(t *testing.T) {
	s := NewSpectrumPlot()
	s.SetHistory([][]float64{{0, 2, 1}}, 100, .25)
	s.SetMode(SpectrumHeatmap)
	tt := ui.NewTester(func(ctx *ui.Context) { s.View(ctx) }, 800, 500)
	tt.Frame()
	if !tt.HasText("0 (center)") || tt.HasText("0.25") || tt.HasText("0.5") || tt.HasText("0.75") {
		t.Fatalf("single window must show only its center time: %q", tt.Texts())
	}
}

func TestSpectrumPlotNativeViews(t *testing.T) {
	s := NewSpectrumPlot()
	tt := ui.NewTester(func(ctx *ui.Context) { s.View(ctx) }, 800, 500)
	tt.Frame()
	if !tt.HasText("One-sided spectrum") || !tt.HasText("Amplitude (linear)") {
		t.Fatalf("missing spectrum labels: %q", tt.Texts())
	}
	s.SetSpectrum([]float64{0, 1, math.NaN(), 0.5}, 1000)
	tt.Frame()
	s.SetHistory([][]float64{{0, 1, 2}, nil, {math.NaN(), 4}, {1}}, 1000, .25)
	s.SetMode(SpectrumHeatmap)
	tt.Frame()
	if !tt.HasText("Time-frequency heatmap") || !tt.HasText("Frequency (Hz)") || !tt.HasText("Time (rows), oldest to newest   •   Linear amplitude: 0 → 4") {
		t.Fatalf("missing heatmap labels: %q", tt.Texts())
	}
	if tt.FramePending() {
		t.Fatal("static plot should not schedule frames")
	}
}
