package app

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/uikit"
)

const (
	maxLiveSpectrumWindowsPerSecond = 125
	maxLiveSpectrumSamplesPerSecond = 40960
	// maxSpectrumHistoryWindows bounds the heatmap rows kept for both live and
	// selected time-frequency views.
	maxSpectrumHistoryWindows = 64
	// maxSpectrumWholeFrameSize is the largest padded FFT a whole-selection
	// analysis may use. It covers any selection the spectrum ring can retain.
	maxSpectrumWholeFrameSize = 16384
	// maxLiveSpectrumFFTSize is the largest live frame. Higher point counts give
	// finer Δf = sampleRate / N (0.0305 Hz at 500 Hz with 16384 points).
	maxLiveSpectrumFFTSize = 16384
)

// spectrumFFTSizes are the standard FFT lengths offered by the point-count
// select. The radix-2 analyzer is the only supported implementation.
var spectrumFFTSizes = []string{"64", "128", "256", "512", "1024", "2048", "4096", "8192", "16384"}

// spectrumOverlayState is one extra channel analysed on the same live grid as
// the primary channel. Selection and measurement stay on the primary.
type spectrumOverlayState struct {
	channel        int
	liveValues     []float64
	maxAbs         float64
	peakUnreliable bool
	smoothed       []float64
	last           Spectrum
	averaged       []float64
	avgSq          []float64
	held           []float64
	display        []float64
	history        [][]float64
	historyTimes   []time.Time
	count          int
	window         []float64
}

// spectrumState is owned by the UI thread, as is the retained selection
// capture. FFT work and history are bounded to keep each update small.
// spectrumChannelReadout is one selected channel's peak line: label plus a
// concise frequency/value pair, so every selected parameter gets its own
// reading instead of only the primary channel.
type spectrumChannelReadout struct {
	Channel int
	Label   string
	Value   string
}

type spectrumState struct {
	Channel, Size, Rate, Span, Start, End, Message, Overlap                          string
	Mode, SelectionMode                                                              string
	Window, Quantity, Scale, FrequencyScale                                          string
	FreqLow, FreqHigh, BandLow, BandHigh, Fundamental, Harmonics, HalfWidth, Average string
	Smooth                                                                           string
	AmpMin, AmpMax                                                                   string
	DBReference, DBMin, DBMax                                                        string
	DisplayError                                                                     string
	ConfigError                                                                      string
	// SelectionMessage survives the next live frame: the live path clears the
	// transient status Message on every completed window, which used to erase a
	// selection rejection before it could be read.
	SelectionMessage                          string
	RemoveDC, Hold, Advanced, Interpolate     bool
	paused                                    bool
	OverlayChannels                           []int
	overlays                                  []spectrumOverlayState
	ChannelReadouts                           []spectrumChannelReadout
	settingsScroll                            ui.ScrollState
	channelMenu                               multiSelectState
	activeQuantity, activeScale, activeWindow string
	decimateFactor                            int
	activeSpan                                float64
	decimators                                []*SpectrumDecimator
	decimateCount                             int
	decimatedValues                           []float64
	decimatedInvalid                          []bool
	activeAverage                             int
	activeReference                           float64
	smoothWeight                              float64
	display, smoothed                         []float64
	activeHold, activeRemoveDC                bool
	overlap                                   int
	Measurement                               string
	last                                      Spectrum
	averaged, avgSq, held                     []float64
	averageCount                              int
	plot                                      *uikit.SpectrumPlot
	analyzer                                  *SpectrumAnalyzer
	channel, size                             int
	// interval is the decimated grid spacing the FFT and retained rings use;
	// inputInterval is the raw arrival spacing the decimator consumes.
	interval           time.Duration
	inputInterval      time.Duration
	configuredInterval time.Duration
	source             string
	device             spectrumDeviceTiming
	alias              string
	history            [][]float64
	historyTimes       []time.Time
	historyRaw         bool
	since, continuous  int
	virtualRate        bool
	liveValues         []float64
	liveTimes          []time.Time
	// channelRings keeps the same live-window ring for every parsed channel,
	// not only the selected overlays. A channel ticked in the multi-select
	// drop-down can then be seeded from samples already received instead of
	// appearing only after another full FFT window (5 s at 50 Hz).
	channelRings          [][]float64
	liveStart, liveCount  int
	liveNext, liveArrival time.Time
	liveWindowValues      []float64
	liveWindowTimes       []time.Time
	lastAnalyzer          *SpectrumAnalyzer
	lastPadded            int
	peakUnreliable        bool
	interrupted           bool
	// pendingRateAlign records an analyzer started before a stable measured
	// cadence was available. lockCadence must align it once the arrival rate
	// locks, even if the fallback happened to differ by more than worthLocking's
	// margin only later.
	pendingRateAlign bool
}

func (m *Model) spectrumInit() {
	m.spectrum = spectrumState{Channel: "1", Size: "256", Overlap: "50", Span: "", Start: "0", End: "255", Mode: "频谱", SelectionMode: "分窗时频", Window: "Hann", Quantity: "峰值", Scale: "线性", FrequencyScale: "线性", RemoveDC: true, Average: "1", Smooth: "0", DBReference: "1", DBMin: "", DBMax: "", FreqLow: "0", FreqHigh: "0", AmpMin: "", AmpMax: "", BandLow: "0", BandHigh: "0", Fundamental: "", Harmonics: "2", HalfWidth: "1", Message: "", plot: uikit.NewSpectrumPlot()}
	// A wheel zoom or drag on the plot is an axis edit: mirroring it into the
	// 显示 form keeps the typed range, the toolbar and the drawn axis the same
	// window instead of two competing ones.
	m.spectrum.plot.SetFrequencyRangeHandler(m.spectrumSetFrequencyRange)
}

// spectrumSetFrequencyRange writes a window chosen by a plot gesture back into
// the 显示 form. (0, 0) is the automatic range.
func (m *Model) spectrumSetFrequencyRange(lo, hi float64) {
	s := &m.spectrum
	if !(hi > lo) {
		s.FreqLow, s.FreqHigh = "0", "0"
		return
	}
	s.FreqLow, s.FreqHigh = spectrumFrequencyText(lo), spectrumFrequencyText(hi)
}

// spectrumFrequencyText writes a frequency for an editable field with six
// significant digits: enough to round-trip a zoomed window without the long
// decimal tail of the derived bin edges.
func spectrumFrequencyText(hz float64) string { return strconv.FormatFloat(hz, 'g', 6, 64) }

// spectrumZoom narrows (factor > 1) or widens the drawn band about its centre.
func (m *Model) spectrumZoom(factor float64) { m.spectrum.plot.ZoomFrequency(factor) }

// spectrumResetZoom restores the automatic, full-band axis.
func (m *Model) spectrumResetZoom() { m.spectrum.plot.ResetFrequencyRange() }

// spectrumWindowText describes the band the plot is drawing right now, and how
// to leave it. It stays empty on the automatic range, where the axis title and
// the ticks already say everything.
func (m *Model) spectrumWindowText() string {
	lo, hi := m.spectrum.plot.VisibleFrequencyBounds()
	if !m.spectrum.plot.Zoomed() || !(hi > lo) {
		return ""
	}
	return "显示 " + uikit.FrequencyLabel(lo) + " – " + uikit.FrequencyLabel(hi) + " · 双击恢复全带宽"
}

// SpectrumPauseLabel describes the action performed by SpectrumTogglePause.
func (m *Model) SpectrumPauseLabel() string {
	if m.spectrum.paused {
		return "继续"
	}
	return "暂停"
}

// SpectrumTogglePause freezes acquisition so a retained range can be selected
// and analyzed. Resuming restarts the live window: samples that arrived while
// paused are missing from the grid and must not be folded into a frame.
func (m *Model) SpectrumTogglePause() {
	s := &m.spectrum
	s.paused = !s.paused
	if s.paused {
		s.SelectionMessage = ""
		s.Message = "已暂停采样：在选区中输入起止样本后点“分析选区”"
		return
	}
	// The paused interval is missing from the grid, so the retained samples and
	// the live window start a new segment instead of being stitched together.
	m.spectrumClear()
	m.selection.Clear()
	s.Message = "继续采集中"
}

func (m *Model) spectrumClear() {
	s := &m.spectrum
	s.spectrumDropHistory()
	s.resetOverlayCapture()
	s.resetDecimators()
	s.SelectionMessage = ""
	s.continuous = 0
	s.liveStart, s.liveCount = 0, 0
	s.liveNext, s.liveArrival = time.Time{}, time.Time{}
	s.interrupted = false
	s.channelRings = nil
	s.plot.SetSpectrum(nil, 0)
	s.plot.SetOverlays(nil)
	s.since = 0
	s.device.reset()
	s.source = ""
	s.alias = ""
	s.Message = "等待连续样本"
}

// resetOverlayCapture clears the live overlay rings and their plotted results
// without changing which channels the user selected.
func (s *spectrumState) resetOverlayCapture() {
	for i := range s.overlays {
		ov := &s.overlays[i]
		if len(ov.liveValues) != s.size {
			ov.liveValues = make([]float64, s.size)
		}
		for j := range ov.liveValues {
			ov.liveValues[j] = math.NaN()
		}
		ov.last = Spectrum{}
		ov.averaged, ov.avgSq, ov.held, ov.display, ov.window = nil, nil, nil, nil, nil
		ov.smoothed = nil
		ov.maxAbs, ov.peakUnreliable = 0, false
		ov.history, ov.historyTimes = nil, nil
		ov.count = 0
	}
}

