package app

import (
	"math"
	"strings"
	"testing"
	"time"
)

func TestScopeCursorRawFrames(t *testing.T) {
	scope, _ := NewMultiChannelOscilloscope(3, 2)
	base := time.Unix(10, 0)
	for _, f := range []ScopeFrame{
		{Time: base, Values: []float64{1, 10}},
		{Time: base.Add(time.Second), Values: []float64{2, math.NaN()}},
		{Time: base.Add(time.Second), Values: []float64{4, 16}},
	} {
		scope.AddFrame(f)
	}
	m := &Model{Scope: scope, ScopePaused: true, ScopeChannel: "2"}
	c := m.scopeCursor()
	for _, tc := range []struct{ a, b, channel, want string }{
		{"0", "2", "2", "Δt = 1s · 通道 2 · A = 10 · B = 16 · Δ值 = 6"},
		{"2", "0", "2", "Δt = -1s · 通道 2 · A = 16 · B = 10 · Δ值 = -6"},
		{"1", "2", "1", "Δt = 0s · 通道 1（时间相同）"},
		{"0", "1", "2", "Δ值不可用（样本缺失）"},
		{"-1", "1", "0", "游标索引须为 0–2"},
		{"0", "3", "0", "游标索引须为 0–2"},
		{"x", "0", "0", "游标索引须为 0–2"},
		{"0", "1", "3", "所选通道无效或不存在"},
		{"0", "1", "0", "所选通道无效或不存在"},
	} {
		c.A, c.B, m.ScopeChannel = tc.a, tc.b, tc.channel
		m.scopeApplyCursor()
		if !strings.Contains(c.Result, tc.want) {
			t.Errorf("A=%s B=%s channel=%s: got %q, want %q", tc.a, tc.b, tc.channel, c.Result, tc.want)
		}
	}
	m.ScopePaused = false
	m.scopeApplyCursor()
	if !strings.Contains(c.Result, "请先暂停") {
		t.Fatal(c.Result)
	}
	m.ScopePaused = true
	scope.Clear()
	m.scopeApplyCursor()
	if c.Result != "没有捕获帧" {
		t.Fatal(c.Result)
	}
}
