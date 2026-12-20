package spectrum

import (
	"encoding/csv"
	"errors"
	"io"
	"math"
	"strconv"
)

// SpectrumExportParams records caller-supplied acquisition and analysis settings.
// AmplitudeUnit describes the input signal's unit, if known. These settings are
// not inferred from or verified against the spectrum.
type SpectrumExportParams struct {
	Channel       string
	SampleRateHz  float64
	FFTSize       int
	Window        string
	RemoveDC      bool
	AmplitudeUnit string
}

// WriteSpectrumCSV writes caller-supplied metadata followed by one row per bin.
// Peak amplitude and RMS use the input unit, PSD uses input-unit²/Hz, and ASD
// uses input-unit/sqrt(Hz). RMS is a per-bin sinusoidal amplitude, not the RMS
// of an entire windowed tone. Use Spectrum.BandPower and Spectrum.THD to
// integrate PSD across the appropriate bins.
func WriteSpectrumCSV(w io.Writer, spectrum Spectrum, params SpectrumExportParams) error {
	if w == nil {
		return errors.New("nil CSV writer")
	}
	if err := spectrum.validateMeasurement(); err != nil {
		return err
	}
	if len(spectrum.RMS) != len(spectrum.Frequencies) || len(spectrum.ASD) != len(spectrum.Frequencies) {
		return errors.New("incomplete spectrum RMS or ASD")
	}
	for i := range spectrum.Frequencies {
		if !finiteSpectrumValue(spectrum.RMS[i]) || spectrum.RMS[i] < 0 || !finiteSpectrumValue(spectrum.ASD[i]) || spectrum.ASD[i] < 0 {
			return errors.New("invalid spectrum RMS or ASD")
		}
	}
	if !finiteSpectrumValue(params.SampleRateHz) || params.SampleRateHz <= 0 || params.FFTSize <= 0 {
		return errors.New("invalid spectrum export sample rate or FFT size")
	}
	cw := csv.NewWriter(w)
	rows := [][]string{
		{"parameter", "value"},
		{"channel", params.Channel},
		{"sample_rate_hz", spectrumFloat(params.SampleRateHz)},
		{"fft_size", strconv.Itoa(params.FFTSize)},
		{"window", params.Window},
		{"remove_dc", strconv.FormatBool(params.RemoveDC)},
		{"amplitude_unit", params.AmplitudeUnit},
		{"frequency_hz", "peak_amplitude", "rms_amplitude", "psd", "asd"},
	}
	for _, row := range rows {
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	for i, f := range spectrum.Frequencies {
		if err := cw.Write([]string{spectrumFloat(f), spectrumFloat(spectrum.Amplitudes[i]), spectrumFloat(spectrum.RMS[i]), spectrumFloat(spectrum.PSD[i]), spectrumFloat(spectrum.ASD[i])}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// FormatFloat formats a spectrum value for CSV and UI display.
func FormatFloat(v float64) string { return spectrumFloat(v) }

// FiniteValue reports whether v is finite.
func FiniteValue(v float64) bool { return finiteSpectrumValue(v) }

func spectrumFloat(v float64) string     { return strconv.FormatFloat(v, 'g', -1, 64) }
func finiteSpectrumValue(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
