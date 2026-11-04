package uikit

import (
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/oneo-me/onevra/source/components"
)

// SpectrumMode selects the one-sided spectrum or its time-frequency history.
type SpectrumMode int

const (
	SpectrumLine SpectrumMode = iota
	SpectrumHeatmap
)

// SpectrumPlot displays uniformly spaced one-sided linear amplitudes. Mutate it
// on the UI thread, and request a redraw after changing data. Its zero value is
// usable. It does not calculate an FFT.
type SpectrumPlot struct {
	mode                    SpectrumMode
	amplitudes              []float64
	referenceBins           []float64
	referenceMaxHz          float64
	history                 [][]float64
	historyOrigin           time.Time
	windowSeconds           float64
	historyDescription      string
	maxHz, interval         float64
	db, logFrequency        bool
	powerDB                 bool
	dbMin, dbMax, reference float64
	freqMin, freqMax        float64
	selectedHz              float64
	selected                bool
	plotWidth, plotHeight   float32
}

// NewSpectrumPlot creates an empty spectrum plot.
func NewSpectrumPlot() *SpectrumPlot { return &SpectrumPlot{} }

// SetSpectrum copies bins from DC through maxHz, inclusive. maxHz must be
// finite and positive; an invalid value clears the frequency scale. A single
// bin is positioned at DC. Invalid or negative amplitudes are gaps.
func (s *SpectrumPlot) SetSpectrum(amplitudes []float64, maxHz float64) {
	s.amplitudes = append(s.amplitudes[:0], amplitudes...)
	s.maxHz = spectrumPositive(maxHz)
}

// SetReference copies a frozen line spectrum with its own frequency scale.
// Pass nil or an invalid maxHz to clear it. Reference bins follow the same
// validity rules as SetSpectrum and are shown only in line mode.
func (s *SpectrumPlot) SetReference(amplitudes []float64, maxHz float64) {
	if len(amplitudes) == 0 || spectrumPositive(maxHz) == 0 {
		s.referenceBins, s.referenceMaxHz = nil, 0
		return
	}
	s.referenceBins = append(s.referenceBins[:0], amplitudes...)
	s.referenceMaxHz = maxHz
}

// CaptureReference freezes the current line spectrum. It clears the reference
// if no spectrum or valid frequency scale is available.
func (s *SpectrumPlot) CaptureReference() { s.SetReference(s.amplitudes, s.maxHz) }

// ClearReference removes the frozen curve.
func (s *SpectrumPlot) ClearReference() { s.SetReference(nil, 0) }

// SetHistory copies equally spaced slices ordered oldest to newest. Each row
// spans DC through maxHz, inclusive; rows may have different bin counts.
// intervalSeconds is the elapsed time between adjacent slices. Invalid scale
// values clear their respective scales. Invalid or negative cells are blank.
// Sample centers span the axes; edge cells are clipped at the plot boundary.
// A single time sample or frequency bin fills that dimension.
func (s *SpectrumPlot) SetHistory(history [][]float64, maxHz, intervalSeconds float64) {
	s.history = make([][]float64, len(history))
	for i, row := range history {
		s.history[i] = append([]float64(nil), row...)
	}
	s.maxHz, s.interval = spectrumPositive(maxHz), spectrumPositive(intervalSeconds)
	s.historyOrigin, s.windowSeconds, s.historyDescription = time.Time{}, 0, ""
}

// SetHistoryTiming labels the first displayed window center and analysis window
// duration. Times use the capture's time base, which may be synthetic.
func (s *SpectrumPlot) SetHistoryTiming(origin time.Time, windowSeconds float64, description string) {
	s.historyOrigin, s.windowSeconds, s.historyDescription = origin, spectrumPositive(windowSeconds), description
}

// SetMode selects which representation View draws. Unknown modes use the line.
func (s *SpectrumPlot) SetMode(mode SpectrumMode) { s.mode = mode }

// SetDecibels enables amplitude dB for the line and heatmap. Values are
// 20*log10(amplitude/reference). Both views use the configured display bounds,
// so the axis always matches the limits the caller set. Zero is a gap.
// Invalid arguments leave the configuration unchanged and return false.
func (s *SpectrumPlot) SetDecibels(enabled bool, minDB, maxDB, reference float64) bool {
	if enabled && (!spectrumFinite(minDB) || !spectrumFinite(maxDB) || maxDB <= minDB || spectrumPositive(reference) == 0) {
		return false
	}
	s.db, s.dbMin, s.dbMax, s.reference, s.powerDB = enabled, minDB, maxDB, reference, false
	return true
}

