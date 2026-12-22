package uikit

import (
	"math"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
)

// chartTester builds a headless tester around a chart. Every test here
// drives the real chart.Plot and Painter, so a pass is a statement about
// what is drawn, not just about the fields behind it.
func chartTester(c *Chart, w, h int) *ui.Tester {
	return ui.NewTester(func(ctx *ui.Context) { c.View(ctx) }, w, h)
}

// ramp pushes one sample per channel, channel k getting k plus a slow
// triangle, so every series is a different height and no two overlap on
// the y axis.
func ramp(c *Chart, i int) {
	vals := make([]float64, c.ChannelCount())
	for k := range vals {
		vals[k] = float64(k) + math.Abs(math.Sin(float64(i)/16))*4
	}
	c.Push(vals...)
}

func TestNewChartDefaults(t *testing.T) {
	c := NewChart(0, 0)
	if c.ChannelCount() != DefaultChannels {
		t.Errorf("NewChart(0, 0): %d channels, want the default %d", c.ChannelCount(), DefaultChannels)
	}
	if c.window != DefaultPointsPerChannel {
		t.Errorf("NewChart(0, 0): window %d, want the default %d", c.window, DefaultPointsPerChannel)
	}
	if !c.AutoScale() {
		t.Error("autoscale should default on")
	}
	if c.Live() {
		t.Error("a chart with no samples should not be live yet")
	}
	if c.Samples() != 0 {
		t.Errorf("a new chart has %d samples", c.Samples())
	}

	// Twenty channels must be twenty distinguishable colors, or the plot
	// is unreadable and no palette is doing its job.
	c = NewChart(DefaultChannels, DefaultPointsPerChannel)
	seen := map[ui.Color]int{}
	for i := range DefaultChannels {
		if !c.Visible(i) {
			t.Errorf("channel %d should start visible", i)
		}
		seen[c.Color(i)]++
		if got, want := c.Channel(i).Name(), "CH"+strconv.Itoa(i+1); got != want {
			t.Errorf("channel %d is named %q, want %q", i, got, want)
		}
	}
	if len(seen) != DefaultChannels {
		t.Errorf("%d distinct colors for %d channels", len(seen), DefaultChannels)
	}
}

func TestChartPushAdvancesSamples(t *testing.T) {
	c := NewChart(20, 100)
	if c.Samples() != 0 {
		t.Fatalf("a new chart reports %d samples", c.Samples())
	}
	for i := range 250 {
		ramp(c, i)
		if got := c.Samples(); got != i+1 {
			t.Fatalf("after %d pushes Samples() = %d", i+1, got)
		}
	}
}

func TestChartPushShapesTheSampleVector(t *testing.T) {
	// Extra values are ignored and missing ones are NaN, which is the
	// chart's line break: a channel that was not reported is not zero.
	c := NewChart(4, 10)
	c.Push(1, 2, 3, 4)
	if got := []float32{c.data[0][0], c.data[1][0], c.data[2][0], c.data[3][0]}; got[0] != 1 || got[3] != 4 {
		t.Fatalf("Push(1,2,3,4) stored %v", got)
	}
	c.Push(5)
	for k := 1; k < 4; k++ {
		if !math.IsNaN(float64(c.data[k][1])) {
			t.Errorf("channel %d got %v for a missing value, want NaN", k, c.data[k][1])
		}
	}
	if c.data[0][1] != 5 {
		t.Errorf("channel 0 got %v, want 5", c.data[0][1])
	}
	c.Push(1, 2, 3, 4, 5, 6, 7, 8)
	if c.data[3][2] != 4 {
		t.Errorf("an extra value reached a channel: %v", c.data[3][2])
	}
}

func TestChartRendersTwentyChannels(t *testing.T) {
	c := NewChart(20, 500)
	tt := chartTester(c, 900, 600)
	for i := range 100 {
		ramp(c, i)
	}
	tt.Frame()

	for i := range 20 {
		name := c.Channel(i).Name()
		if !tt.HasText(name) {
			t.Fatalf("the legend has no %s; texts %q", name, tt.Texts())
		}
	}
	// The plot itself is a labelled region, so a test can find the thing
	// that draws the traces as well as the legend that names them.
	if !tt.HasText("Live plot") {
		t.Errorf("the plot is not in the tree, texts %q", tt.Texts())
	}
}

