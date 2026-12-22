package uikit

import (
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/oneo-me/onevra/source/components"
)

const (
	// DefaultChannels is how many channels a serial debug tool usually
	// watches: enough to cover a typical multi-axis sensor or PWM bank,
	// few enough that twenty lines are still readable.
	DefaultChannels = 20

	// DefaultPointsPerChannel is the rolling window each channel keeps.
	// At 2000 points a 900px-wide plot is already oversampled by more
	// than two to one, which is where chart.MinMax stops losing detail,
	// so more points would cost memory and downsampling work for nothing
	// visible.
	DefaultPointsPerChannel = 2000

	// yTicks is how many grid lines and left-axis labels the plot aims
	// for. Five divides a typical range into readable steps without
	// crowding a 600px-tall panel.
	yTicks = 5

	// xTicks is how many marks the bottom axis carries.
	xTicks = 5

	// seriesWidth is the stroke width of a channel, in DIPs. Two is thin
	// enough that twenty overlapping series stay distinguishable and
	// thick enough to see on a high-DPI display.
	seriesWidth = 2.0

	// legendGap is the spacing between a legend row's swatch and its name.
	legendGap = 6

	// swatch is the size of the color chip beside a legend row's name.
	swatch = 10.0

	// panelGap is the spacing between the plot and the legend.
	panelGap = 8
)

// Channel is one plotted series' own settings: the name shown in the
// legend, whether it is drawn at all, and the color it is drawn in. A
// Chart owns its channels and hands out pointers into them, so
// ch.SetName on the pointer returned by Chart.Channel mutates that
// channel of that chart.
//
// Channels are not safe for concurrent use, same as their Chart.
type Channel struct {
	// name is the label the legend shows and SetName replaces.
	name string

	// visible is whether View strokes this channel's trace. The legend
	// lists every channel regardless: a hidden channel keeps its row, with
	// a gray swatch and a gray name, so it stays discoverable and one click
	// brings it back.
	visible bool

	// color is the stroke color; SetColor overrides the palette.
	color ui.Color
}

// Name returns the channel's legend label.
func (ch *Channel) Name() string { return ch.name }

// SetName sets the channel's legend label, which the legend shows from
// the next frame. Names are not used as element keys — a Chart gives
// each legend row its own stable key — so a name may be duplicated or
// changed freely.
func (ch *Channel) SetName(s string) { ch.name = s }

// Color returns the channel's stroke color.
func (ch *Channel) Color() ui.Color { return ch.color }

// SetColor overrides the channel's stroke color.
func (ch *Channel) SetColor(c ui.Color) { ch.color = c }

