package uikit

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestScopeTimeWindowAndFrames(t *testing.T) {
	s := NewScope(2, 10*time.Second, 4)
	base := time.Unix(1700000000, 0)
	values := []float64{1, 2}
	if !s.PushFrame(ScopeFrame{base, values}) {
		t.Fatal("first frame rejected")
	}
	values[0] = 99
	s.PushFrame(ScopeFrame{base.Add(3 * time.Second), []float64{3}})
	s.PushFrame(ScopeFrame{base.Add(3 * time.Second), []float64{4, 5}})
	if s.PushFrame(ScopeFrame{base.Add(2 * time.Second), nil}) {
		t.Fatal("accepted out-of-order frame")
	}
	n := s.layout()
	if n != 3 || s.xs[0] != .7 || s.xs[1] != 1 || s.xs[2] != 1 || s.ys[0][0] != 1 || !math.IsNaN(float64(s.ys[1][1])) {
		t.Fatalf("unexpected layout: n=%d x=%v y=%v", n, s.xs[:n], s.ys)
	}
	s.PushFrame(ScopeFrame{base.Add(14 * time.Second), []float64{6, math.Inf(1)}})
	if n = s.layout(); n != 1 || s.xs[0] != 1 || !math.IsNaN(float64(s.ys[1][0])) {
		t.Fatalf("window eviction: n=%d", n)
	}
	s.Clear()
	if !s.PushFrame(ScopeFrame{base, nil}) {
		t.Fatal("clear did not reset time ordering")
	}
}

func TestScopeCapacityAndLegend(t *testing.T) {
	s := NewScope(2, time.Minute, 2)
	base := time.Unix(1700000000, 0)
	for i := range 3 {
		s.PushFrame(ScopeFrame{base.Add(time.Duration(i) * time.Second), []float64{float64(i), 100}})
	}
	if n := s.layout(); n != 2 || s.ys[0][0] != 1 {
		t.Fatalf("ring did not retain newest frames: %d", n)
	}
	tt := ui.NewTester(func(ctx *ui.Context) { s.View(ctx) }, 800, 500)
	tt.Frame()
	if !tt.HasText("Oscilloscope plot") || !tt.HasText("CH2") {
		t.Fatalf("missing plot or legend: %v", tt.Texts())
	}
	if err := tt.Click("CH2"); err != nil {
		t.Fatal(err)
	}
	if s.Visible(1) || !tt.HasText("CH2") {
		t.Fatal("hidden channel must remain in legend")
	}
	s.layout()
	if s.hi != 2 {
		t.Fatalf("hidden channel affects scale: %v", s.hi)
	}
	if err := tt.Click("CH2"); err != nil || !s.Visible(1) {
		t.Fatal("could not restore channel", err)
	}
}

func TestScopeGapSurvivesDownsampling(t *testing.T) {
	s := NewScope(1, time.Second, 100)
	base := time.Unix(1700000000, 0)
	for i := range 100 {
		v := float64(i)
		if i == 50 {
			v = math.NaN()
		}
		s.PushFrame(ScopeFrame{base.Add(time.Duration(i) * time.Millisecond), []float64{v}})
	}
	n := s.layout()
	for _, cols := range []int{1, 10, 800} {
		var runs int
		s.segments(0, n, cols, func(xs, ys []float32) {
			runs++
			for _, v := range ys {
				if math.IsNaN(float64(v)) || (runs == 1 && v >= 50) || (runs == 2 && v <= 50) {
					t.Fatalf("cols=%d run=%d crosses gap: %v", cols, runs, ys)
				}
			}
		})
		if runs != 2 {
			t.Fatalf("cols=%d: got %d segments, want 2", cols, runs)
		}
	}
}

