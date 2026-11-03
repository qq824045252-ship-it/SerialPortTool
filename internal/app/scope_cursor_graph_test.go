package app

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestScopeGraphCursorMeasurement(t *testing.T) {
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	scope, _ := NewMultiChannelOscilloscope(5, 2)
	for _, f := range []ScopeFrame{
		{Time: base, Values: []float64{1, 10}},
		{Time: base.Add(time.Second), Values: []float64{2, math.NaN()}},
		{Time: base.Add(time.Second), Values: []float64{3, 30}},
		{Time: base.Add(3 * time.Second), Values: []float64{4, 40}},
	} {
		scope.AddFrame(f)
	}
	m := &Model{Scope: scope, ScopeChannel: "1"}
	for _, tc := range []struct {
		name, channel string
		a, b          time.Time
		want          []string
	}{
		{"snapped", "1", base.Add(400 * time.Millisecond), base.Add(2700 * time.Millisecond), []string{"CH1", "A 样本 12:00:00.000000 · 值 1", "B 样本 12:00:03.000000 · 值 4", "Δt 3s", "ΔY 3"}},
		{"outside", "1", base.Add(-time.Second), base.Add(4 * time.Second), []string{"A 无可用样本时间", "B 无可用样本时间"}},
		{"reverse", "1", base.Add(3 * time.Second), base, []string{"Δt -3s", "ΔY -3"}},
		{"duplicate first", "1", base.Add(time.Second), base.Add(time.Second), []string{"值 2", "Δt 0s", "ΔY 0"}},
		{"tie first", "1", base.Add(500 * time.Millisecond), time.Time{}, []string{"CH1", "A 样本 12:00:00.000000 · 值 1", "B 未放置"}},
		{"missing", "2", base.Add(time.Second), base.Add(3 * time.Second), []string{"CH2", "值缺失", "Δt 2s", "ΔY 不可用"}},
		{"zero", "0", base, base, []string{"通道无效"}},
		{"invalid", "3", base, base, []string{"通道无效"}},
		{"unplaced", "1", time.Time{}, time.Time{}, []string{"点击图表"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.ScopeChannel = tc.channel
			got := m.scopeGraphCursorText(tc.a, tc.b)
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("got %q; want %q", got, want)
				}
			}
		})
	}
	scope.Clear()
	m.ScopeChannel = "1"
	if got := m.scopeGraphCursorText(base, base); !strings.Contains(got, "没有捕获帧") {
		t.Fatal(got)
	}
	scope.AddFrame(ScopeFrame{Values: []float64{1, 2}})
	if got := m.scopeGraphCursorText(base, base); !strings.Contains(got, "无可用样本时间") {
		t.Fatal(got)
	}
}