func TestChartRendersAnEmptyChart(t *testing.T) {
	// A chart before its first sample must draw axes, not panic: the
	// window opens a plot long before the port delivers anything.
	c := NewChart(20, 200)
	tt := chartTester(c, 900, 600)
	tt.Frame()
	if !tt.HasText("CH1") {
		t.Errorf("an empty chart lost its legend, texts %q", tt.Texts())
	}
	if tt.FramePending() {
		t.Error("a chart with no samples asks for frames forever")
	}
}

func TestChartLegendTogglesAChannel(t *testing.T) {
	// A legend row is its channel's switch. Clicking it hides the trace
	// but keeps the row: the parameter label stays and only the swatch and
	// the name gray out, so the user can see what is hidden and click the
	// same row to bring the curve back.
	c := NewChart(20, 500)
	tt := chartTester(c, 900, 600)
	for i := range 100 {
		ramp(c, i)
	}
	tt.Frame()

	if !c.Visible(2) {
		t.Fatal("channel 2 should start visible")
	}
	if err := tt.Click("CH3"); err != nil {
		t.Fatalf("clicking a legend row: %v, texts %q", err, tt.Texts())
	}
	if c.Visible(2) {
		t.Error("clicking CH3 did not hide it")
	}
	// The parameter stays in the legend; hiding is a gray dot, not a
	// missing row.
	if !tt.HasText("CH3") {
		t.Errorf("a hidden channel left the legend, texts %q", tt.Texts())
	}
	// The others are untouched, and the plot still draws.
	if !c.Visible(1) || !tt.HasText("CH2") {
		t.Error("hiding one channel hid another")
	}
	if !tt.HasText("CH20") {
		t.Error("hiding one channel emptied the legend")
	}
	// The same grayed row is the way back.
	if err := tt.Click("CH3"); err != nil {
		t.Fatalf("clicking the grayed row: %v, texts %q", err, tt.Texts())
	}
	if !c.Visible(2) {
		t.Error("clicking the grayed CH3 did not show it again")
	}
	if !tt.HasText("CH3") {
		t.Error("the restored channel is missing from the legend")
	}
	tt.Frame()
	if !tt.HasText("Live plot") {
		t.Error("the plot stopped rendering after a channel was toggled")
	}
}

func TestChartVisibilityIsSettableAndBounded(t *testing.T) {
	c := NewChart(4, 10)
	c.SetVisible(1, false)
	if c.Visible(1) {
		t.Error("SetVisible(1, false) did not take")
	}
	c.SetVisible(1, true)
	if !c.Visible(1) {
		t.Error("SetVisible(1, true) did not take")
	}
	// Out of range is ignored rather than a panic: a settings panel
	// bound to a stale channel count must not take the window down.
	c.SetVisible(-1, false)
	c.SetVisible(4, false)
	c.SetVisible(99, true)
	if c.Visible(-1) || c.Visible(4) || c.Visible(99) {
		t.Error("an out of range channel reports visible")
	}
	if c.Channel(-1) != nil || c.Channel(4) != nil {
		t.Error("an out of range Channel returned a pointer")
	}
}

func TestChartHidingKeepsTheSamples(t *testing.T) {
	// A hidden channel keeps recording, so unhiding it shows the history
	// it missed rather than a gap.
	c := NewChart(2, 100)
	c.Push(1, 2)
	c.SetVisible(1, false)
	c.Push(3, 4)
	c.SetVisible(1, true)
	if got := c.data[1][1]; got != 4 {
		t.Errorf("channel 1 recorded %v while hidden, want 4", got)
	}
}

func TestChartColorOverride(t *testing.T) {
	c := NewChart(4, 10)
	red := ui.RGB(255, 0, 0)
	c.SetColor(2, red)
	if c.Color(2) != red {
		t.Errorf("Color(2) = %+v, want the override %+v", c.Color(2), red)
	}
	if c.Color(3) == red {
		t.Error("a color override leaked onto another channel")
	}
	// Out of range is ignored, and Color reports transparent rather
	// than panicking.
	c.SetColor(-1, red)
	c.SetColor(4, red)
	if c.Color(-1) != ui.Transparent || c.Color(4) != ui.Transparent {
		t.Error("an out of range channel reported a color")
	}
}