// SetPowerDecibels enables power dB for power or power spectral density data.
// Values are 10*log10(value/reference). Both views use the configured bounds.
// Reference must use the same units as the input. Zero is a line-plot gap. Invalid
// enabled configurations leave the previous configuration unchanged.
func (s *SpectrumPlot) SetPowerDecibels(enabled bool, minDB, maxDB, reference float64) bool {
	if !s.SetDecibels(enabled, minDB, maxDB, reference) {
		return false
	}
	s.powerDB = true
	return true
}

// SetFrequencyRange sets the visible frequency range, clipped to the data's
// maximum. Use (0, 0) to restore the automatic range. Log mode excludes DC;
// its automatic lower bound is the first positive bin across the active data.
func (s *SpectrumPlot) SetFrequencyRange(minHz, maxHz float64, logarithmic bool) bool {
	if !(minHz == 0 && maxHz == 0) && (!spectrumFinite(minHz) || !spectrumFinite(maxHz) || minHz < 0 || maxHz <= minHz || (logarithmic && minHz == 0)) {
		return false
	}
	s.freqMin, s.freqMax, s.logFrequency = minHz, maxHz, logarithmic
	return true
}

// SelectedFrequency returns the frequency selected by clicking the plot.
func (s *SpectrumPlot) SelectedFrequency() (float64, bool) { return s.selectedHz, s.selected }

// ClearSelection removes the frequency cursor.
func (s *SpectrumPlot) ClearSelection() { s.selected = false }

// AmplitudeAt returns the nearest line-spectrum bin and its actual frequency.
// Invalid bins and frequencies outside the data return false.
func (s *SpectrumPlot) AmplitudeAt(hz float64) (float64, float64, bool) {
	if len(s.amplitudes) == 0 || !spectrumFinite(hz) || hz < 0 || hz > s.maxHz || s.maxHz <= 0 {
		return 0, 0, false
	}
	i := 0
	if len(s.amplitudes) > 1 {
		i = int(math.Round(hz / s.maxHz * float64(len(s.amplitudes)-1)))
	}
	v := s.amplitudes[i]
	if !spectrumValid(v) {
		return 0, 0, false
	}
	f := 0.0
	if len(s.amplitudes) > 1 {
		f = float64(i) * s.maxHz / float64(len(s.amplitudes)-1)
	}
	return f, v, true
}
func spectrumFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func (s *SpectrumPlot) frequencyBounds() (float64, float64) {
	lo, hi := s.freqMin, s.freqMax
	if hi == 0 || hi > s.maxHz {
		hi = s.maxHz
	}
	if s.logFrequency && lo == 0 {
		n := len(s.amplitudes)
		if s.mode == SpectrumHeatmap {
			n = 0
			for _, row := range s.history {
				n = max(n, len(row))
			}
		}
		if n > 1 {
			lo = s.maxHz / float64(n-1)
		}
	}
	if hi <= lo || (s.logFrequency && lo <= 0) {
		return 0, 0
	}
	return lo, hi
}
func (s *SpectrumPlot) frequencyAt(at float64) float64 {
	lo, hi := s.frequencyBounds()
	if hi == 0 {
		return 0
	}
	if s.logFrequency {
		return math.Exp(math.Log(lo) + at*(math.Log(hi)-math.Log(lo)))
	}
	return lo + at*(hi-lo)
}
func (s *SpectrumPlot) frequencyPosition(hz float64) float64 {
	lo, hi := s.frequencyBounds()
	if hi == 0 || (s.logFrequency && hz <= 0) {
		return math.NaN()
	}
	if s.logFrequency {
		return (math.Log(hz) - math.Log(lo)) / (math.Log(hi) - math.Log(lo))
	}
	return (hz - lo) / (hi - lo)
}
func (s *SpectrumPlot) decibels(v float64) float64 {
	if v == 0 {
		return math.Inf(-1)
	}
	factor := 20.0
	if s.powerDB {
		factor = 10
	}
	return factor * (math.Log10(v) - math.Log10(s.reference))
}

func (s *SpectrumPlot) level(v, peak float64) float64 {
	if !s.db {
		return v / peak
	}
	return math.Max(0, math.Min(1, (s.decibels(v)-s.dbMin)/(s.dbMax-s.dbMin)))
}
func (s *SpectrumPlot) frequencyTicks() []chart.Tick {
	if _, hi := s.frequencyBounds(); hi == 0 {
		return chart.NewLinear(0, 1).Ticks(5)
	}
	ticks := make([]chart.Tick, 5)
	for i := range ticks {
		at := float64(i) / 4
		f := s.frequencyAt(at)
		ticks[i] = chart.Tick{At: float32(at), Value: f, Label: spectrumNumber(f)}
	}
	return ticks
}