// Chart plots N channels of streaming samples in one live plot. Each
// channel keeps a rolling window of the last pointsPerChannel samples
// in a fixed-size ring, so a session that streams for hours holds the
// same memory as one that just started.
//
// A Chart is not safe for concurrent use. Push writes the sample rings
// that the next frame reads with no lock at all, so call it on the
// thread that builds the view — from win.Update, not from a reader
// goroutine. See the package doc.
//
// The zero value is not usable; call NewChart.
type Chart struct {
	// channels are the series and their settings, in index order.
	channels []Channel

	// window is how many samples each ring holds.
	window int

	// data is the per-channel ring: data[k][i] is channel k's sample at
	// ring position i. head is the next position written, so once the
	// ring is full the oldest sample is at head and the newest at
	// head-1.
	data [][]float32
	head int

	// samples is how many samples have been pushed in total, past the
	// window as much as within it.
	samples  int
	retained int

	// xs and ys[k] are the window laid out as plot fractions — x from 0
	// to 1 across the window, y through the current scale — which is
	// what chart.MinMax and chart.X/chart.Y take. They are filled from
	// the rings by sync and reused, never reallocated per frame.
	xs []float32
	ys [][]float32

	// laid is how many samples xs and ys currently hold: the window
	// once full, and fewer while the chart fills up.
	laid int

	// lo and hi are the extremes of the visible channels' latest
	// window, computed by sync so that autoscaling costs nothing on a
	// frame where no sample arrived.
	lo, hi float64

	// dirty is whether a sample has arrived since the last sync.
	dirty bool

	// auto is whether the y axis follows the data or uses fixed.
	auto bool

	// fixLo and fixHi are the fixed y range, used when auto is false.
	fixLo, fixHi float64

	// xAuto is whether the x axis follows the rolling window, or the fixed
	// sample-offset range fixXLo..fixXHi (0 = newest sample).
	xAuto          bool
	fixXLo, fixXHi float64

	// frameLimit caps how often View asks for another frame, in frames
	// per second; 0 means uncapped.
	frameLimit int

	// asked is when View last asked for a frame, for the frame limit.
	asked time.Time

	// live is whether View asks for frames at all. It starts false and
	// becomes true with the first sample, so an empty chart costs
	// nothing; see SetLive.
	live bool

	// The scratch below is reused every frame. It is the difference
	// between a live plot and a garbage collector problem: twenty
	// channels of a 2000-point window is 40000 samples, and allocating
	// the downsampled point buffers for each of them on each of 60
	// frames a second would be 2.4M slices a minute. chart.MinMax
	// documents that it appends to dst[:0] for exactly this reason.

	// bucketX and bucketY[k] hold the per-pixel-column extremes that
	// chart.MinMax reduces a channel to.
	bucketX, bucketY [][]float32

	// points[k] holds the reduced series as window coordinates for
	// StrokePolyline.
	points [][][2]float32

	// ticks is the bottom axis's marks, reused so the axis does not
	// allocate a slice per frame.
	ticks []chart.Tick

	// builds counts View calls, for tests that assert a frame budget.
	// The chart itself never reads it.
	builds int

	// lineWidth is the stroke width of series lines in DIPs (default 2.0).
	lineWidth float32

	// showGrid controls whether grid lines are drawn (default true).
	showGrid bool

	// showPoints controls whether data points (dots) are drawn along curves (default false).
	showPoints bool

	// showAxisValues controls whether axis numeric labels are drawn (default true).
	showAxisValues bool

	// smooth controls whether moving-average smoothing is enabled (default false).
	smooth bool

	// smoothWindow is the moving-average window size (default 10, min 2).
	smoothWindow int

	// scratchPrefix is reused during smoothing calculations without allocation.
	scratchPrefix []float64
}

// NewChart returns a chart of channels series, each keeping a rolling
// window of pointsPerChannel samples. The channels are named CH1, CH2
// and so on and all start visible, each with a color of the palette.
// SetName and SetVisible are how a caller changes either.
//
// A channels or pointsPerChannel of zero or less is replaced by
// DefaultChannels and DefaultPointsPerChannel. Neither is a valid
// configuration for a plot, and silently substituting a zero-channel
// chart would hide a wiring mistake at the cost of an empty screen that
// looks like a broken one.
func NewChart(channels, pointsPerChannel int) *Chart {
	if channels <= 0 {
		channels = DefaultChannels
	}
	if pointsPerChannel <= 0 {
		pointsPerChannel = DefaultPointsPerChannel
	}

	c := &Chart{
		channels:       make([]Channel, channels),
		window:         pointsPerChannel,
		data:           make([][]float32, channels),
		xs:             make([]float32, pointsPerChannel),
		ys:             make([][]float32, channels),
		bucketX:        make([][]float32, channels),
		bucketY:        make([][]float32, channels),
		points:         make([][][2]float32, channels),
		auto:           true,
		fixLo:          -1,
		fixHi:          1,
		xAuto:          true,
		fixXLo:         -1000,
		fixXHi:         0,
		frameLimit:     DefaultFrameLimit,
		lineWidth:      2.0,
		showGrid:       true,
		showPoints:     false,
		showAxisValues: true,
		smooth:         false,
		smoothWindow:   10,
	}
	for k := range c.channels {
		c.channels[k] = Channel{
			name:    "CH" + strconv.Itoa(k+1),
			visible: true,
			color:   palette(k),
		}
		c.data[k] = make([]float32, pointsPerChannel)
		c.ys[k] = make([]float32, pointsPerChannel)
		c.bucketX[k] = nil
		c.bucketY[k] = nil
		c.points[k] = nil
	}
	return c
}

// DefaultFrameLimit is the frames-per-second cap NewChart starts with.
// 60 is the usual refresh rate, so the plot follows its data at screen
// speed without spinning the CPU on a plot that has stopped moving.
const DefaultFrameLimit = 60

