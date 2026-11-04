package uikit

import (
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/oneo-me/onevra/source/components"
)

// ScopeFrame is one received frame. Time is supplied by the caller, making
// replay deterministic. Values are in channel order; missing values are gaps.
type ScopeFrame struct {
	Time   time.Time
	Values []float64
}

// Scope is a time-based rolling plot. All methods, including PushFrame, must
// run on the UI thread. The caller must invalidate the window after updates.
// Use NewScope; its zero value is not usable.
type Scope struct {
	channels    *Chart
	window      time.Duration
	times       []time.Time
	values      [][]float32
	head, count int
	xs          []float32
	ys          [][]float32
	bx, by      [][]float32
	points      [][][2]float32
	lo, hi      float64
	cursors     [2]float64
	cursorSet   [2]bool
	nextCursor  int
	plotWidth   float32
	// OnLegendClick receives the zero-based channel index after visibility toggles.
	OnLegendClick func(int)
}

// NewScope creates a plot with a fixed time window and a bounded frame ring.
// Nonpositive arguments use 20 channels, a 10 second window, and 2000 frames.
// If capacity is reached before the time window expires, oldest frames leave.
func NewScope(channels int, window time.Duration, capacity int) *Scope {
	if channels <= 0 {
		channels = DefaultChannels
	}
	if window <= 0 {
		window = 10 * time.Second
	}
	if capacity <= 0 {
		capacity = DefaultPointsPerChannel
	}
	s := &Scope{channels: NewChart(channels, 1), window: window, times: make([]time.Time, capacity), values: make([][]float32, channels), xs: make([]float32, capacity), ys: make([][]float32, channels), bx: make([][]float32, channels), by: make([][]float32, channels), points: make([][][2]float32, channels)}
	for i := range s.values {
		s.values[i] = make([]float32, capacity)
		s.ys[i] = make([]float32, capacity)
	}
	return s
}

// PushFrame copies a frame into the ring. Equal timestamps retain arrival
// order; a zero or earlier timestamp is rejected without changing the plot.
// NaN, infinity, missing values, and float32 overflow become gaps.
func (s *Scope) PushFrame(frame ScopeFrame) bool {
	if frame.Time.IsZero() {
		return false
	}
	if s.count > 0 && frame.Time.Before(s.times[(s.head-1+len(s.times))%len(s.times)]) {
		return false
	}
	s.times[s.head] = frame.Time
	for i := range s.values {
		v := float32(math.NaN())
		if i < len(frame.Values) {
			v = float32(frame.Values[i])
			if math.IsInf(float64(v), 0) {
				v = float32(math.NaN())
			}
		}
		s.values[i][s.head] = v
	}
	s.head = (s.head + 1) % len(s.times)
	if s.count < len(s.times) {
		s.count++
	}
	return true
}

// Clear removes all frames and cursors and permits a new timestamp sequence.
func (s *Scope) Clear() {
	s.head, s.count = 0, 0
	s.cursors = [2]float64{}
	s.cursorSet = [2]bool{}
	s.nextCursor = 0
}

// CursorTimes returns the A and B cursor timestamps. A zero time means that
// cursor has not been placed. Plot clicks alternate between A and B; cursor
// positions stay fixed while their timestamps follow the displayed window.
func (s *Scope) CursorTimes() (a, b time.Time) {
	if s.count == 0 {
		return
	}
	end := s.times[(s.head-1+len(s.times))%len(s.times)]
	start := end.Add(-s.window)
	if s.cursorSet[0] {
		a = start.Add(time.Duration(s.cursors[0] * float64(s.window)))
	}
	if s.cursorSet[1] {
		b = start.Add(time.Duration(s.cursors[1] * float64(s.window)))
	}
	return
}

// Window returns the duration ending at the newest received timestamp.
func (s *Scope) Window() time.Duration { return s.window }

// SetWindow changes the visible time window without discarding frames.
// Nonpositive durations are rejected.
func (s *Scope) SetWindow(window time.Duration) bool {
	if window <= 0 {
		return false
	}
	s.window = window
	return true
}

// ChannelCount returns the number of channels.
func (s *Scope) ChannelCount() int { return s.channels.ChannelCount() }

// Channel returns the channel settings, or nil for an invalid index.
func (s *Scope) Channel(i int) *Channel { return s.channels.Channel(i) }

// Visible reports whether a channel is drawn.
func (s *Scope) Visible(i int) bool { return s.channels.Visible(i) }

// SetVisible changes visibility without discarding samples.
func (s *Scope) SetVisible(i int, visible bool) { s.channels.SetVisible(i, visible) }

// layout uses relative time so wall-clock precision is retained. Frames older
// than the window are excluded; the window does not advance while input stops.
func (s *Scope) layout() int {
	s.lo, s.hi = math.Inf(1), math.Inf(-1)
	if s.count == 0 {
		s.lo, s.hi = -1, 1
		return 0
	}
	end := s.times[(s.head-1+len(s.times))%len(s.times)]
	start := end.Add(-s.window)
	first := (s.head - s.count + len(s.times)) % len(s.times)
	n := 0
	for j := 0; j < s.count; j++ {
		idx := (first + j) % len(s.times)
		if s.times[idx].Before(start) {
			continue
		}
		s.xs[n] = float32(float64(s.times[idx].Sub(start)) / float64(s.window))
		for k := range s.values {
			v := s.values[k][idx]
			s.ys[k][n] = v
			if s.Visible(k) && !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) {
				s.lo = math.Min(s.lo, float64(v))
				s.hi = math.Max(s.hi, float64(v))
			}
		}
		n++
	}
	if s.lo > s.hi {
		s.lo, s.hi = -1, 1
	}
	return n
}

