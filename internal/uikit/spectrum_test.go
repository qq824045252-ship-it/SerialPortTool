package uikit

import (
	"math"
	"strings"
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
	if !tt.HasText("幅度 -40 → 0 dB") {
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
	if !tt.HasText("选中 50 Hz   ·   频点 50 Hz · 0.01 输入单位 · -20 dB") || !tt.HasText("Power (dB)") {
		t.Fatalf("power cursor: %q", tt.Texts())
	}
	s.selectedHz = 0
	tt.Frame()
	if !tt.HasText("选中 0 Hz   ·   频点 0 Hz · 0 输入单位 · -Inf dB") {
		t.Fatalf("zero cursor: %q", tt.Texts())
	}
	if !s.SetDecibels(true, -40, 0, 1) || s.powerDB {
		t.Fatal("amplitude mode not restored")
	}
	s.selectedHz = 50
	tt.Frame()
	if !tt.HasText("选中 50 Hz   ·   频点 50 Hz · 0.01 输入单位 · -40 dB") {
		t.Fatalf("amplitude cursor: %q", tt.Texts())
	}
	s.SetHistory([][]float64{{.1, 1}}, 100, 1)
	s.SetMode(SpectrumHeatmap)
	s.SetPowerDecibels(true, -10, 10, 1)
	tt.Frame()
	if !tt.HasText("功率 -10 → 10 dB") {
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
	if !tt.HasText("● 实时") || !tt.HasText("● 参考（已冻结）") {
		t.Fatalf("missing reference legend: %q", tt.Texts())
	}
	s.SetDecibels(true, -40, 10, 1)
	s.SetFrequencyRange(10, 200, true)
	tt.Frame()
	s.SetHistory([][]float64{{1, 2}}, 300, 1)
	s.SetMode(SpectrumHeatmap)
	tt.Frame()
	if tt.HasText("● 参考（已冻结）") || s.referenceMaxHz != 100 {
		t.Fatal("heatmap must hide but preserve reference")
	}
	s.SetMode(SpectrumLine)
	s.ClearReference()
	tt.Frame()
	if tt.HasText("● 参考（已冻结）") || len(s.referenceBins) != 0 {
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
	if !tt.HasText("0（中心）") || tt.HasText("0.25") || tt.HasText("0.5") || tt.HasText("0.75") {
		t.Fatalf("single window must show only its center time: %q", tt.Texts())
	}
}

// TestSpectrumWheelZoomAnchorsDragPansAndDoubleClickResets pins the axis
// gestures: the wheel keeps the frequency under the pointer fixed, a drag moves
// the window with the pointer instead of jumping, a double click returns to the
// full band, and the caller hears about every window the plot decides on.
func TestSpectrumWheelZoomAnchorsDragPansAndDoubleClickResets(t *testing.T) {
	s := NewSpectrumPlot()
	s.SetSpectrum([]float64{1, 2, 3, 2, 1}, 1000)
	var syncedLo, syncedHi float64
	s.SetFrequencyRangeHandler(func(lo, hi float64) { syncedLo, syncedHi = lo, hi })
	tt := ui.NewTester(func(ctx *ui.Context) { s.View(ctx) }, 800, 500)
	tt.Frame()
	area, ok := tt.Find("One-sided spectrum")
	if !ok || area.W <= 0 || area.H <= 0 {
		t.Fatalf("plot area missing: %+v found=%v", area, ok)
	}
	if lo, hi := s.VisibleFrequencyBounds(); lo != 0 || hi != 1000 {
		t.Fatalf("automatic band = %g, %g", lo, hi)
	}

	anchor := 0.8
	x, y := area.X+area.W*float32(anchor), area.Y+area.H/2
	tt.Scroll(x, y, 0, -1)
	tt.Frame()
	lo, hi := s.VisibleFrequencyBounds()
	if !(hi-lo < 1000) || !(hi > lo) || !s.Zoomed() {
		t.Fatalf("wheel did not zoom: %g, %g", lo, hi)
	}
	if got := lo + anchor*(hi-lo); math.Abs(got-1000*anchor) > 1 {
		t.Fatalf("zoom moved the anchored frequency: %g Hz, want %g Hz", got, 1000*anchor)
	}
	if syncedLo != lo || syncedHi != hi {
		t.Fatalf("handler got %g, %g; plot draws %g, %g", syncedLo, syncedHi, lo, hi)
	}

	// Dragging left moves the content left, so the window slides to higher
	// frequencies while keeping the span the wheel chose.
	span := hi - lo
	tt.Press(x, y)
	tt.Move(x-area.W*0.25, y)
	tt.Release(x-area.W*0.25, y)
	tt.Frame()
	pannedLo, pannedHi := s.VisibleFrequencyBounds()
	if math.Abs((pannedHi-pannedLo)-span) > 1e-6 || pannedLo <= lo {
		t.Fatalf("drag did not pan: %g, %g from %g, %g", pannedLo, pannedHi, lo, hi)
	}

	// A double click is two presses at the same point, and it restores the
	// automatic range both on the plot and in the caller's form.
	cx, cy := area.X+area.W/2, area.Y+area.H/2
	tt.Press(cx, cy)
	tt.Release(cx, cy)
	tt.Press(cx, cy)
	tt.Release(cx, cy)
	tt.Frame()
	if s.Zoomed() {
		t.Fatalf("double click kept the zoom: %v", s.freqMin)
	}
	if syncedLo != 0 || syncedHi != 0 {
		t.Fatalf("handler got %g, %g after reset", syncedLo, syncedHi)
	}
	if lo, hi := s.VisibleFrequencyBounds(); lo != 0 || hi != 1000 {
		t.Fatalf("reset band = %g, %g", lo, hi)
	}
}

// TestSpectrumLogZoomKeepsPositiveAxis checks that a wheel zoom on the log axis
// cannot walk the window down to DC, where it has no coordinates.
func TestSpectrumLogZoomKeepsPositiveAxis(t *testing.T) {
	s := NewSpectrumPlot()
	s.SetSpectrum([]float64{1, 2, 3, 2, 1}, 1000)
	s.SetFrequencyRange(10, 1000, true)
	for i := 0; i < 40; i++ {
		s.ZoomFrequency(1.5)
	}
	lo, hi := s.VisibleFrequencyBounds()
	if !(lo > 0) || !(hi > lo) || hi > 1000 {
		t.Fatalf("log zoom left the axis: %g, %g", lo, hi)
	}
}

// TestSpectrumFrequencyTicksUseUnits pins the readability fix: every bottom
// tick states its unit instead of a bare decimal number.
func TestSpectrumFrequencyTicksUseUnits(t *testing.T) {
	for _, tc := range []struct {
		maxHz float64
		want  string
	}{
		{1000, " Hz"},
		{44100, " kHz"},
	} {
		s := NewSpectrumPlot()
		s.SetSpectrum(make([]float64, 2049), tc.maxHz)
		ticks := s.frequencyTicks()
		if len(ticks) < 2 {
			t.Fatalf("%g Hz: too few ticks: %v", tc.maxHz, ticks)
		}
		found := false
		for _, tick := range ticks {
			if !strings.HasSuffix(tick.Label, " Hz") && !strings.HasSuffix(tick.Label, " kHz") && !strings.HasSuffix(tick.Label, " MHz") {
				t.Fatalf("%g Hz: tick %q has no unit", tc.maxHz, tick.Label)
			}
			if strings.HasSuffix(tick.Label, tc.want) {
				found = true
			}
		}
		if !found {
			t.Fatalf("%g Hz: no tick in %q: %v", tc.maxHz, tc.want, ticks)
		}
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
	if !tt.HasText("Time-frequency heatmap") || !tt.HasText("Frequency (Hz)") || !tt.HasText("Time (clock, window center)") || !tt.HasText("线性幅度 0 → 4") {
		t.Fatalf("missing heatmap labels: %q", tt.Texts())
	}
	if tt.FramePending() {
		t.Fatal("static plot should not schedule frames")
	}
}

func benchmarkSpectrumHeatmap(b *testing.B, streaming bool) {
	s := NewSpectrumPlot()
	s.SetMode(SpectrumHeatmap)
	history := make([][]float64, 120)
	for i := range history {
		row := make([]float64, 512)
		for j := range row {
			row[j] = math.Abs(math.Sin(float64(i+j) * 0.01))
		}
		history[i] = row
	}
	s.SetHistory(history, 1000, 0.01)
	tt := ui.NewTester(func(ctx *ui.Context) { s.View(ctx) }, 900, 600)
	tt.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if streaming {
			// A live spectrogram replaces its history every frame, which bumps
			// the version and forces the raster to be recomputed.
			s.SetHistoryView(history, 1000, 0.01)
		}
		tt.Frame()
	}
}

// BenchmarkSpectrumHeatmapStatic is a redraw whose data and settings did not
// change (for example, moving the selection cursor): the raster cache hits.
func BenchmarkSpectrumHeatmapStatic(b *testing.B) {
	benchmarkSpectrumHeatmap(b, false)
}

// BenchmarkSpectrumHeatmapStreaming is a live spectrogram frame: new history
// arrives every frame, so the peak scan and cell raster both run.
func BenchmarkSpectrumHeatmapStreaming(b *testing.B) {
	benchmarkSpectrumHeatmap(b, true)
}

func TestSpectrumPlotOverlaysAreCopiedAndIncludedInBounds(t *testing.T) {
	p := NewSpectrumPlot()
	p.SetSpectrum([]float64{0, 1, 0}, 10)
	src := []float64{0, 0, 5}
	// SpectrumOverlay color is only for drawing; any valid color works.
	p.SetOverlays([]SpectrumOverlay{{Amplitudes: src, MaxHz: 10, Color: ui.RGB(1, 2, 3)}})
	src[2] = 999
	if p.OverlayCount() != 1 || p.overlays[0].Amplitudes[2] != 5 {
		t.Fatalf("overlay not copied: count=%d %v", p.OverlayCount(), p.overlays)
	}
	if _, hi := p.lineBounds(); math.Abs(hi-5*1.05) > 1e-9 {
		t.Fatalf("overlay not included in bounds: hi=%g", hi)
	}
}

func TestSpectrumPlotRendersMultipleHeatmapSeries(t *testing.T) {
	s := NewSpectrumPlot()
	s.SetHistory([][]float64{{0, 1, 0}}, 100, 1)
	s.SetHeatLabel("CH1 · a")
	s.SetHeatExtras([]SpectrumHeatLayer{{
		Label:           "CH2 · b",
		History:         [][]float64{{0, 0, 1}},
		MaxHz:           100,
		IntervalSeconds: 1,
	}})
	s.SetMode(SpectrumHeatmap)
	tt := ui.NewTester(func(ctx *ui.Context) { s.View(ctx) }, 900, 600)
	tt.Frame()
	if s.HeatExtraCount() != 1 {
		t.Fatalf("heat extra count = %d, want 1", s.HeatExtraCount())
	}
	if !tt.HasText("CH1 · a") || !tt.HasText("CH2 · b") {
		t.Fatalf("heatmap series labels missing: %v", tt.Texts())
	}
	if !tt.HasText("Time-frequency heatmap") {
		t.Fatalf("heatmap plot missing: %v", tt.Texts())
	}
}

func TestSpectrumHoverReadoutsAndLeaveClears(t *testing.T) {
	s := NewSpectrumPlot()
	s.SetSpectrum([]float64{0, 1, 2, 1, 0}, 1000)
	s.SetOverlays([]SpectrumOverlay{{Amplitudes: []float64{0, 0, 5, 0, 0}, MaxHz: 1000, Color: ui.RGB(1, 2, 3), Label: "CH2 · ref"}})
	s.SetPrimaryLabel("CH1 · sig")
	tt := ui.NewTester(func(ctx *ui.Context) { s.View(ctx) }, 800, 500)
	tt.Frame()
	area, ok := tt.Find("One-sided spectrum")
	if !ok {
		t.Fatal("plot missing")
	}
	tt.Move(area.X+area.W*0.5, area.Y+area.H*0.5)
	tt.Frame()
	hz, hovered := s.HoverFrequency()
	if !hovered || math.Abs(hz-500) > 1e-6 {
		t.Fatalf("hover = %g Hz, %v; want 500", hz, hovered)
	}
	readouts := s.HoverReadouts()
	if len(readouts) != 2 {
		t.Fatalf("readouts = %d, want 2: %+v", len(readouts), readouts)
	}
	if readouts[0].Label != "CH1 · sig" || !readouts[0].Valid || math.Abs(readouts[0].Value-2) > 1e-9 {
		t.Fatalf("primary readout = %+v", readouts[0])
	}
	if readouts[1].Label != "CH2 · ref" || math.Abs(readouts[1].Value-5) > 1e-9 {
		t.Fatalf("overlay readout = %+v", readouts[1])
	}
	// MyGo does not deliver pointer-leave to HandleInput; the View build clears
	// the hover once the area is no longer hovered.
	tt.Move(area.X-40, area.Y-40)
	tt.Frame()
	if _, ok := s.HoverFrequency(); ok {
		t.Fatal("hover survived pointer leaving the plot")
	}
	if got := s.HoverReadouts(); len(got) != 0 {
		t.Fatalf("readouts after leave = %+v", got)
	}
}

func TestSpectrumVisiblePeakMarkersCoordinates(t *testing.T) {
	s := NewSpectrumPlot()
	n := 101
	bins := make([]float64, n)
	// Three peaks at 10 Hz, 30 Hz, 50 Hz over a 100 Hz axis.
	bins[10] = 4
	bins[30] = 2
	bins[50] = 1
	// Plus small noise below the 5% significance floor.
	bins[70] = 0.05
	s.SetSpectrum(bins, 100)
	tt := ui.NewTester(func(ctx *ui.Context) { s.View(ctx) }, 800, 500)
	tt.Frame()
	peaks := s.VisiblePeaks()
	if len(peaks) != 3 {
		t.Fatalf("peaks = %d, want 3: %+v", len(peaks), peaks)
	}
	// Sorted by amplitude, so 10 Hz (4), 30 Hz (2), 50 Hz (1).
	if peaks[0].Index != 10 || math.Abs(peaks[0].X-0.1) > 1e-9 || peaks[0].Amplitude != 4 {
		t.Fatalf("first peak = %+v", peaks[0])
	}
	if peaks[1].Index != 30 || math.Abs(peaks[1].X-0.3) > 1e-9 {
		t.Fatalf("second peak = %+v", peaks[1])
	}
	// Y is normalized against lineBounds hi = 4*1.05.
	wantY := (4.0 - 0) / (4.0 * 1.05)
	if math.Abs(peaks[0].Y-wantY) > 1e-9 {
		t.Fatalf("peak Y = %g, want %g", peaks[0].Y, wantY)
	}
	// Zooming narrows the visible band: only the 30 Hz and 50 Hz peaks remain.
	s.SetFrequencyRange(20, 60, false)
	tt.Frame()
	peaks = s.VisiblePeaks()
	if len(peaks) != 2 || peaks[0].Frequency != 30 || peaks[1].Frequency != 50 {
		t.Fatalf("zoomed peaks = %+v", peaks)
	}
}

func TestSpectrumAutoDecibelsAdaptsAndManualForces(t *testing.T) {
	s := NewSpectrumPlot()
	s.SetSpectrum([]float64{0, 0.5, 1, 0.01}, 100)
	if !s.SetAutoDecibels(true, 1) {
		t.Fatal("auto dB rejected")
	}
	lo1, hi1 := s.ResolvedDBLimits()
	if !s.AutoDecibels() || !(hi1 > lo1) || hi1-lo1 > 130 {
		t.Fatalf("auto dB limits = %g..%g auto=%v", lo1, hi1, s.AutoDecibels())
	}
	// A much quieter frame adapts instead of being pinned below a fixed -120 dB.
	s.SetSpectrum([]float64{0, 0.0001, 0.0002, 0}, 100)
	lo2, hi2 := s.ResolvedDBLimits()
	if hi2 >= hi1-20 || !(hi2 > lo2) {
		t.Fatalf("auto dB did not follow the frame: frame1=%g..%g frame2=%g..%g", lo1, hi1, lo2, hi2)
	}
	// Manual bounds remain verbatim and disable auto mode.
	if !s.SetDecibels(true, -40, 0, 1) || s.AutoDecibels() {
		t.Fatal("manual dB did not leave auto mode")
	}
	if lo, hi := s.ResolvedDBLimits(); lo != -40 || hi != 0 {
		t.Fatalf("manual dB bounds = %g..%g", lo, hi)
	}
	if !s.SetPowerDecibels(true, -10, 10, 1) || s.AutoDecibels() {
		t.Fatal("explicit power dB setup failed")
	}
	if lo, hi := s.ResolvedDBLimits(); lo != -10 || hi != 10 {
		t.Fatalf("power dB bounds = %g..%g", lo, hi)
	}
	if !s.SetAutoPowerDecibels(true, 1) || !s.AutoDecibels() || !s.powerDB {
		t.Fatal("auto power dB not enabled")
	}
}

func TestSpectrumLinearAxisHysteresisOnFallingPeak(t *testing.T) {
	s := NewSpectrumPlot()
	s.SetSpectrum([]float64{0, 10, 0}, 100)
	_, hi1 := s.lineBounds()
	if math.Abs(hi1-10*1.05) > 1e-9 {
		t.Fatalf("initial auto hi = %g", hi1)
	}
	// A falling peak decays smoothly instead of jumping to the new max.
	s.SetSpectrum([]float64{0, 5, 0}, 100)
	_, hi2 := s.lineBounds()
	if !(hi2 < hi1) || !(hi2 > 5*1.05) {
		t.Fatalf("falling peak jumped: %g -> %g (target %g)", hi1, hi2, 5*1.05)
	}
	s.SetSpectrum([]float64{0, 1, 0}, 100)
	_, hi3 := s.lineBounds()
	if !(hi3 < hi2) || !(hi3 >= 1*1.05) {
		t.Fatalf("second falling peak = %g from %g", hi3, hi2)
	}
	// A rising peak is followed immediately.
	s.SetSpectrum([]float64{0, 8, 0}, 100)
	_, hi4 := s.lineBounds()
	if math.Abs(hi4-8*1.05) > 1e-9 {
		t.Fatalf("rising peak not followed immediately: %g, want %g", hi4, 8*1.05)
	}
}