// spectrumSyncOverlayStates keeps the live overlay states aligned with the
// selected channel list and the active FFT size.
func (s *spectrumState) spectrumSyncOverlayStates() {
	old := s.overlays
	next := make([]spectrumOverlayState, 0, len(s.OverlayChannels))
	for _, ch := range s.OverlayChannels {
		if ch < 0 || ch == s.channel {
			continue
		}
		var state spectrumOverlayState
		found := false
		for i := range old {
			if old[i].channel == ch {
				state, found = old[i], true
				break
			}
		}
		state.channel = ch
		if !found || len(state.liveValues) != s.size {
			state.liveValues = make([]float64, s.size)
			for j := range state.liveValues {
				state.liveValues[j] = math.NaN()
			}
			if ch >= 0 && ch < len(s.channelRings) && len(s.channelRings[ch]) == s.size {
				copy(state.liveValues, s.channelRings[ch])
			}
			state.last = Spectrum{}
			state.averaged, state.avgSq, state.held, state.display, state.window = nil, nil, nil, nil, nil
			state.smoothed = nil
			state.count = 0
		}
		next = append(next, state)
	}
	s.overlays = next
}

func (m *Model) spectrumOverlaySelected(channel int) bool {
	for _, ch := range m.spectrum.OverlayChannels {
		if ch == channel {
			return true
		}
	}
	return false
}

// setSpectrumOverlay toggles an overlay channel immediately. The same channel
// cannot be both primary and overlay, and duplicates are removed.
func (m *Model) setSpectrumOverlay(channel int, on bool) {
	s := &m.spectrum
	if channel < 0 || channel >= len(m.captureOrder) {
		return
	}
	next := make([]int, 0, len(s.OverlayChannels)+1)
	for _, ch := range s.OverlayChannels {
		if ch != channel {
			next = append(next, ch)
		}
	}
	if on && channel != s.channel {
		next = append(next, channel)
	}
	s.OverlayChannels = next
	s.spectrumSyncOverlayStates()
	if on {
		for i := range s.overlays {
			if s.overlays[i].channel == channel {
				m.spectrumPrimeOverlay(&s.overlays[i])
				break
			}
		}
	}
	m.spectrumSyncPlotOverlays()
	s.plot.SetHeatExtras(m.spectrumHeatExtras())
	if s.analyzer != nil {
		m.spectrumMeasure()
	}
}

// spectrumPrimeOverlay analyses one freshly selected overlay from the live
// window that is already retained, so ticking a channel shows its curve on
// the next frame instead of waiting for another full FFT window.
func (m *Model) spectrumPrimeOverlay(ov *spectrumOverlayState) {
	s := &m.spectrum
	if s.analyzer == nil || s.liveCount < s.size || len(ov.liveValues) != s.size {
		return
	}
	if cap(ov.window) < s.size {
		ov.window = make([]float64, s.size)
	}
	window := ov.window[:s.size]
	maxAbs := 0.0
	for j := 0; j < s.size; j++ {
		source := (s.liveStart + j) % s.size
		v := ov.liveValues[source]
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return
		}
		window[j] = v
		maxAbs = math.Max(maxAbs, math.Abs(v))
	}
	result, err := s.analyzer.Analyze(window)
	if err != nil {
		return
	}
	ov.window = window
	ov.maxAbs = maxAbs
	ov.last = result
	peakIndex := 0
	for i := 1; i < len(result.Amplitudes); i++ {
		if result.Amplitudes[i] > result.Amplitudes[peakIndex] {
			peakIndex = i
		}
	}
	ov.peakUnreliable = result.Amplitudes[peakIndex] <= maxAbs*1e-9
	m.updateOverlayDisplay(ov, result)
}

// normalizeOverlayChannels removes the primary, out-of-range and duplicate
// entries; every other parsed channel may be overlaid.
func normalizeOverlayChannels(channels []int, primary, maxChannel int) []int {
	out := make([]int, 0, len(channels))
	seen := map[int]bool{}
	for _, ch := range channels {
		if ch < 0 || ch >= maxChannel || ch == primary || seen[ch] {
			continue
		}
		seen[ch] = true
		out = append(out, ch)
	}
	return out
}

// spectrumDropHistory forgets the windows that would join an incompatible
// frequency axis or a previous continuous segment. The analyzer, source and
// device timing stay intact: a completed window can still be valid even when
// the history it would extend is not.
func (s *spectrumState) spectrumDropHistory() {
	s.history = nil
	s.historyTimes = nil
	s.historyRaw = false
	s.last = Spectrum{}
	s.lastAnalyzer, s.lastPadded = nil, 0
	s.peakUnreliable = false
	s.averaged, s.avgSq, s.held = nil, nil, nil
	s.display, s.smoothed = nil, nil
	s.averageCount = 0
	s.Measurement = ""
	for i := range s.overlays {
		ov := &s.overlays[i]
		ov.history, ov.historyTimes = nil, nil
		ov.last = Spectrum{}
		ov.averaged, ov.avgSq, ov.held, ov.display, ov.smoothed = nil, nil, nil, nil, nil
		ov.count = 0
	}
	s.plot.SetHistory(nil, 0, 0)
	s.plot.SetHeatExtras(nil)
}

// spectrumStart starts live analysis from the toolbar. A real serial line has
// no simulator rate, so before the user types one the toolbar uses the measured
// arrival cadence (falling back to 100 Hz until frames arrive) instead of
// failing with an empty rate field.
func (m *Model) spectrumStart() {
	s := &m.spectrum
	align := false
	if !m.virtualDeviceLive() && strings.TrimSpace(s.Rate) == "" {
		rate := m.arrival.rate()
		if rate <= 0 {
			rate = 100
			align = true
		} else if !m.arrival.steady() {
			align = true
		}
		s.Rate = strconv.FormatFloat(rate, 'g', 6, 64)
	}
	m.spectrumApply()
	s.pendingRateAlign = align
}

// spectrumChannelOptions lists the channels parsed from the current stream for
// the spectrum picker. Before any data arrives there is one placeholder slot.
func (m *Model) spectrumChannelOptions() []string {
	if len(m.captureOrder) == 0 {
		return []string{"1"}
	}
	options := make([]string, len(m.captureOrder))
	for i, name := range m.captureOrder {
		options[i] = fmt.Sprintf("%d · %s", i+1, name)
	}
	return options
}

// spectrumChannelValue maps the stored channel index (or an older label) to
// the current picker option, falling back to the first channel.
func (m *Model) spectrumChannelValue(value string) string {
	options := m.spectrumChannelOptions()
	index, ok := spectrumChannelIndex(value)
	if !ok || index > len(options) {
		index = 1
	}
	return options[index-1]
}

// spectrumChannelLabel names the selected channel for the header and export:
// CH<n> plus the parsed label when one exists.
func (m *Model) spectrumChannelLabel(index int) string {
	label := fmt.Sprintf("CH%d", index+1)
	if index >= 0 && index < len(m.captureOrder) && m.captureOrder[index] != "" {
		label += " · " + m.captureOrder[index]
	}
	return label
}

// spectrumChannelPickOptions builds the checked rows of the channel drop-down:
// the primary channel plus every selected overlay. Each row is selectable, so
// all channels can be chosen from one control.
func (m *Model) spectrumChannelPickOptions() []multiSelectOption {
	s := &m.spectrum
	if len(m.captureOrder) == 0 {
		return []multiSelectOption{{Label: "1", On: true}}
	}
	options := make([]multiSelectOption, len(m.captureOrder))
	for i, name := range m.captureOrder {
		options[i] = multiSelectOption{
			Label: fmt.Sprintf("%d · %s", i+1, name),
			On:    i == s.channel || m.spectrumOverlaySelected(i),
		}
	}
	return options
}

// spectrumChannelSummary is the closed drop-down's one-line value: the primary
// channel and how many extra channels are overlaid.
func (m *Model) spectrumChannelSummary() string {
	s := &m.spectrum
	if len(m.captureOrder) == 0 {
		return "1"
	}
	label := fmt.Sprintf("%d", s.channel+1)
	if s.channel >= 0 && s.channel < len(m.captureOrder) {
		label = fmt.Sprintf("%d · %s", s.channel+1, m.captureOrder[s.channel])
	}
	if n := len(m.spectrumSelectedChannels()) - 1; n > 0 {
		label += fmt.Sprintf(" +%d 通道", n)
	}
	return label
}

// spectrumSelectedChannels lists the primary and overlaid channel indexes in a
// stable order, so the drop-down's summary and visible note always match the
// curves that are drawn.
func (m *Model) spectrumSelectedChannels() []int {
	s := &m.spectrum
	out := []int{s.channel}
	for i := range m.captureOrder {
		if i != s.channel && m.spectrumOverlaySelected(i) {
			out = append(out, i)
		}
	}
	return out
}

// spectrumSelectedChannelText names every selected channel for the note under
// the drop-down. With no parsed channels the placeholder slot is reported.
func (m *Model) spectrumSelectedChannelText() string {
	if len(m.captureOrder) == 0 {
		return "1"
	}
	parts := make([]string, 0, len(m.captureOrder))
	for _, i := range m.spectrumSelectedChannels() {
		if i < 0 || i >= len(m.captureOrder) {
			continue
		}
		label := fmt.Sprintf("%d · %s", i+1, m.captureOrder[i])
		if i == m.spectrum.channel {
			label += "（主）"
		}
		parts = append(parts, label)
	}
	if len(parts) == 0 {
		return "1"
	}
	return strings.Join(parts, "、")
}

// setSpectrumChannelSelected toggles one row of the multi-select channel
// drop-down immediately. Unchecking the primary promotes the first overlay so
// at least one channel always remains selected; every other channel joins or
// leaves the overlay set.
func (m *Model) setSpectrumChannelSelected(channel int, on bool) {
	s := &m.spectrum
	if channel < 0 || channel >= len(m.captureOrder) {
		return
	}
	if on {
		if channel != s.channel {
			m.setSpectrumOverlay(channel, true)
		}
		return
	}
	if channel != s.channel {
		m.setSpectrumOverlay(channel, false)
		return
	}
	if len(s.overlays) == 0 {
		// The spectrum always needs a primary channel; keep the last one
		// selected rather than leaving the view with nothing to analyse.
		return
	}
	next := s.overlays[0].channel
	kept := make([]int, 0, len(s.OverlayChannels))
	for _, ch := range s.OverlayChannels {
		if ch != next {
			kept = append(kept, ch)
		}
	}
	s.OverlayChannels = kept
	s.Channel = m.spectrumChannelValue(strconv.Itoa(next + 1))
	s.channel = next
	s.spectrumSyncOverlayStates()
	m.spectrumSyncPlotOverlays()
	s.plot.SetHeatExtras(m.spectrumHeatExtras())
}

