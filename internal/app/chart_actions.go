package app

import (
	"strconv"
	"strings"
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
	// Delimiter
	delim := m.ChartDelimiter
	if delim == "自定义" {
		if m.CustomDelimiter != "" {
			delim = m.CustomDelimiter
		} else {
			delim = ","
		}
	} else if delim == "制表符 (\\t)" || delim == "\t" {
		delim = "\t"
	} else if delim == "空格" || delim == " " {
		delim = " "
	} else if delim == "分号 (;)" || delim == ";" {
		delim = ";"
	} else {
		delim = ","
	}
	m.Decoder.Delimiter = delim

	// Window Size
	if w, err := strconv.Atoi(m.ChartWindow); err == nil && w > 0 {
		m.Chart.SetWindow(w)
	}

	// Y-Axis Range
	if m.ChartYAxisMode == "固定范围" {
		yMin, errMin := strconv.ParseFloat(m.ChartYMin, 64)
		yMax, errMax := strconv.ParseFloat(m.ChartYMax, 64)
		if errMin == nil && errMax == nil && yMax > yMin {
			m.Chart.SetFixedRange(yMin, yMax)
		}
		m.Chart.SetAutoScale(false)
	} else {
		m.Chart.SetAutoScale(true)
	}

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

	// Smoothing
	m.Chart.SetSmooth(m.ChartSmooth)
	if sw, err := strconv.Atoi(m.ChartSmoothWindow); err == nil && sw >= 2 {
		m.Chart.SetSmoothWindow(sw)
	}

	// Channel Custom Names
	for i := 0; i < m.Chart.ChannelCount() && i < len(m.ChannelCustomNames); i++ {
		name := strings.TrimSpace(m.ChannelCustomNames[i])
		if name != "" {
			m.Chart.Channel(i).SetName(name)
		}
	}
}
