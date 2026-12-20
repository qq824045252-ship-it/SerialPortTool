package app

import (
	"strings"
	"testing"
	"time"
)

func TestSpectrumLiveWorkLimit(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Overlap = "8", "500", "50"
	m.spectrumApply()
	if s.analyzer == nil {
		t.Fatalf("limit should be accepted: %s", s.Message)
	}
	previous := s.analyzer
	s.Rate = "501"
	m.spectrumApply()
	if s.analyzer != previous || !strings.Contains(s.Message, "每秒 125 窗") {
		t.Fatalf("over limit should preserve settings and explain rejection: %s", s.Message)
	}
}

func TestSpectrumSelectionRejectsExcessiveWindows(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Overlap = "8", "16", "87.5"
	m.spectrumApply()
	for i := 0; i < 136; i++ {
		m.receiveTelemetryPacket(TelemetryPacket{Names: []string{"x"}, Values: []float64{float64(i)}}, time.Now())
	}
	m.SpectrumTogglePause()
	s.Start, s.End = "0", "135"
	m.spectrumSelection()
	if !strings.Contains(s.Message, "最多支持 128 窗") {
		t.Fatalf("selection should be rejected: %s", s.Message)
	}
}
