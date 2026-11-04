package app

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/servi/SerialPortTool/internal/uikit"
)

const (
	maxLiveSpectrumWindowsPerSecond = 125
	maxLiveSpectrumSamplesPerSecond = 40960
)

// spectrumState is owned by the UI thread, as is the shared scope capture.
// FFT work and history are bounded to keep each update small.
type spectrumState struct {
	Channel, Size, Rate, Start, End, Message, Overlap                                string
	Mode, SelectionMode                                                              string
	Window, Quantity, Scale, FrequencyScale                                          string
	FreqLow, FreqHigh, BandLow, BandHigh, Fundamental, Harmonics, HalfWidth, Average string
	DBReference, DBMin, DBMax                                                        string
	RemoveDC, Hold, Advanced, Interpolate                                            bool
	settingsScroll                                                                   ui.ScrollState
	activeQuantity, activeScale, activeWindow                                        string
	activeAverage                                                                    int
	activeReference, activeFreqHigh                                                  float64
	activeHold, activeRemoveDC                                                       bool
	overlap                                                                          int
	Measurement                                                                      string
	last                                                                             Spectrum
	averaged, held                                                                   []float64
	averageCount                                                                     int
	plot                                                                             *uikit.SpectrumPlot
	waveform                                                                         *uikit.Scope
	analyzer                                                                         *SpectrumAnalyzer
	channel, size                                                                    int
	interval                                                                         time.Duration
	history                                                                          [][]float64
	historyTimes                                                                     []time.Time
	since, continuous                                                                int
	virtualRate                                                                      bool
	liveFrames                                                                       []ScopeFrame
	liveStart, liveCount                                                             int
	liveNext, liveArrival                                                            time.Time
	cursorA, cursorB                                                                 time.Time
	cursorFrozen                                                                     bool
	interrupted                                                                      bool
}

func (m *Model) spectrumInit() {
	m.spectrum = spectrumState{Channel: "1", Size: "256", Overlap: "50", Start: "0", End: "255", Mode: "频谱", SelectionMode: "分窗时频", Window: "Hann", Quantity: "峰值", Scale: "线性", FrequencyScale: "线性", RemoveDC: true, Average: "1", DBReference: "1", DBMin: "-120", DBMax: "20", FreqLow: "0", FreqHigh: "0", BandLow: "0", BandHigh: "0", Fundamental: "", Harmonics: "2", HalfWidth: "1", Message: "真实串口请输入采样率并应用；虚拟设备自动使用所选采样率", plot: uikit.NewSpectrumPlot(), waveform: uikit.NewScope(1, time.Second, 2048)}
}

func (m *Model) spectrumClear() {
	s := &m.spectrum
	s.history = nil
	s.historyTimes = nil
	s.last = Spectrum{}
	s.averaged, s.held = nil, nil
	s.averageCount = 0
	s.Measurement = ""
	s.continuous = 0
	s.liveStart, s.liveCount = 0, 0
	s.liveNext, s.liveArrival = time.Time{}, time.Time{}
	s.interrupted = false
	s.plot.SetSpectrum(nil, 0)
	s.plot.SetHistory(nil, 0, 0)
	s.since = 0
	s.waveform.Clear()
	s.Message = "等待连续样本；频率轴在实测到达节奏锁定前按假定采样率标定"
}