// Push records one sample per channel and advances the window. Values
// past ChannelCount are ignored; a channel with no value of its own is
// recorded as NaN, which is the chart convention for a break in the
// line — a missing sample is not zero, and drawing it as zero would
// invent a spike that the device never sent. The same is true of a
// value that is already NaN or infinite.
//
// Push must be called on the thread that builds the view.
func (c *Chart) Push(values ...float64) {
	n := len(c.channels)
	for k := 0; k < n; k++ {
		var v float32
		if k < len(values) {
			v = float32(values[k])
		} else {
			v = float32(math.NaN())
		}
		c.data[k][c.head] = v
	}
	c.head = (c.head + 1) % c.window
	c.retained = min(c.retained+1, c.window)
	if c.samples < math.MaxInt {
		c.samples++
	}
	c.live = true
	c.dirty = true
}

// Samples returns how many samples have been pushed in total. It is not
// bounded by the window: past it, it counts every sample ever received,
// which is what a "have I received anything" or a throughput readout
// wants.
func (c *Chart) Samples() int { return c.samples }

// Window returns the rolling window size.
func (c *Chart) Window() int { return c.window }

// SetWindow changes the rolling window capacity and keeps the newest samples.
func (c *Chart) SetWindow(n int) {
	if n <= 0 || n == c.window {
		return
	}
	kept := min(c.retained, n)
	first := (c.head - kept + c.window) % c.window
	tail := min(kept, c.window-first)
	for k, old := range c.data {
		row := make([]float32, n)
		copy(row, old[first:first+tail])
		copy(row[tail:kept], old[:kept-tail])
		c.data[k] = row
		c.ys[k] = make([]float32, n)
	}
	c.window = n
	c.xs = make([]float32, n)
	c.head, c.retained = kept%n, kept
	c.dirty = true
}

// Clear clears all buffered samples.
func (c *Chart) Clear() {
	for k := range c.data {
		for i := range c.data[k] {
			c.data[k][i] = float32(math.NaN())
		}
	}
	c.head = 0
	c.laid = 0
	c.samples, c.retained = 0, 0
	c.live = false
	c.dirty = true
}

// ChannelCount returns how many channels the chart has.
func (c *Chart) ChannelCount() int { return len(c.channels) }

// SetChannelCount grows or shrinks the chart to n channels. Existing
// channels keep their names, colors, visibility and samples; newly added
// channels start visible with palette colors and no history (NaN), so a
// channel discovered mid-stream does not paint a fake line through the
// past. n may be zero.
func (c *Chart) SetChannelCount(n int) {
	if n < 0 {
		n = 0
	}
	if n == len(c.channels) {
		return
	}
	old := len(c.channels)
	if n > old {
		for k := old; k < n; k++ {
			row := make([]float32, c.window)
			for i := range row {
				row[i] = float32(math.NaN())
			}
			c.channels = append(c.channels, Channel{
				name:    "CH" + strconv.Itoa(k+1),
				visible: true,
				color:   palette(k),
			})
			c.data = append(c.data, row)
			c.ys = append(c.ys, make([]float32, c.window))
			c.bucketX = append(c.bucketX, nil)
			c.bucketY = append(c.bucketY, nil)
			c.points = append(c.points, nil)
		}
	} else {
		c.channels = c.channels[:n]
		c.data = c.data[:n]
		c.ys = c.ys[:n]
		c.bucketX = c.bucketX[:n]
		c.bucketY = c.bucketY[:n]
		c.points = c.points[:n]
	}
	c.dirty = true
}

// Channel returns channel i, or nil if i is out of range. The pointer is
// valid until SetChannelCount changes the channel set.
func (c *Chart) Channel(i int) *Channel {
	if i < 0 || i >= len(c.channels) {
		return nil
	}
	return &c.channels[i]
}

// Visible reports whether channel i is stroked.
func (c *Chart) Visible(i int) bool {
	if i < 0 || i >= len(c.channels) {
		return false
	}
	return c.channels[i].visible
}

// SetVisible shows or hides channel i. A hidden channel stops being
// stroked but keeps its legend row, grayed out, so the plot still leaves
// it one click away; its samples keep being recorded, so unhiding it
// shows the history it missed rather than a gap. Out of range indices are
// ignored.
func (c *Chart) SetVisible(i int, on bool) {
	if i < 0 || i >= len(c.channels) {
		return
	}
	if c.channels[i].visible == on {
		return
	}
	c.channels[i].visible = on
	c.dirty = true // the autoscaled range is over the visible channels
}

// Color returns the color channel i is drawn in, or ui.Transparent if i
// is out of range.
func (c *Chart) Color(i int) ui.Color {
	if i < 0 || i >= len(c.channels) {
		return ui.Transparent
	}
	return c.channels[i].color
}