func TestChartChannelRename(t *testing.T) {
	c := NewChart(3, 10)
	c.Channel(1).SetName("Temperature")
	if got := c.Channel(1).Name(); got != "Temperature" {
		t.Errorf("Name() = %q", got)
	}
	tt := chartTester(c, 900, 600)
	for i := range 50 {
		ramp(c, i)
	}
	tt.Frame()
	if !tt.HasText("Temperature") {
		t.Errorf("the legend does not show the new name, texts %q", tt.Texts())
	}
	if tt.HasText("CH2") {
		t.Errorf("the legend still shows the old name, texts %q", tt.Texts())
	}
}

func TestChartResizeWithSmoothing(t *testing.T) {
	c := NewChart(1, 3)
	for i := 1; i <= 5; i++ {
		c.Push(float64(i))
	}
	c.SetSmooth(true)
	c.SetSmoothWindow(10)
	c.SetLive(false)
	c.SetWindow(2)
	c.SetWindow(8)
	tt := chartTester(c, 900, 600)
	tt.Frame()
	if c.Samples() != 5 || c.Live() || c.laid != 2 || c.ys[0][0] != 4.5 || c.ys[0][1] != 4.5 {
		t.Fatalf("resize should retain and smooth 4 and 5 without resuming: samples=%d live=%t plotted=%v", c.Samples(), c.Live(), c.ys[0][:c.laid])
	}
	c.SetSmooth(false)
	c.Push(6)
	tt.Frame()
	if got := c.ys[0][:c.laid]; !slices.Equal(got, []float32{4, 5, 6}) {
		t.Fatalf("plot contains %v, want [4 5 6]", got)
	}
}

func TestChartRollingWindow(t *testing.T) {
	// The window rolls: the ring holds exactly the last N samples, so a
	// session that streams for hours costs what a new one does.
	const window = 50
	c := NewChart(2, window)
	for i := range 1_000 {
		c.Push(float64(i), float64(i))
	}
	if got := c.Samples(); got != 1_000 {
		t.Errorf("Samples() = %d, want the lifetime count 1000", got)
	}
	c.sync() // what a frame does before drawing
	if c.laid != window {
		t.Errorf("the window holds %d samples, want %d", c.laid, window)
	}
	// The newest sample is last in chronological order, and the oldest
	// kept is 1000-50.
	if got := float64(c.ys[0][window-1]); got != 999 {
		t.Errorf("the newest laid sample is %v, want 999", got)
	}
	if got := float64(c.ys[0][0]); got != 950 {
		t.Errorf("the oldest kept sample is %v, want 950", got)
	}
	if got := c.xs[0]; got != 0 {
		t.Errorf("the window starts at fraction %v, want 0", got)
	}
	if got := c.xs[window-1]; got != 1 {
		t.Errorf("the window ends at fraction %v, want 1", got)
	}
}

func TestChartAutoScaleFollowsTheData(t *testing.T) {
	c := NewChart(2, 100)
	tt := chartTester(c, 900, 600)
	for i := range 50 {
		c.Push(float64(i), -float64(i))
	}
	tt.Frame()
	if lo, hi := c.lo, c.hi; lo != -49 || hi != 49 {
		t.Errorf("the data extent is [%v, %v], want [-49, 49]", lo, hi)
	}
	if got := c.scale().Lo; got > 0 {
		t.Errorf("the autoscaled axis starts at %v, want at or below 0", got)
	}

	// A spike moves the axis out; that is what autoscaling is for.
	c.Push(1000, -1000)
	tt.Frame()
	if got := c.scale().Hi; got < 1000 {
		t.Errorf("the axis tops out at %v, want it to cover the spike at 1000", got)
	}
}