func TestScopeSinglePointsAndFiniteScale(t *testing.T) {
	base := time.Unix(1700000000, 0)
	for _, value := range []float64{0, 42, -1e30, math.MaxFloat32} {
		s := NewScope(1, time.Second, 4)
		for i, v := range []float64{value, math.NaN(), value} {
			s.PushFrame(ScopeFrame{base.Add(time.Duration(i) * time.Millisecond), []float64{v}})
		}
		n := s.layout()
		y := s.yScale()
		if y.Hi <= y.Lo || math.IsNaN(float64(y.At(value))) || math.IsInf(float64(y.At(value)), 0) {
			t.Fatalf("value %g: invalid scale %+v", value, y)
		}
		for _, tick := range y.Ticks(yTicks) {
			if math.IsNaN(float64(tick.At)) || math.IsInf(float64(tick.At), 0) {
				t.Fatalf("value %g: invalid tick %+v", value, tick)
			}
		}
		runs := 0
		s.segments(0, n, 100, func(xs, ys []float32) {
			runs++
			if len(xs) != 1 || len(ys) != 1 || float64(ys[0]) != float64(float32(value)) {
				t.Fatalf("value %g: invalid singleton %v %v", value, xs, ys)
			}
		})
		if runs != 2 {
			t.Fatalf("value %g: got %d singleton runs", value, runs)
		}
		tt := ui.NewTester(func(ctx *ui.Context) { s.View(ctx) }, 800, 500)
		tt.Frame()
	}
}

func TestScopeSetWindow(t *testing.T) {
	s := NewScope(1, 10*time.Second, 10)
	base := time.Unix(1700000000, 0)
	for i := 0; i < 3; i++ {
		s.PushFrame(ScopeFrame{base.Add(time.Duration(i) * time.Second), []float64{float64(i)}})
	}
	if s.SetWindow(0) || s.SetWindow(-time.Second) || s.Window() != 10*time.Second {
		t.Fatal("invalid window changed the duration")
	}
	if !s.SetWindow(time.Second) || s.Window() != time.Second || s.layout() != 2 {
		t.Fatal("shorter window did not filter frames")
	}
	if !s.SetWindow(10*time.Second) || s.layout() != 3 {
		t.Fatal("expanding window did not restore retained frames")
	}
}

func TestScopeCursorClicks(t *testing.T) {
	s := NewScope(1, 10*time.Second, 10)
	base := time.Date(2024, 1, 1, 0, 0, 10, 0, time.UTC)
	tt := ui.NewTester(func(ctx *ui.Context) { s.View(ctx) }, 800, 500)
	tt.Frame()
	r, ok := tt.Find("Oscilloscope plot")
	if !ok {
		t.Fatal("plot not found")
	}
	tt.ClickAt(r.X+r.W/4, r.Y+r.H/2)
	if a, b := s.CursorTimes(); !a.IsZero() || !b.IsZero() {
		t.Fatal("empty plot accepted cursor")
	}
	s.PushFrame(ScopeFrame{base, []float64{1}})
	tt.Frame()
	tt.ClickAt(r.X+r.W/4, r.Y+r.H/2)
	if a, b := s.CursorTimes(); a.IsZero() || !b.IsZero() || !s.cursorSet[0] || s.cursorSet[1] {
		t.Fatal("first click should set only cursor A")
	}
	tt.ClickAt(r.X+3*r.W/4, r.Y+r.H/2)
	a, b := s.CursorTimes()
	if d := a.Sub(base.Add(-7500 * time.Millisecond)); d < -100*time.Millisecond || d > 100*time.Millisecond {
		t.Fatalf("A: %v", a)
	}
	if d := b.Sub(base.Add(-2500 * time.Millisecond)); d < -100*time.Millisecond || d > 100*time.Millisecond {
		t.Fatalf("B: %v", b)
	}
	if tt.HasText("A: "+a.Format(time.RFC3339Nano)) || tt.HasText("B: "+b.Format(time.RFC3339Nano)) {
		t.Fatalf("unexpected raw cursor labels: %v", tt.Texts())
	}
	positions := s.cursors
	s.PushFrame(ScopeFrame{base.Add(time.Second), nil})
	if x, y := s.CursorTimes(); !x.Equal(a.Add(time.Second)) || !y.Equal(b.Add(time.Second)) || s.cursors != positions {
		t.Fatal("new frame did not preserve cursor positions and advance times")
	}
	s.SetWindow(time.Second)
	end := base.Add(time.Second)
	if x, y := s.CursorTimes(); !x.Equal(end.Add(-time.Second).Add(time.Duration(positions[0]*float64(time.Second)))) || !y.Equal(end.Add(-time.Second).Add(time.Duration(positions[1]*float64(time.Second)))) || s.cursors != positions {
		t.Fatal("window change did not preserve cursor positions and update times")
	}
	s.Clear()
	if x, y := s.CursorTimes(); !x.IsZero() || !y.IsZero() || s.cursorSet[0] || s.cursorSet[1] {
		t.Fatal("clear retained cursors")
	}
}