// SetColor overrides the color channel i is drawn in, for a settings
// panel that lets the user match a series to its physical wire. A
// ui.Color of zero is not special: use SetVisible to hide a channel.
func (c *Chart) SetColor(i int, col ui.Color) {
	if i < 0 || i >= len(c.channels) {
		return
	}
	c.channels[i].color = col
}

// AutoScale reports whether the y axis follows the data's extent.
func (c *Chart) AutoScale() bool { return c.auto }

// SetAutoScale turns autoscaling on or off. With it off the y axis uses
// the fixed range last set by SetFixedRange, which is how a user reads
// absolute values on a slowly drifting signal instead of a plot that
// rescales itself under their eyes.
func (c *Chart) SetAutoScale(on bool) { c.auto = on }

// FixedRange returns the y range used when autoscaling is off. It is
// (-1, 1) until SetFixedRange says otherwise.
func (c *Chart) FixedRange() (lo, hi float64) { return c.fixLo, c.fixHi }

// SetFixedRange sets the y range used when autoscaling is off. A hi that
// is not above lo is corrected to lo+1, because a zero-height domain
// would make every value map to the middle of the plot and the axis
// would have no ticks to show.
func (c *Chart) SetFixedRange(lo, hi float64) {
	if math.IsNaN(lo) || math.IsNaN(hi) || math.IsInf(lo, 0) || math.IsInf(hi, 0) {
		return
	}
	if !(hi > lo) {
		hi = lo + 1
	}
	c.fixLo, c.fixHi = lo, hi
}

// XAutoScale reports whether the x axis follows the rolling window.
func (c *Chart) XAutoScale() bool { return c.xAuto }

// SetXAutoScale selects between the automatic rolling x axis and the fixed
// sample-offset range.
func (c *Chart) SetXAutoScale(on bool) {
	if c.xAuto == on {
		return
	}
	c.xAuto = on
	c.dirty = true
}

// FixedXRange returns the fixed x range, in sample offsets where 0 is the
// newest sample and negative values are older.
func (c *Chart) FixedXRange() (lo, hi float64) { return c.fixXLo, c.fixXHi }

// SetXFixedRange sets the x range used when the x axis is not automatic. A
// hi that is not above lo leaves a usable unit range instead of an empty plot.
func (c *Chart) SetXFixedRange(lo, hi float64) {
	if math.IsNaN(lo) || math.IsNaN(hi) || math.IsInf(lo, 0) || math.IsInf(hi, 0) {
		return
	}
	if !(hi > lo) {
		hi = lo + 1
	}
	if c.fixXLo == lo && c.fixXHi == hi {
		return
	}
	c.fixXLo, c.fixXHi = lo, hi
	c.dirty = true
}

// xBounds returns the sample-offset range the x axis currently covers.
func (c *Chart) xBounds() (lo, hi float64) {
	if !c.xAuto {
		return c.fixXLo, c.fixXHi
	}
	if c.laid >= 2 {
		return -float64(c.laid - 1), 0
	}
	return 0, 1
}

// LineWidth returns the stroke width of series lines.
func (c *Chart) LineWidth() float32 { return c.lineWidth }

// SetLineWidth sets the stroke width of series lines (1.0 to 5.0).
func (c *Chart) SetLineWidth(w float32) {
	if w < 1.0 {
		w = 1.0
	} else if w > 5.0 {
		w = 5.0
	}
	c.lineWidth = w
}

// ShowGrid reports whether grid lines are rendered.
func (c *Chart) ShowGrid() bool { return c.showGrid }

// SetShowGrid sets whether grid lines are rendered.
func (c *Chart) SetShowGrid(show bool) { c.showGrid = show }

// ShowPoints reports whether vertices are drawn as dots.
func (c *Chart) ShowPoints() bool { return c.showPoints }

// SetShowPoints sets whether vertices are drawn as dots.
func (c *Chart) SetShowPoints(show bool) { c.showPoints = show }

// ShowAxisValues reports whether numeric axis values are shown.
func (c *Chart) ShowAxisValues() bool { return c.showAxisValues }

// SetShowAxisValues sets whether numeric axis values are shown.
func (c *Chart) SetShowAxisValues(show bool) { c.showAxisValues = show }

// Smooth reports whether moving-average smoothing is enabled.
func (c *Chart) Smooth() bool { return c.smooth }

// SetSmooth toggles moving-average smoothing.
func (c *Chart) SetSmooth(smooth bool) { c.smooth = smooth; c.dirty = true }