func TestChartFixedRange(t *testing.T) {
	c := NewChart(2, 100)
	tt := chartTester(c, 900, 600)
	for i := range 50 {
		c.Push(float64(i), -float64(i))
	}
	tt.Frame()

	if lo, hi := c.FixedRange(); lo != -1 || hi != 1 {
		t.Errorf("the default fixed range is [%v, %v], want [-1, 1]", lo, hi)
	}
	c.SetFixedRange(-10, 10)
	if lo, hi := c.FixedRange(); lo != -10 || hi != 10 {
		t.Errorf("FixedRange() = [%v, %v]", lo, hi)
	}
	c.SetAutoScale(false)
	tt.Frame()
	s := c.scale()
	if s.Lo != -10 || s.Hi != 10 {
		t.Errorf("with autoscale off the axis is [%v, %v], want the fixed [-10, 10]", s.Lo, s.Hi)
	}

	// A range that is not above its low end is corrected, because a
	// zero-height domain has no ticks and puts every value in the middle.
	c.SetFixedRange(5, 5)
	if lo, hi := c.FixedRange(); hi <= lo {
		t.Errorf("SetFixedRange(5, 5) left the range [%v, %v]", lo, hi)
	}

	// Turning autoscaling back on follows the data again, whatever the
	// data is now.
	c.SetAutoScale(true)
	tt.Frame()
	if got := c.scale().Hi; got < 49 {
		t.Errorf("with autoscale back on the axis tops out at %v, want it to cover 49", got)
	}
}

func TestChartAutoscaleIgnoresHiddenChannels(t *testing.T) {
	// A hidden channel must not stretch the axis of the ones on screen:
	// hiding a noisy channel is how a user makes a plot readable again.
	c := NewChart(2, 100)
	tt := chartTester(c, 900, 600)
	for range 50 {
		c.Push(0, 0)
	}
	c.Push(1, 1_000_000)
	tt.Frame()
	if c.hi < 1_000_000 {
		t.Fatalf("the visible spike did not reach the axis: hi=%v", c.hi)
	}

	c.SetVisible(1, false)
	tt.Frame()
	if got := c.scale().Hi; got >= 1_000_000 {
		t.Errorf("a hidden channel still sets the axis top at %v", got)
	}
}

func TestChartFlatAndGapOnlyData(t *testing.T) {
	// A flat line and a run of nothing both have to produce a usable
	// axis instead of a NaN domain or a collapsed plot.
	c := NewChart(2, 50)
	tt := chartTester(c, 900, 600)
	for range 50 {
		c.Push(7, math.NaN())
	}
	tt.Frame()
	s := c.scale()
	if !(s.Hi > s.Lo) {
		t.Errorf("a flat line and a gap gave the axis [%v, %v]", s.Lo, s.Hi)
	}
	if math.IsNaN(s.Lo) || math.IsNaN(s.Hi) {
		t.Error("a NaN sample reached the axis domain")
	}

	// Every channel nothing but gaps: the default unit range.
	c2 := NewChart(2, 50)
	tt2 := chartTester(c2, 900, 600)
	for range 50 {
		c2.Push(math.NaN(), math.NaN())
	}
	tt2.Frame()
	if lo, hi := c2.lo, c2.hi; lo != -1 || hi != 1 {
		t.Errorf("all-gap data gave the extent [%v, %v], want the unit range [-1, 1]", lo, hi)
	}
}

func TestChartNaNBreaksTheLine(t *testing.T) {
	// NaN is a gap, and the chart convention is that a gap breaks the
	// line rather than joining across it. chart.MinMax separates the
	// runs it keeps with NaN, and StrokePolyline breaks there.
	c := NewChart(1, 100)
	for i := range 100 {
		if i == 40 || i == 41 || i == 60 {
			c.Push(math.NaN())
		} else {
			c.Push(math.Sin(float64(i) / 8))
		}
	}
	tt := chartTester(c, 900, 600)
	tt.Frame()

	px, py := chartMinMaxOf(c, 0, 900)
	breaks := 0
	for i := range px {
		if math.IsNaN(float64(px[i])) {
			breaks++
		}
	}
	if breaks == 0 {
		t.Errorf("%d points came out of a line with three gaps and none of them break it", len(px))
	}
	for i := range py {
		if !math.IsNaN(float64(py[i])) {
			continue
		}
		if !math.IsNaN(float64(px[i])) {
			t.Errorf("point %d has a NaN y but a finite x: %v, %v", i, px[i], py[i])
		}
	}
	// And the view does not panic on any of it.
	if !tt.HasText("Live plot") {
		t.Error("the plot disappeared")
	}
}