// spectrumChannelIndex parses both the legacy numeric value ("2") and a picker
// label ("2 · 湿度").
func spectrumChannelIndex(value string) (int, bool) {
	value = strings.TrimSpace(value)
	digits := 0
	for digits < len(value) && value[digits] >= '0' && value[digits] <= '9' {
		digits++
	}
	if digits == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(value[:digits])
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

// applyError keeps a validation failure visible in the settings rail even when
// live analysis resets the transient status line on its next window.
func (s *spectrumState) applyError(msg string) {
	s.Message = msg
	s.ConfigError = msg
}

func (m *Model) spectrumApply() {
	s := &m.spectrum
	virtual := m.virtualDeviceLive()
	rateText := s.Rate
	if virtual {
		rateText = strconv.FormatFloat(1/streamingInterval(m.SelectedRate).Seconds(), 'f', -1, 64)
	}
	channel, okChannel := spectrumChannelIndex(s.Channel)
	requestedSize, e2 := strconv.Atoi(strings.TrimSpace(s.Size))
	rate, err := strconv.ParseFloat(rateText, 64)
	if err != nil || math.IsNaN(rate) || math.IsInf(rate, 0) || rate < .001 || rate > 1000000 {
		s.applyError("请输入 0.001–1000000 Hz 的采样率并应用")
		return
	}
	maxChannel := len(m.captureOrder)
	if maxChannel < 1 {
		maxChannel = 1
	}
	if !okChannel || channel < 1 || channel > maxChannel || e2 != nil || requestedSize < 4 || requestedSize > maxLiveSpectrumFFTSize {
		s.applyError(fmt.Sprintf("通道须为 1–%d；点数须为 4–%d", maxChannel, maxLiveSpectrumFFTSize))
		return
	}
	// The FFT is radix-2. A non-power-of-two request is rounded up to the next
	// power of two, and the rounded size is written back to the form so the
	// displayed point count can never disagree with the active analyzer.
	size := spectrumNextFrameSize(requestedSize)
	span, spanErr := parseSpectrumSpan(s.Span, rate)
	if spanErr != "" {
		s.applyError(spanErr)
		return
	}
	factor, bandwidth := spectrumDecimationPlan(rate, span)
	// Keep the field in step with what actually takes effect: a requested span
	// that is not an integer division of fs/2 resolves to fs_eff/2.
	if span > 0 && !spanEqual(span, bandwidth) {
		span = bandwidth
	}
	effectiveRate := rate / float64(factor)
	overlapPercent, overlapErr := strconv.ParseFloat(s.Overlap, 64)
	if overlapErr != nil || math.IsNaN(overlapPercent) || math.IsInf(overlapPercent, 0) || overlapPercent < 0 || overlapPercent >= 100 {
		s.applyError("重叠率须为 0（含）至 100（不含）的百分数")
		return
	}
	overlap := int(float64(size) * overlapPercent / 100)
	if windowsPerSecond := effectiveRate / float64(size-overlap); windowsPerSecond > maxLiveSpectrumWindowsPerSecond || windowsPerSecond*float64(size) > maxLiveSpectrumSamplesPerSecond {
		s.applyError(fmt.Sprintf("实时频谱最多每秒 %d 窗、处理 %d 个点；请降低采样率或重叠率，或调整点数", maxLiveSpectrumWindowsPerSecond, maxLiveSpectrumSamplesPerSecond))
		return
	}
	average, avgErr := strconv.Atoi(s.Average)
	if avgErr != nil || average < 1 || average > 1024 {
		s.applyError("平均次数须为 1–1024")
		return
	}
	inputInterval := time.Duration(float64(time.Second) / rate)
	interval := inputInterval * time.Duration(factor)
	analyzer, err := NewSpectrumAnalyzerWithOptions(size, 1/interval.Seconds(), SpectrumOptions{Window: spectrumWindow(s.Window), RemoveDC: s.RemoveDC})
	if err != nil {
		s.applyError("分析设置无效：" + err.Error())
		return
	}
	s.ConfigError = ""
	s.pendingRateAlign = false
	s.plot.ClearReference()
	s.Rate = rateText
	s.virtualRate = virtual
	s.activeQuantity, s.activeWindow = s.Quantity, s.Window
	s.activeAverage, s.activeHold, s.activeRemoveDC = average, s.Hold, s.RemoveDC
	s.overlap = overlap
	s.channel, s.size, s.interval = channel-1, size, interval
	s.inputInterval = inputInterval
	s.decimateFactor = factor
	s.activeSpan = span
	s.configuredInterval = inputInterval
	s.analyzer = analyzer
	s.Size = strconv.Itoa(size)
	if span > 0 {
		s.Span = spectrumSpanText(span)
	}
	s.OverlayChannels = normalizeOverlayChannels(s.OverlayChannels, s.channel, maxChannel)
	s.spectrumSyncOverlayStates()
	m.spectrumDisplay()
	m.spectrumClear()
	s.source = spectrumSourceForm
	if virtual {
		s.source = spectrumSourceVirtual
	} else if m.recording.replayDisplay {
		s.source = spectrumSourceReplay
	}
	if size != requestedSize {
		s.Message = fmt.Sprintf("FFT 点数 %d 已取整到 %d 点（Δf %.6g Hz）", requestedSize, size, analyzer.SampleRate()/float64(size))
	}
}

// parseSpectrumSpan reads the 有效带宽 field. Empty or 0 means the full
// bandwidth fs/2; a positive span plans an integer decimation factor and its
// actual effective bandwidth is synced back after Apply.
func parseSpectrumSpan(text string, sampleRate float64) (float64, string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, ""
	}
	span, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(span) || math.IsInf(span, 0) || span < 0 {
		return 0, "有效带宽须为 0（全带宽）或大于 0 的 Hz 数值"
	}
	if span == 0 {
		return 0, ""
	}
	return span, ""
}

// spectrumSpanText writes a synced effective bandwidth with full float64
// round-trip precision. Rounding it to six digits could make the next Apply
// parse a span that floors to a different decimation factor.
func spectrumSpanText(hz float64) string {
	return strconv.FormatFloat(hz, 'g', -1, 64)
}

// spanEqual compares two bandwidths at a relative tolerance that ignores
// binary rounding from synced-back field text.
func spanEqual(a, b float64) bool {
	if a == b {
		return true
	}
	scale := math.Max(math.Abs(a), math.Abs(b))
	return scale > 0 && math.Abs(a-b) <= 1e-9*scale
}

// resetDecimators clears all per-channel anti-alias filter state. Called when
// acquisition starts, stops, or the decimation factor changes.
func (s *spectrumState) resetDecimators() {
	s.decimators = nil
	s.decimatedInvalid = nil
	s.decimateCount = 0
}

// resetDecimatorState clears filter history and phase without dropping the
// allocated decimators. A continuity break must not carry filter memory across.
func (s *spectrumState) resetDecimatorState() {
	for _, d := range s.decimators {
		d.Reset()
	}
	for i := range s.decimatedInvalid {
		s.decimatedInvalid[i] = false
	}
	s.decimateCount = 0
}

