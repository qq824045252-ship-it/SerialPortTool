package app

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// The spectrum names its time base in the UI and in diagnostics. Device
// timestamps win when a valid timestamp is present; the host arrival cadence
// and the configured rate remain fallbacks.
const (
	spectrumSourceForm    = "表单指定（实测节奏未锁定）"
	spectrumSourceDevice  = "设备时间戳"
	spectrumSourceArrival = "实测到达节奏"
	spectrumSourceVirtual = "左侧虚拟设备配置"
	spectrumSourceReplay  = "回放分析假定"

	spectrumDeviceFallbackMessage = "设备时间戳缺失或无效，已回退到主机到达节奏重新采集"
)

// spectrumDeviceTiming tracks the device timestamp time base. Timestamps are
// device-relative seconds; rate stores their observed deltas so the median is
// robust against a stalled or duplicated frame. base/epoch define the current
// continuous segment, and next is the next uniform grid index to emit.
type spectrumDeviceTiming struct {
	rate       cadence
	hasLast    bool
	last       float64
	base       float64
	epoch      time.Time
	prevT      float64
	prevV      float64
	prevValues []float64
	scratch    []float64
	next       int
}

func (d *spectrumDeviceTiming) reset() { *d = spectrumDeviceTiming{} }

// shouldLock reports whether the observed device interval disagrees enough with
// the active one to rebuild the frequency axis. A single interval may replace a
// form-assumed rate; after that, an unstable cadence has to disagree by a wider
// margin so jitter cannot thrash the analyzer and its history.
func (d *spectrumDeviceTiming) shouldLock(active time.Duration) bool {
	if d.rate.samples() == 0 || active <= 0 {
		return false
	}
	median := d.rate.median()
	if median <= 0 {
		return false
	}
	if d.rate.samples() < 2 {
		return ratioOf(median, active) > cadenceLockRatio
	}
	if !d.rate.steady() {
		return ratioOf(median, active) > 0.05
	}
	return ratioOf(median, active) > cadenceLockRatio
}

func spectrumDeviceTimeAvailable(meta TelemetryMetadata) bool {
	return meta.HasTimestamp && !meta.Invalid &&
		!math.IsNaN(meta.TimestampSeconds) && !math.IsInf(meta.TimestampSeconds, 0)
}

// spectrumDefaultSource describes the fallback time base in the same words the
// spectrum header uses. It is only consulted when no device timestamp is active.
func (m *Model) spectrumDefaultSource() string {
	switch {
	case m.recording.replayDisplay:
		return spectrumSourceReplay
	case m.virtualDeviceLive():
		return spectrumSourceVirtual
	case m.arrival.locked() && m.spectrum.inputInterval > 0 && !differs(m.arrival.median(), m.spectrum.inputInterval):
		return spectrumSourceArrival
	default:
		return spectrumSourceForm
	}
}

