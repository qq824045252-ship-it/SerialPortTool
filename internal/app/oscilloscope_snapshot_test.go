package app

import (
	"testing"
	"time"
)

func TestScopeSnapshotIsolationAcrossWrappedFrames(t *testing.T) {
	o, err := NewMultiChannelOscilloscope(2, 2)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Unix(10, 0)
	for i := 0; i < 3; i++ {
		o.AddFrame(ScopeFrame{Time: base.Add(time.Duration(i) * time.Second), Values: []float64{float64(i), float64(i + 10)}})
	}
	frames := o.Frames()
	if len(frames) != 2 || !frames[0].Time.Equal(base.Add(time.Second)) || frames[0].Values[0] != 1 || frames[1].Values[0] != 2 {
		t.Fatalf("wrapped snapshot: %+v", frames)
	}
	frames[0].Values[0] = 99
	frames[0].Values = append(frames[0].Values, 77)
	if frames[1].Values[0] != 2 {
		t.Fatal("appending to one frame modified another frame")
	}
	again := o.Frames()
	if again[0].Values[0] != 1 || again[1].Values[0] != 2 {
		t.Fatal("snapshot modified capture")
	}
	o.AddFrame(ScopeFrame{Values: []float64{3, 13}})
	if frames[1].Values[0] != 2 {
		t.Fatal("capture modified retained snapshot")
	}
}
