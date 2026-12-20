package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

// A virtual device emits on its configured grid, and the driver delivers several
// due lines per read. Host read times therefore measure the batching, not the
// sample spacing: treating them as a cadence reported 500 Hz as ~562 Hz with
// invented jitter and interrupted frames. The receive path must stamp the batch
// on the configured grid and must not relock either instrument to the reads.
func TestVirtualFixedGridIgnoresBatchArrivals(t *testing.T) {
	q := &queuedUpdater{}
	m := New(serial.NewMockBackend(serial.PortInfo{Name: serial.VirtualIOTPortName}), q.update)
	m.SelectedPort = serial.VirtualIOTPortName
	m.SelectedRate = "500 Hz (2 ms - 超高速)"
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	deadline := time.Now().Add(2 * time.Second)
	for {
		q.drain()
		if m.State == serial.StateConnected && m.spectrum.interval == 2*time.Millisecond && m.spectrum.analyzer != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("virtual rate not applied: state=%v interval=%v spectrum=%s", m.State, m.spectrum.interval, m.spectrum.Message)
		}
		time.Sleep(time.Millisecond)
	}
	if !m.virtualGridSampling() {
		t.Fatalf("capture not on the virtual grid: interval=%v message=%s", m.spectrum.interval, m.spectrum.Message)
	}

	// The simulator wakes every 5 ms and emits the lines that came due: three at
	// the first wake, two at the next, and so on. Splitting each read's 5 ms span
	// across its lines would stamp 2.5 ms and 1.67 ms steps on a 2 ms grid.
	base := time.Unix(1000, 0)
	due := 0
	for read := 0; read < 120; read++ {
		lines := 2 + read%2 // 3, 2, 3, 2 ...
		payload := make([]byte, 0, 16*lines)
		for line := 0; line < lines; line++ {
			payload = fmt.Appendf(payload, "x:%d\n", due)
			due++
		}
		m.handleRXAt(payload, base.Add(time.Duration(read)*5*time.Millisecond))
	}

	frames := m.selection.Frames()
	if len(frames) != 300 {
		t.Fatalf("captured %d frames, want 300", len(frames))
	}
	for i := 1; i < len(frames); i++ {
		if step := frames[i].Time.Sub(frames[i-1].Time); step != 2*time.Millisecond {
			t.Fatalf("frame %d stamped off the configured grid: step %v", i, step)
		}
	}
	if m.spectrum.interval != 2*time.Millisecond {
		t.Fatalf("spectrum relocked to the batch cadence: %v (%s)", m.spectrum.interval, m.spectrum.Message)
	}
	if strings.Contains(m.spectrum.Message, "锁定") {
		t.Fatalf("spectrum reported a host lock: %s", m.spectrum.Message)
	}
	if samples, gaps := m.arrival.samples(), m.arrival.gaps(); samples != 0 || gaps != 0 {
		t.Fatalf("batch cadence measured as sample cadence: samples=%d gaps=%d", samples, gaps)
	}

	s := &m.spectrum
	if s.interval != 2*time.Millisecond || s.source != spectrumSourceVirtual {
		t.Fatalf("spectrum time base changed: interval=%v source=%q", s.interval, s.source)
	}
	timeBase := m.spectrumTimeBaseText()
	for _, want := range []string{"频谱时间基准：" + spectrumSourceVirtual, "配置间隔 2 ms", "缺口未知"} {
		if !strings.Contains(timeBase, want) {
			t.Fatalf("time base diagnostics missing %q: %s", want, timeBase)
		}
	}
	if len(s.history) == 0 || len(s.last.Amplitudes) == 0 {
		t.Fatalf("no spectrum window was produced: %s", s.Message)
	}
}