// SmoothWindow returns the moving-average window.
func (c *Chart) SmoothWindow() int { return c.smoothWindow }

// SetSmoothWindow sets the moving-average window (min 2).
func (c *Chart) SetSmoothWindow(w int) {
	if w < 2 {
		w = 2
	}
	c.smoothWindow = w
	c.dirty = true
}

// FrameLimit returns the frames-per-second cap on how often the plot
// asks for a frame; 0 means uncapped.
func (c *Chart) FrameLimit() int { return c.frameLimit }

// SetFrameLimit caps how often View asks for another frame, in frames
// per second; 0 uncaps it. A plot fed faster than the display refreshes
// gains nothing from asking for frames it cannot show, and on a laptop
// that is the difference between a quiet CPU and a hot one.
//
// The cap is enforced against the view's own clock, c.Now(), which a
// headless tester drives with tt.Advance — so the behavior is testable
// without sleeping.
func (c *Chart) SetFrameLimit(n int) {
	if n < 0 {
		n = 0
	}
	c.frameLimit = n
}

// Live reports whether the chart asks for frames of its own accord. It
// becomes true with the first Push.
func (c *Chart) Live() bool { return c.live }

// SetLive stops or resumes the chart asking for frames of its own
// accord. This is the caller-facing end of the frame budget: a window
// should turn it off when the port closes and no sample will ever
// arrive again, because a live plot otherwise keeps asking for frames
// at its frame limit forever with nothing to show for them. Turning it
// off does not stop the chart drawing — the app's own invalidations
// still redraw it — it only stops the plot driving the frame clock.
//
// Note that this is an addition to the component's brief rather than a
// part of it; it is here because a chart with no way to go idle has no
// honest frame budget.
func (c *Chart) SetLive(on bool) { c.live = on }

// sync lays the rings out as plot fractions, oldest sample first. It is
// the only place the ring's wrap-around is untangled, and it runs only
// when a sample has actually arrived, so a chart whose stream has gone
// quiet redraws without touching 40000 samples.
func (c *Chart) sync() {
	if !c.dirty {
		return
	}
	c.dirty = false

	c.laid = c.retained
	first := (c.head - c.laid + c.window) % c.window

	n := c.laid
	if n == 0 {
		return
	}
	// The window is plotted from its oldest sample at 0 to its newest at
	// 1, so the trace scrolls leftwards as new samples arrive. A fixed x
	// range maps the same sample offsets into the configured window instead.
	den := float32(n - 1)
	if n == 1 {
		den = 1
	}
	xLo, xHi := c.xBounds()
	xSpan := xHi - xLo
	inXRange := func(i int) bool {
		if c.xAuto {
			return true
		}
		offset := float64(i - (n - 1))
		return offset >= xLo && offset <= xHi
	}
	for i := range n {
		if c.xAuto {
			c.xs[i] = float32(i) / den
			continue
		}
		offset := float64(i - (n - 1))
		frac := (offset - xLo) / xSpan
		if frac < 0 {
			frac = 0
		} else if frac > 1 {
			frac = 1
		}
		c.xs[i] = float32(frac)
	}

	lo, hi := math.Inf(1), math.Inf(-1)
	for k := range c.channels {
		row, ys := c.data[k], c.ys[k]
		// Only what the legend shows counts towards the range: a hidden
		// channel must not stretch the axis of the ones on screen.
		for i := range n {
			v := row[(first+i)%c.window]
			ys[i] = v
			if c.channels[k].visible && inXRange(i) {
				// NaN is a gap, not an extreme; counting it would put
				// the range at NaN and empty the plot.
				if !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) {
					lo, hi = math.Min(lo, float64(v)), math.Max(hi, float64(v))
				}
			}
		}
	}

	// Apply moving average smoothing if enabled
	if c.smooth && c.smoothWindow >= 2 && n >= 2 {
		if cap(c.scratchPrefix) < n+1 {
			c.scratchPrefix = make([]float64, n+1)
		}
		prefix := c.scratchPrefix[:n+1]
		half := c.smoothWindow / 2
		for k := range c.channels {
			if !c.channels[k].visible {
				continue
			}
			ys := c.ys[k]
			prefix[0] = 0
			for i := 0; i < n; i++ {
				val := float64(ys[i])
				if math.IsNaN(val) || math.IsInf(val, 0) {
					val = 0
				}
				prefix[i+1] = prefix[i] + val
			}
			for i := 0; i < n; i++ {
				start := max(0, i-half)
				end := min(n, i+half+1)
				count := end - start
				if count > 0 {
					ys[i] = float32((prefix[end] - prefix[start]) / float64(count))
				}
			}
		}
	}

	// A fixed x window hides samples outside it as gaps, so a trace that
	// leaves the configured axis does not pile up against the plot edge.
	if !c.xAuto {
		for k := range c.channels {
			ys := c.ys[k]
			for i := range n {
				if !inXRange(i) {
					ys[i] = float32(math.NaN())
				}
			}
		}
	}

	if lo > hi {
		// Nothing visible, or nothing but gaps: a unit range around zero
		// is a plot with axes rather than a blank one.
		lo, hi = -1, 1
	}
	c.lo, c.hi = lo, hi
}