// spectrumReceiveDevice consumes one sample on the device timestamp clock. FFT
// frames must be uniformly spaced, so the incoming timestamp/value pairs are
// linearly resampled onto a grid anchored at the first sample of a continuous
// segment. A non-increasing timestamp or a gap restarts the segment instead of
// folding invented samples into the next frame.
func (m *Model) spectrumReceiveDevice(values []float64, received time.Time, meta TelemetryMetadata) {
	s := &m.spectrum
	d := &s.device
	value := math.NaN()
	if s.channel >= 0 && s.channel < len(values) {
		value = values[s.channel]
	}
	ts := meta.TimestampSeconds
	if received.IsZero() {
		received = time.Now()
	}
	// A partial window collected on the host grid cannot be completed on the
	// device clock; discard it while keeping the analyzer and history.
	if s.source != spectrumSourceDevice {
		s.spectrumRestartWindow()
		s.interrupted = true
	}
	s.source = spectrumSourceDevice

	if d.hasLast {
		if dtSeconds := ts - d.last; dtSeconds > 0 {
			if dt := time.Duration(dtSeconds * float64(time.Second)); dt > 0 {
				d.rate.observe(dt)
			}
		}
	}
	if d.shouldLock(s.inputInterval) {
		m.spectrumLockRateFrom(d.rate.median(), spectrumSourceDevice)
		// The grid changed, so the current timestamp starts a fresh segment.
		d.hasLast = false
	}
	if !d.hasLast {
		d.base, d.epoch = ts, received
		d.prevT, d.prevV = ts, value
		d.prevValues = append(d.prevValues[:0], values...)
		d.hasLast, d.last, d.next = true, ts, 0
		m.spectrumPushValues(values, d.epoch)
		return
	}

	dtSeconds := ts - d.last
	if dtSeconds <= 0 {
		d.rate.reset()
		s.interrupted = true
		s.Message = "设备时间戳未递增，已重新采集本窗；历史在下一个完整窗时清除"
		s.spectrumRestartWindow()
		d.base, d.epoch = ts, received
		d.prevT, d.prevV = ts, value
		d.prevValues = append(d.prevValues[:0], values...)
		d.last, d.next = ts, 0
		m.spectrumPushValues(values, d.epoch)
		return
	}
	expected := s.inputInterval.Seconds()
	if expected > 0 && dtSeconds > 1.5*expected {
		s.interrupted = true
		s.Message = fmt.Sprintf("设备时间间隔 %.6g ms ≠ 假定 %.6g ms，已重新采集本窗；历史在下一个完整窗时清除", dtSeconds*1000, expected*1000)
		s.spectrumRestartWindow()
		d.base, d.epoch = ts, received
		d.prevT, d.prevV = ts, value
		d.prevValues = append(d.prevValues[:0], values...)
		d.last, d.next = ts, 0
		m.spectrumPushValues(values, d.epoch)
		return
	}
	if expected <= 0 {
		expected = dtSeconds
	}
	if d.next == 0 {
		d.next = 1
	}
	for {
		grid := d.base + float64(d.next)*expected
		if grid > ts+1e-12 {
			break
		}
		fraction := 0.0
		if ts > d.prevT {
			fraction = (grid - d.prevT) / (ts - d.prevT)
			fraction = math.Max(0, math.Min(1, fraction))
		}
		sample := d.prevV + (value-d.prevV)*fraction
		// Duration arithmetic keeps every grid timestamp exactly one interval
		// apart, which the analyzer's continuity check requires.
		at := d.epoch.Add(time.Duration(d.next) * s.inputInterval)
		d.scratch = resampleSpectrumValues(d.prevValues, values, fraction, s.channel, sample, d.scratch)
		m.spectrumPushValues(d.scratch, at)
		d.next++
	}
	d.prevT, d.prevV = ts, value
	d.prevValues = append(d.prevValues[:0], values...)
	d.last = ts
}

// resampleSpectrumValues interpolates every channel between the previous and
// current device sample, with the primary channel using the already-computed
// scalar sample. Missing overlay endpoints stay NaN.
func resampleSpectrumValues(prev, cur []float64, fraction float64, primary int, primaryValue float64, dst []float64) []float64 {
	n := max(len(prev), len(cur))
	if cap(dst) < n {
		dst = make([]float64, n)
	} else {
		dst = dst[:n]
	}
	for j := 0; j < n; j++ {
		if j == primary {
			dst[j] = primaryValue
			continue
		}
		a, b := math.NaN(), math.NaN()
		if j < len(prev) {
			a = prev[j]
		}
		if j < len(cur) {
			b = cur[j]
		}
		if math.IsNaN(a) || math.IsNaN(b) || math.IsInf(a, 0) || math.IsInf(b, 0) {
			dst[j] = math.NaN()
			continue
		}
		dst[j] = a + (b-a)*fraction
	}
	return dst
}

