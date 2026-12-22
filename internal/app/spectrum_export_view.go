package app

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
)

// spectrumExportSnapshot captures the latest raw frame and its applied settings
// on the UI thread, independently of subsequent changes to the controls.
func (m *Model) spectrumExportSnapshot() (Spectrum, SpectrumExportParams, error) {
	s := &m.spectrum
	analyzer := s.lastAnalyzer
	if analyzer == nil {
		analyzer = s.analyzer
	}
	if analyzer == nil || len(s.last.Frequencies) == 0 {
		return Spectrum{}, SpectrumExportParams{}, fmt.Errorf("没有可导出的完整频谱")
	}
	r := s.last
	r.Frequencies = append([]float64(nil), r.Frequencies...)
	r.Amplitudes = append([]float64(nil), r.Amplitudes...)
	r.RMS = append([]float64(nil), r.RMS...)
	r.PSD = append([]float64(nil), r.PSD...)
	r.ASD = append([]float64(nil), r.ASD...)
	channel := fmt.Sprintf("CH%d", s.channel+1)
	if s.channel >= 0 && s.channel < len(m.captureOrder) && m.captureOrder[s.channel] != "" {
		channel += " · " + m.captureOrder[s.channel]
	}
	return r, SpectrumExportParams{
		Channel: channel, SampleRateHz: analyzer.SampleRate(),
		FFTSize: analyzer.Size(), Window: string(spectrumWindow(s.activeWindow)), RemoveDC: analyzer.RemoveDC(),
	}, nil
}

// writeSpectrumExport creates a new file without overwriting existing exports.
func writeSpectrumExport(dir string, spectrum Spectrum, params SpectrumExportParams) (string, error) {
	var data bytes.Buffer
	if err := WriteSpectrumCSV(&data, spectrum, params); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "spectrum-*.csv")
	if err != nil {
		return "", err
	}
	path := f.Name()
	if _, err = f.Write(data.Bytes()); err == nil {
		err = f.Close()
	} else {
		_ = f.Close()
	}
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

// renderSpectrumExport can be placed in the spectrum tab's controls. CSV files
// are created in the user's home directory with unique names; the status shows
// the full path. The exported values are the latest raw frame, not the plotted
// average or peak hold.
// writeDisplayedSpectrumExport snapshots the plotted line, including its applied scale.
func (m *Model) displayedSpectrumCSV() ([]byte, error) {
	s := &m.spectrum
	if s.Mode == "时频图" {
		return nil, fmt.Errorf("时频图包含多个窗口，请切换到频谱后导出显示曲线")
	}
	if len(s.last.Frequencies) == 0 || len(s.averaged) != len(s.last.Frequencies) {
		return nil, fmt.Errorf("没有可导出的显示频谱")
	}
	bins := s.averaged
	source := "latest_raw_frame"
	if s.activeAverage > 1 {
		source = "exponential_average"
	}
	if s.activeHold {
		bins = s.held
		source = "per_bin_peak_hold"
	}
	if len(bins) != len(s.last.Frequencies) {
		return nil, fmt.Errorf("显示频谱不完整")
	}
	unit := "input_unit"
	if s.activeQuantity == "PSD" {
		unit = "input_unit^2/Hz"
	} else if s.activeQuantity == "ASD" {
		unit = "input_unit/sqrt(Hz)"
	}
	valueUnit := unit
	if s.activeScale == "dB" {
		valueUnit = "dB"
	}
	var out bytes.Buffer
	cw := csv.NewWriter(&out)
	rows := [][]string{{"parameter", "value"}, {"data_source", source}, {"channel", fmt.Sprintf("CH%d", s.channel+1)}, {"sample_rate_hz", spectrumFloat(s.analyzer.SampleRate())}, {"fft_size", strconv.Itoa(s.analyzer.Size())}, {"window", string(spectrumWindow(s.activeWindow))}, {"remove_dc", strconv.FormatBool(s.activeRemoveDC)}, {"quantity", s.activeQuantity}, {"scale", s.activeScale}, {"linear_unit", unit}, {"value_unit", valueUnit}, {"db_reference", spectrumFloat(s.activeReference)}, {"average_target", strconv.Itoa(s.activeAverage)}, {"average_count", strconv.Itoa(s.averageCount)}, {"average_method", "cumulative_then_exponential"}, {"peak_hold", strconv.FormatBool(s.activeHold)}, {"peak_hold_definition", "per-bin historical maximum; bins may come from different frames"}, {"frequency_hz", "display_value"}}
	for _, row := range rows {
		if err := cw.Write(row); err != nil {
			return nil, err
		}
	}
	for i, v := range bins {
		if !finiteSpectrumValue(v) || v < 0 {
			return nil, fmt.Errorf("显示频谱数值无效")
		}
		text := spectrumFloat(v)
		if s.activeScale == "dB" {
			if s.activeReference <= 0 || !finiteSpectrumValue(s.activeReference) {
				return nil, fmt.Errorf("dB 参考值无效")
			}
			if v == 0 {
				text = "-Inf"
			} else {
				factor := 20.0
				if s.activeQuantity == "PSD" {
					factor = 10
				}
				text = spectrumFloat(factor * (math.Log10(v) - math.Log10(s.activeReference)))
			}
		}
		if err := cw.Write([]string{spectrumFloat(s.last.Frequencies[i]), text}); err != nil {
			return nil, err
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func writeDisplayedSpectrumExport(dir string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, "spectrum-display-*.csv")
	if err != nil {
		return "", err
	}
	path := f.Name()
	if _, err = f.Write(data); err == nil {
		err = f.Close()
	} else {
		_ = f.Close()
	}
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func (m *Model) renderSpectrumExport(c *ui.Context) {
	components.Text(c, "原始导出：最新帧；显示导出：当前频谱曲线（完整频点）").FontSize(11)
	if components.Button(c, "导出显示频谱 CSV", components.ButtonSecondary).Clicked() {
		data, err := m.displayedSpectrumCSV()
		if err != nil {
			m.StatusMessage = err.Error()
			m.StatusIsError = true
		} else {
			m.StatusMessage = "正在导出显示频谱…"
			m.StatusIsError = false
			go func() {
				dir, err := os.UserHomeDir()
				var path string
				if err == nil {
					path, err = writeDisplayedSpectrumExport(dir, data)
				}
				m.Updater(func() {
					if err != nil {
						m.StatusMessage = "显示频谱导出失败：" + err.Error()
						m.StatusIsError = true
					} else {
						m.StatusMessage = fmt.Sprintf("显示频谱已导出：%s", filepath.Clean(path))
						m.StatusIsError = false
					}
				})
			}()
		}
	}

	if components.Button(c, "导出频谱 CSV", components.ButtonSecondary).Clicked() {
		spectrum, params, err := m.spectrumExportSnapshot()
		if err != nil {
			m.StatusMessage = err.Error()
			m.StatusIsError = true
			return
		}
		m.StatusMessage = "正在导出最新帧频谱…"
		m.StatusIsError = false
		go func() {
			dir, err := os.UserHomeDir()
			var path string
			if err == nil {
				path, err = writeSpectrumExport(dir, spectrum, params)
			}
			m.Updater(func() {
				if err != nil {
					m.StatusMessage = "频谱导出失败：" + err.Error()
					m.StatusIsError = true
				} else {
					m.StatusMessage = fmt.Sprintf("频谱已导出：%s", filepath.Clean(path))
					m.StatusIsError = false
				}
			})
		}()
	}
	if m.StatusMessage != "" {
		components.Text(c, m.StatusMessage).FontSize(11)
	}
}
