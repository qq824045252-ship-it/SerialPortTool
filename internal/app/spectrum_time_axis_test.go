package app

import (
	"testing"
	"time"
)

func TestSpectrumHistoryWindowCentersAndRetention(t *testing.T) {
	m := New(nil, nil)
	s := &m.spectrum
	s.Size, s.Rate, s.Overlap = "4", "4", "50"
	m.spectrumApply()
	base := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	for i := 0; i < 70; i++ {
		frames := make([]selectionCaptureFrame, 4)
		for j := range frames {
			frames[j] = selectionCaptureFrame{Time: base.Add(time.Duration(2*i+j) * 250 * time.Millisecond), Value: float64(j)}
		}
		m.spectrumAnalyze(frames, true)
	}
	if len(s.historyTimes) != 64 || len(s.history) != 64 {
		t.Fatalf("history lengths: %d, %d", len(s.historyTimes), len(s.history))
	}
	want := base.Add(6*500*time.Millisecond + 375*time.Millisecond)
	if !s.historyTimes[0].Equal(want) {
		t.Fatalf("first retained center = %v, want %v", s.historyTimes[0], want)
	}
	gapFrames := make([]selectionCaptureFrame, 4)
	for j := range gapFrames {
		gapFrames[j] = selectionCaptureFrame{Time: base.Add(100*time.Second + time.Duration(j)*250*time.Millisecond), Value: float64(j)}
	}
	m.spectrumAnalyze(gapFrames, true)
	if len(s.history) != 1 || len(s.historyTimes) != 1 || !s.historyTimes[0].Equal(base.Add(100*time.Second+375*time.Millisecond)) {
		t.Fatal("gap did not start a fresh history")
	}
	m.spectrumClear()
	if len(s.historyTimes) != 0 {
		t.Fatal("clear retained timestamps")
	}
}
