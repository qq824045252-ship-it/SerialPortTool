package app

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/servi/SerialPortTool/internal/serial"
	"github.com/servi/SerialPortTool/internal/uikit"
)

// Cursor state is kept separately because Model is defined outside this feature's
// files. Weak keys avoid retaining closed models; access is serialized for tests.
type scopeCursorState struct {
	A, B                            string
	Result                          string
	triggerKind, pulseMin, pulseMax string
	metadata                        telemetryCaptureMetadata
	metadataSettings                telemetryMetadataSettings
}

func (m *Model) scopeCursor() *scopeCursorState { return &m.cursor }

func (m *Model) scopeInvalidateCursor() {
	m.scopeCursor().Result = "暂停或完成捕获后应用游标"
}

func (m *Model) scopeApplyCursor() {
	state := m.scopeCursor()
	if m.Scope == nil || (!m.ScopePaused && !m.Scope.Triggered()) {
		state.Result = "请先暂停或完成捕获，再应用游标"
		return
	}
	frames := m.Scope.DisplayFrames()
	if len(frames) == 0 {
		state.Result = "没有捕获帧"
		return
	}
	a, errA := strconv.Atoi(state.A)
	b, errB := strconv.Atoi(state.B)
	if errA != nil || errB != nil || a < 0 || b < 0 || a >= len(frames) || b >= len(frames) {
		state.Result = fmt.Sprintf("游标索引须为 0–%d 的整数", len(frames)-1)
		return
	}
	channel, err := strconv.Atoi(m.ScopeChannel)
	if err != nil || channel < 1 || channel > len(frames[a].Values) || channel > len(frames[b].Values) {
		state.Result = "所选通道无效或不存在"
		return
	}
	av, bv := frames[a].Values[channel-1], frames[b].Values[channel-1]
	dt := frames[b].Time.Sub(frames[a].Time)
	state.Result = fmt.Sprintf("A %d → B %d · Δt = %s · 通道 %d", a, b, dt, channel)
	if dt == 0 {
		state.Result += "（时间相同）"
	}
	if math.IsNaN(av) || math.IsNaN(bv) || math.IsInf(av, 0) || math.IsInf(bv, 0) {
		state.Result += " · Δ值不可用（样本缺失）"
		return
	}
	state.Result += fmt.Sprintf(" · A = %.6g · B = %.6g · Δ值 = %.6g", av, bv, bv-av)
}

// scopeGraphCursorText measures the nearest retained frame for each placed
// cursor. Equal distances (including duplicate timestamps) use the first frame
// in capture order; a missing value is never replaced by a more distant one.
func (m *Model) scopeGraphCursorText(a, b time.Time) string {
	if a.IsZero() && b.IsZero() {
		return "点击图表交替放置游标 A / B"
	}
	channel, err := strconv.Atoi(m.ScopeChannel)
	if m.Scope == nil || err != nil || channel < 1 || channel > m.Scope.channels {
		return "游标测量：所选通道无效或不存在"
	}
	channel--
	frames := m.Scope.DisplayFrames()
	if len(frames) == 0 {
		return "游标测量：没有捕获帧"
	}
	nearest := func(at time.Time) (ScopeFrame, bool) {
		if at.IsZero() || (!frames[0].Time.IsZero() && at.Before(frames[0].Time)) || (!frames[len(frames)-1].Time.IsZero() && at.After(frames[len(frames)-1].Time)) {
			return ScopeFrame{}, false
		}
		var selected ScopeFrame
		found := false
		var distance time.Duration
		for _, frame := range frames {
			if frame.Time.IsZero() {
				continue
			}
			d := frame.Time.Sub(at)
			if d < 0 {
				d = at.Sub(frame.Time)
			}
			if !found || d < distance {
				selected, distance, found = frame, d, true
			}
		}
		return selected, found
	}
	af, aok := nearest(a)
	bf, bok := nearest(b)
	format := func(label string, placed time.Time, frame ScopeFrame, ok bool) string {
		if placed.IsZero() {
			return label + " 未放置"
		}
		if !ok {
			return label + " 无可用样本时间"
		}
		value := frame.Values[channel]
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return fmt.Sprintf("%s 样本 %s · 值缺失", label, frame.Time.Format("15:04:05.000000"))
		}
		return fmt.Sprintf("%s 样本 %s · 值 %.6g", label, frame.Time.Format("15:04:05.000000"), value)
	}
	result := fmt.Sprintf("CH%d · %s · %s", channel+1, format("A", a, af, aok), format("B", b, bf, bok))
	if aok && bok {
		result += fmt.Sprintf(" · Δt %s", bf.Time.Sub(af.Time))
		av, bv := af.Values[channel], bf.Values[channel]
		if !math.IsNaN(av) && !math.IsInf(av, 0) && !math.IsNaN(bv) && !math.IsInf(bv, 0) {
			result += fmt.Sprintf(" · ΔY %.6g", bv-av)
		} else {
			result += " · ΔY 不可用（样本缺失）"
		}
	}
	return result
}

