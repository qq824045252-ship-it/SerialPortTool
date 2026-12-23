package app

import (
	"encoding/csv"
	"math"
	"os"
	"strings"
	"testing"
)

func TestDisplayedSpectrumExportSources(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Average, s.Window = "4", "4", "2", "矩形"
	m.spectrumApply()
	a, _ := s.analyzer.Analyze([]float64{0, 1, 0, -1})
	b, _ := s.analyzer.Analyze([]float64{0, 3, 0, -3})
	s.last = a
	m.spectrumUpdatePlot(a, true)
	s.last = b
	m.spectrumUpdatePlot(b, true)
	for _, tc := range []struct {
		hold   bool
		source string
		want   float64
	}{{false, "exponential_average", math.Sqrt(5)}, {true, "per_bin_peak_hold", math.Sqrt(5)}} {
		s.activeHold = tc.hold
		if tc.hold {
			s.held = []float64{0, math.Sqrt(5), 0}
		}
		data, err := m.displayedSpectrumCSV()
		if err != nil {
			t.Fatal(err)
		}
		r := csv.NewReader(strings.NewReader(string(data)))
		r.FieldsPerRecord = -1
		rows, err := r.ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		metadata := map[string]string{}
		for _, row := range rows[:len(rows)-4] {
			metadata[row[0]] = row[1]
		}
		if metadata["data_source"] != tc.source || metadata["average_target"] != "2" || metadata["window"] != "rectangular" {
			t.Fatal(metadata)
		}
		if rows[len(rows)-2][1] != spectrumFloat(tc.want) {
			t.Fatal(rows)
		}
	}
	s.activeHold = false
	s.activeAverage = 1
	s.activeScale = "dB"
	s.activeReference = 1
	data, err := m.displayedSpectrumCSV()
	if err != nil {
		t.Fatal(err)
	}
	r := csv.NewReader(strings.NewReader(string(data)))
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if rows[len(rows)-3][1] != "-Inf" || rows[len(rows)-2][1] != spectrumFloat(20*math.Log10(math.Sqrt(5))) {
		t.Fatal(rows)
	}
	dir := t.TempDir()
	p, err := writeDisplayedSpectrumExport(dir, data)
	if err != nil {
		t.Fatal(err)
	}
	q, err := writeDisplayedSpectrumExport(dir, data)
	if err != nil || p == q {
		t.Fatalf("%s %s %v", p, q, err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
	s.Mode = "时频图"
	if _, err := m.displayedSpectrumCSV(); err == nil {
		t.Fatal("heatmap accepted")
	}
}