// lineBounds derives the drawn amplitude range. In dB the configured display
// range is used verbatim: a lower/upper limit the user typed must be the axis
// they see, not a silent auto-scale. Zero has no finite dB and is skipped.
func (s *SpectrumPlot) lineBounds() (float64, float64) {
	if s.db {
		return s.dbMin, s.dbMax
	}
	lo, hi := s.frequencyBounds()
	minValue, maxValue := math.Inf(1), math.Inf(-1)
	for _, curve := range []struct {
		bins  []float64
		maxHz float64
	}{{s.amplitudes, s.maxHz}, {s.referenceBins, s.referenceMaxHz}} {
		for i, v := range curve.bins {
			hz := 0.0
			if len(curve.bins) > 1 {
				hz = float64(i) * curve.maxHz / float64(len(curve.bins)-1)
			}
			if hi == 0 || hz < lo || hz > hi || !spectrumValid(v) {
				continue
			}
			minValue, maxValue = math.Min(minValue, v), math.Max(maxValue, v)
		}
	}
	if math.IsInf(minValue, 1) {
		return 0, 1
	}
	if maxValue == 0 {
		return 0, 1
	}
	return 0, maxValue * 1.05
}

func spectrumPositive(v float64) float64 {
	if v > 0 && !math.IsInf(v, 0) && !math.IsNaN(v) {
		return v
	}
	return 0
}
func spectrumValid(v float64) bool    { return v >= 0 && !math.IsNaN(v) && !math.IsInf(v, 0) }
func spectrumNumber(v float64) string { return strconv.FormatFloat(v, 'g', 4, 64) }
func spectrumMax(rows [][]float64) float64 {
	var max float64
	for _, row := range rows {
		for _, v := range row {
			if spectrumValid(v) && v > max {
				max = v
			}
		}
	}
	return max
}