// samplingQualityText describes the applied capture time base, not pending form edits.
// Text telemetry supplies neither a trusted sequence number nor device timestamps.
func (m *Model) samplingQualityText() string {
	if m.cursor.metadata.config != nil {
		return m.cursor.metadata.qualityText(m.Scope) + " · " + m.cadenceText()
	}
	if m.Scope == nil {
		return "采样质量：时间基准未知 · " + m.cadenceText()
	}
	if m.Scope.interval > 0 {
		source := "表单指定"
		if m.scopeVirtualLive() {
			source = "左侧虚拟设备配置"
		}
		basis := "按" + source
		if m.arrival.locked() && !differs(m.arrival.median(), m.Scope.interval) {
			basis = "已按实测锁定"
		}
		return fmt.Sprintf("采样质量：%.6g Hz · %s · %s · 中断 %d 次 · 缺帧数未知", 1/m.Scope.interval.Seconds(), basis, m.cadenceText(), m.arrival.gaps())
	}
	return fmt.Sprintf("采样质量：主机接收时间（同批已按读取间隔分摊） · %s · 中断 %d 次", m.cadenceText(), m.arrival.gaps())
}

func (m *Model) scopeReceive(pkt TelemetryPacket, received time.Time) {
	// Reject invalid reception timestamps before advancing metadata tracking.
	if !m.ScopePaused && !m.Scope.Triggered() && m.Scope.interval == 0 && (received.IsZero() || (m.Scope.LastFrame(&m.scopeLast) && received.Before(m.scopeLast.Time))) {
		m.Scope.ResetContinuity()
		// The fixed-rate spectrum clock does not depend on host receive times.
		// Reuse established channel mapping without advancing scope metadata.
		values := make([]float64, uikit.DefaultChannels)
		for i := range values {
			values[i] = math.NaN()
		}
		for i, name := range pkt.Names {
			if index, ok := m.scopeNames[name]; ok && i < len(pkt.Values) {
				values[index] = pkt.Values[i]
			}
		}
		m.spectrumReceive(values, received)
		return
	}
	// Metadata and spectrum follow the incoming stream even when scope capture is frozen.
	if m.observeTelemetryMetadata(pkt.Metadata) {
		if m.ScopePaused || m.Scope.Triggered() {
			m.spectrumClear()
		} else {
			m.scopeMetadataBoundary()
		}
	}
	values := make([]float64, uikit.DefaultChannels)
	for i := range values {
		values[i] = math.NaN()
	}
	for i, value := range pkt.Values {
		if i >= len(pkt.Names) {
			break
		}
		name := pkt.Names[i]
		index, ok := m.scopeNames[name]
		if !ok {
			if len(m.scopeNames) >= len(values) {
				continue
			}
			index = len(m.scopeNames)
			m.scopeNames[name] = index
			m.ScopePlot.Channel(index).SetName(name)
		}
		if !math.IsInf(value, 0) {
			values[index] = value
		}
	}
	m.spectrumReceive(values, received)
	if m.ScopePaused || m.Scope.Triggered() {
		return
	}
	if !m.Scope.AddFrame(ScopeFrame{Time: received, Values: values}) {
		return
	}
	if m.Scope.Triggered() || m.Scope.captureReady || m.Scope.autoRefresh {
		frames := m.Scope.Frames()
		if len(frames) > 1 {
			span := frames[len(frames)-1].Time.Sub(frames[0].Time)
			if span > m.ScopePlot.Window() {
				m.ScopePlot.SetWindow(span)
				m.ScopeWindow = strconv.FormatFloat(span.Seconds(), 'f', -1, 64)
			}
		}
		m.ScopePlot.Clear()
		for _, f := range frames {
			m.ScopePlot.PushFrame(uikit.ScopeFrame{Time: f.Time, Values: f.Values})
		}
	} else if (!m.Scope.armed || m.Scope.mode == TriggerSingle) && m.Scope.LastFrame(&m.scopeLast) {
		m.ScopePlot.PushFrame(uikit.ScopeFrame{Time: m.scopeLast.Time, Values: m.scopeLast.Values})
	}
}