// spectrumDisplay applies the 显示 group to the plot on every build. These
// settings only choose how existing bins are drawn: they never restart the
// analyzer and never drop history, so the axis the user types is the axis drawn.
func (m *Model) spectrumDisplay() {
	s := &m.spectrum
	note := ""
	lo, loErr := strconv.ParseFloat(s.FreqLow, 64)
	hi, hiErr := strconv.ParseFloat(s.FreqHigh, 64)
	if loErr != nil || hiErr != nil {
		lo, hi = 0, 0
		note = "频率范围须为数字；0–0 为自动范围"
	}
	if hi > 0 && s.analyzer != nil {
		if nyquist := s.analyzer.SampleRate() / 2; hi > nyquist {
			hi = nyquist
			note = fmt.Sprintf("频率上限超过奈奎斯特 %.5g Hz，已按该值绘制", nyquist)
		}
	}
	if lo > 0 && s.analyzer != nil {
		// A lower limit at or above the highest analysable bin would leave the
		// axis with nothing to draw. Fall back to the automatic range and say so
		// instead of silently ignoring the typed number.
		if nyquist := s.analyzer.SampleRate() / 2; lo >= nyquist {
			lo = 0
			note = fmt.Sprintf("频率下限须小于奈奎斯特 %.5g Hz，已按自动下限绘制", nyquist)
		}
	}
	logScale := s.FrequencyScale == "对数"
	rangeLo, rangeHi := lo, hi
	if logScale {
		// DC has no place on a logarithmic axis. A typed lower bound of 0
		// means "start at the first positive bin", not "reject the whole
		// range": otherwise picking 对数 while a 0–30 Hz window is set leaves
		// the plot on the old linear axis and only shows a warning.
		if rangeLo == 0 && rangeHi > 0 {
			if s.analyzer != nil {
				first := s.analyzer.SampleRate() / float64(s.analyzer.Size())
				if first < rangeHi && first < s.analyzer.SampleRate()/2 {
					rangeLo = first
				} else {
					rangeLo, rangeHi = 0, 0
					if note == "" {
						note = fmt.Sprintf("对数刻度须有正频段，已按自动范围绘制（上限 %.5g Hz 过小）", hi)
					}
				}
			} else {
				// No bins yet: remember logarithmic mode while the empty plot
				// waits for data; the real first bin is used next frame.
				rangeLo = 1e-12
			}
		}
		if rangeHi == 0 && rangeLo > 0 {
			if s.analyzer != nil {
				if nyquist := s.analyzer.SampleRate() / 2; nyquist > rangeLo {
					rangeHi = nyquist
				}
			}
			if rangeHi <= rangeLo {
				if s.analyzer != nil && note == "" {
					note = "对数刻度上限须大于下限，已按自动范围绘制"
				}
				rangeLo, rangeHi = 0, 0
			}
		}
	}
	if !s.plot.SetFrequencyRange(rangeLo, rangeHi, logScale) && note == "" {
		note = "频率范围无效：上限须大于下限，对数刻度不含 DC"
	}

	// The linear amplitude axis is configurable too: both fields empty keeps
	// the automatic extent, and a typed pair draws exactly that range.
	if strings.TrimSpace(s.AmpMin) == "" && strings.TrimSpace(s.AmpMax) == "" {
		s.plot.SetLinearRange(0, 0, false)
	} else {
		ampMin, minErr := strconv.ParseFloat(strings.TrimSpace(s.AmpMin), 64)
		ampMax, maxErr := strconv.ParseFloat(strings.TrimSpace(s.AmpMax), 64)
		if minErr != nil || maxErr != nil {
			if note == "" {
				note = "幅度范围须为数字；两处留空为自动范围"
			}
		} else if !s.plot.SetLinearRange(ampMin, ampMax, true) {
			if note == "" {
				note = "幅度范围无效：上限须大于下限"
			}
		}
	}

	if s.Scale == "dB" {
		ref, refErr := strconv.ParseFloat(strings.TrimSpace(s.DBReference), 64)
		minText, maxText := strings.TrimSpace(s.DBMin), strings.TrimSpace(s.DBMax)
		ok := refErr == nil
		if minText == "" && maxText == "" && ok {
			if s.activeQuantity == "PSD" {
				ok = s.plot.SetAutoPowerDecibels(true, ref)
			} else {
				ok = s.plot.SetAutoDecibels(true, ref)
			}
		} else {
			dbMin, minErr := strconv.ParseFloat(minText, 64)
			dbMax, maxErr := strconv.ParseFloat(maxText, 64)
			ok = ok && minErr == nil && maxErr == nil
			if s.activeQuantity == "PSD" {
				ok = ok && s.plot.SetPowerDecibels(true, dbMin, dbMax, ref)
			} else {
				ok = ok && s.plot.SetDecibels(true, dbMin, dbMax, ref)
			}
		}
		if ok {
			s.activeScale, s.activeReference = s.Scale, ref
		} else if note == "" {
			note = "dB 设置无效：参考值须为正数，上下限留空为自动或下限须小于上限"
		}
	} else {
		if s.activeQuantity == "PSD" {
			s.plot.SetPowerDecibels(false, 0, 0, 1)
		} else {
			s.plot.SetDecibels(false, 0, 0, 1)
		}
		s.activeScale = s.Scale
	}
	// Smoothing is a display setting: 0 disables it, 1–99 is the retained
	// fraction of the previous frame (larger = calmer curve). Changing the
	// weight starts a fresh blend so a newly selected setting is not mixed
	// with the previous curve's history.
	weight := 0.0
	if text := strings.TrimSpace(s.Smooth); text != "" {
		v, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v >= 100 {
			if note == "" {
				note = "平滑须为 0–99 的百分数"
			}
		} else {
			weight = v / 100
		}
	}
	if weight != s.smoothWeight {
		s.smoothWeight = weight
		s.smoothed = nil
		for i := range s.overlays {
			s.overlays[i].smoothed = nil
		}
	}
	s.DisplayError = note
}

// spectrumAxisLabels names the drawn axes with the displayed parameter: the
// quantity, its unit and the frequency scale. The chart states what it plots, so
// the page does not need prose repeating the settings.
func (s *spectrumState) spectrumAxisLabels() (x, y string) {
	quantity, unit := "幅度", "输入单位"
	switch s.activeQuantity {
	case "RMS":
		quantity = "RMS"
	case "PSD":
		quantity, unit = "PSD", "输入单位²/Hz"
	case "ASD":
		quantity, unit = "ASD", "输入单位/√Hz"
	}
	if s.activeScale == "dB" {
		y = quantity + "（dB）"
	} else {
		y = quantity + "（" + unit + "）"
	}
	frequency := "频率（Hz，线性）"
	if s.plot.FrequencyLog() {
		frequency = "频率（Hz，对数）"
	}
	if s.Mode == "时频图" {
		return "时间（窗中心）", frequency
	}
	return frequency, y
}

func (m *Model) spectrumReceive(values []float64, received time.Time, metadata ...TelemetryMetadata) {
	s := &m.spectrum
	if s.analyzer == nil || s.paused {
		return
	}
	if s.channel >= len(values) || math.IsNaN(values[s.channel]) || math.IsInf(values[s.channel], 0) {
		m.spectrumClear()
		s.Message = "样本缺失或时间不连续，已拒绝分析并清除时频历史"
		return
	}
	if len(s.liveValues) != s.size {
		s.liveValues = make([]float64, s.size)
		s.liveTimes = make([]time.Time, s.size)
		s.liveStart, s.liveCount = 0, 0
		s.liveNext, s.liveArrival = time.Time{}, time.Time{}
	}
	var meta TelemetryMetadata
	if len(metadata) > 0 {
		meta = metadata[0]
	}
	if spectrumDeviceTimeAvailable(meta) {
		m.spectrumReceiveDevice(values, received, meta)
		return
	}
	// A device timestamp may disappear mid-stream. Drop the partial device
	// window and return to the configured/host time base instead of silently
	// continuing on a stale grid.
	fallback := false
	if s.source == spectrumSourceDevice {
		s.device.reset()
		s.spectrumRestartWindow()
		s.interrupted = true
		if s.configuredInterval > 0 && differs(s.configuredInterval, s.inputInterval) {
			m.spectrumLockRateFrom(s.configuredInterval, "")
		}
		s.source = m.spectrumDefaultSource()
		s.alias = ""
		fallback = true
	}
	if s.source == "" || s.source == spectrumSourceForm {
		if m.arrival.locked() && !differs(m.arrival.median(), s.inputInterval) {
			s.source = spectrumSourceArrival
		}
	}
	m.spectrumReceiveHost(values, received)
	if fallback {
		s.Message = spectrumDeviceFallbackMessage + "；" + s.Message
	}
}

// spectrumReceiveHost keeps the original host-arrival grid. The FFT needs
// uniformly spaced samples, so live frames sit on that grid; a real interruption
// restarts the window at the arrival instead of folding the gap into a
// full-length frame that never existed.
func (m *Model) spectrumReceiveHost(values []float64, received time.Time) {
	s := &m.spectrum
	if !s.liveArrival.IsZero() && !received.IsZero() {
		gap := received.Sub(s.liveArrival)
		limit := 5 * s.inputInterval
		if limit < 100*time.Millisecond {
			limit = 100 * time.Millisecond
		}
		if gap < 0 || gap > limit {
			if s.liveCount > 0 {
				s.interrupted = true
				s.Message = fmt.Sprintf("采样停流 %.6g ms，已重新采集本窗；历史在下一个完整窗时清除", float64(gap)/float64(time.Millisecond))
			}
			s.liveStart, s.liveCount = 0, 0
			s.liveNext = received
			s.resetDecimatorState()
		}
	}
	if s.liveNext.IsZero() {
		s.liveNext = received
		if s.liveNext.IsZero() {
			s.liveNext = time.Now()
		}
	}
	at := s.liveNext
	s.liveNext = s.liveNext.Add(s.inputInterval)
	s.liveArrival = received
	m.spectrumPushValues(values, at)
}

// spectrumRestartWindow drops the partial live window after a time-base change
// or a continuity break. The analyzer and completed history stay until a window
// on the new segment proves whether it belongs to the same history.
func (s *spectrumState) spectrumRestartWindow() {
	s.liveStart, s.liveCount = 0, 0
	s.liveNext, s.liveArrival = time.Time{}, time.Time{}
	s.since = 0
	s.channelRings = nil
	s.resetDecimatorState()
}

// spectrumPushValues receives one sample vector on the raw input grid. With a
// decimation factor it filters every raw sample first and forwards only the
// downsampled result on the effective grid; M = 1 passes straight through.
// Both the host-arrival path and the resampled device timestamp path share it.
func (m *Model) spectrumPushValues(values []float64, at time.Time) {
	s := &m.spectrum
	if s.decimateFactor > 1 {
		m.spectrumPushRaw(values, at)
		return
	}
	m.spectrumPushDecimated(values, at)
}

// spectrumPushRaw feeds every raw input sample through the per-channel
// anti-alias decimators. Only every M-th filtered sample is passed on to the
// analyzer rings, all stamped on the decimated grid (interval = inputInterval*M).
func (m *Model) spectrumPushRaw(values []float64, at time.Time) {
	s := &m.spectrum
	channels := len(m.captureOrder)
	if len(values) > channels {
		channels = len(values)
	}
	if channels < 1 {
		channels = 1
	}
	if len(s.decimators) < channels {
		next := make([]*SpectrumDecimator, channels)
		copy(next, s.decimators)
		for i := len(s.decimators); i < channels; i++ {
			d, err := newSpectrumDecimator(s.decimateFactor)
			if err != nil {
				return
			}
			next[i] = d
		}
		s.decimators = next
	}
	if len(s.decimatedInvalid) < channels {
		s.decimatedInvalid = append(s.decimatedInvalid, make([]bool, channels-len(s.decimatedInvalid))...)
	}
	for i := 0; i < channels; i++ {
		v := math.NaN()
		if i < len(values) {
			v = values[i]
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			// A missing sample invalidates this channel's window; clear the
			// filter instead of letting NaN poison every later output.
			s.decimators[i].Reset()
			s.decimatedInvalid[i] = true
			continue
		}
		s.decimators[i].Push(v)
	}
	s.decimateCount++
	if s.decimateCount < s.decimateFactor {
		return
	}
	s.decimateCount = 0
	if cap(s.decimatedValues) < channels {
		s.decimatedValues = make([]float64, channels)
	}
	out := s.decimatedValues[:channels]
	for i := range out {
		if s.decimatedInvalid[i] {
			out[i] = math.NaN()
			s.decimatedInvalid[i] = false
		} else {
			out[i] = s.decimators[i].Output()
		}
	}
	m.spectrumPushDecimated(out, at)
}

