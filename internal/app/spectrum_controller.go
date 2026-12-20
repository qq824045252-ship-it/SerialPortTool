package app

import (
	"fmt"
	"math"
	"strconv"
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
)

// spectrumState is owned by the UI thread, as is the retained selection
// capture. FFT work and history are bounded to keep each update small.
type spectrumState struct {
	Channel, Size, Rate, Start, End, Message, Overlap                                string
	Mode, SelectionMode                                                              string
	Window, Quantity, Scale, FrequencyScale                                          string
	FreqLow, FreqHigh, BandLow, BandHigh, Fundamental, Harmonics, HalfWidth, Average string
	DBReference, DBMin, DBMax                                                        string
	DisplayError                                                                     string
	RemoveDC, Hold, Advanced, Interpolate                                            bool
	paused                                                                           bool
	settingsScroll                                                                   ui.ScrollState
	activeQuantity, activeScale, activeWindow                                        string
	activeAverage                                                                    int
	activeReference                                                                  float64
	activeHold, activeRemoveDC                                                       bool
	overlap                                                                          int
	Measurement                                                                      string
	last                                                                             Spectrum
	averaged, held                                                                   []float64
	averageCount                                                                     int
	plot                                                                             *uikit.SpectrumPlot
	analyzer                                                                         *SpectrumAnalyzer
	channel, size                                                                    int
	interval                                                                         time.Duration
	configuredInterval                                                               time.Duration
	source                                                                           string
	device                                                                           spectrumDeviceTiming
	alias                                                                            string
	history                                                                          [][]float64
	historyTimes                                                                     []time.Time
	historyRaw                                                                       bool
	since, continuous                                                                int
	virtualRate                                                                      bool
	liveValues                                                                       []float64
	liveTimes                                                                        []time.Time
	liveStart, liveCount                                                             int
	liveNext, liveArrival                                                            time.Time
	liveWindowValues                                                                 []float64
	liveWindowTimes                                                                  []time.Time
	lastAnalyzer                                                                     *SpectrumAnalyzer
	lastPadded                                                                       int
	peakUnreliable                                                                   bool
	interrupted                                                                      bool
}

func (m *Model) spectrumInit() {
	m.spectrum = spectrumState{Channel: "1", Size: "256", Overlap: "50", Start: "0", End: "255", Mode: "频谱", SelectionMode: "分窗时频", Window: "Hann", Quantity: "峰值", Scale: "线性", FrequencyScale: "线性", RemoveDC: true, Average: "1", DBReference: "1", DBMin: "-120", DBMax: "20", FreqLow: "0", FreqHigh: "0", BandLow: "0", BandHigh: "0", Fundamental: "", Harmonics: "2", HalfWidth: "1", Message: "", plot: uikit.NewSpectrumPlot()}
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
	s.continuous = 0
	s.liveStart, s.liveCount = 0, 0
	s.liveNext, s.liveArrival = time.Time{}, time.Time{}
	s.interrupted = false
	s.plot.SetSpectrum(nil, 0)
	s.since = 0
	s.device.reset()
	s.source = ""
	s.alias = ""
	s.Message = "等待连续样本"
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
	s.averaged, s.held = nil, nil
	s.averageCount = 0
	s.Measurement = ""
	s.plot.SetHistory(nil, 0, 0)
}