// View builds a native MyGo plot with frequency, amplitude or time axes and a
// labeled linear-amplitude legend. No animation is scheduled automatically.
func (s *SpectrumPlot) View(ctx *ui.Context) ui.Element {
	th := ctx.Theme()
	heat := s.mode == SpectrumHeatmap
	peak := spectrumMax([][]float64{s.amplitudes, s.referenceBins})
	if heat {
		peak = 0
		lo, hi := s.frequencyBounds()
		if hi > lo {
			for _, row := range s.history {
				peak = math.Max(peak, s.spectrumHeatPeak(row, lo, hi))
			}
		}
	}
	scalePeak := peak
	if scalePeak == 0 {
		scalePeak = 1
	}
	yMax := scalePeak
	xMax := s.maxHz
	if heat {
		yMax = s.maxHz
		xMax = float64(max(0, len(s.history)-1)) * s.interval
	}
	if yMax == 0 {
		yMax = 1
	}
	if xMax == 0 && !heat {
		xMax = 1
	}
	lineMin, lineMax := s.lineBounds()
	yMin := 0.0
	if !heat {
		yMin, yMax = lineMin, lineMax
	}
	left := make([]chart.Tick, 5)
	bottom := make([]chart.Tick, 5)
	for i := range left {
		at := float64(i) / 4
		left[i] = chart.Tick{At: float32(at), Label: spectrumNumber(yMin + at*(yMax-yMin))}
		bottom[i] = chart.Tick{At: float32(at), Label: spectrumNumber(at * xMax)}
	}
	if heat {
		left = s.frequencyTicks()
		switch {
		case len(s.history) == 1:
			bottom = []chart.Tick{{At: 0.5, Label: "0 (center)"}}
		case xMax == 0:
			bottom = nil
		case !s.historyOrigin.IsZero():
			// Rows are window centers on the capture's time base; label the axis
			// with those times so the heatmap cannot claim a t=0 that moves.
			for i := range bottom {
				at := float64(i) / 4
				bottom[i].Label = s.historyOrigin.Add(time.Duration(at * xMax * float64(time.Second))).Format("15:04:05.000")
			}
		}
	} else {
		bottom = s.frequencyTicks()
	}
	return ui.Column(ctx).Fill().Gap(6).Children(func() {
		if heat {
			components.Text(ctx, "Frequency (Hz)").FontSize(11).TextColor(th.TextMuted)
		} else if s.db {
			label := "Amplitude (dB)"
			if s.powerDB {
				label = "Power (dB)"
			}
			components.Text(ctx, label).FontSize(11).TextColor(th.TextMuted)
		} else {
			components.Text(ctx, "Amplitude (linear)").FontSize(11).TextColor(th.TextMuted)
		}
		ui.Row(ctx).Grow(1).FillWidth().Gap(4).Children(func() {
			ui.Column(ctx).Width(55).FillHeight().Children(func() {
				for i := len(left) - 1; i >= 0; i-- {
					components.Text(ctx, left[i].Label).FontSize(10).TextColor(th.TextMuted).NoWrap()
					if i > 0 {
						ui.Box(ctx).Grow(1)
					}
				}
			})
			ui.Column(ctx).Grow(1).FillHeight().Gap(4).Children(func() {
				area := ui.Box(ctx).Grow(1).FillWidth()
				label := "One-sided spectrum"
				if heat {
					label = "Time-frequency heatmap"
				}
				area.Label(label).HandleInput(func(ev ui.InputEvent) bool {
					if ev.Kind != ui.InputPointerDown || ev.Button != 0 {
						return false
					}
					_, hi := s.frequencyBounds()
					if hi == 0 || s.plotWidth <= 0 || s.plotHeight <= 0 {
						return false
					}
					at := float64(ev.X / s.plotWidth)
					if heat {
						at = 1 - float64(ev.Y/s.plotHeight)
					}
					s.selectedHz, s.selected = s.frequencyAt(math.Max(0, math.Min(1, at))), true
					return true
				}).Draw(func(p *ui.Painter, r ui.Rect) {
					s.plotWidth, s.plotHeight = r.W, r.H
					p.Fill(r, th.Background, 0)
					if !heat {
						for _, tick := range left {
							yy := r.Y + r.H*(1-tick.At)
							p.Line(r.X, yy, r.X+r.W, yy, 1, th.Border)
						}
						for _, tick := range bottom {
							xx := r.X + r.W*tick.At
							p.Line(xx, r.Y, xx, r.Y+r.H, 1, th.Border)
						}
					}
					if heat {
						s.drawHeat(p, r, scalePeak)
					} else {
						s.drawLine(p, r, lineMin, lineMax, s.referenceBins, s.referenceMaxHz, ui.RGB(230, 140, 35))
						s.drawLine(p, r, lineMin, lineMax, s.amplitudes, s.maxHz, th.Accent)
					}
					if s.selected {
						at := s.frequencyPosition(s.selectedHz)
						if at >= 0 && at <= 1 {
							if heat {
								y := r.Y + r.H*(1-float32(at))
								p.Line(r.X, y, r.X+r.W, y, 1, th.Accent)
							} else {
								x := r.X + r.W*float32(at)
								p.Line(x, r.Y, x, r.Y+r.H, 1, th.Accent)
							}
						}
					}
					p.Stroke(r, th.Border, 0, 1)
				})
				ui.Row(ctx).Children(func() {
					if heat && len(s.history) == 1 {
						ui.Box(ctx).Grow(1)
					}
					for i, tick := range bottom {
						if i > 0 {
							ui.Box(ctx).Grow(1)
						}
						components.Text(ctx, tick.Label).FontSize(10).TextColor(th.TextMuted).NoWrap()
					}
					if heat && len(s.history) == 1 {
						ui.Box(ctx).Grow(1)
					}
				})
			})
		})
		if heat {
			axis := "Time (rows), oldest to newest"
			if !s.historyOrigin.IsZero() {
				axis = "Time (clock, window center), oldest to newest"
			}
			legend := axis + "   •   Linear amplitude: 0 → " + spectrumNumber(peak)
			if s.db {
				quantity := "Amplitude"
				if s.powerDB {
					quantity = "Power"
				}
				legend = axis + "   •   " + quantity + " (dB): " + spectrumNumber(s.dbMin) + " → " + spectrumNumber(s.dbMax)
			}
			components.Text(ctx, legend).FontSize(11).TextColor(th.TextMuted)
			timing := ""
			if !s.historyOrigin.IsZero() {
				timing = "Oldest window center: " + s.historyOrigin.UTC().Format(time.RFC3339Nano) + " UTC"
			}
			if s.windowSeconds > 0 && s.interval > 0 {
				timing += "   •   Window " + spectrumNumber(s.windowSeconds) + " s; hop " + spectrumNumber(s.interval) + " s"
			}
			if timing != "" {
				components.Text(ctx, timing).FontSize(11).TextColor(th.TextMuted)
			}
			if s.historyDescription != "" {
				components.Text(ctx, s.historyDescription).FontSize(11).TextColor(th.TextMuted)
			}
			ui.Row(ctx).Height(10).Gap(0).Children(func() {
				for i := 0; i < 32; i++ {
					ui.Box(ctx).Grow(1).Height(10).Background(spectrumColor(float64(i) / 31))
				}
			})
		} else {
			label := "Frequency (Hz)   •   Spectrum (linear amplitude)"
			if s.db {
				label = "Frequency (Hz)   •   Spectrum (dB)"
			}
			components.Text(ctx, label).FontSize(11).TextColor(th.TextMuted)
			if len(s.referenceBins) > 0 {
				ui.Row(ctx).Gap(12).Children(func() {
					components.Text(ctx, "● Live").FontSize(11).TextColor(th.Accent)
					components.Text(ctx, "● Reference (frozen)").FontSize(11).TextColor(ui.RGB(230, 140, 35))
				})
			}
		}
		if s.selected {
			label := "Selected: " + spectrumNumber(s.selectedHz) + " Hz"
			if f, v, ok := s.AmplitudeAt(s.selectedHz); ok && !heat {
				label += "   •   Bin: " + spectrumNumber(f) + " Hz, " + spectrumNumber(v) + " (input units)"
				if s.db {
					label += ", " + spectrumNumber(s.decibels(v)) + " dB relative to " + spectrumNumber(s.reference) + " (input units)"
				}
			}
			components.Text(ctx, label).FontSize(11).TextColor(th.TextMuted)
		}
	})
}