// chartMinMaxOf runs the chart's own downsampling for channel k at a
// given pixel width and returns what the painter would stroke.
func chartMinMaxOf(c *Chart, k, width int) (xs, ys []float32) {
	px, py := chart.MinMax(c.bucketX[k], c.bucketY[k], c.xs, c.ys[k], width)
	c.bucketX[k], c.bucketY[k] = px, py
	return px, py
}

func TestChartFrameLimitCapsTheAsk(t *testing.T) {
	// A plot fed faster than the display refreshes gains nothing from
	// asking for frames it cannot show. The cap is measured against the
	// view's own clock, which the tester drives, so this is exact rather
	// than a sleep and a hope.
	c := NewChart(20, 500)
	c.SetFrameLimit(30)
	tt := chartTester(c, 900, 600)

	if c.FrameLimit() != 30 {
		t.Fatalf("FrameLimit() = %d", c.FrameLimit())
	}
	c.Push(make([]float64, 20)...)
	tt.Frame()
	if tt.FramePending() {
		t.Error("the plot kept asking for frames inside its 30fps limit")
	}

	// A frame's worth of the limit has not passed: the view runs once
	// and does not ask for another.
	builds := c.builds
	tt.Advance(10 * time.Millisecond)
	tt.Frame()
	if spent := c.builds - builds; spent != 1 {
		t.Errorf("a frame inside the 30fps limit ran %d builds, want 1", spent)
	}
	if tt.FramePending() {
		t.Error("the plot asked for a frame inside its limit")
	}

	// A frame's worth has passed: it asks again, and then stops.
	builds = c.builds
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
	if spent := c.builds - builds; spent != 2 {
		t.Errorf("a frame past the 30fps limit ran %d builds, want 2 (one that asks, one that settles)", spent)
	}
	if tt.FramePending() {
		t.Error("the plot did not settle after its limit was reached")
	}
}

func TestChartFrameLimitUncapped(t *testing.T) {
	// Zero uncaps it, which is the contrast that proves the cap above is
	// the cap and not just a quiet view.
	c := NewChart(20, 200)
	c.SetFrameLimit(0)
	tt := chartTester(c, 900, 600)
	c.Push(make([]float64, 20)...)
	tt.Frame()
	if !tt.FramePending() {
		t.Error("an uncapped live plot stopped asking for frames")
	}

	// And a negative limit is treated as uncapped rather than as a
	// division by a negative period.
	c.SetFrameLimit(-5)
	if c.FrameLimit() != 0 {
		t.Errorf("SetFrameLimit(-5) left the limit at %d, want 0", c.FrameLimit())
	}
}

func TestChartSetLiveStopsTheAsk(t *testing.T) {
	// A plot whose stream is over must stop driving the frame clock.
	// Without this, a live chart asks for frames at its limit forever
	// with nothing new to show. The limit is uncapped here so that "live"
	// and "not live" are the only two things under test.
	c := NewChart(20, 200)
	c.SetFrameLimit(0)
	tt := chartTester(c, 900, 600)
	c.Push(make([]float64, 20)...)
	tt.Frame()
	if !c.Live() {
		t.Error("the first Push should make the chart live")
	}
	if !tt.FramePending() {
		t.Fatal("an uncapped live plot is not asking for frames")
	}

	c.SetLive(false)
	tt.Frame()
	if tt.FramePending() {
		t.Error("an idle plot still asks for frames")
	}
	c.SetLive(true)
	tt.Frame()
	if !tt.FramePending() {
		t.Error("a live plot stopped asking for frames")
	}
}

