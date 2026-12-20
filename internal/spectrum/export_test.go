package spectrum

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"math"
	"reflect"
	"testing"
)

func TestSpectrumExportCSV(t *testing.T) {
	s := Spectrum{Frequencies: []float64{0, 1.5, 3}, Amplitudes: []float64{0, 2.25, 1}, RMS: []float64{0, 1.5, 1}, PSD: []float64{0, 2, 1}, ASD: []float64{0, 1.25, 1}}
	params := SpectrumExportParams{Channel: "CH,1", SampleRateHz: 6, FFTSize: 4, Window: "Hann\nperiodic", RemoveDC: true, AmplitudeUnit: "V"}
	var out bytes.Buffer
	if err := WriteSpectrumCSV(&out, s, params); err != nil {
		t.Fatal(err)
	}
	reader := csv.NewReader(&out)
	reader.FieldsPerRecord = -1
	rows, err := reader.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"parameter", "value"}, {"channel", "CH,1"}, {"sample_rate_hz", "6"}, {"fft_size", "4"}, {"window", "Hann\nperiodic"}, {"remove_dc", "true"}, {"amplitude_unit", "V"}, {"frequency_hz", "peak_amplitude", "rms_amplitude", "psd", "asd"}, {"0", "0", "0", "0", "0"}, {"1.5", "2.25", "1.5", "2", "1.25"}, {"3", "1", "1", "1", "1"}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("rows: %#v", rows)
	}
	if err := WriteSpectrumCSV(failingSpectrumWriter{}, s, params); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("writer error: %v", err)
	}
}

type failingSpectrumWriter struct{}

func (failingSpectrumWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestSpectrumExportHannMeasurements(t *testing.T) {
	a, err := NewSpectrumAnalyzer(128, 128)
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]float64, 128)
	for i := range samples {
		samples[i] = 4*math.Sin(2*math.Pi*8*float64(i)/128) + math.Sin(2*math.Pi*16*float64(i)/128)
	}
	s, err := a.Analyze(samples)
	if err != nil {
		t.Fatal(err)
	}
	power, err := s.BandPower(7, 9)
	if err != nil || math.Abs(power-8) > 1e-10 {
		t.Fatalf("fundamental mean square=%g err=%v", power, err)
	}
	thd, err := s.THD(8, 2, 1)
	if err != nil || math.Abs(thd-.25) > 1e-12 {
		t.Fatalf("THD=%g err=%v", thd, err)
	}
	var out bytes.Buffer
	if err := WriteSpectrumCSV(&out, s, SpectrumExportParams{SampleRateHz: 128, FFTSize: 128, Window: "hann", RemoveDC: true, AmplitudeUnit: "V"}); err != nil {
		t.Fatal(err)
	}
	r := csv.NewReader(&out)
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	row := rows[8+8]
	if !reflect.DeepEqual(row, []string{spectrumFloat(s.Frequencies[8]), spectrumFloat(s.Amplitudes[8]), spectrumFloat(s.RMS[8]), spectrumFloat(s.PSD[8]), spectrumFloat(s.ASD[8])}) {
		t.Fatalf("exported bin: %v", row)
	}
}

func TestSpectrumExportRejectsInvalid(t *testing.T) {
	valid := Spectrum{Frequencies: []float64{0, 1, 2}, Amplitudes: []float64{0, 1, 0}, RMS: []float64{0, 1, 0}, PSD: []float64{0, 1, 0}, ASD: []float64{0, 1, 0}}
	params := SpectrumExportParams{SampleRateHz: 4, FFTSize: 4}
	invalid := []Spectrum{
		{},
		{Frequencies: valid.Frequencies, Amplitudes: valid.Amplitudes, PSD: valid.PSD},
		{Frequencies: valid.Frequencies, Amplitudes: valid.Amplitudes, RMS: []float64{0, math.NaN(), 0}, PSD: valid.PSD, ASD: valid.ASD},
		{Frequencies: valid.Frequencies, Amplitudes: valid.Amplitudes, RMS: valid.RMS, PSD: valid.PSD, ASD: []float64{0, -1, 0}},
	}
	for _, s := range invalid {
		if err := WriteSpectrumCSV(io.Discard, s, params); err == nil {
			t.Fatalf("accepted invalid spectrum %+v", s)
		}
	}
	if err := WriteSpectrumCSV(nil, valid, params); err == nil {
		t.Fatal("accepted nil writer")
	}
	params.SampleRateHz = math.Inf(1)
	if err := WriteSpectrumCSV(io.Discard, valid, params); err == nil {
		t.Fatal("accepted invalid metadata")
	}
}
