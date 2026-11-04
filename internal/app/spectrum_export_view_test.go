package app

import (
	"encoding/csv"
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSpectrumExportSnapshotUsesAppliedSettings(t *testing.T) {
	m := &Model{}
	if _, _, err := m.spectrumExportSnapshot(); err == nil {
		t.Fatal("empty spectrum accepted")
	}
	a, err := NewSpectrumAnalyzerWithOptions(4, 100, SpectrumOptions{Window: WindowHann, RemoveDC: true})
	if err != nil {
		t.Fatal(err)
	}
	result, err := a.Analyze([]float64{1, 2, 3, 4})
	if err != nil {
		t.Fatal(err)
	}
	m.spectrum = spectrumState{analyzer: a, last: result, channel: 1, activeWindow: "Hann", Window: "矩形", RemoveDC: false, Rate: "999"}
	snapshot, params, err := m.spectrumExportSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if params.Channel != "CH2" || params.SampleRateHz != 100 || params.FFTSize != 4 || params.Window != "hann" || !params.RemoveDC {
		t.Fatalf("incorrect applied settings: %+v", params)
	}
	m.spectrum.last.Amplitudes[0] = 999
	if snapshot.Amplitudes[0] == 999 {
		t.Fatal("snapshot shares spectrum data")
	}
	dir := t.TempDir()
	path, err := writeSpectrumExport(dir, snapshot, params)
	if err != nil {
		t.Fatal(err)
	}
	second, err := writeSpectrumExport(dir, snapshot, params)
	if err != nil || path == second {
		t.Fatalf("unique exports: %q %q %v", path, second, err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil || len(rows) != 8+len(snapshot.Frequencies) {
		t.Fatalf("CSV rows: %v, %v", rows, err)
	}
	if rows[1][1] != "CH2" || rows[2][1] != "100" || rows[5][1] != "true" {
		t.Fatalf("metadata: %v", rows[:8])
	}
}

func TestSpectrumExportViewWithoutFrame(t *testing.T) {
	m := &Model{}
	tt := ui.NewTester(m.renderSpectrumExport, 700, 100)
	if err := tt.Click("导出频谱 CSV"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("没有可导出的完整频谱") {
		t.Fatalf("missing error: %v", tt.Texts())
	}
}

func TestSpectrumExportRejectsInvalidDataBeforeCreatingFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := writeSpectrumExport(dir, Spectrum{}, SpectrumExportParams{}); err == nil {
		t.Fatal("invalid data accepted")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("unexpected files: %v, %v", entries, err)
	}
}
