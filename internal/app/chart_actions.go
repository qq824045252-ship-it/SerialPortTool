package app

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// SelectAllChannels sets visibility for all chart channels.
func (m *Model) SelectAllChannels(vis bool) {
	for i := 0; i < m.Chart.ChannelCount(); i++ {
		m.Chart.SetVisible(i, vis)
	}
}

// SetFPSLimit toggles the rendering frame limit (30 FPS vs uncapped).
func (m *Model) SetFPSLimit(on bool) {
	m.ChartFPSLimit = on
	if on {
		m.Chart.SetFrameLimit(30)
	} else {
		m.Chart.SetFrameLimit(0)
	}
}

// ApplyChartSettings commits all current settings in the Chart Settings panel to the chart.
func (m *Model) ApplyChartSettings() {
	if _, err := chartDelimiterValue(m.ChartDelimiter, m.CustomDelimiter); err != nil {
		m.setActionResult("应用解析设置", err)
		return
	}
	if err := m.applyChartDisplay(); err != nil {
		m.setActionResult("应用显示设置", err)
		return
	}
	m.applyChartParser()
	m.applyChartChannels()
}

func chartDelimiterValue(delimiter, custom string) (string, error) {
	switch delimiter {
	case "自定义":
		delimiter = custom
	case "\\t", "制表符 (\\t)":
		delimiter = "\t"
	case "空格":
		delimiter = " "
	case "分号 (;)":
		delimiter = ";"
	}
	if delimiter == "" {
		delimiter = ","
	}
	if strings.ContainsAny(delimiter, "\r\n") {
		return "", errors.New("分隔符不能包含换行符")
	}
	return delimiter, nil
}

func (m *Model) applyChartParser() error {
	if m.telemetrySettingsLocked() {
		return nil
	}
	delimiter, err := chartDelimiterValue(m.ChartDelimiter, m.CustomDelimiter)
	if err != nil || m.Decoder.Delimiter == delimiter {
		return err
	}
	if m.Decoder.Buffered() > 0 {
		m.Decoder.DiscardPartialLine()
	}
	m.Decoder.Delimiter = delimiter
	m.Chart.Clear()
	m.resetChartChannelNames()
	m.resetCaptureNames()
	m.ResetTelemetryContinuity()
	m.arrival.reset()
	m.rxLast = time.Time{}
	return nil
}

// ensureChannelCustomNames keeps the per-channel rename form and applied-name
// storage at least as long as the dynamic channel list. One slot always exists
// so an idle channel-1 rename remains addressable before data arrives.
func (m *Model) ensureChannelCustomNames(n int) {
	if n < 1 {
		n = 1
	}
	if len(m.ChannelCustomNames) < n {
		grown := make([]string, n)
		copy(grown, m.ChannelCustomNames)
		m.ChannelCustomNames = grown
	}
	if len(m.chartCustomNames) < n {
		grown := make([]string, n)
		copy(grown, m.chartCustomNames)
		m.chartCustomNames = grown
	}
}

func (m *Model) resetChartChannelNames() {
	m.ensureChannelCustomNames(m.Chart.ChannelCount())
	for i := 0; i < m.Chart.ChannelCount(); i++ {
		name := "CH" + strconv.Itoa(i+1)
		if i < len(m.chartCustomNames) && m.chartCustomNames[i] != "" {
			name = m.chartCustomNames[i]
		}
		m.Chart.Channel(i).SetName(name)
	}
}

const maxChartWindow = 100_000

func chartWindowSize(value string) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > maxChartWindow {
		return 0, fmt.Errorf("数据点数量必须是 1–%d 之间的整数", maxChartWindow)
	}
	return n, nil
}

func (m *Model) applyChartDisplay() error {
	window, err := chartWindowSize(m.ChartWindow)
	if err != nil {
		return err
	}
	fixed := m.ChartYAxisMode == "固定范围"
	var yMin, yMax float64
	if fixed {
		var errMin, errMax error
		yMin, errMin = strconv.ParseFloat(strings.TrimSpace(m.ChartYMin), 64)
		yMax, errMax = strconv.ParseFloat(strings.TrimSpace(m.ChartYMax), 64)
		if errMin != nil || errMax != nil || !(yMin < yMax) || math.IsInf(yMax-yMin, 0) {
			return errors.New("Y 轴范围必须为有限数值，且最大值大于最小值")
		}
	}
	fixedX := m.ChartXAxisMode == "固定范围"
	var xMin, xMax float64
	if fixedX {
		var errMin, errMax error
		xMin, errMin = strconv.ParseFloat(strings.TrimSpace(m.ChartXMin), 64)
		xMax, errMax = strconv.ParseFloat(strings.TrimSpace(m.ChartXMax), 64)
		if errMin != nil || errMax != nil || !(xMin < xMax) || math.IsInf(xMax-xMin, 0) {
			return errors.New("X 轴范围必须为有限数值，且最大值大于最小值")
		}
	}
	smoothWindow := m.Chart.SmoothWindow()
	if m.ChartSmooth {
		smoothWindow, err = strconv.Atoi(strings.TrimSpace(m.ChartSmoothWindow))
		if err != nil || smoothWindow < 2 {
			return errors.New("平滑窗口必须是大于等于 2 的整数")
		}
	}
	m.Chart.SetWindow(window)
	if fixed {
		m.Chart.SetFixedRange(yMin, yMax)
	}
	m.Chart.SetAutoScale(!fixed)
	if fixedX {
		m.Chart.SetXFixedRange(xMin, xMax)
	}
	m.Chart.SetXAutoScale(!fixedX)

	// Line Width
	switch m.ChartLineWidth {
	case "1px":
		m.Chart.SetLineWidth(1.0)
	case "3px":
		m.Chart.SetLineWidth(3.0)
	case "4px":
		m.Chart.SetLineWidth(4.0)
	case "5px":
		m.Chart.SetLineWidth(5.0)
	default:
		m.Chart.SetLineWidth(2.0)
	}

	// Grid, Points, Axis values
	m.Chart.SetShowGrid(m.ChartShowGrid)
	m.Chart.SetShowPoints(m.ChartShowPoints)
	m.Chart.SetShowAxisValues(m.ChartShowAxisValues)

	// FPS Limit
	m.SetFPSLimit(m.ChartFPSLimit)

	m.Chart.SetSmooth(m.ChartSmooth)
	m.Chart.SetSmoothWindow(smoothWindow)
	return nil
}

func (m *Model) applyChartChannels() {
	if m.recording.replayDisplay {
		return
	}
	n := m.Chart.ChannelCount()
	for i := range m.ChannelCustomNames {
		if i >= n && strings.TrimSpace(m.ChannelCustomNames[i]) != "" {
			n = i + 1
		}
	}
	m.ensureChannelCustomNames(n)
	if n > m.Chart.ChannelCount() {
		m.Chart.SetChannelCount(n)
	}
	for i := 0; i < m.Chart.ChannelCount(); i++ {
		name := strings.TrimSpace(m.ChannelCustomNames[i])
		if name == m.chartCustomNames[i] {
			continue
		}
		m.chartCustomNames[i] = name
		if name == "" {
			name = "CH" + strconv.Itoa(i+1)
		}
		m.Chart.Channel(i).SetName(name)
	}
}