func (m *Model) scopeVirtualLive() bool {
	return !m.recording.replayDisplay && m.Session.State() == serial.StateConnected && m.Session.Settings().Port == serial.VirtualIOTPortName
}

func (m *Model) scopeVirtualConfigured() bool {
	return !m.recording.replayDisplay && (m.scopeVirtualLive() || (m.Session.State() != serial.StateConnected && m.SelectedPort == serial.VirtualIOTPortName))
}

func (m *Model) scopeLimitWindow(interval time.Duration) bool {
	if interval <= 0 {
		return false
	}
	limit := time.Duration(scopeFrameCapacity-1) * interval
	if m.ScopePlot.Window() <= limit {
		return false
	}
	m.ScopePlot.SetWindow(limit)
	m.ScopeWindow = strconv.FormatFloat(limit.Seconds(), 'f', -1, 64)
	return true
}

func (m *Model) ScopeApplyTiming() {
	if m.scopeVirtualLive() {
		// The sidebar owns the virtual device's cadence; the time base chosen here
		// still decides whether frames follow that grid or their real arrivals.
		m.ScopeRate = strconv.FormatFloat(1/streamingInterval(m.SelectedRate).Seconds(), 'f', -1, 64)
	} else if m.recording.replayDisplay {
		m.ScopeTiming = "接收时间"
	}
	seconds, err := strconv.ParseFloat(m.ScopeWindow, 64)
	if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < .001 || seconds > 3600 {
		m.ScopeMessage = "时间窗口须在 0.001–3600 秒之间"
		return
	}
	var interval time.Duration
	if m.ScopeTiming == "固定采样率" {
		rate, err := strconv.ParseFloat(m.ScopeRate, 64)
		if err != nil || math.IsNaN(rate) || math.IsInf(rate, 0) || rate < .001 || rate > 1000000 {
			m.ScopeMessage = "采样率须在 0.001–1000000 Hz 之间"
			return
		}
		interval = time.Duration(float64(time.Second) / rate)
	} else if m.ScopeTiming != "接收时间" {
		m.ScopeMessage = "无效时间基准"
		return
	}
	window := time.Duration(seconds * float64(time.Second))
	if interval > 0 {
		limit := time.Duration(scopeFrameCapacity-1) * interval
		if window > limit {
			m.ScopeMessage = fmt.Sprintf("当前采样率下窗口最长 %s（最多 %d 帧）；请缩短窗口", limit, scopeFrameCapacity)
			return
		}
	}
	if interval != m.Scope.interval {
		if err := m.Scope.SetTiming(time.Now(), interval); err != nil {
			m.ScopeMessage = err.Error()
			return
		}
		m.scopeInvalidateCursor()
		m.ScopePlot.Clear()
		m.ScopePaused = false
	}
	if m.Scope.Triggered() {
		frames := m.Scope.Frames()
		if len(frames) > 1 {
			if span := frames[len(frames)-1].Time.Sub(frames[0].Time); span > window {
				window = span
			}
		}
	}
	m.ScopePlot.SetWindow(window)
	m.ScopeWindow = strconv.FormatFloat(window.Seconds(), 'f', -1, 64)
	if m.scopeVirtualLive() {
		if m.ScopeTiming == "接收时间" {
			m.ScopeMessage = "接收时间：虚拟设备按真实到达时间绘制；同批数据已按读取间隔分摊"
		} else {
			m.ScopeMessage = "虚拟设备采样率自动同步；到达节奏实测后按实测锁定"
		}
	} else if interval > 0 {
		m.ScopeMessage = "固定采样率估算；到达节奏实测后按实测锁定，中断按到达间隔识别"
	} else {
		m.ScopeMessage = "接收时间；同批数据按读取间隔分摊，窗口时长取决于实际帧率"
	}
}