// scale returns the y scale for this frame.
func (c *Chart) scale() chart.Linear {
	lo, hi := c.lo, c.hi
	if c.auto {
		if !(hi > lo) {
			// A flat signal, or no samples yet: give the axis a unit of
			// range around the value so the trace has somewhere to sit
			// instead of collapsing onto one horizontal line.
			lo, hi = lo-0.5, hi+0.5
		}
		// Nice rounds the domain out to round numbers so the tick labels
		// are the values a reader expects (0, 5, 10 rather than
		// 0.037, 0.061), and so the axis does not jitter while the data
		// streams.
		return chart.NewLinear(lo, hi).Nice(yTicks)
	}
	if !(c.fixHi > c.fixLo) {
		hi = lo + 1
	} else {
		lo, hi = c.fixLo, c.fixHi
	}
	return chart.NewLinear(lo, hi)
}

// ask reports whether the plot may ask for another frame, and records
// the ask. The cap is measured against the view's own clock, c.Now(),
// which is what makes it testable: a headless tester's clock stands
// still until tt.Advance moves it, so a test drives the limit exactly
// instead of sleeping and hoping.
func (c *Chart) ask(now time.Time) bool {
	if !c.live {
		return false
	}
	if c.frameLimit <= 0 {
		c.asked = now
		return true
	}
	period := time.Duration(float64(time.Second) / float64(c.frameLimit))
	if !c.asked.IsZero() && now.Sub(c.asked) < period {
		return false
	}
	c.asked = now
	return true
}

// View builds the plot and its legend. It is called every frame and
// returns a new element each time; nothing about it is stored.
func (c *Chart) View(ctx *ui.Context) ui.Element {
	c.builds++
	c.sync()

	// Asking for a frame is what tells the runtime another one is due.
	// The ask goes through the frame limit, so a plot fed faster than
	// the display refreshes does not spin asking for frames it cannot
	// show; SetLive(false) stops it entirely once the stream is over.
	if c.ask(ctx.Now()) {
		ctx.AnimationFrame()
	}

	y := c.scale()
	// Every color the plot draws with is the frame theme's, so the chart
	// belongs to the palette the window installed (Onevra's light or dark
	// one) rather than asserting a palette of its own.
	th := ctx.Theme()

	axes := chart.Axes{}
	if c.showAxisValues {
		axes = chart.Axes{
			Left:   y.Ticks(yTicks),
			Bottom: c.bottomTicks(),
			Label: func(side chart.Side, t chart.Tick) {
				components.Text(ctx, t.Label).
					FontSize(10).
					TextColor(th.TextMuted).
					NoWrap()
			},
		}
	}

	return ui.Column(ctx).
		Fill().
		Gap(10).
		Children(func() {
			// Children collects whatever the closure builds, so the
			// plot's value is deliberately dropped: storing or returning
			// an element is the mistake MyGo's single build pass forbids.
			chart.Plot(ctx, axes, func(area ui.Element) {
				area.Label("Live plot").
					Description("Rolling window of every visible channel; click a legend row to toggle its channel").
					Draw(func(p *ui.Painter, r ui.Rect) {
						c.drawGrid(p, r, y, th)
						c.drawSeries(p, r, y)
					})
			}).Gap(8).Grow(1)

			// Subtle hairline divider separating axis numbers from channel legend
			ui.Box(ctx).Height(1).Background(th.Border).Margin(2, 0)

			c.legend(ctx, nil)
		})
}