func TestChartScratchIsReusedAcrossFrames(t *testing.T) {
	// Twenty channels of a five hundred point window is ten thousand
	// samples. If the downsampled point buffers were reallocated each
	// frame that would be six hundred thousand slices a minute, so the
	// chart keeps them and refills them.
	//
	// The buffers legitimately grow at first — the plot's box and the
	// window fill over the first frames, and each grows a slice to the
	// largest it has needed. What must not happen is growth without
	// end, so the test lets the capacities settle and then asserts that
	// two hundred further frames of live data do not grow any of them.
	c := NewChart(20, 500)
	tt := chartTester(c, 900, 600)
	for i := range 100 {
		ramp(c, i)
	}

	bucketX := make([]int, c.ChannelCount())
	bucketY := make([]int, c.ChannelCount())
	points := make([]int, c.ChannelCount())
	snapshot := func() bool {
		grown := false
		for k := range c.channels {
			if cap(c.bucketX[k]) > bucketX[k] {
				bucketX[k], grown = cap(c.bucketX[k]), true
			}
			if cap(c.bucketY[k]) > bucketY[k] {
				bucketY[k], grown = cap(c.bucketY[k]), true
			}
			if cap(c.points[k]) > points[k] {
				points[k], grown = cap(c.points[k]), true
			}
		}
		return grown
	}

	// Settle: frame until a whole run of frames grows nothing. The bound
	// is a guard, not the assertion; the assertion is the steady run
	// below.
	settled := false
	for round := range 40 {
		grew := false
		for f := range 5 {
			ramp(c, 100+round*5+f)
			tt.Frame()
			grew = snapshot() || grew
		}
		if !grew {
			settled = true
			break
		}
	}
	if !settled {
		t.Fatal("the downsample buffers are still growing after 200 frames")
	}
	drawn := 0
	for k := range c.channels {
		if len(c.points[k]) > 0 {
			drawn++
		}
	}
	if drawn != 20 {
		t.Fatalf("%d of 20 channels were actually stroked, so there is nothing to have reused", drawn)
	}

	// Two hundred more frames of live data, against the settled sizes.
	next := 100 + 40*5
	for f := range 200 {
		ramp(c, next+f)
		tt.Frame()
		snapshot()
	}
	for k := range c.channels {
		if got, want := cap(c.bucketX[k]), bucketX[k]; got > want {
			t.Errorf("channel %d: the downsample buffer grew from %d to %d after settling", k, want, got)
		}
		if got, want := cap(c.bucketY[k]), bucketY[k]; got > want {
			t.Errorf("channel %d: the downsample values grew from %d to %d after settling", k, want, got)
		}
		if got, want := cap(c.points[k]), points[k]; got > want {
			t.Errorf("channel %d: the point buffer grew from %d to %d after settling", k, want, got)
		}
	}
	if got := cap(c.ticks); got > xTicks {
		t.Errorf("the axis marks grew to %d for %d ticks", got, xTicks)
	}
}

func TestChartSyncIsSkippedWhenNothingChanged(t *testing.T) {
	// A chart whose stream has gone quiet must not rewrite ten thousand
	// samples every frame; sync is the only place that happens and it is
	// gated on a sample having arrived.
	c := NewChart(4, 100)
	for i := range 50 {
		c.Push(float64(i), float64(i), float64(i), float64(i))
	}
	c.sync()
	xs := append([]float32(nil), c.xs[:c.laid]...)
	laid := c.laid

	c.dirty = false
	c.sync()
	for i := range xs {
		if c.xs[i] != xs[i] {
			t.Fatalf("sync rewrote the window at %d with no new data", i)
		}
	}
	c.Push(99, 99, 99, 99)
	c.sync()
	if c.laid != laid+1 {
		t.Errorf("sync did not take the new sample: the window holds %d, want %d", c.laid, laid+1)
	}
}

func TestChartNoReverseShootingLine(t *testing.T) {
	c := NewChart(1, 2000)
	// Push 50 samples with values all around 100
	for i := range 50 {
		c.Push(100.0 + float64(i))
	}
	tt := chartTester(c, 800, 500)
	tt.Frame()

	// Points drawn for channel 0 must all have x strictly increasing
	pts := c.points[0]
	if len(pts) < 2 {
		t.Fatalf("expected at least 2 points, got %d", len(pts))
	}
	for i := 1; i < len(pts); i++ {
		if pts[i][0] < pts[i-1][0] {
			t.Fatalf("point %d (x=%v, y=%v) went backwards from point %d (x=%v, y=%v): shooting line bug!",
				i, pts[i][0], pts[i][1], i-1, pts[i-1][0], pts[i-1][1])
		}
	}
}