// spectrumPushDecimated appends one sample vector on the effective (decimated)
// grid and analyzes the completed live window.
func (m *Model) spectrumPushDecimated(values []float64, at time.Time) {
	s := &m.spectrum
	primary := math.NaN()
	if s.channel >= 0 && s.channel < len(values) {
		primary = values[s.channel]
	}
	// Retain the sample on the analyzer's own grid: the 选区 indexes refer to
	// this ring, so a selected range is uniformly spaced by construction.
	m.selection.Push(at, primary)
	var slot int
	if s.liveCount < s.size {
		slot = (s.liveStart + s.liveCount) % s.size
		s.liveValues[slot], s.liveTimes[slot] = primary, at
		s.liveCount++
	} else {
		slot = s.liveStart
		s.liveValues[slot], s.liveTimes[slot] = primary, at
		s.liveStart = (s.liveStart + 1) % s.size
	}
	// Retain every parsed channel on the same ring, so an overlay ticked later
	// can be seeded with the current window immediately.
	channels := len(m.captureOrder)
	if len(values) > channels {
		channels = len(values)
	}
	s.ensureChannelRings(channels)
	for ci := range s.channelRings {
		value := math.NaN()
		if ci < len(values) {
			v := values[ci]
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				value = v
			}
		}
		s.channelRings[ci][slot] = value
	}
	for i := range s.overlays {
		ov := &s.overlays[i]
		if len(ov.liveValues) != s.size {
			ov.liveValues = make([]float64, s.size)
			for j := range ov.liveValues {
				ov.liveValues[j] = math.NaN()
			}
		}
		value := math.NaN()
		if ov.channel >= 0 && ov.channel < len(values) {
			v := values[ov.channel]
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				value = v
			}
		}
		ov.liveValues[slot] = value
	}
	s.since++
	if s.liveCount < s.size {
		if s.interrupted {
			s.Message = fmt.Sprintf("采样间隔中断，已重新采集 %d / %d；历史在下一个完整窗时清除", s.liveCount, s.size)
		} else {
			s.Message = fmt.Sprintf("等待样本 %d / %d", s.liveCount, s.size)
		}
		return
	}
	if s.since < s.size-s.overlap {
		return
	}
	s.since = 0
	if cap(s.liveWindowValues) < s.size {
		s.liveWindowValues = make([]float64, s.size)
		s.liveWindowTimes = make([]time.Time, s.size)
	}
	s.liveWindowValues = s.liveWindowValues[:s.size]
	s.liveWindowTimes = s.liveWindowTimes[:s.size]
	for i := 0; i < s.size; i++ {
		source := (s.liveStart + i) % s.size
		s.liveWindowValues[i], s.liveWindowTimes[i] = s.liveValues[source], s.liveTimes[source]
	}
	m.spectrumAnalyzeSamples(s.liveWindowValues, s.liveWindowTimes, s.analyzer, true)
	if len(s.history) > 0 {
		m.spectrumAnalyzeOverlays(s.analyzer)
	}
}

// ensureChannelRings grows the per-channel capture rings to n channels at the
// analyzer's current frame size, filling new rows with NaN gaps.
func (s *spectrumState) ensureChannelRings(n int) {
	if n < 1 {
		n = 1
	}
	if len(s.channelRings) < n {
		rings := make([][]float64, n)
		copy(rings, s.channelRings)
		s.channelRings = rings
	}
	for i := range s.channelRings {
		if len(s.channelRings[i]) != s.size {
			row := make([]float64, s.size)
			for j := range row {
				row[j] = math.NaN()
			}
			s.channelRings[i] = row
		}
	}
}

// spectrumResultValues selects the active displayed quantity from one FFT
// result without copying.
func spectrumResultValues(r Spectrum, quantity string) []float64 {
	switch quantity {
	case "RMS":
		return r.RMS
	case "PSD":
		return r.PSD
	case "ASD":
		return r.ASD
	default:
		return r.Amplitudes
	}
}

// spectrumAnalyzeOverlays runs the same analyzer over each selected overlay
// channel's live window. A channel with a missing sample in the window has no
// valid spectrum for that frame; its curve is dropped until the next complete
// window instead of inventing zeros.
func (m *Model) spectrumAnalyzeOverlays(analyzer *SpectrumAnalyzer) {
	s := &m.spectrum
	if analyzer == nil || len(s.overlays) == 0 {
		return
	}
	center := spectrumSampleCenter(s.liveWindowTimes)
	for i := range s.overlays {
		ov := &s.overlays[i]
		if cap(ov.window) < s.size {
			ov.window = make([]float64, s.size)
		}
		window := ov.window[:s.size]
		valid := true
		maxAbs := 0.0
		for j := 0; j < s.size; j++ {
			source := (s.liveStart + j) % s.size
			v := ov.liveValues[source]
			if math.IsNaN(v) || math.IsInf(v, 0) {
				valid = false
				break
			}
			window[j] = v
			maxAbs = math.Max(maxAbs, math.Abs(v))
		}
		var display []float64
		if valid {
			if result, err := analyzer.Analyze(window); err == nil {
				ov.maxAbs = maxAbs
				ov.last = result
				peakIndex := 0
				for i := 1; i < len(result.Amplitudes); i++ {
					if result.Amplitudes[i] > result.Amplitudes[peakIndex] {
						peakIndex = i
					}
				}
				ov.peakUnreliable = result.Amplitudes[peakIndex] <= maxAbs*1e-9
				m.updateOverlayDisplay(ov, result)
				display = append([]float64(nil), ov.display...)
			}
		}
		if display == nil {
			ov.last = Spectrum{}
			ov.averaged, ov.avgSq, ov.held, ov.display, ov.smoothed = nil, nil, nil, nil, nil
			ov.count = 0
		}
		ov.history = append(ov.history, display)
		ov.historyTimes = append(ov.historyTimes, center)
		if len(ov.history) > maxSpectrumHistoryWindows {
			ov.history = ov.history[len(ov.history)-maxSpectrumHistoryWindows:]
			ov.historyTimes = ov.historyTimes[len(ov.historyTimes)-maxSpectrumHistoryWindows:]
		}
	}
	m.spectrumSyncPlotOverlays()
	if len(s.history) > 0 {
		m.spectrumSetHistory()
	}
	m.spectrumMeasure()
}

// updateOverlayDisplay mirrors the primary channel's average and peak-hold
// semantics for one overlay result. Amplitude-like quantities (peak, RMS, ASD)
// average in the power domain and take the square root; PSD is already a power
// quantity and averages linearly.
func (m *Model) updateOverlayDisplay(ov *spectrumOverlayState, result Spectrum) {
	s := &m.spectrum
	values := spectrumResultValues(result, s.activeQuantity)
	n := s.activeAverage
	if n < 1 || n > 1024 {
		n = 1
	}
	powerAverage := n > 1 && s.activeQuantity != "PSD"
	if len(ov.averaged) != len(values) {
		ov.averaged = append([]float64(nil), values...)
		if powerAverage {
			ov.avgSq = make([]float64, len(values))
			for i, v := range values {
				ov.avgSq[i] = v * v
				ov.averaged[i] = math.Sqrt(ov.avgSq[i])
			}
		} else {
			ov.avgSq = ov.avgSq[:0]
		}
		ov.count = 1
	} else {
		ov.count = min(ov.count+1, n)
		if powerAverage {
			if len(ov.avgSq) != len(values) {
				ov.avgSq = make([]float64, len(values))
				for i, v := range ov.averaged {
					ov.avgSq[i] = v * v
				}
			}
			for i, v := range values {
				ov.avgSq[i] += (v*v - ov.avgSq[i]) / float64(ov.count)
				ov.averaged[i] = math.Sqrt(ov.avgSq[i])
			}
		} else {
			ov.avgSq = ov.avgSq[:0]
			for i, v := range values {
				ov.averaged[i] += (v - ov.averaged[i]) / float64(ov.count)
			}
		}
	}
	display := ov.averaged
	if s.activeHold {
		display = append([]float64(nil), ov.averaged...)
		if len(ov.held) != len(display) {
			ov.held = append([]float64(nil), display...)
		}
		for i, v := range display {
			ov.held[i] = math.Max(ov.held[i], v)
			display[i] = ov.held[i]
		}
	} else {
		ov.held = nil
	}
	display = smoothBins(s.smoothWeight, display, &ov.smoothed)
	ov.display = display
}

// smoothBins blends the previous displayed bins with the new frame using the
// configured retained fraction. weight <= 0 disables smoothing.
func smoothBins(weight float64, bins []float64, state *[]float64) []float64 {
	if weight <= 0 {
		*state = (*state)[:0]
		return bins
	}
	if len(*state) != len(bins) {
		*state = append((*state)[:0], bins...)
		return *state
	}
	for i := range bins {
		(*state)[i] = weight*(*state)[i] + (1-weight)*bins[i]
	}
	return *state
}

