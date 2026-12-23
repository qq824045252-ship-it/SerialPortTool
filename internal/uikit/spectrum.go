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

// SpectrumOverlay is one extra line spectrum drawn over the primary trace.
// Amplitudes are copied by SetOverlays.
type SpectrumOverlay struct {
	Amplitudes []float64
	MaxHz      float64
	Color      ui.Color
	// Label names the channel in hover readouts; empty falls back to a number.
	Label string
}

// SpectrumHeatLayer is one extra time-frequency history drawn in heatmap mode.
// The caller owns History and must not mutate its rows while the plot may draw
// them (the live spectrum replaces whole rows).
type SpectrumHeatLayer struct {
	Label           string
	History         [][]float64
	MaxHz           float64
	IntervalSeconds float64
}

// spectrumHeatSeries is an extra heatmap layer with its own raster cache.
type spectrumHeatSeries struct {
	label       string
	history     [][]float64
	historyBins int
	maxHz       float64
	interval    float64
	heat        spectrumHeatRaster
	heatLo      []float64
	heatHi      []float64
}

// SpectrumReadout is one channel's amplitude at the hovered frequency.
type SpectrumReadout struct {
	Label string
	Value float64
	Valid bool
}

// SpectrumPeakMarker locates one significant primary peak inside the visible
// band. Coordinates are normalized in [0,1] across the plot area, Y up.
type SpectrumPeakMarker struct {
	Index     int
	Frequency float64
	Amplitude float64
	X, Y      float64
}

// SpectrumPlot displays uniformly spaced one-sided linear amplitudes. Mutate it
// on the UI thread, and request a redraw after changing data. Its zero value is
// usable. It does not calculate an FFT.
type SpectrumPlot struct {
	mode                    SpectrumMode
	amplitudes              []float64
	overlays                []SpectrumOverlay
	referenceBins           []float64
	referenceMaxHz          float64
	history                 [][]float64
	heatLabel               string
	heatExtras              []spectrumHeatSeries
	historyOrigin           time.Time
	maxHz, interval         float64
	db, logFrequency        bool
	powerDB                 bool
	dbMin, dbMax, reference float64
	linearRange             bool
	linearMin, linearMax    float64
	freqMin, freqMax        float64
	axisX, axisY            string
	primaryLabel            string
	selectedHz              float64
	selected                bool
	hover                   bool
	hoverHz                 float64
	hoverX, hoverY          float32
	plotWidth, plotHeight   float32
	// dbAuto derives dB bounds from the visible frame instead of fixed limits.
	dbAuto        bool
	dbAutoMin     float64
	dbAutoMax     float64
	dbAutoValid   bool
	dbAutoVersion uint64
	linearAutoMax float64
	linearDirty   bool
	peaks         []SpectrumPeakMarker

	// rangeHandler mirrors a pointer zoom or pan into the caller's axis form.
	// The plot still updates its own range first, so it also works standalone.
	rangeHandler func(minHz, maxHz float64)
	drag         spectrumDrag

	// historyBins is the widest retained history row. version changes whenever
	// an input to the heatmap raster changes, so drawHeat can reuse the previous
	// per-cell levels instead of rescanning every bin on every frame.
	historyBins int
	version     uint64
	heat        spectrumHeatRaster

	// heatPeak caches the heatmap normalization peak for one version, so a
	// redraw that only moves the cursor does not rescan every history bin.
	heatPeakVersion uint64
	heatPeakValid   bool
	heatPeak        float64
	// heatLo/heatHi hold the frequency bounds of each heatmap row for one
	// heatLevels pass, reused across frames.
	heatLo, heatHi []float64
}

// spectrumDrag is one pointer drag over the plot: where it started, the window
// it started from, and whether it travelled far enough to count as a pan rather
// than a click that selects a frequency.
type spectrumDrag struct {
	active         bool
	moved          bool
	heat           bool
	startX, startY float32
	lo, hi         float64
}

// spectrumHeatRaster caches normalized heatmap cell levels. Level -1 is a blank
// cell (no valid bin), which is distinguishable from a valid zero amplitude.
type spectrumHeatRaster struct {
	valid         bool
	version       uint64
	width, height float32
	scale         float32
	peak          float64
	cols, rows    int
	levels        []float64
}

// NewSpectrumPlot creates an empty spectrum plot.
func NewSpectrumPlot() *SpectrumPlot { return &SpectrumPlot{} }

// SetSpectrum copies bins from DC through maxHz, inclusive. maxHz must be
// finite and positive; an invalid value clears the frequency scale. A single
// bin is positioned at DC. Invalid or negative amplitudes are gaps.
func (s *SpectrumPlot) SetSpectrum(amplitudes []float64, maxHz float64) {
	s.amplitudes = append(s.amplitudes[:0], amplitudes...)
	s.maxHz = spectrumPositive(maxHz)
	s.dbAutoValid = false
	s.linearDirty = true
}

// SetOverlays replaces the extra line spectra drawn with the primary trace.
// Invalid scale values drop that overlay; the slice and bins are copied.
func (s *SpectrumPlot) SetOverlays(curves []SpectrumOverlay) {
	s.dbAutoValid = false
	s.linearDirty = true
	s.overlays = s.overlays[:0]
	for _, curve := range curves {
		maxHz := spectrumPositive(curve.MaxHz)
		if len(curve.Amplitudes) == 0 || maxHz == 0 {
			continue
		}
		s.overlays = append(s.overlays, SpectrumOverlay{
			Amplitudes: append([]float64(nil), curve.Amplitudes...),
			MaxHz:      maxHz,
			Color:      curve.Color,
			Label:      curve.Label,
		})
	}
}

// OverlayCount reports how many extra line spectra are configured.
func (s *SpectrumPlot) OverlayCount() int { return len(s.overlays) }

// HeatExtraCount reports how many extra heatmap histories are configured.
func (s *SpectrumPlot) HeatExtraCount() int { return len(s.heatExtras) }

// SeriesColor returns the chart palette color for channel index i, so an
// overlay spectrum matches the same channel's trace in the chart.
func SeriesColor(i int) ui.Color { return palette(i) }

