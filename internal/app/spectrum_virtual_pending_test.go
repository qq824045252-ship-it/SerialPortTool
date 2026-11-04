package app

import (
	"strings"
	"testing"
	"time"
)

func TestSpectrumVirtualReconfigureKeepsPendingForm(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Window, s.Overlap = "8", "100", "矩形", "25"
	m.spectrumApply()
	if s.analyzer == nil {
		t.Fatal(s.Message)
	}
	s.Size, s.Rate, s.Window, s.Overlap, s.Channel = "16", "999", "Hann", "75", "2"
	s.RemoveDC, s.Average = false, "7"
	m.spectrumReconfigureVirtualRate(20 * time.Millisecond)
	if s.analyzer == nil || s.interval != 20*time.Millisecond || s.size != 8 || s.channel != 0 || s.overlap != 2 || s.activeWindow != "矩形" || !s.activeRemoveDC || s.activeAverage != 1 {
		t.Fatalf("applied settings changed: %+v", s)
	}
	if s.Size != "16" || s.Rate != "999" || s.Window != "Hann" || s.Overlap != "75" || s.Channel != "2" || s.RemoveDC || s.Average != "7" {
		t.Fatal("pending form changed")
	}
}

func TestSpectrumVirtualReconfigureWithoutAppliedSettings(t *testing.T) {
	m := New(nil, nil)
	m.spectrum.Size = "8"
	m.spectrumReconfigureVirtualRate(10 * time.Millisecond)
	if m.spectrum.analyzer != nil || !strings.Contains(m.spectrum.Message, "请先应用") || m.spectrum.Size != "8" {
		t.Fatalf("unexpected state: %+v", m.spectrum)
	}
}

func TestSpectrumVirtualReconfigureRejectsIncompatibleAppliedSettingsAndRecovers(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.FreqHigh = "8", "100", "40"
	m.spectrumApply()
	if s.analyzer == nil {
		t.Fatal(s.Message)
	}
	s.FreqHigh = "0"
	m.spectrumReconfigureVirtualRate(20 * time.Millisecond)
	if s.analyzer != nil || !strings.Contains(s.Message, "奈奎斯特") {
		t.Fatalf("missing warning: %s", s.Message)
	}
	m.spectrumReconfigureVirtualRate(10 * time.Millisecond)
	if s.analyzer == nil || s.activeFreqHigh != 40 || s.FreqHigh != "0" {
		t.Fatalf("failed to recover: %s", s.Message)
	}
	m.spectrumReconfigureVirtualRate(time.Millisecond)
	if s.analyzer != nil || !strings.Contains(s.Message, "处理上限") {
		t.Fatalf("missing workload warning: %s", s.Message)
	}
}