func (m *Model) spectrumApply() {
	s := &m.spectrum
	virtual := m.virtualDeviceLive()
	rateText := s.Rate
	if virtual {
		rateText = strconv.FormatFloat(1/streamingInterval(m.SelectedRate).Seconds(), 'f', -1, 64)
	}
	channel, e1 := strconv.Atoi(s.Channel)
	size, e2 := strconv.Atoi(s.Size)
	rate, err := strconv.ParseFloat(rateText, 64)
	if err != nil || math.IsNaN(rate) || math.IsInf(rate, 0) || rate < .001 || rate > 1000000 {
		s.Message = "请输入 0.001–1000000 Hz 的采样率并应用"
		return
	}
	if e1 != nil || channel < 1 || channel > uikit.DefaultChannels || e2 != nil || size < 4 || size > 2048 || size&(size-1) != 0 {
		s.Message = "通道须为 1–20；点数须为 4–2048 的 2 的幂"
		return
	}
	overlapPercent, overlapErr := strconv.ParseFloat(s.Overlap, 64)
	if overlapErr != nil || math.IsNaN(overlapPercent) || math.IsInf(overlapPercent, 0) || overlapPercent < 0 || overlapPercent >= 100 {
		s.Message = "重叠率须为 0（含）至 100（不含）的百分数"
		return
	}
	overlap := int(float64(size) * overlapPercent / 100)
	if windowsPerSecond := rate / float64(size-overlap); windowsPerSecond > maxLiveSpectrumWindowsPerSecond || windowsPerSecond*float64(size) > maxLiveSpectrumSamplesPerSecond {
		s.Message = fmt.Sprintf("实时频谱最多每秒 %d 窗、处理 %d 个点；请降低采样率或重叠率，或调整点数", maxLiveSpectrumWindowsPerSecond, maxLiveSpectrumSamplesPerSecond)
		return
	}
	average, avgErr := strconv.Atoi(s.Average)
	if avgErr != nil || average < 1 || average > 1024 {
		s.Message = "平均次数须为 1–1024"
		return
	}
	interval := time.Duration(float64(time.Second) / rate)
	analyzer, err := NewSpectrumAnalyzerWithOptions(size, 1/interval.Seconds(), SpectrumOptions{Window: spectrumWindow(s.Window), RemoveDC: s.RemoveDC})
	if err != nil {
		s.Message = "分析设置无效：" + err.Error()
		return
	}
	s.plot.ClearReference()
	s.Rate = rateText
	s.virtualRate = virtual
	s.activeQuantity, s.activeWindow = s.Quantity, s.Window
	s.activeAverage, s.activeHold, s.activeRemoveDC = average, s.Hold, s.RemoveDC
	s.overlap = overlap
	s.channel, s.size, s.interval = channel-1, size, interval
	s.configuredInterval = interval
	s.analyzer = analyzer
	m.spectrumDisplay()
	m.spectrumClear()
	s.source = spectrumSourceForm
	if virtual {
		s.source = spectrumSourceVirtual
	} else if m.recording.replayDisplay {
		s.source = spectrumSourceReplay
	}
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
	if !s.plot.SetFrequencyRange(lo, hi, s.FrequencyScale == "对数") && note == "" {
		note = "频率范围无效：上限须大于下限，对数刻度不含 DC"
	}

	if s.Scale == "dB" {
		ref, refErr := strconv.ParseFloat(s.DBReference, 64)
		dbMin, minErr := strconv.ParseFloat(s.DBMin, 64)
		dbMax, maxErr := strconv.ParseFloat(s.DBMax, 64)
		ok := refErr == nil && minErr == nil && maxErr == nil
		if s.activeQuantity == "PSD" {
			ok = ok && s.plot.SetPowerDecibels(true, dbMin, dbMax, ref)
		} else {
			ok = ok && s.plot.SetDecibels(true, dbMin, dbMax, ref)
		}
		if ok {
			s.activeScale, s.activeReference = s.Scale, ref
		} else if note == "" {
			note = "dB 设置无效：参考值须为正数，下限须小于上限"
		}
	} else {
		if s.activeQuantity == "PSD" {
			s.plot.SetPowerDecibels(false, 0, 0, 1)
		} else {
			s.plot.SetDecibels(false, 0, 0, 1)
		}
		s.activeScale = s.Scale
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
		m.spectrumReceiveDevice(values[s.channel], received, meta)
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
		if s.configuredInterval > 0 && differs(s.configuredInterval, s.interval) {
			m.spectrumLockRateFrom(s.configuredInterval, "")
		}
		s.source = m.spectrumDefaultSource()
		s.alias = ""
		fallback = true
	}
	if s.source == "" || s.source == spectrumSourceForm {
		if m.arrival.locked() && !differs(m.arrival.median(), s.interval) {
			s.source = spectrumSourceArrival
		}
	}
	m.spectrumReceiveHost(values[s.channel], received)
	if fallback {
		s.Message = spectrumDeviceFallbackMessage + "；" + s.Message
	}
}