// spectrumSyncPlotOverlays publishes every analyzed overlay curve to the plot.
func (m *Model) spectrumSyncPlotOverlays() {
	s := &m.spectrum
	curves := make([]uikit.SpectrumOverlay, 0, len(s.overlays))
	if s.Mode != "时频图" {
		for i := range s.overlays {
			ov := &s.overlays[i]
			if len(ov.last.Frequencies) < 2 || len(ov.display) == 0 {
				continue
			}
			curves = append(curves, uikit.SpectrumOverlay{
				Amplitudes: ov.display,
				MaxHz:      ov.last.Frequencies[len(ov.last.Frequencies)-1],
				Color:      uikit.SeriesColor(ov.channel),
				Label:      m.spectrumChannelLabel(ov.channel),
			})
		}
	}
	s.plot.SetOverlays(curves)
}

func (m *Model) spectrumAnalyze(frames []selectionCaptureFrame, live bool) {
	values := make([]float64, len(frames))
	times := make([]time.Time, len(frames))
	for i, f := range frames {
		times[i] = f.Time
		values[i] = f.Value
	}
	m.spectrumAnalyzeSamples(values, times, m.spectrum.analyzer, live)
}

// spectrumAnalyzeSamples analyzes one full fixed-size frame with the active
// analyzer. values must have exactly analyzer.Size() entries and times holds
// one timestamp per sample.
func (m *Model) spectrumAnalyzeSamples(values []float64, times []time.Time, analyzer *SpectrumAnalyzer, live bool) {
	s := &m.spectrum
	if analyzer == nil {
		return
	}
	if len(values) != analyzer.Size() || len(times) != len(values) || len(times) == 0 {
		m.spectrumClear()
		s.Message = "样本缺失或时间不连续，已拒绝分析并清除时频历史"
		return
	}
	for i := 1; i < len(times); i++ {
		if times[i].Sub(times[i-1]) != s.interval {
			m.spectrumClear()
			s.Message = "样本缺失或时间不连续，已拒绝分析并清除时频历史"
			return
		}
	}
	result, err := analyzer.Analyze(values)
	if err != nil {
		m.spectrumClear()
		s.Message = "分析失败：" + err.Error()
		return
	}
	m.spectrumAcceptFrame(result, values, times, analyzer, 0, live)
}

// spectrumAcceptFrame installs one analyzed frame as the current spectrum,
// updates plot history and measurements, and keeps the raw input slice for the
// scale used by the unreliable-peak caveat. values holds only real samples,
// never a zero-padded tail.
func (m *Model) spectrumAcceptFrame(result Spectrum, values []float64, times []time.Time, analyzer *SpectrumAnalyzer, padded int, live bool) {
	s := &m.spectrum
	// Do not compress a skipped interval between otherwise valid FFT windows.
	historyGap := false
	if live && len(s.historyTimes) > 0 {
		center := spectrumSampleCenter(times)
		previous := s.historyTimes[len(s.historyTimes)-1]
		if center.IsZero() || previous.IsZero() || center.Sub(previous) != time.Duration(s.size-s.overlap)*s.interval {
			historyGap = true
			s.spectrumDropHistory()
		}
	}
	s.last = result
	s.lastAnalyzer, s.lastPadded = analyzer, padded
	s.interrupted = false
	m.spectrumUpdatePlot(result, live)
	if live {
		s.history = append(s.history, s.spectrumDisplayBins())
		s.historyTimes = append(s.historyTimes, spectrumSampleCenter(times))
		if len(s.history) > maxSpectrumHistoryWindows {
			s.history = s.history[len(s.history)-maxSpectrumHistoryWindows:]
			s.historyTimes = s.historyTimes[len(s.historyTimes)-maxSpectrumHistoryWindows:]
		}
		s.historyRaw = false
		m.spectrumSetHistory()
	}
	peakIndex := 0
	for i := 1; i < len(result.Amplitudes); i++ {
		if result.Amplitudes[i] > result.Amplitudes[peakIndex] {
			peakIndex = i
		}
	}
	// A peak that is negligible against the input is not a reading worth
	// quoting as a peak. The first bin after DC removal is still a real bin:
	// it gets a low-frequency caveat in the measurement line, not a refusal,
	// because a strong low-frequency peak is exactly what a user may need to
	// measure. The flag is recomputed here because only this frame has the raw
	// sample scale.
	maxSample := 0.0
	for _, value := range values {
		maxSample = math.Max(maxSample, math.Abs(value))
	}
	s.peakUnreliable = result.Amplitudes[peakIndex] <= maxSample*1e-9
	// The caveat depends on the peak and on the time base that produced this
	// window, so it is recomputed for every frame instead of carried over.
	s.alias = m.spectrumAliasingWarning(result, peakIndex, analyzer)
	// The status line carries only what needs saying: waiting, rejections and
	// caveats. Parameters live in the parameter line and on the axes, and the
	// reading lives in the measurement line, so nothing is stated twice.
	s.Message = ""
	if historyGap {
		s.spectrumStatus("到达间隔跳变，时频历史已清除")
	}
	if s.alias != "" {
		s.spectrumStatus(s.alias)
	}
	m.spectrumMeasure()
}

// spectrumStatus appends one short status phrase without leaving a dangling
// separator when the line was empty.
func (s *spectrumState) spectrumStatus(text string) {
	if text == "" {
		return
	}
	if s.Message == "" {
		s.Message = text
		return
	}
	s.Message += "；" + text
}

// spectrumLockRate rebuilds the analyzer at the measured arrival interval so the
// frequency axis reports observed Hz instead of the number typed into the form.
// Windows already analysed at the old rate belong to a different frequency axis,
// so they cannot be relabelled: the history and the partial live window are
// dropped and rebuilt at the measured rate.
func (m *Model) spectrumLockRate(interval time.Duration) {
	m.spectrumLockRateFrom(interval, spectrumSourceArrival)
}

func (m *Model) spectrumLockRateFrom(interval time.Duration, source string) {
	s := &m.spectrum
	if interval <= 0 || s.analyzer == nil || !differs(interval, s.inputInterval) {
		return
	}
	rawRate := 1 / interval.Seconds()
	factor, bandwidth := spectrumDecimationPlan(rawRate, s.activeSpan)
	if factor < 1 {
		factor = 1
	}
	effectiveInterval := interval * time.Duration(factor)
	analyzer, err := NewSpectrumAnalyzerWithOptions(s.size, 1/effectiveInterval.Seconds(), SpectrumOptions{Window: spectrumWindow(s.activeWindow), RemoveDC: s.activeRemoveDC})
	if err != nil {
		return
	}
	if source == "" {
		source = spectrumSourceArrival
	}
	if s.activeSpan > 0 && !spanEqual(s.activeSpan, bandwidth) {
		s.activeSpan = bandwidth
	}
	if s.activeSpan > 0 {
		s.Span = spectrumSpanText(s.activeSpan)
	}
	s.decimateFactor = factor
	s.inputInterval = interval
	s.analyzer, s.interval = analyzer, effectiveInterval
	s.Rate = strconv.FormatFloat(rawRate, 'f', -1, 64)
	s.source = source
	s.resetDecimators()
	// Windows analysed at the old rate are not re-labelled: their bins belong to
	// a different frequency axis, so the history and the partial live window are
	// dropped and rebuilt at the measured rate.
	s.history, s.historyTimes = nil, nil
	s.historyRaw = false
	s.last, s.lastAnalyzer, s.lastPadded = Spectrum{}, nil, 0
	s.peakUnreliable = false
	s.averaged, s.avgSq, s.held = nil, nil, nil
	s.display, s.smoothed = nil, nil
	s.averageCount = 0
	s.liveStart, s.liveCount = 0, 0
	s.liveNext, s.liveArrival = time.Time{}, time.Time{}
	s.since = 0
	s.interrupted = false
	s.alias = ""
	s.plot.SetHistory(nil, 0, 0)
	s.resetOverlayCapture()
	s.plot.SetOverlays(nil)
	m.selection.Clear()
	m.selectionMsg = fmt.Sprintf("采样率已按%s锁定，保留样本重新采集", source)
	s.Message = fmt.Sprintf("采样率已按%s锁定为 %.6g Hz；时频历史按新时间基准重新采集", source, 1/interval.Seconds())
}

// spectrumSelectionError reports a rejected selection. The text is kept in
// SelectionMessage as well as the transient status line so the next live frame
// cannot erase it before the user reads it.
func (s *spectrumState) spectrumSelectionError(msg string) {
	s.Message, s.SelectionMessage = msg, msg
}