// bottomTicks returns the bottom axis's marks, reusing c.ticks so the
// axis costs no slice per frame. They mark the window, not absolute
// time: the leftmost kept sample at 0 and the newest at 1, because a
// rolling window has no fixed left edge for a tick to name.
func (c *Chart) bottomTicks() []chart.Tick {
	if cap(c.ticks) < xTicks {
		c.ticks = make([]chart.Tick, xTicks)
	}
	ticks := c.ticks[:xTicks]
	if !c.xAuto {
		lo, hi := c.xBounds()
		for k := range ticks {
			at := float32(k) / float32(xTicks-1)
			value := lo + (hi-lo)*float64(at)
			ticks[k] = chart.Tick{
				At:    at,
				Value: value,
				Label: strconv.FormatFloat(value, 'g', 6, 64),
			}
		}
		return ticks
	}
	for k := range ticks {
		at := float32(k) / float32(xTicks-1)
		back := float64(c.laid) * (1 - float64(at))
		rounded := math.Round(back)
		var label string
		if rounded <= 0 {
			label = "0"
		} else {
			label = "-" + strconv.FormatFloat(rounded, 'f', 0, 64)
		}
		ticks[k] = chart.Tick{
			At:    at,
			Value: back,
			Label: label,
		}
	}
	return ticks
}

// drawGrid paints the horizontal grid lines and the zero line in the frame
// theme's own colors, so the plot belongs to the app rather than asserting a
// palette: t.Border is the muted line a grid is made of, and t.Accent marks the
// baseline a signed signal is read against.
func (c *Chart) drawGrid(p *ui.Painter, r ui.Rect, y chart.Linear, th *ui.Theme) {
	// The plot sits on the theme's page surface, one step behind the card.
	p.Fill(r, th.Background, 4)

	// Subdued visible grid lines in the theme hairline color.
	if c.showGrid {
		gridColor := th.Border
		for _, tick := range y.Ticks(yTicks) {
			at := chart.Y(r, tick.At)
			p.Line(r.X, at, r.X+r.W, at, 1, gridColor)
		}
		for _, tick := range c.bottomTicks() {
			at := chart.X(r, tick.At)
			p.Line(at, r.Y, at, r.Y+r.H, 1, gridColor)
		}
	}

	if c.lo <= 0 && c.hi >= 0 && !c.auto {
		// Zero baseline in the theme accent.
		at := chart.Y(r, y.At(0))
		p.Line(r.X, at, r.X+r.W, at, 1.5, th.Accent)
	}

	// Crisp visible coordinate axes.
	axisColor := th.Border.Mix(th.Text, 0.35)
	// Left vertical Y-axis line
	p.Line(r.X, r.Y, r.X, r.Y+r.H, 1.5, axisColor)
	// Bottom horizontal X-axis line
	p.Line(r.X, r.Y+r.H, r.X+r.W, r.Y+r.H, 1.5, axisColor)
	// Top and Right frame borders
	p.Line(r.X, r.Y, r.X+r.W, r.Y, 1, th.Border)
	p.Line(r.X+r.W, r.Y, r.X+r.W, r.Y+r.H, 1, th.Border)

	// Inward tick marks on axes for clear instrument calibration feel
	for _, tick := range y.Ticks(yTicks) {
		at := chart.Y(r, tick.At)
		p.Line(r.X, at, r.X+5, at, 1.5, axisColor)
	}
	for _, tick := range c.bottomTicks() {
		at := chart.X(r, tick.At)
		p.Line(at, r.Y+r.H-5, at, r.Y+r.H, 1.5, axisColor)
	}
}

// drawSeries strokes every visible channel, reduced to one min and one
// max per pixel column so a 2000-point window costs about as much to
// draw as a 900-point one, and so a spike narrower than a pixel still
// shows.
//
// Every slice it writes into is the chart's own, reused across frames:
// chart.MinMax appends to dst[:0] and points[k] is truncated and refilled,
// which is what keeps twenty channels allocation-stable.
func (c *Chart) drawSeries(p *ui.Painter, r ui.Rect, y chart.Linear) {
	if c.laid < 2 {
		return
	}
	// ceil(r.W * Scale) is the plot's width in device pixels, which is
	// what MinMax buckets by; the scale factor matters on a HiDPI screen.
	cols := int(math.Ceil(float64(r.W * p.Scale())))
	if cols <= 0 {
		return
	}

	lw := c.lineWidth
	if lw <= 0 {
		lw = 2.0
	}

	p.Clip(r, 0, func() {
		for k := range c.channels {
			if !c.channels[k].visible {
				continue
			}
			// Slicing to [:c.laid] guarantees that unpopulated trailing zeroes are NOT passed,
			// preventing reverse lines jumping to (0, 0).
			px, py := chart.MinMax(c.bucketX[k], c.bucketY[k], c.xs[:c.laid], c.ys[k][:c.laid], cols)
			c.bucketX[k], c.bucketY[k] = px, py

			// pts[:0] then append reuses the backing array: the
			// previous frame's points, overwritten, not new ones.
			pts := c.points[k][:0]
			for i, x := range px {
				// A NaN separator between two runs of defined samples
				// maps to a NaN point, and StrokePolyline breaks the
				// line there, which is the chart convention for a
				// missing sample.
				pts = append(pts, [2]float32{chart.X(r, x), chart.Y(r, y.At(float64(py[i])))})
			}
			c.points[k] = pts
			p.StrokePolyline(pts, lw, c.channels[k].color)

			// Draw points if showPoints is enabled
			if c.showPoints {
				for _, pt := range pts {
					if !math.IsNaN(float64(pt[0])) && !math.IsNaN(float64(pt[1])) {
						p.Fill(ui.Rect{X: pt[0] - 2.5, Y: pt[1] - 2.5, W: 5, H: 5}, c.channels[k].color, 2.5)
					}
				}
			}
		}
	})
}