func spectrumColor(v float64) ui.Color {
	v = math.Max(0, math.Min(1, v))
	// Dark blue → cyan → yellow, perceptually ordered by brightness.
	if v < 0.5 {
		return ui.RGB(10, 20, 60).Mix(ui.RGB(0, 190, 210), float32(v*2))
	}
	return ui.RGB(0, 190, 210).Mix(ui.RGB(255, 235, 40), float32((v-0.5)*2))
}

// spectrumLineIndices retains the first, last and extrema of each pixel column,
// in source order. Invalid samples remain as breaks in the polyline.
func (s *SpectrumPlot) spectrumLineIndices(bins []float64, maxHz float64, width int) []int {
	if len(bins) == 0 {
		return nil
	}
	width = max(1, width)
	out := make([]int, 0, min(len(bins), width*4+2))
	first, last, low, high, column := -1, -1, -1, -1, -1
	flush := func() {
		if first < 0 {
			return
		}
		indices := [4]int{first, low, high, last}
		for i := 0; i < len(indices); i++ {
			for j := i + 1; j < len(indices); j++ {
				if indices[j] < indices[i] {
					indices[i], indices[j] = indices[j], indices[i]
				}
			}
		}
		for _, index := range indices {
			if len(out) == 0 || out[len(out)-1] != index {
				out = append(out, index)
			}
		}
		first = -1
	}
	for i, v := range bins {
		hz := 0.0
		if len(bins) > 1 {
			hz = float64(i) * maxHz / float64(len(bins)-1)
		}
		pos := s.frequencyPosition(hz)
		if math.IsNaN(pos) || !spectrumValid(v) || (s.db && v == 0) {
			flush()
			if len(out) == 0 || out[len(out)-1] != i {
				out = append(out, i)
			}
			column = -1
			continue
		}
		col := int(math.Floor(math.Max(-1, math.Min(float64(width), pos*float64(width)))))
		if first < 0 || col != column {
			flush()
			first, low, high, column = i, i, i, col
		}
		last = i
		if v < bins[low] {
			low = i
		}
		if v > bins[high] {
			high = i
		}
	}
	flush()
	return out
}