// spectrumTimeBaseText reports the measured rate, source, gap count, stability
// and aliasing caveat for the spectrum page. It never presents a fallback rate
// as if it had been measured from device timestamps.
func (m *Model) spectrumTimeBaseText() string {
	s := &m.spectrum
	if s.analyzer == nil {
		return ""
	}
	source := s.source
	if source == "" {
		source = m.spectrumDefaultSource()
	}
	parts := []string{
		"频谱时间基准：" + source,
		fmt.Sprintf("采样率 %.6g Hz", s.analyzer.SampleRate()),
		fmt.Sprintf("可分析上限 %.6g Hz", s.analyzer.SampleRate()/2),
	}
	if source == spectrumSourceDevice {
		median, samples := s.device.rate.median(), s.device.rate.samples()
		if samples >= 2 && median > 0 {
			parts = append(parts, fmt.Sprintf("中位间隔 %.6g ms", float64(median)/float64(time.Millisecond)))
			if jitter := s.device.rate.jitter(); !math.IsInf(jitter, 0) && !math.IsNaN(jitter) {
				parts = append(parts, fmt.Sprintf("抖动 %.4g%%", 100*jitter))
			}
			if s.device.rate.steady() {
				parts = append(parts, "节奏稳定")
			} else {
				parts = append(parts, "节奏不稳")
			}
		} else {
			parts = append(parts, "采样间隔未知（样本不足）")
		}
		parts = append(parts, fmt.Sprintf("缺口 %d 次", s.device.rate.gaps()))
	} else if source == spectrumSourceReplay {
		parts = append(parts, "采样间隔由回放分析假定", "缺口未知（回放未提供设备元数据）")
	} else if source == spectrumSourceVirtual {
		if s.configuredInterval > 0 {
			parts = append(parts, fmt.Sprintf("配置间隔 %.6g ms", float64(s.configuredInterval)/float64(time.Millisecond)))
		}
		// The device sends on its own grid; a read carries a batch of lines and
		// says nothing about the spacing between them, so arrival gaps are not a
		// property of this time base.
		parts = append(parts, "缺口未知（固定网格不按到达节奏统计）")
	} else {
		median, samples := m.arrival.median(), m.arrival.samples()
		if samples >= 2 && median > 0 {
			parts = append(parts, fmt.Sprintf("中位间隔 %.6g ms", float64(median)/float64(time.Millisecond)))
			if jitter := m.arrival.jitter(); !math.IsInf(jitter, 0) && !math.IsNaN(jitter) {
				parts = append(parts, fmt.Sprintf("抖动 %.4g%%", 100*jitter))
			}
			if m.arrival.steady() {
				parts = append(parts, "节奏稳定")
			} else {
				parts = append(parts, "节奏不稳")
			}
		} else {
			parts = append(parts, "采样间隔未知（样本不足）")
		}
		parts = append(parts, fmt.Sprintf("缺口 %d 次", m.arrival.gaps()))
	}
	if s.alias != "" {
		parts = append(parts, s.alias)
	}
	return strings.Join(parts, " · ")
}

// spectrumAliasingWarning is a heuristic UI warning, not a detector: a peak
// near Nyquist, an unstable cadence, or a rate that is merely assumed mean the
// displayed frequency may be an alias, but a clean-looking spectrum does not
// prove the input was band-limited.
func (m *Model) spectrumAliasingWarning(result Spectrum, peak int, analyzer *SpectrumAnalyzer) string {
	s := &m.spectrum
	if analyzer == nil || len(result.Frequencies) < 2 || peak <= 0 || peak >= len(result.Frequencies) {
		return ""
	}
	if !(result.Amplitudes[peak] > 0) {
		return ""
	}
	source := s.source
	if source == "" {
		source = m.spectrumDefaultSource()
	}
	unstable := false
	switch source {
	case spectrumSourceDevice:
		unstable = s.device.rate.samples() >= 2 && !s.device.rate.steady()
	case spectrumSourceReplay:
	default:
		unstable = m.arrival.samples() >= 2 && !m.arrival.steady()
	}
	nyquist := analyzer.SampleRate() / 2
	frequency := result.Frequencies[peak]
	edge := nyquist > 0 && frequency >= 0.9*nyquist
	var warnings []string
	if edge {
		warnings = append(warnings, fmt.Sprintf("主峰 %.6g Hz 接近奈奎斯特 %.6g Hz，可能为混叠", frequency, nyquist))
	}
	if unstable {
		warnings = append(warnings, "采样节奏不稳，频率轴与混叠判断不可靠")
	}
	if len(warnings) == 0 {
		return ""
	}
	return "混叠提示：" + strings.Join(warnings, "；")
}