func (m *Model) ScopeArm() {
	if m.recording.replay != nil {
		m.ScopeMessage = "回放期间无法应用触发，请先停止回放"
		return
	}
	channel, err := strconv.Atoi(m.ScopeChannel)
	level, e := strconv.ParseFloat(m.ScopeLevel, 64)
	if err != nil || e != nil || math.IsNaN(level) || math.IsInf(level, 0) || channel < 1 || channel > uikit.DefaultChannels {
		m.ScopeMessage = fmt.Sprintf("通道请输入 1–%d 的整数，并输入有效阈值", uikit.DefaultChannels)
		return
	}
	hysteresis, hErr := strconv.ParseFloat(m.ScopeHysteresis, 64)
	if hErr != nil || math.IsNaN(hysteresis) || math.IsInf(hysteresis, 0) || hysteresis < 0 {
		m.ScopeMessage = "迟滞须为非负有限数值"
		return
	}
	edge := RisingEdge
	if m.ScopeEdge == "下降沿" {
		edge = FallingEdge
	} else if m.ScopeEdge != "上升沿" {
		m.ScopeMessage = "无效触发沿"
		return
	}
	pre, preErr := strconv.Atoi(m.ScopePre)
	post, postErr := strconv.Atoi(m.ScopePost)
	if preErr != nil || postErr != nil || pre < 0 || post < 0 || pre+post > 4999 {
		m.ScopeMessage = "触发前后帧数须为非负整数，合计不超过 4999"
		return
	}
	mode := TriggerSingle
	switch m.ScopeMode {
	case "单次":
	case "正常":
		mode = TriggerNormal
	case "自动":
		mode = TriggerAuto
	default:
		m.ScopeMessage = "无效触发模式"
		return
	}
	var armErr error
	state := m.scopeCursor()
	if state.triggerKind == "脉宽" {
		if m.Scope.interval <= 0 {
			m.ScopeMessage = "脉宽触发需要先应用固定采样率；接收时间按批次记录，不能测量脉宽"
			return
		}
		minWidth, minErr := time.ParseDuration(state.pulseMin)
		maxWidth, maxErr := time.ParseDuration(state.pulseMax)
		if minErr != nil || maxErr != nil {
			m.ScopeMessage = "脉宽请输入时间，例如 1ms 和 100ms"
			return
		}
		armErr = m.Scope.ArmPulseMode(mode, channel-1, PulseWidthConfig{Edge: edge, Level: level, Hysteresis: hysteresis, MinWidth: minWidth, MaxWidth: maxWidth}, pre, post)
	} else if state.triggerKind == "" || state.triggerKind == "边沿" {
		armErr = m.Scope.ArmMode(mode, channel-1, edge, level, hysteresis, pre, post)
	} else {
		m.ScopeMessage = "无效触发类型"
		return
	}
	if armErr != nil {
		m.ScopeMessage = armErr.Error()
		return
	}
	m.spectrumClear()
	m.scopeInvalidateCursor()
	m.ScopePlot.Clear()
	m.ScopePaused = false
	m.ScopeMessage = fmt.Sprintf("%s · 通道 %d：触发前最多 %d 帧，触发后 %d 帧；自动模式无触发时每 %d 帧刷新", m.ScopeMode, channel, pre, post, pre+post+1)
	if state.triggerKind == "脉宽" {
		m.ScopeMessage = "脉宽闭合沿触发；起始沿可能不在保留帧内 · " + m.ScopeMessage
	}
}
func (m *Model) ScopeReset() {
	m.cursor.metadata.reset()
	m.spectrumClear()
	m.scopeInvalidateCursor()
	m.Scope.Clear()
	m.ScopePlot.Clear()
	clear(m.scopeNames)
	for i := 0; i < m.ScopePlot.ChannelCount(); i++ {
		m.ScopePlot.Channel(i).SetName(fmt.Sprintf("CH%d", i+1))
	}
	m.ScopePaused = false
	m.ScopeMessage = ""
}

// ScopePauseLabel describes the action performed by ScopeTogglePause.
func (m *Model) ScopePauseLabel() string {
	if m.ScopePaused || (m.Scope != nil && m.Scope.Triggered()) {
		return "继续"
	}
	return "暂停"
}

func (m *Model) ScopeTogglePause() {
	if m.recording.replay != nil {
		m.ScopeMessage = "回放期间无法暂停示波器，请使用回放暂停或先停止回放"
		return
	}
	if m.Scope.Triggered() {
		m.spectrumClear()
		m.scopeInvalidateCursor()
		m.Scope.Clear()
		m.ScopePlot.Clear()
		m.ScopePaused = false
		m.ScopeMessage = ""
		return
	}
	if m.ScopePaused {
		m.cursor.metadata.reset()
		m.spectrumClear()
		m.scopeInvalidateCursor()
		// A resumed stream starts a new capture; fixed timestamps cannot reveal
		// how many samples arrived while capture was paused.
		armed, mode := m.Scope.armed, m.Scope.mode
		m.Scope.Clear()
		m.Scope.armed, m.Scope.mode = armed, mode
		m.ScopePlot.Clear()
	}
	m.ScopePaused = !m.ScopePaused
	m.Scope.SetPaused(m.ScopePaused)
}
