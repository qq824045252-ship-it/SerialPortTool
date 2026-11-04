package uikit

import (
	"testing"
	"time"
)

func TestScopeThirtySecondWindowRetainsSamples(t *testing.T) {
	const capacity = 15001
	s := NewScope(1, 30*time.Second, capacity)
	origin := time.Unix(1, 0)
	for i := 0; i <= 16000; i++ {
		if !s.PushFrame(ScopeFrame{Time: origin.Add(time.Duration(i) * 2 * time.Millisecond), Values: []float64{float64(i)}}) {
			t.Fatal("frame rejected")
		}
	}
	if n := s.layout(); n != capacity || s.xs[0] != 0 || s.xs[n-1] != 1 {
		t.Fatalf("layout: count %d, first %v, last %v", n, s.xs[0], s.xs[n-1])
	}
	if !s.SetWindow(10 * time.Second) {
		t.Fatal("window rejected")
	}
	if n := s.layout(); n != 5001 {
		t.Fatalf("10-second layout count = %d", n)
	}
}