func (m *Model) spectrumApply() {
	s := &m.spectrum
	virtual := m.scopeVirtualLive()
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
	if e1 != nil || channel < 1 || channel > m.Scope.channels || e2 != nil || size < 4 || size > 2048 || size&(size-1) != 0 {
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
	lo, loErr := strconv.ParseFloat(s.FreqLow, 64)
	hi, hiErr := strconv.ParseFloat(s.FreqHigh, 64)
	if avgErr != nil || average < 1 || average > 1024 || loErr != nil || hiErr != nil || !uikit.NewSpectrumPlot().SetFrequencyRange(lo, hi, s.FrequencyScale == "对数") {
		s.Message = "平均次数须为 1–1024；频率范围须有效，0–0 为自动范围，对数范围不含 DC"
		return
	}
	if hi > 0 && hi > rate/2 {
		s.Message = "频率上限不能超过奈奎斯特频率"
		return
	}
	ref, refErr := strconv.ParseFloat(s.DBReference, 64)
	dbMin, minErr := strconv.ParseFloat(s.DBMin, 64)
	dbMax, maxErr := strconv.ParseFloat(s.DBMax, 64)
	if refErr != nil || minErr != nil || maxErr != nil || math.IsNaN(ref) || math.IsInf(ref, 0) || ref <= 0 || math.IsNaN(dbMin) || math.IsInf(dbMin, 0) || math.IsNaN(dbMax) || math.IsInf(dbMax, 0) || dbMin >= dbMax {
		s.Message = "dB 参考值须为有限正数；显示下限和上限须为有限数且下限小于上限"
		return
	}
	interval := time.Duration(float64(time.Second) / rate)
	analyzer, err := NewSpectrumAnalyzerWithOptions(size, 1/interval.Seconds(), SpectrumOptions{Window: spectrumWindow(s.Window), RemoveDC: s.RemoveDC})
	if err != nil {
		s.Message = "分析设置无效：" + err.Error()
		return
	}
	s.plot.SetFrequencyRange(lo, hi, s.FrequencyScale == "对数")
	if s.Quantity == "PSD" {
		s.plot.SetPowerDecibels(s.Scale == "dB", dbMin, dbMax, ref)
	} else {
		s.plot.SetDecibels(s.Scale == "dB", dbMin, dbMax, ref)
	}
	s.plot.ClearReference()
	s.Rate = rateText
	s.virtualRate = virtual
	s.activeQuantity, s.activeScale, s.activeWindow = s.Quantity, s.Scale, s.Window
	s.activeAverage, s.activeHold, s.activeRemoveDC, s.activeReference = average, s.Hold, s.RemoveDC, ref
	s.activeFreqHigh = hi
	s.overlap = overlap
	s.channel, s.size, s.interval = channel-1, size, interval
	s.analyzer = analyzer
	m.spectrumClear()
}

func (m *Model) spectrumReceive(values []float64, received time.Time) {
	s := &m.spectrum
	if s.analyzer == nil {
		return
	}
	if s.channel >= len(values) || math.IsNaN(values[s.channel]) || math.IsInf(values[s.channel], 0) {
		m.spectrumClear()
		s.Message = "样本缺失或时间不连续，已拒绝分析并清除时频历史"
		return
	}
	if len(s.liveFrames) != s.size {
		s.liveFrames = make([]ScopeFrame, s.size)
		s.liveStart, s.liveCount = 0, 0
		s.liveNext, s.liveArrival = time.Time{}, time.Time{}
	}
	// The FFT needs uniformly spaced samples, so live frames sit on a grid. That
	// grid is only honest while frames keep arriving on it: a real interruption
	// restarts the window at the arrival instead of folding the gap into a
	// full-length frame that never existed.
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
	frame := ScopeFrame{Time: s.liveNext, Values: append([]float64(nil), values...)}
	s.liveNext = s.liveNext.Add(s.interval)
	s.liveArrival = received
	if s.liveCount < s.size {
		s.liveFrames[(s.liveStart+s.liveCount)%s.size] = frame
		s.liveCount++
	} else {
		s.liveFrames[s.liveStart] = frame
		s.liveStart = (s.liveStart + 1) % s.size
	}
	s.since++
	if s.liveCount < s.size {
		if s.interrupted {
			s.Message = fmt.Sprintf("到达间隔中断，已重新采集 %d / %d；历史在下一个完整窗时清除", s.liveCount, s.size)
		} else {
			s.Message = fmt.Sprintf("等待样本 %d / %d", s.liveCount, s.size)
		}
		return
	}
	if s.since < s.size-s.overlap {
		return
	}
	s.since = 0
	frames := make([]ScopeFrame, s.size)
	for i := range frames {
		frames[i] = s.liveFrames[(s.liveStart+i)%s.size]
	}
	m.spectrumAnalyze(frames, true)
}

func (m *Model) spectrumAnalyze(frames []ScopeFrame, live bool) {
	s := &m.spectrum
	values := make([]float64, len(frames))
	for i, f := range frames {
		if s.channel >= len(f.Values) || math.IsNaN(f.Values[s.channel]) || math.IsInf(f.Values[s.channel], 0) || (i > 0 && f.Time.Sub(frames[i-1].Time) != s.interval) {
			m.spectrumClear()
			s.Message = "样本缺失或时间不连续，已拒绝分析并清除时频历史"
			return
		}
		values[i] = f.Values[s.channel]
	}
	result, err := s.analyzer.Analyze(values)
	if err != nil {
		m.spectrumClear()
		s.Message = "分析失败：" + err.Error()
		return
	}
	// Do not compress a skipped interval between otherwise valid FFT windows.
	historyGap := false
	if live && len(s.historyTimes) > 0 {
		center := spectrumFrameCenter(frames)
		previous := s.historyTimes[len(s.historyTimes)-1]
		if center.IsZero() || previous.IsZero() || center.Sub(previous) != time.Duration(s.size-s.overlap)*s.interval {
			historyGap = true
			m.spectrumClear()
		}
	}
	s.last = result
	s.interrupted = false
	m.spectrumUpdatePlot(result, live)
	s.waveform.Clear()
	s.waveform.SetWindow(time.Duration(s.size) * s.interval)
	for _, f := range frames {
		s.waveform.PushFrame(uikit.ScopeFrame{Time: f.Time, Values: []float64{f.Values[s.channel]}})
	}
	if live {
		s.history = append(s.history, s.spectrumDisplayBins())
		s.historyTimes = append(s.historyTimes, spectrumFrameCenter(frames))
		if len(s.history) > 64 {
			s.history = s.history[len(s.history)-64:]
			s.historyTimes = s.historyTimes[len(s.historyTimes)-64:]
		}
		s.spectrumSetHistory()
	}
	peakIndex := 0
	for i := 1; i < len(result.Amplitudes); i++ {
		if result.Amplitudes[i] > result.Amplitudes[peakIndex] {
			peakIndex = i
		}
	}
	constant := true
	maxSample := 0.0
	for _, value := range values {
		maxSample = math.Max(maxSample, math.Abs(value))
	}
	for _, value := range values[1:] {
		if value != values[0] {
			constant = false
			break
		}
	}
	peak := "最新原始帧：无有效谱峰"
	if s.activeRemoveDC && peakIndex == 1 && result.Amplitudes[peakIndex] > 0 {
		peak = "最新原始帧：无可靠谱峰；能量集中在首个非零频点，低频与 DC 不可分辨，请延长采样时长或降低采样率"
	} else if (!constant || !s.activeRemoveDC) && result.Amplitudes[peakIndex] > 0 {
		peak = fmt.Sprintf("最新原始帧：最高谱峰频点 %.6g Hz · 线性幅度 %.6g", result.Frequencies[peakIndex], result.Amplitudes[peakIndex])
		if result.Amplitudes[peakIndex] > maxSample*1e-12 {
			if _, estimate, err := result.InterpolatedPeak(0, result.Frequencies[len(result.Frequencies)-1]); err == nil {
				peak += fmt.Sprintf(" · 三点插值频率估计 %.6g Hz（适用于孤立峰）", estimate)
			}
		}
		if warning, err := s.analyzer.AmplitudeEdgeWarning(peakIndex); err == nil && warning {
			peak += "（靠近 DC 或奈奎斯特，幅度可能有偏差）"
		}
	}
	s.Message = fmt.Sprintf("CH%d · %.6g Hz · %d 点 · %s 窗 · %.4g%% 重叠；%s；采样时长 %.6g 秒 · 频点间隔 %.6g Hz · 频率上限 %.6g Hz；频点间隔不等于频率测量精度；采样率来源见采样质量", s.channel+1, 1/s.interval.Seconds(), s.size, s.activeWindow, 100*float64(s.overlap)/float64(s.size), peak, float64(s.size)*s.interval.Seconds(), result.Frequencies[1]-result.Frequencies[0], result.Frequencies[len(result.Frequencies)-1])
	if historyGap {
		s.Message += "；到达间隔跳变，时频历史已清除"
	}
	m.spectrumMeasure()
}

// spectrumLockRate rebuilds the analyzer at the measured arrival interval so the
// frequency axis reports observed Hz instead of the number typed into the form.
// Bins and history are kept: every row is relabelled by the shared axis.
func (m *Model) spectrumLockRate(interval time.Duration) {
	s := &m.spectrum
	if interval <= 0 || s.analyzer == nil || !differs(interval, s.interval) {
		return
	}
	analyzer, err := NewSpectrumAnalyzerWithOptions(s.size, 1/interval.Seconds(), SpectrumOptions{Window: spectrumWindow(s.activeWindow), RemoveDC: s.activeRemoveDC})
	if err != nil {
		return
	}
	s.analyzer, s.interval = analyzer, interval
	s.Rate = strconv.FormatFloat(1/interval.Seconds(), 'f', -1, 64)
	// Windows analysed at the old rate are not re-labelled: their bins belong to
	// a different frequency axis, so the history and the partial live window are
	// dropped and rebuilt at the measured rate.
	s.history, s.historyTimes = nil, nil
	s.averaged, s.held = nil, nil
	s.averageCount = 0
	s.liveStart, s.liveCount = 0, 0
	s.liveNext, s.liveArrival = time.Time{}, time.Time{}
	s.interrupted = false
	s.plot.SetHistory(nil, 0, 0)
	s.Message = fmt.Sprintf("采样率已按实测到达节奏锁定为 %.6g Hz；时频历史按新时间基准重新采集", 1/interval.Seconds())
}

func (m *Model) spectrumGraphSelection() {
	s := &m.spectrum
	frozen := m.ScopePaused || m.Scope.Triggered()
	if !frozen {
		s.cursorFrozen = false
		return
	}
	if !s.cursorFrozen {
		// Discard clicks made while the capture was still moving.
		s.cursorFrozen = true
		frames := m.Scope.Frames()
		s.waveform.Clear()
		for _, f := range frames[max(0, len(frames)-s.size):] {
			if s.channel < len(f.Values) {
				s.waveform.PushFrame(uikit.ScopeFrame{Time: f.Time, Values: []float64{f.Values[s.channel]}})
			}
		}
		s.cursorA, s.cursorB = time.Time{}, time.Time{}
		return
	}
	a, b := s.waveform.CursorTimes()
	if a.Equal(s.cursorA) && b.Equal(s.cursorB) {
		return
	}
	s.cursorA, s.cursorB = a, b
	if a.IsZero() || b.IsZero() {
		return
	}
	frames := m.Scope.Frames()
	// A completed pair always starts a fresh pair, including rejected ranges.
	defer func() {
		if x, y := s.waveform.CursorTimes(); !x.IsZero() || !y.IsZero() {
			s.waveform.Clear()
			for _, f := range frames[max(0, len(frames)-s.size):] {
				if s.channel < len(f.Values) {
					s.waveform.PushFrame(uikit.ScopeFrame{Time: f.Time, Values: []float64{f.Values[s.channel]}})
				}
			}
		}
		s.cursorA, s.cursorB = time.Time{}, time.Time{}
	}()
	nearest := func(at time.Time) int {
		if len(frames) == 0 || at.Before(frames[0].Time) || at.After(frames[len(frames)-1].Time) {
			return -1
		}
		index := -1
		var distance time.Duration
		for i, frame := range frames {
			if frame.Time.IsZero() {
				continue
			}
			d := frame.Time.Sub(at)
			if d < 0 {
				d = at.Sub(frame.Time)
			}
			if index < 0 || d < distance {
				index, distance = i, d
			}
		}
		return index
	}
	first, second := nearest(a), nearest(b)
	if first < 0 || second < 0 {
		s.Message = "游标时间超出保留样本范围，请重新选点"
		return
	}
	start, end := min(first, second), max(first, second)
	s.Start, s.End = strconv.Itoa(start), strconv.Itoa(end)
	m.spectrumSelection()
}

func (m *Model) spectrumSelection() {
	s := &m.spectrum
	if s.analyzer == nil {
		s.Message = "请先应用固定采样率和频谱设置"
		return
	}
	if m.Scope.interval != s.interval {
		s.Message = "示波器选区时间基准与频谱采样率不一致，无法分析选区"
		return
	}
	if !m.ScopePaused && !m.Scope.Triggered() {
		s.Message = "请先暂停示波器捕获"
		return
	}
	frames := m.Scope.Frames()
	start, e1 := strconv.Atoi(s.Start)
	end, e2 := strconv.Atoi(s.End)
	if e1 != nil || e2 != nil || start < 0 || end < start || end >= len(frames) || end-start+1 < s.size {
		s.Message = fmt.Sprintf("选区须在 0–%d 内，至少包含 %d 个连续样本（含首尾）", len(frames)-1, s.size)
		return
	}
	length := end - start + 1
	if s.SelectionMode == "选区整体频谱" {
		if length != s.size {
			s.Message = fmt.Sprintf("选区整体频谱须恰好包含 %d 个样本；请调整选区或 FFT 点数（上限 %d）", s.size, maxSpectrumCaptureFrameSize)
			return
		}
	} else if _, err := spectrumCaptureFrameCount(length, s.size, s.overlap); err != nil {
		s.Message = fmt.Sprintf("选区最多支持 %d 窗；请缩短选区或降低重叠率", maxSpectrumCaptureFrames)
		return
	}
	values := make([]float64, end-start+1)
	for i := range values {
		f := frames[start+i]
		if s.channel >= len(f.Values) || math.IsNaN(f.Values[s.channel]) || math.IsInf(f.Values[s.channel], 0) || (i > 0 && f.Time.Sub(frames[start+i-1].Time) != s.interval) {
			m.spectrumClear()
			s.Message = "样本缺失或时间不连续，已拒绝分析并清除时频历史"
			return
		}
		values[i] = f.Values[s.channel]
	}
	if s.SelectionMode == "选区整体频谱" {
		s.history = nil
		s.historyTimes = nil
		s.averaged, s.held = nil, nil
		s.averageCount = 0
		s.plot.SetHistory(nil, 0, 0)
		m.spectrumAnalyze(frames[start:end+1], false)
		s.Mode = "频谱"
		s.Message += "；选区整体频谱（全部选中样本，单窗）"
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
	// A selected spectrum is independent of the live history.
	s.history = nil
	s.historyTimes = nil
	s.averaged, s.held = nil, nil
	s.averageCount = 0
	s.plot.SetHistory(nil, 0, 0)
	last := results[len(results)-1]
	m.spectrumAnalyze(frames[start+last.Start:start+last.Start+s.size], false)
	if len(results) > 1 {
		s.averaged, s.held = nil, nil
		s.averageCount = 0
		for _, frame := range results {
			m.spectrumUpdatePlot(frame.Spectrum, true)
			s.history = append(s.history, s.spectrumDisplayBins())
			window := frames[start+frame.Start : start+frame.Start+s.size]
			s.historyTimes = append(s.historyTimes, spectrumFrameCenter(window))
			if len(s.history) > 64 {
				s.history = s.history[1:]
				s.historyTimes = s.historyTimes[1:]
			}
		}
		s.spectrumSetHistory()
		s.Mode = "时频图"
		s.Message += fmt.Sprintf("；分窗时频：选区 %d 窗，显示最近 %d 窗，末尾不足一窗的样本已忽略", len(results), len(s.history))
	} else {
		s.Mode = "频谱"
	}
}

func spectrumFrameCenter(frames []ScopeFrame) time.Time {
	if len(frames) == 0 || frames[0].Time.IsZero() {
		return time.Time{}
	}
	return frames[0].Time.Add(frames[len(frames)-1].Time.Sub(frames[0].Time) / 2)
}

func (s *spectrumState) spectrumSetHistory() {
	s.plot.SetHistory(s.history, 0.5/s.interval.Seconds(), float64(s.size-s.overlap)*s.interval.Seconds())
	if len(s.historyTimes) > 0 {
		s.plot.SetHistoryTiming(s.historyTimes[0], float64(s.size)*s.interval.Seconds(), "Averaged spectrum; time base follows the measured arrival cadence; discontinuities clear history")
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
	display := append([]float64(nil), s.averaged...)
	if s.activeHold {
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
	unreliablePeak := peak.Amplitude == 0 || (s.activeRemoveDC && peak.Bin == 1)
	values, quantity, unit := s.measurementSeries(r)
	if unreliablePeak {
		s.Measurement = "最新原始帧测量：频带内无可靠谱峰"
		if peak.Amplitude > 0 {
			s.Measurement += "（首个非零频点靠近 DC，低频不可分辨；请延长采样时长或降低采样率）"
		}
	} else {
		s.Measurement = fmt.Sprintf("最新原始帧测量：%s 频带峰值 %.5g Hz / %.5g %s", quantity, peak.Frequency, values[peak.Bin], unit)
		if warning, err := s.analyzer.AmplitudeEdgeWarning(peak.Bin); err == nil && warning {
			s.Measurement += "（靠近 DC 或奈奎斯特，幅度可能有偏差）"
		}
	}
	s.Measurement += fmt.Sprintf("；频带均方 %.5g 输入单位² (Σ PSD·Δf)", power)
	// Three-point interpolation is defined on amplitude-like bins only.
	if s.Interpolate && !unreliablePeak && (quantity == "峰值" || quantity == "RMS") {
		_, frequency, err := r.InterpolatedPeak(low, high)
		if err != nil {
			s.Measurement += "；插值不可用：" + err.Error()
		} else {
			s.Measurement += fmt.Sprintf("；三点插值 %.5g Hz（弱信号、邻峰及窗函数可能造成偏差）", frequency)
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
	s.Measurement += fmt.Sprintf("；THD %.4g%%（基频频点 %.5g Hz，积分 ±%d 点至 %d 次谐波）", 100*thd, r.Frequencies[bin], width, order)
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