// spectrumReceiveHost keeps the original host-arrival grid. The FFT needs
// uniformly spaced samples, so live frames sit on that grid; a real interruption
// restarts the window at the arrival instead of folding the gap into a
// full-length frame that never existed.
func (m *Model) spectrumReceiveHost(value float64, received time.Time) {
	s := &m.spectrum
	if !s.liveArrival.IsZero() && !received.IsZero() {
		gap := received.Sub(s.liveArrival)
		if gap < 0 || gap > 3*s.interval/2 {
			if s.liveCount > 0 {
				s.interrupted = true
				s.Message = fmt.Sprintf("到达间隔 %.6g ms ≠ 假定 %.6g ms，已重新采集本窗；历史在下一个完整窗时清除", float64(gap)/float64(time.Millisecond), float64(s.interval)/float64(time.Millisecond))
			}
			s.liveStart, s.liveCount = 0, 0
			s.liveNext = received
		}
	}
	if s.liveNext.IsZero() {
		s.liveNext = received
		if s.liveNext.IsZero() {
			s.liveNext = time.Now()
		}
	}
	at := s.liveNext
	s.liveNext = s.liveNext.Add(s.interval)
	s.liveArrival = received
	m.spectrumPushSample(value, at)
}

// spectrumRestartWindow drops the partial live window after a time-base change
// or a continuity break. The analyzer and completed history stay until a window
// on the new segment proves whether it belongs to the same history.
func (s *spectrumState) spectrumRestartWindow() {
	s.liveStart, s.liveCount = 0, 0
	s.liveNext, s.liveArrival = time.Time{}, time.Time{}
	s.since = 0
}