func (m *Model) spectrumSelection() {
	s := &m.spectrum
	s.SelectionMessage = ""
	if s.analyzer == nil {
		s.spectrumSelectionError("请先应用固定采样率和频谱设置")
		return
	}
	frames := m.selection.Frames()
	if !s.paused {
		if len(frames) == 0 {
			s.spectrumSelectionError("暂无保留样本：请先启动频谱分析并采集")
			return
		}
		// Analyzing a retained range is a read-only operation: pause the live
		// window automatically instead of forcing a separate step first.
		s.paused = true
	}
	start, e1 := strconv.Atoi(strings.TrimSpace(s.Start))
	end, e2 := strconv.Atoi(strings.TrimSpace(s.End))
	if e1 != nil || e2 != nil || start < 0 || end < start || end >= len(frames) {
		s.spectrumSelectionError(fmt.Sprintf("选区须在 0–%d 内（样本序号，含首尾）", len(frames)-1))
		return
	}
	length := end - start + 1
	whole := s.SelectionMode == "选区整体频谱"
	if whole {
		if length < 4 || length > maxSpectrumWholeFrameSize {
			s.spectrumSelectionError(fmt.Sprintf("选区整体频谱须包含 4–%d 个连续样本；请缩短选区", maxSpectrumWholeFrameSize))
			return
		}
	} else if length < s.size {
		s.spectrumSelectionError(fmt.Sprintf("选区须在 0–%d 内，至少包含 %d 个连续样本（含首尾）；当前只选了 %d 个", len(frames)-1, s.size, length))
		return
	} else if _, err := spectrumCaptureFrameCount(length, s.size, s.overlap); err != nil {
		s.spectrumSelectionError(fmt.Sprintf("选区最多支持 %d 窗；请缩短选区或降低重叠率", maxSpectrumCaptureFrames))
		return
	}
	values := make([]float64, length)
	times := make([]time.Time, length)
	for i := 0; i < length; i++ {
		f := frames[start+i]
		if math.IsNaN(f.Value) || math.IsInf(f.Value, 0) || (i > 0 && f.Time.Sub(frames[start+i-1].Time) != s.interval) {
			m.spectrumClear()
			s.spectrumSelectionError("样本缺失或时间不连续，已拒绝分析并清除时频历史")
			return
		}
		values[i], times[i] = f.Value, f.Time
	}
	// A selected spectrum is independent of the live history.
	s.history = nil
	s.historyTimes = nil
	s.historyRaw = false
	s.averaged, s.avgSq, s.held = nil, nil, nil
	s.display, s.smoothed = nil, nil
	s.averageCount = 0
	for i := range s.overlays {
		s.overlays[i].history, s.overlays[i].historyTimes = nil, nil
	}
	s.plot.SetHistory(nil, 0, 0)
	s.plot.SetHeatExtras(nil)
	if whole {
		// Zero-padding the whole selection keeps every selected sample in one
		// window; padding narrows the bin spacing but does not add resolution.
		// The original N sample count owns DC removal, windowing and
		// normalization, so the padded tail is exact zero and no DC step leaks.
		padded := spectrumPaddedFrameSize(length)
		result, err := AnalyzeZeroPadded(values, padded, 1/s.interval.Seconds(), SpectrumOptions{Window: spectrumWindow(s.activeWindow), RemoveDC: s.activeRemoveDC})
		if err != nil {
			s.spectrumSelectionError("分析设置无效：" + err.Error())
			return
		}
		analyzer, err := NewSpectrumAnalyzerWithOptions(padded, 1/s.interval.Seconds(), SpectrumOptions{Window: spectrumWindow(s.activeWindow), RemoveDC: s.activeRemoveDC})
		if err != nil {
			s.spectrumSelectionError("分析设置无效：" + err.Error())
			return
		}
		m.spectrumAcceptFrame(result, values, times, analyzer, padded-length, false)
		s.Mode = "频谱"
		s.spectrumStatus(fmt.Sprintf("选区整体频谱：%d 个选中样本零填充到 %d 点", length, padded))
		return
	}
	results, err := AnalyzeSpectrumCapture(values, SpectrumCaptureOptions{
		Start: 0, End: len(values), FrameSize: s.size, Overlap: s.overlap,
		SampleRate: 1 / s.interval.Seconds(), Spectrum: SpectrumOptions{Window: spectrumWindow(s.activeWindow), RemoveDC: s.activeRemoveDC},
	})
	if err != nil {
		m.spectrumClear()
		s.spectrumSelectionError("分析失败：" + err.Error())
		return
	}
	last := results[len(results)-1]
	m.spectrumAnalyze(frames[start+last.Start:start+last.Start+s.size], false)
	if len(results) > 1 {
		for _, frame := range results {
			s.history = append(s.history, s.spectrumQuantityBins(frame.Spectrum))
			s.historyTimes = append(s.historyTimes, spectrumSampleCenter(times[frame.Start:frame.Start+s.size]))
			if len(s.history) > maxSpectrumHistoryWindows {
				s.history = s.history[len(s.history)-maxSpectrumHistoryWindows:]
				s.historyTimes = s.historyTimes[len(s.historyTimes)-maxSpectrumHistoryWindows:]
			}
		}
		s.historyRaw = true
		m.spectrumSetHistory()
		s.Mode = "时频图"
		s.spectrumStatus(fmt.Sprintf("分窗时频：选区 %d 窗，显示最近 %d 窗", len(results), len(s.history)))
	} else {
		s.Mode = "频谱"
	}
}

// spectrumPaddedFrameSize returns the smallest usable FFT size that can hold
// length samples. Padding is zero fill, so it only interpolates the spectrum.
func spectrumPaddedFrameSize(length int) int {
	size := 4
	for size < length && size < maxSpectrumWholeFrameSize {
		size <<= 1
	}
	return size
}

// spectrumSelectAll fills the selection fields with every retained sample, so a
// user does not have to read the ring bound off the note and type it in.
func (m *Model) spectrumSelectAll() {
	if count := m.selection.Count(); count > 0 {
		m.spectrum.Start = "0"
		m.spectrum.End = strconv.Itoa(count - 1)
	}
}

// spectrumSelectionPreview describes what the current selection fields would
// analyse: sample count, effective FFT size and Δf. The selection is a range of
// retained samples, not a frequency window; this note makes that visible before
// the user presses 分析选区.
func (m *Model) spectrumSelectionPreview() string {
	s := &m.spectrum
	count := m.selection.Count()
	if count == 0 {
		return "暂无保留样本：先启动频谱分析并暂停采样"
	}
	start, e1 := strconv.Atoi(strings.TrimSpace(s.Start))
	end, e2 := strconv.Atoi(strings.TrimSpace(s.End))
	rate := 0.0
	if s.analyzer != nil {
		rate = s.analyzer.SampleRate()
	}
	prefix := fmt.Sprintf("保留样本 0–%d（含首尾）", count-1)
	if e1 != nil || e2 != nil || start < 0 || end < start || end >= count {
		return prefix + "；起点/终点须在上述样本序号内"
	}
	length := end - start + 1
	if s.SelectionMode == "选区整体频谱" {
		if length < 4 || length > maxSpectrumWholeFrameSize {
			return fmt.Sprintf("%s；已选 %d 个样本，整体频谱须 4–%d 个", prefix, length, maxSpectrumWholeFrameSize)
		}
		size := spectrumPaddedFrameSize(length)
		if rate > 0 {
			return fmt.Sprintf("%s；已选 %d 个样本 → %d 点 FFT，Δf = %.6g Hz", prefix, length, size, rate/float64(size))
		}
		return fmt.Sprintf("%s；已选 %d 个样本 → %d 点 FFT", prefix, length, size)
	}
	if length < s.size {
		return fmt.Sprintf("%s；已选 %d 个样本，分窗时频至少需一窗 %d 个样本", prefix, length, s.size)
	}
	if wins, err := spectrumCaptureFrameCount(length, s.size, s.overlap); err != nil {
		return fmt.Sprintf("%s；已选 %d 个样本，超过 %d 窗上限", prefix, length, maxSpectrumCaptureFrames)
	} else if rate > 0 {
		return fmt.Sprintf("%s；已选 %d 个样本 → %d 窗 × %d 点 FFT，Δf = %.6g Hz", prefix, length, wins, s.size, rate/float64(s.size))
	} else {
		return fmt.Sprintf("%s；已选 %d 个样本 → %d 窗 × %d 点 FFT", prefix, length, wins, s.size)
	}
}

func spectrumSampleCenter(times []time.Time) time.Time {
	if len(times) == 0 || times[0].IsZero() {
		return time.Time{}
	}
	return times[0].Add(times[len(times)-1].Sub(times[0]) / 2)
}

// spectrumHeatExtras describes the overlay channels' heatmap histories for the
// plot's multi-channel heatmap panels.
func (m *Model) spectrumHeatExtras() []uikit.SpectrumHeatLayer {
	s := &m.spectrum
	if len(s.overlays) == 0 || s.interval <= 0 {
		return nil
	}
	maxHz := 0.5 / s.interval.Seconds()
	step := float64(s.size-s.overlap) * s.interval.Seconds()
	extras := make([]uikit.SpectrumHeatLayer, 0, len(s.overlays))
	for i := range s.overlays {
		ov := &s.overlays[i]
		if len(ov.history) == 0 {
			continue
		}
		label := fmt.Sprintf("CH%d", ov.channel+1)
		if ov.channel >= 0 && ov.channel < len(m.captureOrder) && m.captureOrder[ov.channel] != "" {
			label += " · " + m.captureOrder[ov.channel]
		}
		extras = append(extras, uikit.SpectrumHeatLayer{
			Label:           label,
			History:         ov.history,
			MaxHz:           maxHz,
			IntervalSeconds: step,
		})
	}
	return extras
}

// spectrumSetHistory publishes the retained windows on the plot's time axis;
// the settings rail owns the explanation of how they were produced.
func (m *Model) spectrumSetHistory() {
	s := &m.spectrum
	maxHz := 0.0
	if s.interval > 0 {
		maxHz = 0.5 / s.interval.Seconds()
	}
	s.plot.SetHistoryView(s.history, maxHz, float64(s.size-s.overlap)*s.interval.Seconds())
	if len(s.historyTimes) > 0 {
		s.plot.SetHistoryTiming(s.historyTimes[0])
	}
	s.plot.SetHeatLabel(m.spectrumChannelLabel(s.channel))
	s.plot.SetHeatExtras(m.spectrumHeatExtras())
}

func spectrumWindow(name string) SpectrumWindow {
	switch name {
	case "矩形":
		return WindowRectangular
	case "Blackman-Harris":
		return WindowBlackmanHarris
	case "Flat-top":
		return WindowFlatTop
	default:
		return WindowHann
	}
}