// legend lists every channel as a row that toggles it: a legend entry that
// is also its switch needs no checkbox column and no second control to keep
// in sync.
//
// A hidden channel keeps its row — only the swatch and the name turn gray —
// because a legend entry that disappeared would leave the user no way back
// from the legend, and no way to see which series the plot is omitting.
// Each row is keyed by channel index, so rows keep their identity while
// labels change.
func (c *Chart) legend(ctx *ui.Context, onClick func(int)) ui.Element {
	th := ctx.Theme()
	rows := ui.Row(ctx.Key("uikit-legend")).Wrap().Gap(8).AlignItems(ui.Center)
	for k := range c.channels {
		ch := &c.channels[k]
		// The closure captures copies, not the channel pointer: the row is
		// built once per frame from the values this frame decided on.
		i, name, visible := k, ch.name, ch.visible
		swatchColor, nameColor := ch.color, th.Text
		tip := "点击隐藏 " + name
		if !visible {
			// Gray is the whole signal: the dot loses its series color and
			// the name loses its emphasis, while the label itself stays.
			swatchColor, nameColor = th.TextMuted, th.TextMuted
			tip = "点击显示 " + name
		}
		rows.Children(func() {
			ui.Row(ctx.Key("uikit-legend-" + strconv.Itoa(i))).
				Gap(legendGap).
				AlignItems(ui.Center).
				Label(name).
				Tooltip(tip).
				OnClick(func() {
					c.SetVisible(i, !c.Visible(i))
					if onClick != nil {
						onClick(i)
					}
				}).
				Children(func() {
					ui.Box(ctx).Size(swatch, swatch).Radius(3).Background(swatchColor)
					components.Text(ctx, name).FontSize(11).Bold().TextColor(nameColor).SingleLine()
				})
		})
	}
	return rows
}

// palette returns the default color of series i: the golden-angle hue
// sequence at high saturation, which spreads consecutive channels as far
// apart as the color wheel allows. An evenly spaced hue wheel looks
// tidy in a list but puts neighbors three apart on adjacent channels of
// a 20-series plot, and the golden angle does not. The lightness
// alternates as well so that two hues which do land close still differ
// in value on a bad display.
func palette(i int) ui.Color {
	const (
		golden = 0.6180339887498949
		sat    = 0.85
		val    = 0.95
	)
	hue := math.Mod(float64(i)*golden, 1)
	light := val
	if i%2 == 1 {
		light = val * 0.72
	}
	return hsv(hue, sat, light)
}

// hsv converts HSV (all 0..1) to an opaque ui.Color.
func hsv(h, s, v float64) ui.Color {
	h = math.Mod(h, 1) * 6
	i := math.Floor(h)
	f := h - i
	p := v * (1 - s)
	q := v * (1 - f*s)
	t := v * (1 - (1-f)*s)
	var r, g, b float64
	switch int(i) % 6 {
	case 0:
		r, g, b = v, t, p
	case 1:
		r, g, b = q, v, p
	case 2:
		r, g, b = p, v, t
	case 3:
		r, g, b = p, q, v
	case 4:
		r, g, b = t, p, v
	case 5:
		r, g, b = v, p, q
	}
	return ui.RGBA(uint8(r*255+0.5), uint8(g*255+0.5), uint8(b*255+0.5), 1)
}