// spectrumPushSample appends one sample on a uniformly spaced grid and analyzes
// the completed live window. Both the host-arrival path and the resampled device
// timestamp path share it so their overlap and history behavior stay identical.
func (m *Model) spectrumPushSample(value float64, at time.Time) {
	s := &m.spectrum
	// Retain the sample on the analyzer's own grid: the 选区 indexes refer to
	// this ring, so a selected range is uniformly spaced by construction.
	m.selection.Push(at, value)
	if s.liveCount < s.size {
		i := (s.liveStart + s.liveCount) % s.size
		s.liveValues[i], s.liveTimes[i] = value, at
		s.liveCount++
	} else {
		s.liveValues[s.liveStart], s.liveTimes[s.liveStart] = value, at
		s.liveStart = (s.liveStart + 1) % s.size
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
	m.spectrumAnalyzeSamples(s.liveWindowValues, s.liveWindowTimes, s.analyzer, 0, true)
}

func (m *Model) spectrumAnalyze(frames []selectionCaptureFrame, live bool) {
	values := make([]float64, len(frames))
	times := make([]time.Time, len(frames))
	for i, f := range frames {
		times[i] = f.Time
		values[i] = f.Value
	}
	m.spectrumAnalyzeSamples(values, times, m.spectrum.analyzer, 0, live)
}

// spectrumAnalyzeSamples analyzes one frame of a caller-selected analyzer.
// values must have exactly analyzer.Size() entries; times holds the original
// samples, so padded > 0 means the trailing values are zero padding. Keeping
// the analyzer explicit lets a whole-selection spectrum use a padded size while
// measurements and export report the size that actually produced the bins.
func (m *Model) spectrumAnalyzeSamples(values []float64, times []time.Time, analyzer *SpectrumAnalyzer, padded int, live bool) {
	s := &m.spectrum
	if analyzer == nil {
		return
	}
	if len(values) != analyzer.Size() || len(times) != len(values)-padded || len(times) == 0 {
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
		s.spectrumSetHistory()
	}
	peakIndex := 0
	for i := 1; i < len(result.Amplitudes); i++ {
		if result.Amplitudes[i] > result.Amplitudes[peakIndex] {
			peakIndex = i
		}
	}
	// A peak that is negligible against the input, or the first resolvable bin
	// after DC removal, is not a reading worth quoting as a peak. The flag is
	// recomputed here because only this frame has the raw sample scale.
	maxSample := 0.0
	for _, value := range values[:len(times)] {
		maxSample = math.Max(maxSample, math.Abs(value))
	}
	s.peakUnreliable = result.Amplitudes[peakIndex] <= maxSample*1e-9 || (s.activeRemoveDC && peakIndex == 1 && result.Amplitudes[peakIndex] > 0)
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
	if interval <= 0 || s.analyzer == nil || !differs(interval, s.interval) {
		return
	}
	analyzer, err := NewSpectrumAnalyzerWithOptions(s.size, 1/interval.Seconds(), SpectrumOptions{Window: spectrumWindow(s.activeWindow), RemoveDC: s.activeRemoveDC})
	if err != nil {
		return
	}
	if source == "" {
		source = spectrumSourceArrival
	}
	s.analyzer, s.interval = analyzer, interval
	s.Rate = strconv.FormatFloat(1/interval.Seconds(), 'f', -1, 64)
	s.source = source
	// Windows analysed at the old rate are not re-labelled: their bins belong to
	// a different frequency axis, so the history and the partial live window are
	// dropped and rebuilt at the measured rate.
	s.history, s.historyTimes = nil, nil
	s.historyRaw = false
	s.last, s.lastAnalyzer, s.lastPadded = Spectrum{}, nil, 0
	s.peakUnreliable = false
	s.averaged, s.held = nil, nil
	s.averageCount = 0
	s.liveStart, s.liveCount = 0, 0
	s.liveNext, s.liveArrival = time.Time{}, time.Time{}
	s.since = 0
	s.interrupted = false
	s.alias = ""
	s.plot.SetHistory(nil, 0, 0)
	m.selection.Clear()
	m.selectionMsg = fmt.Sprintf("采样率已按%s锁定，保留样本重新采集", source)
	s.Message = fmt.Sprintf("采样率已按%s锁定为 %.6g Hz；时频历史按新时间基准重新采集", source, 1/interval.Seconds())
}

func (m *Model) spectrumSelection() {
	s := &m.spectrum
	if s.analyzer == nil {
		s.Message = "请先应用固定采样率和频谱设置"
		return
	}
	if !s.paused {
		s.Message = "请先暂停频谱采样再分析选区"
		return
	}
	frames := m.selection.Frames()
	start, e1 := strconv.Atoi(s.Start)
	end, e2 := strconv.Atoi(s.End)
	if e1 != nil || e2 != nil || start < 0 || end < start || end >= len(frames) {
		s.Message = fmt.Sprintf("选区须在 0–%d 内", len(frames)-1)
		return
	}
	length := end - start + 1
	whole := s.SelectionMode == "选区整体频谱"
	if whole {
		if length < 4 || length > maxSpectrumWholeFrameSize {
			s.Message = fmt.Sprintf("选区整体频谱须包含 4–%d 个连续样本；请缩短选区", maxSpectrumWholeFrameSize)
			return
		}
	} else if length < s.size {
		s.Message = fmt.Sprintf("选区须在 0–%d 内，至少包含 %d 个连续样本（含首尾）", len(frames)-1, s.size)
		return
	} else if _, err := spectrumCaptureFrameCount(length, s.size, s.overlap); err != nil {
		s.Message = fmt.Sprintf("选区最多支持 %d 窗；请缩短选区或降低重叠率", maxSpectrumCaptureFrames)
		return
	}
	values := make([]float64, length)
	times := make([]time.Time, length)
	for i := 0; i < length; i++ {
		f := frames[start+i]
		if math.IsNaN(f.Value) || math.IsInf(f.Value, 0) || (i > 0 && f.Time.Sub(frames[start+i-1].Time) != s.interval) {
			m.spectrumClear()
			s.Message = "样本缺失或时间不连续，已拒绝分析并清除时频历史"
			return
		}
		values[i], times[i] = f.Value, f.Time
	}
	// A selected spectrum is independent of the live history.
	s.history = nil
	s.historyTimes = nil
	s.historyRaw = false
	s.averaged, s.held = nil, nil
	s.averageCount = 0
	s.plot.SetHistory(nil, 0, 0)
	if whole {
		// Zero-padding the whole selection keeps every selected sample in one
		// window; padding narrows the bin spacing but does not add resolution.
		padded := spectrumPaddedFrameSize(length)
		analyzer, err := NewSpectrumAnalyzerWithOptions(padded, 1/s.interval.Seconds(), SpectrumOptions{Window: spectrumWindow(s.activeWindow), RemoveDC: s.activeRemoveDC})
		if err != nil {
			s.Message = "分析设置无效：" + err.Error()
			return
		}
		samples := make([]float64, padded)
		copy(samples, values)
		m.spectrumAnalyzeSamples(samples, times, analyzer, padded-length, false)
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
		s.Message = "分析失败：" + err.Error()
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
		s.spectrumSetHistory()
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

func spectrumSampleCenter(times []time.Time) time.Time {
	if len(times) == 0 || times[0].IsZero() {
		return time.Time{}
	}
	return times[0].Add(times[len(times)-1].Sub(times[0]) / 2)
}

// spectrumSetHistory publishes the retained windows on the plot's time axis;
// the settings rail owns the explanation of how they were produced.
func (s *spectrumState) spectrumSetHistory() {
	s.plot.SetHistoryView(s.history, 0.5/s.interval.Seconds(), float64(s.size-s.overlap)*s.interval.Seconds())
	if len(s.historyTimes) > 0 {
		s.plot.SetHistoryTiming(s.historyTimes[0])
	}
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

// Average is an exponentially weighted mean in the selected linear quantity.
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
	if !live || len(s.averaged) != len(values) {
		s.averaged = append([]float64(nil), values...)
		s.averageCount = 1
	} else {
		s.averageCount = min(s.averageCount+1, n)
		for i, v := range values {
			s.averaged[i] += (v - s.averaged[i]) / float64(s.averageCount)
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
	s.plot.SetSpectrum(display, result.Frequencies[len(result.Frequencies)-1])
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

func (m *Model) spectrumMeasure() {
	s := &m.spectrum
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
	unreliablePeak := peak.Amplitude == 0 || s.peakUnreliable || (s.activeRemoveDC && peak.Bin == 1)
	values, quantity, unit := s.measurementSeries(r)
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
		s.Measurement = fmt.Sprintf("频带峰值 %.6g Hz · %.5g %s", peak.Frequency, values[peak.Bin], unit)
		if warning, err := analyzer.AmplitudeEdgeWarning(peak.Bin); err == nil && warning {
			s.Measurement += "（贴近 DC/奈奎斯特，幅度可能有偏差）"
		}
	}
	s.Measurement += fmt.Sprintf("；均方 %.5g 输入单位²", power)
	// Three-point interpolation is defined on amplitude-like bins only.
	if s.Interpolate && !unreliablePeak && (quantity == "峰值" || quantity == "RMS") {
		_, frequency, err := r.InterpolatedPeak(low, high)
		if err != nil {
			s.Measurement += "；插值不可用：" + err.Error()
		} else {
			s.Measurement += fmt.Sprintf("；三点插值 %.6g Hz", frequency)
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