// Average is an exponentially weighted mean: amplitude-like quantities (peak,
// RMS, ASD) average in the power domain and take the square root, so random
// noise is not biased low and a steady sine keeps its peak amplitude. PSD is
// already a power quantity and averages linearly.
func (m *Model) spectrumUpdatePlot(result Spectrum, live bool) {
	s := &m.spectrum
	values := result.Amplitudes
	switch s.activeQuantity {
	case "RMS":
		values = result.RMS
	case "PSD":
		values = result.PSD
	case "ASD":
		values = result.ASD
	}
	n := s.activeAverage
	if n < 1 || n > 1024 {
		n = 1
	}
	powerAverage := n > 1 && s.activeQuantity != "PSD"
	if !live || len(s.averaged) != len(values) {
		s.averaged = append([]float64(nil), values...)
		if powerAverage {
			s.avgSq = make([]float64, len(values))
			for i, v := range values {
				s.avgSq[i] = v * v
				s.averaged[i] = math.Sqrt(s.avgSq[i])
			}
		} else {
			s.avgSq = s.avgSq[:0]
		}
		s.averageCount = 1
	} else {
		s.averageCount = min(s.averageCount+1, n)
		if powerAverage {
			if len(s.avgSq) != len(values) {
				s.avgSq = make([]float64, len(values))
				for i, v := range s.averaged {
					s.avgSq[i] = v * v
				}
			}
			for i, v := range values {
				s.avgSq[i] += (v*v - s.avgSq[i]) / float64(s.averageCount)
				s.averaged[i] = math.Sqrt(s.avgSq[i])
			}
		} else {
			s.avgSq = s.avgSq[:0]
			for i, v := range values {
				s.averaged[i] += (v - s.averaged[i]) / float64(s.averageCount)
			}
		}
	}
	display := s.averaged
	if s.activeHold {
		display = append([]float64(nil), s.averaged...)
		if len(s.held) != len(display) {
			s.held = append([]float64(nil), display...)
		}
		for i, v := range display {
			s.held[i] = math.Max(s.held[i], v)
			display[i] = s.held[i]
		}
	} else {
		s.held = nil
	}
	display = smoothBins(s.smoothWeight, display, &s.smoothed)
	s.display = append(s.display[:0], display...)
	s.plot.SetPrimaryLabel(m.spectrumChannelLabel(s.channel))
	s.plot.SetSpectrum(s.display, result.Frequencies[len(result.Frequencies)-1])
	if live {
		m.spectrumSyncPlotOverlays()
	} else {
		s.plot.SetOverlays(nil)
	}
}

func (s *spectrumState) spectrumDisplayBins() []float64 {
	return append([]float64(nil), s.averaged...)
}

// spectrumQuantityBins returns one raw frame in the selected display quantity,
// without averaging or peak hold. Selected time-frequency windows use it so a
// heatmap row is the spectrum of exactly that window.
func (s *spectrumState) spectrumQuantityBins(r Spectrum) []float64 {
	values := r.Amplitudes
	switch s.activeQuantity {
	case "RMS":
		values = r.RMS
	case "PSD":
		values = r.PSD
	case "ASD":
		values = r.ASD
	}
	return append([]float64(nil), values...)
}

// channelPeakText returns a compact band-peak reading from the displayed bins
// (after average/peak-hold/smoothing), so the readout follows the plotted curve
// instead of jumping on every raw frame.
func (s *spectrumState) channelPeakText(r Spectrum, bins []float64, unreliable bool) string {
	if len(r.Frequencies) < 2 || len(bins) == 0 {
		return "等待"
	}
	low, e1 := strconv.ParseFloat(s.BandLow, 64)
	high, e2 := strconv.ParseFloat(s.BandHigh, 64)
	if e1 != nil || e2 != nil {
		return "频带范围无效"
	}
	if low < 0 || high < low || high > r.Frequencies[len(r.Frequencies)-1] {
		return "频带范围无效"
	}
	if high == 0 && low == 0 {
		high = r.Frequencies[len(r.Frequencies)-1]
	}
	limit := min(len(bins), len(r.Frequencies))
	peakBin := -1
	for i := 0; i < limit; i++ {
		hz := r.Frequencies[i]
		if hz < low || hz > high {
			continue
		}
		v := bins[i]
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			continue
		}
		if peakBin < 0 || v > bins[peakBin] {
			peakBin = i
		}
	}
	if peakBin < 0 || bins[peakBin] <= 0 || unreliable {
		return "无可靠谱峰"
	}
	_, _, unit := s.measurementSeries(r)
	return fmt.Sprintf("%.6g Hz · %.5g %s", r.Frequencies[peakBin], bins[peakBin], unit)
}

// spectrumChannelReadouts builds one peak line for every selected channel, in
// the same order as the plotted legend: primary first, then each overlay.
func (m *Model) spectrumChannelReadouts() []spectrumChannelReadout {
	s := &m.spectrum
	out := make([]spectrumChannelReadout, 0, 1+len(s.overlays))
	out = append(out, spectrumChannelReadout{
		Channel: s.channel,
		Label:   m.spectrumChannelLabel(s.channel),
		Value:   s.channelPeakText(s.last, s.display, s.peakUnreliable),
	})
	for i := range s.overlays {
		ov := &s.overlays[i]
		out = append(out, spectrumChannelReadout{
			Channel: ov.channel,
			Label:   m.spectrumChannelLabel(ov.channel),
			Value:   s.channelPeakText(ov.last, ov.display, ov.peakUnreliable),
		})
	}
	return out
}

func (m *Model) spectrumMeasure() {
	s := &m.spectrum
	s.ChannelReadouts = m.spectrumChannelReadouts()
	r := s.last
	if len(r.Frequencies) < 2 {
		s.Measurement = "等待频谱"
		return
	}
	low, e1 := strconv.ParseFloat(s.BandLow, 64)
	high, e2 := strconv.ParseFloat(s.BandHigh, 64)
	if high == 0 && low == 0 {
		high = r.Frequencies[len(r.Frequencies)-1]
	}
	if e1 != nil || e2 != nil {
		s.Measurement = "频带范围无效"
		return
	}
	power, err := r.BandPower(low, high)
	if err != nil {
		s.Measurement = "频带功率：" + err.Error()
		return
	}
	peak, err := r.Peak(low, high)
	if err != nil {
		s.Measurement = "峰值：" + err.Error()
		return
	}
	unreliablePeak := peak.Amplitude == 0 || s.peakUnreliable
	values, quantity, unit := s.measurementSeries(r)
	// The peak line follows the displayed curve (average/peak-hold/smoothing).
	// Its edge and low-frequency caveats must be judged on that same peakBin,
	// not on the raw frame's bin, or the line contradicts its own warning.
	peakBin := peak.Bin
	peakFrequency := peak.Frequency
	peakValue := values[peak.Bin]
	if len(s.display) == len(r.Frequencies) {
		displayBin := -1
		for i, hz := range r.Frequencies {
			if hz < low || hz > high {
				continue
			}
			v := s.display[i]
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
				continue
			}
			if displayBin < 0 || v > s.display[displayBin] {
				displayBin = i
			}
		}
		if displayBin >= 0 && s.display[displayBin] > 0 {
			peakBin = displayBin
			peakFrequency = r.Frequencies[displayBin]
			peakValue = s.display[displayBin]
		}
	}
	lowFrequencyCaveat := s.activeRemoveDC && peakBin == 1
	analyzer := s.lastAnalyzer
	if analyzer == nil {
		analyzer = s.analyzer
	}
	if unreliablePeak {
		s.Measurement = "频带内无可靠谱峰"
		if peak.Amplitude > 0 {
			s.Measurement += "（贴近 DC，低频不可分辨；降低采样率或改用选区）"
		}
	} else {
		// The y axis already names the quantity; the line quotes its value and unit.
		s.Measurement = fmt.Sprintf("频带峰值 %.6g Hz · %.5g %s", peakFrequency, peakValue, unit)
		if warning, err := analyzer.AmplitudeEdgeWarning(peakBin); err == nil && warning {
			s.Measurement += "（贴近 DC/奈奎斯特，幅度可能有偏差）"
		}
		if lowFrequencyCaveat {
			s.Measurement += "（贴近 DC，更低频不可分辨；降低采样率或改用选区）"
		}
	}
	s.Measurement += fmt.Sprintf("；均方 %.5g 输入单位²", power)
	// Three-point interpolation is defined on amplitude-like bins only, and
	// Flat-top's wide plateau makes a three-point parabola meaningless.
	if s.Interpolate && !unreliablePeak && !lowFrequencyCaveat && (quantity == "峰值" || quantity == "RMS") {
		if spectrumWindow(s.activeWindow) == WindowFlatTop {
			s.Measurement += "；Flat-top 窗不适用三点频率插值"
		} else {
			_, frequency, err := r.InterpolatedPeak(low, high)
			if err != nil {
				s.Measurement += "；插值不可用：" + err.Error()
			} else {
				s.Measurement += fmt.Sprintf("；三点插值 %.6g Hz", frequency)
			}
		}
	}
	if s.Fundamental == "" {
		return
	}
	f, e := strconv.ParseFloat(s.Fundamental, 64)
	order, e3 := strconv.Atoi(s.Harmonics)
	width, e4 := strconv.Atoi(s.HalfWidth)
	if e != nil || e3 != nil || e4 != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 || f > r.Frequencies[len(r.Frequencies)-1] {
		s.Measurement += "；THD 参数无效"
		return
	}
	bin := int(math.Round(f / r.Frequencies[1]))
	thd, err := r.THD(bin, order, width)
	if err != nil {
		s.Measurement += "；THD：" + err.Error()
		return
	}
	s.Measurement += fmt.Sprintf("；THD %.4g%%（基频 %.5g Hz，±%d 点至 %d 次谐波）", 100*thd, r.Frequencies[bin], width, order)
}

// measurementSeries returns the values the chart draws and what they are, so a
// measurement line never quotes a unit the selected quantity does not use.
func (s *spectrumState) measurementSeries(r Spectrum) (values []float64, quantity, unit string) {
	switch s.activeQuantity {
	case "RMS":
		return r.RMS, "RMS", "输入单位"
	case "PSD":
		return r.PSD, "PSD", "输入单位²/Hz"
	case "ASD":
		return r.ASD, "ASD", "输入单位/√Hz"
	}
	return r.Amplitudes, "峰值", "输入单位"
}