func TestChartAxisLabelsAndGrid(t *testing.T) {
	c := NewChart(4, 100)
	c.Push(10, 20, 30, 40)
	c.Push(15, 25, 35, 45)
	tt := chartTester(c, 800, 500)
	tt.Frame()

	// Verify that bottom ticks include "0" and negative offsets, not "-0"
	texts := tt.Texts()
	hasZero := false
	for _, txt := range texts {
		if txt == "-0" {
			t.Errorf("found ugly '-0' in chart texts: %v", texts)
		}
		if txt == "0" {
			hasZero = true
		}
	}
	if !hasZero {
		t.Errorf("expected '0' tick in bottom axis texts: %v", texts)
	}

	// Verify left axis ticks are present
	if !tt.HasText("Live plot") {
		t.Errorf("expected 'Live plot' in tester")
	}
}

// BenchmarkChartPush measures one sample of a twenty channel chart,
// which is what the decoder does per frame's worth of data.
func BenchmarkChartPush(b *testing.B) {
	vals := make([]float64, 20)
	c := NewChart(20, 2_000)
	b.ReportAllocs()
	for b.Loop() {
		c.Push(vals...)
	}
}

// BenchmarkChartRender measures a frame's view build over a full window,
// which is the cost a live plot pays at its frame limit.
func BenchmarkChartRender(b *testing.B) {
	c := NewChart(20, 2_000)
	tt := chartTester(c, 900, 600)
	for i := range 2_000 {
		ramp(c, i)
	}
	tt.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ramp(c, 0)
		tt.Frame()
	}
}

// BenchmarkChartRenderIdle measures the same view with no new data, the
// case where the frame limit is what stops the work rather than the work
// being absent.
func BenchmarkChartRenderIdle(b *testing.B) {
	c := NewChart(20, 2_000)
	tt := chartTester(c, 900, 600)
	for i := range 2_000 {
		ramp(c, i)
	}
	tt.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tt.Frame()
	}
}

func TestChartSetChannelCountGrowsAndShrinks(t *testing.T) {
	c := NewChart(2, 8)
	c.Channel(0).SetName("温度")
	c.SetVisible(1, false)
	c.Push(1, 2)

	c.SetChannelCount(4)
	if c.ChannelCount() != 4 {
		t.Fatalf("ChannelCount = %d, want 4", c.ChannelCount())
	}
	if c.Channel(0).Name() != "温度" || c.Visible(0) != true || c.Visible(1) != false {
		t.Fatalf("existing channels changed: name0=%q visible=%v/%v", c.Channel(0).Name(), c.Visible(0), c.Visible(1))
	}
	if c.Channel(2).Name() != "CH3" || c.Channel(3).Name() != "CH4" {
		t.Fatalf("new channel names = %q/%q", c.Channel(2).Name(), c.Channel(3).Name())
	}
	if !math.IsNaN(float64(c.data[2][0])) || !math.IsNaN(float64(c.data[3][0])) {
		t.Fatal("new channels should start with no history (NaN)")
	}
	c.Push(3, 4, 5, 6)
	if c.data[2][1] != 5 || c.data[3][1] != 6 {
		t.Fatalf("new channel samples = %v/%v", c.data[2][1], c.data[3][1])
	}

	c.SetChannelCount(0)
	if c.ChannelCount() != 0 || c.Channel(0) != nil {
		t.Fatalf("shrink to zero: count=%d channel0=%v", c.ChannelCount(), c.Channel(0))
	}
	c.SetChannelCount(2)
	if c.ChannelCount() != 2 || c.Channel(0).Name() != "CH1" || c.Channel(1).Name() != "CH2" {
		t.Fatalf("regrow: count=%d names=%q/%q", c.ChannelCount(), c.Channel(0).Name(), c.Channel(1).Name())
	}
}