func (s *Scope) ticks() []chart.Tick {
	ticks := make([]chart.Tick, xTicks)
	for i := range ticks {
		at := float32(i) / float32(xTicks-1)
		seconds := -s.window.Seconds() * (1 - float64(at))
		if i == xTicks-1 {
			seconds = 0
		}
		ticks[i] = chart.Tick{At: at, Value: seconds, Label: strconv.FormatFloat(seconds, 'f', -1, 64) + "s"}
	}
	return ticks
}

// View builds the native plot and clickable legend for the current frame.
func (s *Scope) View(ctx *ui.Context) ui.Element {
	n := s.layout()
	y := s.yScale()
	th := ctx.Theme()
	ticks := s.ticks()
	axes := chart.Axes{Left: y.Ticks(yTicks), Bottom: ticks, Label: func(_ chart.Side, t chart.Tick) {
		components.Text(ctx, t.Label).FontSize(10).TextColor(th.TextMuted).NoWrap()
	}}
	return ui.Column(ctx).Fill().Gap(10).Children(func() {
		chart.Plot(ctx, axes, func(area ui.Element) {
			area.Label("Oscilloscope plot").Description("Click to place cursors A and B alternately").HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind != ui.InputPointerDown || ev.Button != 0 || s.count == 0 || s.plotWidth <= 0 {
					return false
				}
				at := math.Max(0, math.Min(1, float64(ev.X/s.plotWidth)))
				s.cursors[s.nextCursor] = at
				s.cursorSet[s.nextCursor] = true
				s.nextCursor = 1 - s.nextCursor
				return true
			}).Draw(func(p *ui.Painter, r ui.Rect) {
				s.plotWidth = r.W
				p.Fill(r, th.Background, 4)
				for _, t := range y.Ticks(yTicks) {
					at := chart.Y(r, t.At)
					p.Line(r.X, at, r.X+r.W, at, 1, th.Border)
				}
				for _, t := range ticks {
					at := chart.X(r, t.At)
					p.Line(at, r.Y, at, r.Y+r.H, 1, th.Border)
				}
				s.draw(p, r, y, n)
				if s.count > 0 {
					for i, cursor := range s.cursors {
						if s.cursorSet[i] {
							x := chart.X(r, float32(cursor))
							if i == 0 {
								p.Line(x, r.Y, x, r.Y+r.H, 2, th.Accent)
							} else {
								for y := r.Y; y < r.Y+r.H; y += 10 {
									p.Line(x, y, x, min(y+6, r.Y+r.H), 2, th.Accent)
								}
							}
						}
					}
				}
			})
		}).Gap(8).Grow(1)
		s.channels.legend(ctx, s.OnLegendClick)
	})
}

func (s *Scope) yScale() chart.Linear {
	lo, hi := s.lo, s.hi
	if !(hi > lo) {
		padding := math.Max(1, math.Abs(lo)*0.01)
		lo -= padding
		hi += padding
	}
	return chart.NewLinear(lo, hi).Nice(yTicks)
}

// segments visits each contiguous run of finite samples independently.
func (s *Scope) segments(k, n, cols int, visit func([]float32, []float32)) {
	for start := 0; start < n; {
		for start < n && (math.IsNaN(float64(s.ys[k][start])) || math.IsInf(float64(s.ys[k][start]), 0)) {
			start++
		}
		end := start
		for end < n && !math.IsNaN(float64(s.ys[k][end])) && !math.IsInf(float64(s.ys[k][end]), 0) {
			end++
		}
		if end-start == 1 {
			visit(s.xs[start:end], s.ys[k][start:end])
		} else if end-start >= 2 {
			px, py := chart.MinMax(s.bx[k], s.by[k], s.xs[start:end], s.ys[k][start:end], cols)
			s.bx[k], s.by[k] = px, py
			visit(px, py)
		}
		start = end
	}
}

func (s *Scope) draw(p *ui.Painter, r ui.Rect, y chart.Linear, n int) {
	cols := int(math.Ceil(float64(r.W * p.Scale())))
	if n == 0 || cols <= 0 {
		return
	}
	p.Clip(r, 0, func() {
		for k := range s.values {
			if !s.Visible(k) {
				continue
			}
			s.segments(k, n, cols, func(px, py []float32) {
				pts := s.points[k][:0]
				for i, x := range px {
					pts = append(pts, [2]float32{chart.X(r, x), chart.Y(r, y.At(float64(py[i])))})
				}
				s.points[k] = pts
				if len(pts) == 1 {
					p.Fill(ui.Rect{X: pts[0][0] - 2.5, Y: pts[0][1] - 2.5, W: 5, H: 5}, s.channels.Color(k), 2.5)
				} else {
					p.StrokePolyline(pts, 2, s.channels.Color(k))
				}
			})
		}
	})
}