// spectrumLineRuns emits consecutive valid points in source order. Clipping is
// left to the painter so segments crossing the plot boundary remain visible.
func (s *SpectrumPlot) spectrumLineRuns(r ui.Rect, minLevel, maxLevel float64, bins []float64, maxHz float64, width int, emit func([][2]float32)) {
	if len(bins) == 0 || r.W <= 0 || r.H <= 0 || !spectrumFinite(minLevel) || !spectrumFinite(maxLevel) || maxLevel <= minLevel {
		return
	}
	var points [][2]float32
	flush := func() {
		if len(points) > 0 {
			emit(points)
			points = points[:0]
		}
	}
	for _, i := range s.spectrumLineIndices(bins, maxHz, width) {
		v := bins[i]
		hz := 0.0
		if len(bins) > 1 {
			hz = float64(i) * maxHz / float64(len(bins)-1)
		}
		pos := s.frequencyPosition(hz)
		if !spectrumValid(v) || (s.db && v == 0) || !spectrumFinite(pos) {
			flush()
			continue
		}
		if s.db {
			v = s.decibels(v)
		}
		x := float64(r.X) + float64(r.W)*pos
		y := float64(r.Y) + float64(r.H)*(1-(v-minLevel)/(maxLevel-minLevel))
		if !spectrumFinite(x) || !spectrumFinite(y) || math.Abs(x) > math.MaxFloat32 || math.Abs(y) > math.MaxFloat32 {
			flush()
			continue
		}
		points = append(points, [2]float32{float32(x), float32(y)})
	}
	flush()
}

func (s *SpectrumPlot) drawLine(p *ui.Painter, r ui.Rect, minLevel, maxLevel float64, bins []float64, maxHz float64, color ui.Color) {
	p.Clip(r, 0, func() {
		s.spectrumLineRuns(r, minLevel, maxLevel, bins, maxHz, int(math.Ceil(float64(r.W*p.Scale()))), func(points [][2]float32) {
			if len(points) == 1 {
				p.Fill(ui.Rect{X: points[0][0] - 2, Y: points[0][1] - 2, W: 4, H: 4}, color, 2)
				return
			}
			p.StrokePolyline(points, 2, color)
		})
	})
}

// spectrumCellBounds returns the normalized extent of a sample-centered cell.
func spectrumCellBounds(index, count int) (float64, float64) {
	if count == 1 {
		return 0, 1
	}
	denom := float64(count - 1)
	return math.Max(0, (float64(index)-0.5)/denom), math.Min(1, (float64(index)+0.5)/denom)
}

// spectrumCellRange finds source cells with positive overlap with [lo, hi].
func spectrumCellRange(lo, hi float64, count int) (int, int) {
	if count == 0 {
		return 0, 0
	}
	if count == 1 {
		return 0, 1
	}
	scale := float64(count - 1)
	start := max(0, int(math.Floor(lo*scale+0.5)))
	end := min(count, int(math.Ceil(hi*scale+0.5)))
	return start, end
}

// spectrumHeatPeak returns the highest valid bin overlapping a frequency cell.
func (s *SpectrumPlot) spectrumHeatPeak(row []float64, flo, fhi float64) float64 {
	start, end := spectrumCellRange(flo/s.maxHz, fhi/s.maxHz, len(row))
	if s.logFrequency && start == 0 {
		start = min(1, end)
	}
	best := -1.0
	for _, v := range row[start:end] {
		if spectrumValid(v) && v > best {
			best = v
		}
	}
	return best
}

func (s *SpectrumPlot) drawHeat(p *ui.Painter, r ui.Rect, peak float64) {
	n := len(s.history)
	if n == 0 || r.W <= 0 || r.H <= 0 {
		return
	}
	// Aggregate into at most one cell per device pixel, retaining narrow peaks.
	cols := min(n, max(1, int(math.Ceil(float64(r.W*p.Scale())))))
	maxBins := 0
	for _, row := range s.history {
		maxBins = max(maxBins, len(row))
	}
	if maxBins == 0 {
		return
	}
	rows := min(maxBins, max(1, int(math.Ceil(float64(r.H*p.Scale())))))
	p.Clip(r, 0, func() {
		for x := 0; x < cols; x++ {
			xlo, xhi := spectrumCellBounds(x, cols)
			first, last := spectrumCellRange(xlo, xhi, n)
			for y := 0; y < rows; y++ {
				ylo, yhi := spectrumCellBounds(y, rows)
				flo, fhi := s.frequencyAt(ylo), s.frequencyAt(yhi)
				if s.maxHz <= 0 || fhi <= flo {
					continue
				}
				best := -1.0
				for i := first; i < last; i++ {
					best = math.Max(best, s.spectrumHeatPeak(s.history[i], flo, fhi))
				}
				if best < 0 {
					continue
				}
				x0, x1 := r.X+r.W*float32(xlo), r.X+r.W*float32(xhi)
				y0, y1 := r.Y+r.H*(1-float32(yhi)), r.Y+r.H*(1-float32(ylo))
				p.Fill(ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, spectrumColor(s.level(best, peak)), 0)
			}
		}
	})
}