// SetReference copies a frozen line spectrum with its own frequency scale.
// Pass nil or an invalid maxHz to clear it. Reference bins follow the same
// validity rules as SetSpectrum and are shown only in line mode.
func (s *SpectrumPlot) SetReference(amplitudes []float64, maxHz float64) {
	s.dbAutoValid = false
	s.linearDirty = true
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

// SetHeatLabel names the primary heatmap series in multi-channel heatmap mode.
func (s *SpectrumPlot) SetHeatLabel(label string) { s.heatLabel = label }

// SetHeatExtras replaces the extra heatmap series shown beside the primary
// history. Histories are referenced, not copied: the caller must replace them
// rather than mutate rows in place.
func (s *SpectrumPlot) SetHeatExtras(extras []SpectrumHeatLayer) {
	s.heatExtras = s.heatExtras[:0]
	for _, extra := range extras {
		maxHz := spectrumPositive(extra.MaxHz)
		if len(extra.History) == 0 || maxHz == 0 {
			continue
		}
		bins := 0
		for _, row := range extra.History {
			bins = max(bins, len(row))
		}
		s.heatExtras = append(s.heatExtras, spectrumHeatSeries{
			label:       extra.Label,
			history:     extra.History,
			historyBins: bins,
			maxHz:       maxHz,
			interval:    spectrumPositive(extra.IntervalSeconds),
		})
	}
	s.version++
}

// SetHistory copies equally spaced slices ordered oldest to newest. Each row
// spans DC through maxHz, inclusive; rows may have different bin counts.
// intervalSeconds is the elapsed time between adjacent slices. Invalid scale
// values clear their respective scales. Invalid or negative cells are blank.
// Sample centers span the axes; edge cells are clipped at the plot boundary.
// A single time sample or frequency bin fills that dimension.
func (s *SpectrumPlot) SetHistory(history [][]float64, maxHz, intervalSeconds float64) {
	s.history = make([][]float64, len(history))
	s.historyBins = 0
	for i, row := range history {
		s.history[i] = append([]float64(nil), row...)
		s.historyBins = max(s.historyBins, len(row))
	}
	s.maxHz, s.interval = spectrumPositive(maxHz), spectrumPositive(intervalSeconds)
	s.historyOrigin = time.Time{}
	s.dbAutoValid = false
	s.version++
}

// SetHistoryView is SetHistory without copying the rows. The caller keeps
// ownership of the slices and must not mutate them while the plot may draw
// them. The live spectrum hands over freshly built rows that it never changes,
// so the per-window copy of the whole retained history is avoided.
func (s *SpectrumPlot) SetHistoryView(history [][]float64, maxHz, intervalSeconds float64) {
	s.history = history
	s.historyBins = 0
	for _, row := range history {
		s.historyBins = max(s.historyBins, len(row))
	}
	s.maxHz, s.interval = spectrumPositive(maxHz), spectrumPositive(intervalSeconds)
	s.historyOrigin = time.Time{}
	s.dbAutoValid = false
	s.version++
}

// SetHistoryTiming labels the first displayed window center. Times use the
// capture's time base, which may be synthetic.
func (s *SpectrumPlot) SetHistoryTiming(origin time.Time) {
	s.historyOrigin = origin
}

// SetMode selects which representation View draws. Unknown modes use the line.
func (s *SpectrumPlot) SetMode(mode SpectrumMode) {
	if s.mode == mode {
		return
	}
	s.mode = mode
	s.version++
}

// SetAxisLabels names the drawn horizontal and vertical axes. The caller owns
// the wording, so the chart can name the quantity, unit and scale it actually
// plots instead of explaining them in prose. Empty labels restore the defaults.
func (s *SpectrumPlot) SetAxisLabels(x, y string) { s.axisX, s.axisY = x, y }

// FrequencyLog reports whether the horizontal frequency axis is logarithmic.
func (s *SpectrumPlot) FrequencyLog() bool { return s.logFrequency }

// SetDecibels enables amplitude dB for the line and heatmap. Values are
// 20*log10(amplitude/reference). Both views use the configured display bounds,
// so the axis always matches the limits the caller set. Zero is a gap.
// Invalid arguments leave the configuration unchanged and return false.
func (s *SpectrumPlot) SetDecibels(enabled bool, minDB, maxDB, reference float64) bool {
	if enabled && (!spectrumFinite(minDB) || !spectrumFinite(maxDB) || maxDB <= minDB || spectrumPositive(reference) == 0) {
		return false
	}
	if s.db != enabled || s.dbMin != minDB || s.dbMax != maxDB || s.reference != reference {
		s.version++
	}
	s.db, s.dbMin, s.dbMax, s.reference, s.powerDB, s.dbAuto = enabled, minDB, maxDB, reference, false, false
	s.dbAutoValid = false
	return true
}

// SetAutoDecibels enables amplitude dB with bounds derived from the visible
// frame. The reference must be positive; zero is a gap. Invalid reference
// leaves the configuration unchanged and returns false.
func (s *SpectrumPlot) SetAutoDecibels(enabled bool, reference float64) bool {
	if enabled && spectrumPositive(reference) == 0 {
		return false
	}
	if s.db != enabled || !s.dbAuto || s.reference != reference {
		s.version++
	}
	s.db, s.dbAuto, s.reference, s.powerDB = enabled, enabled, reference, false
	s.dbAutoValid = false
	return true
}

// SetAutoPowerDecibels is SetAutoDecibels for power and PSD quantities.
func (s *SpectrumPlot) SetAutoPowerDecibels(enabled bool, reference float64) bool {
	if !s.SetAutoDecibels(enabled, reference) {
		return false
	}
	s.powerDB = true
	return true
}

// AutoDecibels reports whether dB bounds are derived from the current frame.
func (s *SpectrumPlot) AutoDecibels() bool { return s.db && s.dbAuto }

// SetPrimaryLabel names the primary channel in hover readouts.
func (s *SpectrumPlot) SetPrimaryLabel(label string) { s.primaryLabel = label }

// ClearHover hides the hover crosshair and readout.
func (s *SpectrumPlot) ClearHover() { s.hover = false }

// HoverFrequency returns the frequency under a non-dragging hover.
func (s *SpectrumPlot) HoverFrequency() (float64, bool) { return s.hoverHz, s.hover }

// HoverPosition returns the pointer position relative to the plot area.
func (s *SpectrumPlot) HoverPosition() (float32, float32, bool) { return s.hoverX, s.hoverY, s.hover }

// SetLinearRange sets the drawn amplitude range for the linear amplitude views.
// Invalid bounds (non-finite or max <= min) leave the configuration unchanged
// and return false. enabled=false restores the automatic range.
func (s *SpectrumPlot) SetLinearRange(min, max float64, enabled bool) bool {
	if enabled && (!spectrumFinite(min) || !spectrumFinite(max) || max <= min) {
		return false
	}
	if s.linearRange != enabled || (enabled && (s.linearMin != min || s.linearMax != max)) {
		s.version++
	}
	s.linearRange, s.linearMin, s.linearMax = enabled, min, max
	if !enabled {
		s.linearDirty = true
	}
	return true
}

// LinearRange returns the configured linear amplitude bounds before the
// automatic fallback. ok is false while the automatic range is active.
func (s *SpectrumPlot) LinearRange() (min, max float64, ok bool) {
	return s.linearMin, s.linearMax, s.linearRange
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
	if s.freqMin != minHz || s.freqMax != maxHz || s.logFrequency != logarithmic {
		s.version++
	}
	s.dbAutoValid = false
	s.freqMin, s.freqMax, s.logFrequency = minHz, maxHz, logarithmic
	return true
}

// FrequencyLimits returns the configured display range, before clipping to the
// data's maximum. (0, 0) means the automatic range.
func (s *SpectrumPlot) FrequencyLimits() (float64, float64) { return s.freqMin, s.freqMax }

// SetFrequencyRangeHandler installs fn to receive the frequency window chosen
// by a wheel zoom, a drag pan or a double-click reset. (0, 0) asks for the
// automatic range. The plot applies the same window locally, so a standalone
// plot responds whether or not a handler is installed.
func (s *SpectrumPlot) SetFrequencyRangeHandler(fn func(minHz, maxHz float64)) {
	s.rangeHandler = fn
}

// VisibleFrequencyBounds returns the frequency range the plot actually draws:
// the configured range clipped to the data, or the automatic range.
func (s *SpectrumPlot) VisibleFrequencyBounds() (float64, float64) {
	return s.frequencyBounds()
}

// Zoomed reports whether the drawn frequency range is narrower than automatic.
func (s *SpectrumPlot) Zoomed() bool { return s.freqMin > 0 || s.freqMax > 0 }

// ZoomFrequency scales the visible frequency span about its centre. A factor
// above one zooms in. It reports whether the range changed.
func (s *SpectrumPlot) ZoomFrequency(factor float64) bool {
	if factor <= 0 || math.IsNaN(factor) || math.IsInf(factor, 0) {
		return false
	}
	return s.zoomAt(1/factor, 0.5)
}

// PanFrequency shifts the visible window by fraction of its span; positive
// values move it towards higher frequencies. It reports whether it changed.
func (s *SpectrumPlot) PanFrequency(fraction float64) bool {
	lo, hi := s.frequencyBounds()
	if hi <= lo || fraction == 0 || math.IsNaN(fraction) || math.IsInf(fraction, 0) {
		return false
	}
	span := hi - lo
	return s.applyWindow(lo+fraction*span, hi+fraction*span)
}

// ResetFrequencyRange restores the automatic range.
func (s *SpectrumPlot) ResetFrequencyRange() { s.setRange(0, 0) }

// dataBounds returns the widest window the data itself covers: the whole
// one-sided band. A log axis starts at the first positive bin, since zero has no
// place on it.
func (s *SpectrumPlot) dataBounds() (float64, float64) {
	hi := s.maxHz
	if !(hi > 0) {
		return 0, 0
	}
	if !s.logFrequency {
		return 0, hi
	}
	n := len(s.amplitudes)
	if s.mode == SpectrumHeatmap {
		n = s.historyBins
	}
	if n < 2 {
		n = 1024
	}
	return hi / float64(n-1), hi
}

// setRange stores a configured window and mirrors it to the caller, so the
// axis fields and the drawn axis can never disagree. (0, 0) is automatic. It
// reports whether the drawn window changed.
func (s *SpectrumPlot) setRange(lo, hi float64) bool {
	if s.freqMin == lo && s.freqMax == hi {
		return false
	}
	s.freqMin, s.freqMax = lo, hi
	s.version++
	if s.rangeHandler != nil {
		s.rangeHandler(lo, hi)
	}
	return true
}

// applyWindow clamps a requested window to the data and stores it. A window as
// wide as the data restores the automatic range, so the axis keeps following a
// new FFT size instead of freezing the span of the moment it was reset.
func (s *SpectrumPlot) applyWindow(lo, hi float64) bool {
	fullLo, fullHi := s.dataBounds()
	if !(fullHi > fullLo) || !spectrumFinite(lo) || !spectrumFinite(hi) || !(hi > lo) {
		return false
	}
	span := hi - lo
	full := fullHi - fullLo
	// A window narrower than about one pixel of the widest axis shows no bins
	// and cannot be zoomed back out from the pointer's anchor.
	minSpan := full / 2048
	if span >= full {
		return s.setRange(0, 0)
	}
	if span < minSpan {
		mid := (lo + hi) / 2
		lo, hi, span = mid-minSpan/2, mid+minSpan/2, minSpan
	}
	if lo < fullLo {
		hi, lo = hi+(fullLo-lo), fullLo
	}
	if hi > fullHi {
		lo, hi = lo-(hi-fullHi), fullHi
	}
	lo, hi = max(lo, fullLo), min(hi, fullHi)
	if !(hi > lo) || hi-lo >= full*0.999 {
		return s.setRange(0, 0)
	}
	return s.setRange(lo, hi)
}

// zoomAt scales the visible window about a normalized position along the axis.
// The frequency under the pointer stays under it, which is what makes a wheel
// zoom feel anchored to the data rather than to the panel. A factor below one
// zooms in.
func (s *SpectrumPlot) zoomAt(factor, anchor float64) bool {
	lo, hi := s.frequencyBounds()
	if !(hi > lo) || !spectrumFinite(factor) || !(factor > 0) {
		return false
	}
	at := s.frequencyValue(lo, hi, math.Max(0, math.Min(1, anchor)))
	return s.applyWindow(at-(at-lo)*factor, at+(hi-at)*factor)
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

// spectrumNearestBin returns the nearest bin index and frequency for hz.
func spectrumNearestBin(count int, maxHz, hz float64) (int, float64, bool) {
	if count == 0 || !spectrumFinite(hz) || !spectrumFinite(maxHz) || maxHz <= 0 || hz < 0 || hz > maxHz {
		return 0, 0, false
	}
	i := 0
	if count > 1 {
		i = int(math.Round(hz / maxHz * float64(count-1)))
	}
	if i < 0 {
		i = 0
	}
	if i >= count {
		i = count - 1
	}
	f := 0.0
	if count > 1 {
		f = float64(i) * maxHz / float64(count-1)
	}
	return i, f, true
}

// HoverReadouts returns one reading per selected channel at the hovered
// frequency. The primary comes first, then each overlay.
func (s *SpectrumPlot) HoverReadouts() []SpectrumReadout {
	if !s.hover {
		return nil
	}
	var out []SpectrumReadout
	add := func(label string, bins []float64, maxHz float64) {
		ro := SpectrumReadout{Label: label}
		if i, _, ok := spectrumNearestBin(len(bins), maxHz, s.hoverHz); ok {
			v := bins[i]
			if spectrumValid(v) {
				ro.Value, ro.Valid = v, true
			}
		}
		out = append(out, ro)
	}
	primary := s.primaryLabel
	if primary == "" {
		primary = "CH1"
	}
	if s.mode == SpectrumHeatmap {
		var row []float64
		if len(s.history) > 0 {
			row = s.history[len(s.history)-1]
		}
		add(primary, row, s.maxHz)
		for i := range s.heatExtras {
			ex := &s.heatExtras[i]
			label := ex.label
			if label == "" {
				label = "CH" + strconv.Itoa(i+2)
			}
			var erow []float64
			if len(ex.history) > 0 {
				erow = ex.history[len(ex.history)-1]
			}
			add(label, erow, ex.maxHz)
		}
		return out
	}
	add(primary, s.amplitudes, s.maxHz)
	for i, curve := range s.overlays {
		label := curve.Label
		if label == "" {
			label = "CH" + strconv.Itoa(i+2)
		}
		add(label, curve.Amplitudes, curve.MaxHz)
	}
	return out
}

// VisiblePeaks returns the primary trace's significant peaks inside the
// visible band, up to three, in normalized plot coordinates (Y up).
func (s *SpectrumPlot) VisiblePeaks() []SpectrumPeakMarker { return s.peaks }

// spectrumPeaks finds up to three prominent local maxima of the primary trace
// within the visible frequency window.
func (s *SpectrumPlot) spectrumPeaks(lineMin, lineMax float64) []SpectrumPeakMarker {
	bins := s.amplitudes
	if len(bins) < 3 || s.maxHz <= 0 {
		return nil
	}
	lo, hi := s.frequencyBounds()
	if hi <= lo {
		return nil
	}
	peakMax := 0.0
	type candidate struct {
		index int
		hz    float64
		amp   float64
	}
	var candidates []candidate
	for i := 1; i < len(bins)-1; i++ {
		hz := float64(i) * s.maxHz / float64(len(bins)-1)
		if hz < lo || hz > hi {
			continue
		}
		v := bins[i]
		if !spectrumValid(v) || v <= 0 || (s.db && v == 0) {
			continue
		}
		prev, next := bins[i-1], bins[i+1]
		if !spectrumValid(prev) || !spectrumValid(next) {
			continue
		}
		if v < prev || v <= next {
			continue
		}
		if v > peakMax {
			peakMax = v
		}
		candidates = append(candidates, candidate{index: i, hz: hz, amp: v})
	}
	if len(candidates) == 0 || peakMax <= 0 {
		return nil
	}
	// Sort descending by amplitude, keeping at most three significant peaks.
	for i := 1; i < len(candidates); i++ {
		for j := i; j > 0 && candidates[j].amp > candidates[j-1].amp; j-- {
			candidates[j], candidates[j-1] = candidates[j-1], candidates[j]
		}
	}
	var markers []SpectrumPeakMarker
	for _, c := range candidates {
		if c.amp < peakMax*0.05 {
			continue
		}
		pos := s.frequencyPosition(c.hz)
		if math.IsNaN(pos) || !spectrumFinite(pos) {
			continue
		}
		level := c.amp
		if s.db {
			level = s.decibels(c.amp)
		}
		y := (level - lineMin) / (lineMax - lineMin)
		if !spectrumFinite(y) {
			continue
		}
		markers = append(markers, SpectrumPeakMarker{Index: c.index, Frequency: c.hz, Amplitude: c.amp, X: pos, Y: y})
		if len(markers) == 3 {
			break
		}
	}
	return markers
}

// drawHover paints the lightweight crosshair and corner readout inside the
// plot area.
func (s *SpectrumPlot) drawHover(p *ui.Painter, r ui.Rect, th *ui.Theme, heat bool) {
	if !s.hover || r.W <= 0 || r.H <= 0 {
		return
	}
	axis := th.Border.Mix(th.Text, 0.35)
	at := s.frequencyPosition(s.hoverHz)
	if !math.IsNaN(at) && at >= 0 && at <= 1 {
		if heat {
			y := chart.Y(r, float32(at))
			p.Line(r.X, y, r.X+r.W, y, 1, axis)
		} else {
			x := chart.X(r, float32(at))
			p.Line(x, r.Y, x, r.Y+r.H, 1, axis)
		}
	}
	px, py := s.hoverX, s.hoverY
	if px < 0 || py < 0 || px > r.W || py > r.H {
		px, py = r.W/2, r.H/2
	}
	if heat {
		p.Line(r.X+px, r.Y, r.X+px, r.Y+r.H, 1, axis)
	} else {
		p.Line(r.X, r.Y+py, r.X+r.W, r.Y+py, 1, axis)
	}
	lines := []string{"悬停 " + spectrumFrequencyLabel(s.hoverHz)}
	for _, ro := range s.HoverReadouts() {
		if !ro.Valid {
			lines = append(lines, ro.Label+"  —")
			continue
		}
		text := ro.Label + "  " + spectrumNumber(ro.Value)
		if s.db {
			text += "  " + spectrumNumber(s.decibels(ro.Value)) + " dB"
		}
		lines = append(lines, text)
	}
	fontSize := float32(10)
	lineH := fontSize + 4
	width := float32(0)
	for _, line := range lines {
		if w, _ := p.MeasureText(0, ui.Span{Text: line, Size: fontSize}); w > width {
			width = w
		}
	}
	boxW := width + 12
	boxH := lineH*float32(len(lines)) + 8
	box := ui.Rect{X: r.X + 6, Y: r.Y + 6, W: boxW, H: boxH}
	if box.X+box.W > r.X+r.W-4 {
		box.X = max(r.X+4, r.X+r.W-box.W-6)
	}
	if box.Y+box.H > r.Y+r.H-4 {
		box.Y = max(r.Y+4, r.Y+r.H-box.H-6)
	}
	p.Fill(box, th.Surface, 4)
	p.Stroke(box, th.Border, 4, 1)
	for i, line := range lines {
		p.Text(box.X+6, box.Y+4+float32(i)*lineH, line, fontSize, th.Text)
	}
}

// drawPeaks paints small dots and short frequency/amplitude labels for the
// primary trace's visible peaks, offsetting colliding labels vertically.
func (s *SpectrumPlot) drawPeaks(p *ui.Painter, r ui.Rect, th *ui.Theme, lineMin, lineMax float64) {
	if len(s.peaks) == 0 || r.W <= 0 || r.H <= 0 {
		return
	}
	fontSize := float32(10)
	labelH := fontSize + 2
	occupied := make([]ui.Rect, 0, len(s.peaks))
	for _, m := range s.peaks {
		x := r.X + r.W*float32(m.X)
		y := chart.Y(r, float32(m.Y))
		if x < r.X || x > r.X+r.W || y < r.Y || y > r.Y+r.H {
			continue
		}
		p.Fill(ui.Rect{X: x - 3, Y: y - 3, W: 6, H: 6}, th.Accent, 3)
		label := spectrumFrequencyLabel(m.Frequency) + " · " + spectrumNumber(m.Amplitude)
		if s.db {
			label = spectrumFrequencyLabel(m.Frequency) + " · " + spectrumNumber(s.decibels(m.Amplitude)) + " dB"
		}
		w, _ := p.MeasureText(0, ui.Span{Text: label, Size: fontSize})
		rect := ui.Rect{X: x + 5, Y: y - labelH - 3, W: w + 2, H: labelH}
		if rect.X+rect.W > r.X+r.W-4 {
			rect.X = x - w - 7
		}
		if rect.Y < r.Y+2 {
			rect.Y = y + 4
		}
		if rect.X < r.X+2 {
			rect.X = r.X + 2
		}
		for _, other := range occupied {
			if rect.X < other.X+other.W && rect.X+rect.W > other.X && rect.Y < other.Y+other.H && rect.Y+rect.H > other.Y {
				rect.Y = other.Y + other.H + 2
				if rect.Y+rect.H > r.Y+r.H-2 {
					rect.Y = other.Y - rect.H - 2
				}
			}
		}
		if rect.Y < r.Y+2 || rect.Y+rect.H > r.Y+r.H-2 {
			continue
		}
		occupied = append(occupied, rect)
		p.Text(rect.X, rect.Y, label, fontSize, th.Text)
	}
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
			n = s.historyBins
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
	return s.frequencyValue(lo, hi, at)
}

// frequencyValue maps a normalized position onto a window, following the same
// linear or logarithmic spacing the axis draws with.
func (s *SpectrumPlot) frequencyValue(lo, hi, at float64) float64 {
	if s.logFrequency && lo > 0 {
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
	lo, hi := s.dbBounds()
	return math.Max(0, math.Min(1, (s.decibels(v)-lo)/(hi-lo)))
}

// dbBounds returns the dB axis limits: configured bounds verbatim, or a
// per-frame adaptive range when dB auto mode is active.
func (s *SpectrumPlot) dbBounds() (float64, float64) {
	if !s.dbAuto {
		return s.dbMin, s.dbMax
	}
	if s.dbAutoValid && s.dbAutoVersion == s.version {
		return s.dbAutoMin, s.dbAutoMax
	}
	var lo, hi float64
	valid := false
	scan := func(bins []float64, maxHz float64, freqLo, freqHi float64) {
		for i, v := range bins {
			hz := 0.0
			if len(bins) > 1 {
				hz = float64(i) * maxHz / float64(len(bins)-1)
			}
			if !spectrumValid(v) || v <= 0 || (freqHi > freqLo && (hz < freqLo || hz > freqHi)) {
				continue
			}
			db := s.decibels(v)
			if !spectrumFinite(db) {
				continue
			}
			if !valid {
				lo, hi, valid = db, db, true
			} else {
				lo, hi = math.Min(lo, db), math.Max(hi, db)
			}
		}
	}
	freqLo, freqHi := s.frequencyBounds()
	if s.mode == SpectrumHeatmap {
		for _, row := range s.history {
			scan(row, s.maxHz, freqLo, freqHi)
		}
		for i := range s.heatExtras {
			ex := &s.heatExtras[i]
			for _, row := range ex.history {
				scan(row, ex.maxHz, freqLo, freqHi)
			}
		}
	} else {
		scan(s.amplitudes, s.maxHz, freqLo, freqHi)
		scan(s.referenceBins, s.referenceMaxHz, freqLo, freqHi)
		for _, curve := range s.overlays {
			scan(curve.Amplitudes, curve.MaxHz, freqLo, freqHi)
		}
	}
	if !valid {
		return -100, 0
	}
	hi += 3
	lo -= 3
	if hi-lo < 20 {
		lo = hi - 20
	}
	if hi-lo > 120 {
		lo = hi - 120
	}
	s.dbAutoMin, s.dbAutoMax = lo, hi
	s.dbAutoVersion, s.dbAutoValid = s.version, true
	return lo, hi
}

// ResolvedDBLimits returns the dB axis actually drawn (configured or auto).
func (s *SpectrumPlot) ResolvedDBLimits() (float64, float64) { return s.dbBounds() }

// frequencyTicks marks round frequencies with a unit, so a zoomed window reads
// like an instrument dial instead of five equally spaced decimal numbers.
func (s *SpectrumPlot) frequencyTicks() []chart.Tick {
	lo, hi := s.frequencyBounds()
	if hi <= lo {
		return chart.NewLinear(0, 1).Ticks(5)
	}
	var ticks []chart.Tick
	if s.logFrequency && lo > 0 {
		ticks = spectrumLogTicks(lo, hi)
	} else {
		for _, t := range chart.NewLinear(lo, hi).Ticks(5) {
			ticks = append(ticks, chart.Tick{At: t.At, Value: t.Value, Label: spectrumFrequencyLabel(t.Value)})
		}
	}
	if len(ticks) < 2 {
		ticks = []chart.Tick{
			{At: 0, Value: lo, Label: spectrumFrequencyLabel(lo)},
			{At: 1, Value: hi, Label: spectrumFrequencyLabel(hi)},
		}
	}
	return ticks
}

// amplitudeTicks marks round values on the amplitude axis. dB keeps the
// configured limits verbatim; linear uses the automatic bounds.
func (s *SpectrumPlot) amplitudeTicks(lo, hi float64) []chart.Tick {
	if !(hi > lo) || !spectrumFinite(lo) || !spectrumFinite(hi) {
		return chart.NewLinear(0, 1).Ticks(5)
	}
	ticks := chart.NewLinear(lo, hi).Ticks(5)
	for i := range ticks {
		ticks[i].Label = spectrumNumber(ticks[i].Value)
	}
	return ticks
}

// timeTicks labels the heatmap's bottom axis with the capture's own clock. The
// precision follows the span, so a long capture does not repeat milliseconds
// and a short one does not repeat the same second.
func (s *SpectrumPlot) timeTicks(xMax float64) []chart.Tick {
	return s.timeTicksFor(len(s.history), xMax)
}

func (s *SpectrumPlot) timeTicksFor(samples int, xMax float64) []chart.Tick {
	switch {
	case samples == 1:
		return []chart.Tick{{At: 0.5, Label: "0（中心）"}}
	case xMax <= 0:
		return nil
	}
	const count = 5
	ticks := make([]chart.Tick, count)
	layout := "15:04:05.000"
	switch {
	case xMax >= 3600:
		layout = "15:04"
	case xMax >= 60:
		layout = "15:04:05"
	case xMax >= 2:
		layout = "15:04:05.0"
	}
	for i := range ticks {
		at := float64(i) / (count - 1)
		ticks[i] = chart.Tick{At: float32(at)}
		if !s.historyOrigin.IsZero() {
			ticks[i].Label = s.historyOrigin.Add(time.Duration(at * xMax * float64(time.Second))).Format(layout)
		} else {
			ticks[i].Label = spectrumNumber(at * xMax)
		}
	}
	return ticks
}

// FrequencyLabel writes a frequency with the unit a reader expects at that
// magnitude: 250 Hz, 1.25 kHz, 2 MHz. It is exported for readouts outside the
// plot that describe the same axis, such as a toolbar window.
func FrequencyLabel(hz float64) string { return spectrumFrequencyLabel(hz) }

// spectrumFrequencyLabel writes a frequency with the unit a reader expects at
// that magnitude: 250 Hz, 1.25 kHz, 2 MHz.
func spectrumFrequencyLabel(hz float64) string {
	switch abs := math.Abs(hz); {
	case abs >= 1e6:
		return spectrumNumber(hz/1e6) + " MHz"
	case abs >= 1e3:
		return spectrumNumber(hz/1e3) + " kHz"
	default:
		return spectrumNumber(hz) + " Hz"
	}
}

// spectrumLogTicks keeps a logarithmic axis readable: 1-2-5 steps within a few
// decades, decade steps when the span would otherwise print too many labels.
func spectrumLogTicks(lo, hi float64) []chart.Tick {
	// Start one decade below the lower bound: a window beginning at 1.95 Hz
	// still needs the 2 and 5 marks of decade 0, otherwise only 10 and 20
	// survive and the axis looks half-labelled.
	first := int(math.Floor(math.Log10(lo)))
	last := int(math.Floor(math.Log10(hi)))
	build := func(multipliers []float64, exponentStep int) []float64 {
		var values []float64
		for exp := first; exp <= last; exp += max(1, exponentStep) {
			for _, m := range multipliers {
				v := m * math.Pow(10, float64(exp))
				if v >= lo && v <= hi {
					values = append(values, v)
				}
			}
		}
		return values
	}
	values := build([]float64{1, 2, 5}, 1)
	if len(values) > 8 {
		values = build([]float64{1}, int(math.Ceil(float64(last-first+1)/6)))
	}
	if len(values) < 2 {
		base := math.Pow(10, math.Floor(math.Log10(lo)))
		values = values[:0]
		for m := 1.0; m <= 9; m++ {
			v := base * m
			if v >= lo && v <= hi {
				values = append(values, v)
			}
		}
	}
	ticks := make([]chart.Tick, 0, len(values))
	for _, v := range values {
		pos := (math.Log(v) - math.Log(lo)) / (math.Log(hi) - math.Log(lo))
		ticks = append(ticks, chart.Tick{At: float32(pos), Value: v, Label: spectrumFrequencyLabel(v)})
	}
	return ticks
}

// lineBounds derives the drawn amplitude range. In dB the configured display
// range is used verbatim: a lower/upper limit the user typed must be the axis
// they see, not a silent auto-scale. Zero has no finite dB and is skipped.
func (s *SpectrumPlot) lineBounds() (float64, float64) {
	if s.db {
		return s.dbBounds()
	}
	if s.linearRange {
		return s.linearMin, s.linearMax
	}
	lo, hi := s.frequencyBounds()
	minValue, maxValue := math.Inf(1), math.Inf(-1)
	scan := func(bins []float64, maxHz float64) {
		for i, v := range bins {
			hz := 0.0
			if len(bins) > 1 {
				hz = float64(i) * maxHz / float64(len(bins)-1)
			}
			if hi == 0 || hz < lo || hz > hi || !spectrumValid(v) {
				continue
			}
			minValue, maxValue = math.Min(minValue, v), math.Max(maxValue, v)
		}
	}
	scan(s.amplitudes, s.maxHz)
	scan(s.referenceBins, s.referenceMaxHz)
	for _, curve := range s.overlays {
		scan(curve.Amplitudes, curve.MaxHz)
	}
	if math.IsInf(minValue, 1) || maxValue == 0 {
		s.linearAutoMax = 0
		s.linearDirty = false
		return 0, 1
	}
	if !s.linearDirty && s.linearAutoMax > 0 {
		return 0, s.linearAutoMax
	}
	target := maxValue * 1.05
	// Hysteresis: a rising peak is followed immediately, while a falling peak
	// decays smoothly once per new frame so noise does not make the axis jump.
	if s.linearAutoMax <= 0 || target >= s.linearAutoMax {
		s.linearAutoMax = target
	} else {
		s.linearAutoMax = math.Max(target, s.linearAutoMax*0.92)
	}
	s.linearDirty = false
	return 0, s.linearAutoMax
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

// View draws the spectrum with chart.Plot, so the grid, tick positions and
// labels line up exactly as they do in the live chart: round frequencies in
// Hz/kHz/MHz on the bottom axis, and the amplitude or dB range on the left. The
// wheel zooms the frequency axis about the pointer, dragging pans, a double
// click restores the automatic range, and a click without dragging selects a
// frequency. No animation is scheduled automatically.
func (s *SpectrumPlot) View(ctx *ui.Context) ui.Element {
	th := ctx.Theme()
	heat := s.mode == SpectrumHeatmap
	var peak float64
	xMax := s.maxHz
	var lineMin, lineMax float64
	var left, bottom []chart.Tick
	if heat {
		peak = s.heatmapPeak()
		n := len(s.history)
		for i := range s.heatExtras {
			if m := len(s.heatExtras[i].history); m > n {
				n = m
			}
		}
		xMax = float64(max(0, n-1)) * s.interval
		left, bottom = s.frequencyTicks(), s.timeTicksFor(n, xMax)
	} else {
		peak = spectrumMax([][]float64{s.amplitudes, s.referenceBins})
		for _, curve := range s.overlays {
			if v := spectrumMax([][]float64{curve.Amplitudes}); v > peak {
				peak = v
			}
		}
		lineMin, lineMax = s.lineBounds()
		s.peaks = s.spectrumPeaks(lineMin, lineMax)
		left, bottom = s.amplitudeTicks(lineMin, lineMax), s.frequencyTicks()
	}
	scalePeak := peak
	if scalePeak == 0 {
		scalePeak = 1
	}
	xLabel, yLabel := s.axisLabels(heat)
	label, description := "One-sided spectrum", "频谱：滚轮缩放频率轴，拖动平移，双击恢复自动范围，单击选中频点"
	if heat {
		label, description = "Time-frequency heatmap", "时频图：滚轮缩放频率轴，拖动平移，双击恢复自动范围，单击选中频点"
	}
	return ui.Column(ctx).Fill().Gap(6).Children(func() {
		ui.Row(ctx).AlignItems(ui.Center).Children(func() {
			components.Text(ctx, yLabel).FontSize(11).TextColor(th.TextMuted).SingleLine()
			ui.Spacer(ctx)
			if lo, hi := s.frequencyBounds(); s.Zoomed() && hi > lo {
				components.Text(ctx, "显示 "+spectrumFrequencyLabel(lo)+" – "+spectrumFrequencyLabel(hi)).FontSize(10).TextColor(th.TextMuted).SingleLine()
			}
		})
		axesLabel := func(_ chart.Side, tick chart.Tick) {
			components.Text(ctx, tick.Label).FontSize(10).TextColor(th.TextMuted).NoWrap()
		}
		plotPanel := func(panelLeft, panelBottom []chart.Tick, draw func(p *ui.Painter, r ui.Rect)) ui.Element {
			return chart.Plot(ctx, chart.Axes{Left: panelLeft, Bottom: panelBottom, Label: axesLabel}, func(area ui.Element) {
				// MyGo delivers no pointer-leave event to HandleInput. While the
				// pointer is pressed the drag owns the hover state; otherwise a
				// plot the pointer is no longer over clears the crosshair.
				if !s.drag.active && !area.Hovered() {
					s.hover = false
				}
				area.Label(label).Description(description).
					HandleInput(s.spectrumInput()).
					Draw(func(p *ui.Painter, r ui.Rect) {
						s.plotWidth, s.plotHeight = r.W, r.H
						draw(p, r)
					})
			}).Grow(1).Fill()
		}
		if heat && len(s.heatExtras) > 0 {
			ui.Column(ctx).Grow(1).Fill().Gap(6).Children(func() {
				panels := 1 + len(s.heatExtras)
				for k := 0; k < panels; k++ {
					panelBottom := []chart.Tick(nil)
					if k == panels-1 {
						panelBottom = bottom
					}
					panelLabel := s.heatLabel
					var ex *spectrumHeatSeries
					if k == 0 {
						if panelLabel == "" {
							panelLabel = "CH1"
						}
					} else {
						ex = &s.heatExtras[k-1]
						panelLabel = ex.label
					}
					if panelLabel != "" {
						components.Text(ctx, panelLabel).FontSize(10).Bold().TextColor(th.TextMuted).SingleLine()
					}
					series := ex
					plotPanel(left, panelBottom, func(p *ui.Painter, r ui.Rect) {
						s.drawHeatPanel(p, r, th, scalePeak, series)
					})
				}
			})
		} else {
			plotPanel(left, bottom, func(p *ui.Painter, r ui.Rect) {
				s.drawSpectrum(p, r, th, left, bottom, lineMin, lineMax, scalePeak)
			})
		}
		ui.Row(ctx).AlignItems(ui.Center).Children(func() {
			ui.Spacer(ctx)
			components.Text(ctx, xLabel).FontSize(10).TextColor(th.TextMuted).SingleLine()
			ui.Spacer(ctx)
		})
		if heat {
			caption := "线性幅度 0 → " + spectrumNumber(peak)
			if s.db {
				quantity := "幅度"
				if s.powerDB {
					quantity = "功率"
				}
				dbLo, dbHi := s.dbBounds()
				caption = quantity + " " + spectrumNumber(dbLo) + " → " + spectrumNumber(dbHi) + " dB"
			}
			components.Text(ctx, caption).FontSize(11).TextColor(th.TextMuted).SingleLine()
			ui.Row(ctx).Height(10).Gap(0).Children(func() {
				for i := 0; i < 32; i++ {
					ui.Box(ctx).Grow(1).Height(10).Background(spectrumColor(float64(i) / 31))
				}
			})
		} else if len(s.referenceBins) > 0 {
			ui.Row(ctx).Gap(12).Children(func() {
				components.Text(ctx, "● 实时").FontSize(11).TextColor(th.Accent)
				components.Text(ctx, "● 参考（已冻结）").FontSize(11).TextColor(ui.RGB(230, 140, 35))
			})
		}
		if s.selected {
			label := "选中 " + spectrumNumber(s.selectedHz) + " Hz"
			if f, v, ok := s.AmplitudeAt(s.selectedHz); ok && !heat {
				label += "   ·   频点 " + spectrumNumber(f) + " Hz · " + spectrumNumber(v) + " 输入单位"
				if s.db {
					label += " · " + spectrumNumber(s.decibels(v)) + " dB"
				}
			}
			components.Text(ctx, label).FontSize(11).TextColor(th.TextMuted).SingleLine()
		}
	})
}

// drawHeatPanel paints one heatmap series panel with its selection cursor and
// frame. A nil series denotes the primary history.
func (s *SpectrumPlot) drawHeatPanel(p *ui.Painter, r ui.Rect, th *ui.Theme, peak float64, ex *spectrumHeatSeries) {
	p.Fill(r, th.Background, 0)
	if ex == nil {
		s.drawHeat(p, r, peak)
	} else {
		s.drawHeatSeries(p, r, peak, ex)
	}
	if s.selected {
		at := s.frequencyPosition(s.selectedHz)
		if at >= 0 && at <= 1 {
			y := chart.Y(r, float32(at))
			p.Line(r.X, y, r.X+r.W, y, 1, th.Accent)
		}
	}
	axisColor := th.Border.Mix(th.Text, 0.35)
	p.Line(r.X, r.Y, r.X, r.Y+r.H, 1.5, axisColor)
	p.Line(r.X, r.Y+r.H, r.X+r.W, r.Y+r.H, 1.5, axisColor)
	p.Line(r.X, r.Y, r.X+r.W, r.Y, 1, th.Border)
	p.Line(r.X+r.W, r.Y, r.X+r.W, r.Y+r.H, 1, th.Border)
	if ex == nil {
		s.drawHover(p, r, th, true)
	}
}

// drawSpectrum paints the grid, the trace or raster, the selection cursor and a
// crisp frame inside the area chart.Plot reserves for the data.
func (s *SpectrumPlot) drawSpectrum(p *ui.Painter, r ui.Rect, th *ui.Theme, left, bottom []chart.Tick, lineMin, lineMax, peak float64) {
	heat := s.mode == SpectrumHeatmap
	p.Fill(r, th.Background, 0)
	// The frame is painted before the traces in line mode: a curve sitting
	// near zero must draw over the baseline, not be erased by it.
	axisColor := th.Border.Mix(th.Text, 0.35)
	if heat {
		s.drawHeat(p, r, peak)
	} else {
		for _, tick := range left {
			y := chart.Y(r, tick.At)
			p.Line(r.X, y, r.X+r.W, y, 1, th.Border)
		}
		for _, tick := range bottom {
			x := chart.X(r, tick.At)
			p.Line(x, r.Y, x, r.Y+r.H, 1, th.Border)
		}
		p.Line(r.X, r.Y, r.X, r.Y+r.H, 1.5, axisColor)
		p.Line(r.X, r.Y+r.H, r.X+r.W, r.Y+r.H, 1.5, axisColor)
		p.Line(r.X, r.Y, r.X+r.W, r.Y, 1, th.Border)
		p.Line(r.X+r.W, r.Y, r.X+r.W, r.Y+r.H, 1, th.Border)
		s.drawLine(p, r, lineMin, lineMax, s.referenceBins, s.referenceMaxHz, ui.RGB(230, 140, 35))
		for _, curve := range s.overlays {
			s.drawLine(p, r, lineMin, lineMax, curve.Amplitudes, curve.MaxHz, curve.Color)
		}
		s.drawLine(p, r, lineMin, lineMax, s.amplitudes, s.maxHz, th.Accent)
	}
	if s.selected {
		at := s.frequencyPosition(s.selectedHz)
		if at >= 0 && at <= 1 {
			if heat {
				y := chart.Y(r, float32(at))
				p.Line(r.X, y, r.X+r.W, y, 1, th.Accent)
			} else {
				x := chart.X(r, float32(at))
				p.Line(x, r.Y, x, r.Y+r.H, 1, th.Accent)
			}
		}
	}
	if heat {
		// The frame names the plotted region: an axis line a step brighter
		// than the grid, and hairlines on the two sides no axis sits on.
		p.Line(r.X, r.Y, r.X, r.Y+r.H, 1.5, axisColor)
		p.Line(r.X, r.Y+r.H, r.X+r.W, r.Y+r.H, 1.5, axisColor)
		p.Line(r.X, r.Y, r.X+r.W, r.Y, 1, th.Border)
		p.Line(r.X+r.W, r.Y, r.X+r.W, r.Y+r.H, 1, th.Border)
	} else {
		s.drawPeaks(p, r, th, lineMin, lineMax)
		s.drawHover(p, r, th, false)
	}
	if heat {
		s.drawHover(p, r, th, true)
	}
}

// spectrumInput handles the pointer over the plot. The wheel zooms the
// frequency axis about the pointer, a drag pans the window with the pointer, a
// double click restores the automatic range, and a press released without
// moving selects the frequency under it. Each action is applied to the plot
// first, so the drawn axis answers immediately; the range handler then mirrors
// the same window into the caller's axis form.
func (s *SpectrumPlot) spectrumInput() func(ui.InputEvent) bool {
	return func(ev ui.InputEvent) bool {
		switch ev.Kind {
		case ui.InputScroll:
			if s.plotWidth <= 0 || s.plotHeight <= 0 {
				return false
			}
			at := float64(ev.X / s.plotWidth)
			if s.mode == SpectrumHeatmap {
				at = 1 - float64(ev.Y/s.plotHeight)
			}
			return s.zoomAt(spectrumZoomFactor(ev.DY, ev.Precise), at)
		case ui.InputPointerDown:
			if ev.Button != 0 {
				return false
			}
			if ev.Clicks >= 2 {
				s.drag = spectrumDrag{}
				s.ResetFrequencyRange()
				return true
			}
			lo, hi := s.frequencyBounds()
			s.drag = spectrumDrag{active: true, heat: s.mode == SpectrumHeatmap, startX: ev.X, startY: ev.Y, lo: lo, hi: hi}
			return true
		case ui.InputPointerMove:
			if !s.drag.active {
				// MyGo reports Button -1 when no button is held; a hover move
				// carries no button, while a press-move does.
				if ev.Button >= 0 || s.plotWidth <= 0 || s.plotHeight <= 0 {
					return false
				}
				if _, hi := s.frequencyBounds(); hi <= 0 {
					return false
				}
				x := math.Max(0, math.Min(1, float64(ev.X/s.plotWidth)))
				at := x
				if s.mode == SpectrumHeatmap {
					at = 1 - math.Max(0, math.Min(1, float64(ev.Y/s.plotHeight)))
				}
				hz := s.frequencyAt(at)
				if s.hover && s.hoverHz == hz && s.hoverX == ev.X && s.hoverY == ev.Y {
					return true
				}
				s.hover, s.hoverHz, s.hoverX, s.hoverY = true, hz, ev.X, ev.Y
				return true
			}
			if ev.Button != 0 {
				return false
			}
			dx, dy := ev.X-s.drag.startX, ev.Y-s.drag.startY
			if !s.drag.moved {
				if math.Hypot(float64(dx), float64(dy)) < 3 {
					return true
				}
				s.drag.moved = true
			}
			span := s.drag.hi - s.drag.lo
			if !(span > 0) {
				return true
			}
			// The content follows the pointer, as it does in a map: dragging right
			// reveals lower frequencies, and on the heatmap's vertical frequency
			// axis dragging up does the same.
			fraction := 0.0
			switch {
			case s.drag.heat && s.plotHeight > 0:
				fraction = float64(dy) / float64(s.plotHeight)
			case !s.drag.heat && s.plotWidth > 0:
				fraction = float64(-dx) / float64(s.plotWidth)
			}
			if fraction != 0 {
				s.applyWindow(s.drag.lo+fraction*span, s.drag.hi+fraction*span)
			}
			return true
		case ui.InputPointerUp:
			if !s.drag.active {
				return false
			}
			moved := s.drag.moved
			s.drag = spectrumDrag{}
			if moved {
				return true
			}
			if s.plotWidth <= 0 || s.plotHeight <= 0 {
				return false
			}
			if _, hi := s.frequencyBounds(); hi == 0 {
				return false
			}
			at := float64(ev.X / s.plotWidth)
			if s.mode == SpectrumHeatmap {
				at = 1 - float64(ev.Y/s.plotHeight)
			}
			s.selectedHz, s.selected = s.frequencyAt(math.Max(0, math.Min(1, at))), true
			return true
		}
		return false
	}
}

// spectrumZoomFactor turns a scroll distance into a scale for the visible span:
// each wheel notch changes the span by 20%, and a touchpad's pixels are scaled
// to about the same step. Scrolling down widens the span.
func spectrumZoomFactor(dy float32, precise bool) float64 {
	steps := float64(dy)
	if precise {
		steps /= 40
	}
	return math.Pow(1.2, steps)
}

// axisLabels returns the labels of the drawn horizontal and vertical axes. The
// caller may override them with SetAxisLabels; the defaults describe the data so
// a standalone plot is still labeled.
func (s *SpectrumPlot) axisLabels(heat bool) (string, string) {
	x, y := s.axisX, s.axisY
	if y == "" {
		switch {
		case heat:
			y = "Frequency (Hz)"
		case s.db && s.powerDB:
			y = "Power (dB)"
		case s.db:
			y = "Amplitude (dB)"
		default:
			y = "Amplitude (linear)"
		}
	}
	if x == "" {
		if heat {
			x = "Time (clock, window center)"
		} else {
			x = "Frequency (Hz)"
		}
	}
	return x, y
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
	return s.spectrumHeatPeakAt(row, flo, fhi, s.maxHz)
}

func (s *SpectrumPlot) spectrumHeatPeakAt(row []float64, flo, fhi, maxHz float64) float64 {
	if maxHz <= 0 || len(row) == 0 {
		return -1
	}
	start, end := spectrumCellRange(flo/maxHz, fhi/maxHz, len(row))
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

// heatmapPeak returns the highest valid bin inside the visible frequency
// window across the primary and every extra heatmap series. It is cached by
// version: a cursor-only redraw reuses the previous scan.
func (s *SpectrumPlot) heatmapPeak() float64 {
	if s.heatPeakValid && s.heatPeakVersion == s.version {
		return s.heatPeak
	}
	peak := 0.0
	lo, hi := s.frequencyBounds()
	if hi > lo {
		for _, row := range s.history {
			peak = math.Max(peak, s.spectrumHeatPeakAt(row, lo, hi, s.maxHz))
		}
		for i := range s.heatExtras {
			ex := &s.heatExtras[i]
			for _, row := range ex.history {
				peak = math.Max(peak, s.spectrumHeatPeakAt(row, lo, hi, ex.maxHz))
			}
		}
	}
	s.heatPeakVersion, s.heatPeak, s.heatPeakValid = s.version, peak, true
	return peak
}

// heatLevelsFor is the shared raster cache for one heatmap history.
func (s *SpectrumPlot) heatLevelsFor(history [][]float64, historyBins int, maxHz float64, cache *spectrumHeatRaster, heatLo, heatHi *[]float64, r ui.Rect, scale float32, peak float64) (int, int, []float64) {
	n := len(history)
	if n == 0 || r.W <= 0 || r.H <= 0 || maxHz <= 0 {
		return 0, 0, nil
	}
	cols := min(n, max(1, int(math.Ceil(float64(r.W*scale)))))
	rows := min(historyBins, max(1, int(math.Ceil(float64(r.H*scale)))))
	if rows == 0 {
		return 0, 0, nil
	}
	if cache.valid && cache.version == s.version && cache.width == r.W && cache.height == r.H && cache.scale == scale && cache.peak == peak && cache.cols == cols && cache.rows == rows {
		return cols, rows, cache.levels
	}
	if cap(*heatLo) < rows {
		*heatLo = make([]float64, rows)
		*heatHi = make([]float64, rows)
	}
	lo, hi := (*heatLo)[:rows], (*heatHi)[:rows]
	for y := range rows {
		ylo, yhi := spectrumCellBounds(y, rows)
		lo[y], hi[y] = s.frequencyAt(ylo), s.frequencyAt(yhi)
	}
	levels := cache.levels[:0]
	if cap(levels) < cols*rows {
		levels = make([]float64, 0, cols*rows)
	}
	for x := 0; x < cols; x++ {
		xlo, xhi := spectrumCellBounds(x, cols)
		first, last := spectrumCellRange(xlo, xhi, n)
		for y := 0; y < rows; y++ {
			flo, fhi := lo[y], hi[y]
			best := -1.0
			if fhi > flo {
				for i := first; i < last; i++ {
					best = math.Max(best, s.spectrumHeatPeakAt(history[i], flo, fhi, maxHz))
				}
			}
			if best < 0 {
				levels = append(levels, -1)
				continue
			}
			levels = append(levels, s.level(best, peak))
		}
	}
	*cache = spectrumHeatRaster{valid: true, version: s.version, width: r.W, height: r.H, scale: scale, peak: peak, cols: cols, rows: rows, levels: levels}
	return cols, rows, levels
}

func (s *SpectrumPlot) heatLevels(r ui.Rect, scale float32, peak float64) (int, int, []float64) {
	return s.heatLevelsFor(s.history, s.historyBins, s.maxHz, &s.heat, &s.heatLo, &s.heatHi, r, scale, peak)
}

func (s *SpectrumPlot) heatLevelsSeries(ex *spectrumHeatSeries, r ui.Rect, scale float32, peak float64) (int, int, []float64) {
	return s.heatLevelsFor(ex.history, ex.historyBins, ex.maxHz, &ex.heat, &ex.heatLo, &ex.heatHi, r, scale, peak)
}

func (s *SpectrumPlot) drawHeatRaster(p *ui.Painter, r ui.Rect, cols, rows int, levels []float64) {
	if cols == 0 || rows == 0 {
		return
	}
	p.Clip(r, 0, func() {
		for y := 0; y < rows; y++ {
			ylo, yhi := spectrumCellBounds(y, rows)
			y0, y1 := r.Y+r.H*(1-float32(yhi)), r.Y+r.H*(1-float32(ylo))
			row := levels[y*cols : (y+1)*cols]
			for x := 0; x < cols; {
				level := row[x]
				if level < 0 {
					x++
					continue
				}
				end := x + 1
				for end < cols && row[end] == level {
					end++
				}
				xlo, _ := spectrumCellBounds(x, cols)
				_, xhi := spectrumCellBounds(end-1, cols)
				x0, x1 := r.X+r.W*float32(xlo), r.X+r.W*float32(xhi)
				p.Fill(ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, spectrumColor(level), 0)
				x = end
			}
		}
	})
}

func (s *SpectrumPlot) drawHeat(p *ui.Painter, r ui.Rect, peak float64) {
	cols, rows, levels := s.heatLevels(r, p.Scale(), peak)
	s.drawHeatRaster(p, r, cols, rows, levels)
}

func (s *SpectrumPlot) drawHeatSeries(p *ui.Painter, r ui.Rect, peak float64, ex *spectrumHeatSeries) {
	cols, rows, levels := s.heatLevelsSeries(ex, r, p.Scale(), peak)
	s.drawHeatRaster(p, r, cols, rows, levels)
}
