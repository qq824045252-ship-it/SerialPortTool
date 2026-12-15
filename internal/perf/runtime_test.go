//go:build perf

package perf

import (
	"bytes"
	"encoding/json"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/servi/SerialPortTool/internal/app"
	"github.com/servi/SerialPortTool/internal/serial"
	"github.com/servi/SerialPortTool/internal/uikit"
	"golang.org/x/sys/windows"
)

// ---------------------------------------------------------------- metrics

// cpuSeconds is the process CPU time (user+kernel, all threads) from
// GetProcessTimes. The Go runtime's /cpu/classes metric reads 0 on this
// Windows build and was not used: a wrong CPU number is worse than none.
func cpuSeconds() float64 {
	h, err := windows.GetCurrentProcess()
	if err != nil {
		return 0
	}
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return 0
	}
	return float64(kernel.Nanoseconds()+user.Nanoseconds()) / 1e9
}

// heapObjects is the live heap (HeapAlloc) in bytes.
func heapObjects() uint64 {
	var s runtime.MemStats
	runtime.ReadMemStats(&s)
	return s.HeapAlloc
}

type heapSampler struct {
	stop     chan struct{}
	done     chan struct{}
	peakHeap atomic.Uint64
	peakGoro atomic.Int64
}

func startHeapSampler(interval time.Duration) *heapSampler {
	s := &heapSampler{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-tick.C:
				for {
					old := s.peakHeap.Load()
					v := heapObjects()
					if v <= old || s.peakHeap.CompareAndSwap(old, v) {
						break
					}
				}
				for {
					old := s.peakGoro.Load()
					v := int64(runtime.NumGoroutine())
					if v <= old || s.peakGoro.CompareAndSwap(old, v) {
						break
					}
				}
			}
		}
	}()
	return s
}

func (s *heapSampler) finish() (peakHeap uint64, peakGoroutines int64) {
	close(s.stop)
	<-s.done
	return s.peakHeap.Load(), s.peakGoro.Load()
}

// emit prints one machine-readable result line.
func emit(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	fmt.Printf("PERFJSON %s\n", b)
}

// ---------------------------------------------------------------- ports

var newline = []byte{'\n'}

// countingPort wraps a Port and counts what the reader took out of it.
type countingPort struct {
	serial.Port
	readBytes atomic.Uint64
	readLines atomic.Uint64
	readCalls atomic.Uint64
}

func (p *countingPort) Read(b []byte) (int, error) {
	n, err := p.Port.Read(b)
	if n > 0 {
		p.readBytes.Add(uint64(n))
		p.readLines.Add(uint64(bytes.Count(b[:n], newline)))
		p.readCalls.Add(1)
	}
	return n, err
}

func (p *countingPort) snapshot() (by, lines, calls uint64) {
	return p.readBytes.Load(), p.readLines.Load(), p.readCalls.Load()
}

// SetInterval/Interval keep the wrapped port's dynamic-rate behaviour visible
// through the wrapper. Embedding serial.Port only promotes the interface
// methods, so without these two the app's rate control would silently skip a
// wrapped VIRTUAL_IOT port.
func (p *countingPort) SetInterval(d time.Duration) {
	if s, ok := p.Port.(serial.IntervalSetter); ok {
		s.SetInterval(d)
	}
}

func (p *countingPort) Interval() time.Duration {
	if s, ok := p.Port.(serial.IntervalSetter); ok {
		return s.Interval()
	}
	return 0
}

// countingBackend serves one VIRTUAL_IOT port and remembers it.
type countingBackend struct {
	mu   sync.Mutex
	last *countingPort
}

func (b *countingBackend) Ports() ([]serial.PortInfo, error) {
	return []serial.PortInfo{serial.VirtualIOTPortInfo()}, nil
}

func (b *countingBackend) Open(s serial.Settings) (serial.Port, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	p := &countingPort{Port: serial.NewVirtualPort(s)}
	b.mu.Lock()
	b.last = p
	b.mu.Unlock()
	return p, nil
}

func (b *countingBackend) port() *countingPort {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.last
}

// streamBackend serves an endless synthetic byte stream as fast as the reader
// asks for it: the software-path ceiling with no generator, timer or hardware.
type streamBackend struct{ block []byte }

func (b streamBackend) Ports() ([]serial.PortInfo, error) { return nil, nil }

func (b streamBackend) Open(serial.Settings) (serial.Port, error) {
	return &streamPort{block: b.block, closed: make(chan struct{})}, nil
}

type streamPort struct {
	block  []byte
	offset int
	closed chan struct{}
	once   sync.Once
}

func (p *streamPort) Settings() serial.Settings {
	return serial.Settings{Port: "SYNTH", BaudRate: 3000000}
}

func (p *streamPort) Read(b []byte) (int, error) {
	select {
	case <-p.closed:
		return 0, serial.ErrClosed
	default:
	}
	n := copy(b, p.block[p.offset:])
	p.offset += n
	if p.offset >= len(p.block) {
		p.offset = 0
	}
	return n, nil
}

func (p *streamPort) Write(b []byte) (int, error) { return len(b), nil }
func (p *streamPort) SetDTR(bool) (bool, error)   { return true, nil }
func (p *streamPort) SetRTS(bool) (bool, error)   { return true, nil }
func (p *streamPort) Close() error {
	p.once.Do(func() { close(p.closed) })
	return nil
}

// echoBackend loops written bytes back to the reader for the latency test.
type echoBackend struct{}

func (echoBackend) Ports() ([]serial.PortInfo, error) { return nil, nil }

func (echoBackend) Open(serial.Settings) (serial.Port, error) {
	return &echoPort{in: make(chan []byte, 64), closed: make(chan struct{})}, nil
}

type echoPort struct {
	in     chan []byte
	closed chan struct{}
	once   sync.Once
}

func (p *echoPort) Settings() serial.Settings {
	return serial.Settings{Port: "ECHO", BaudRate: 3000000}
}

func (p *echoPort) Read(b []byte) (int, error) {
	select {
	case <-p.closed:
		return 0, serial.ErrClosed
	case data := <-p.in:
		return copy(b, data), nil
	}
}

func (p *echoPort) Write(b []byte) (int, error) {
	cp := append([]byte(nil), b...)
	select {
	case p.in <- cp:
		return len(b), nil
	case <-time.After(time.Second):
		return 0, serial.ErrNotOpen
	}
}

func (p *echoPort) SetDTR(bool) (bool, error) { return true, nil }
func (p *echoPort) SetRTS(bool) (bool, error) { return true, nil }
func (p *echoPort) Close() error {
	p.once.Do(func() { close(p.closed) })
	return nil
}

// ---------------------------------------------------------------- helpers

func waitConnected(tb testing.TB, s *serial.Session, d time.Duration) {
	tb.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		st := s.State()
		if st == serial.StateConnected {
			return
		}
		if st == serial.StateError {
			tb.Fatalf("session failed to open: %v", s.LastError())
		}
		time.Sleep(time.Millisecond)
	}
	tb.Fatalf("session did not connect within %v (state %v)", d, s.State())
}

func synthBlock() []byte {
	line := []byte("CH1: 123.456, CH2: 234.567, CH3: 345.678, CH4: 456.789, CH5: 567.890, CH6: 678.901\r\n")
	block := make([]byte, 0, 512*1024)
	for len(block) < 512*1024 {
		block = append(block, line...)
	}
	return block
}

type rateResult struct {
	Scenario       string  `json:"scenario"`
	Hz             int     `json:"requested_hz,omitempty"`
	Seconds        float64 `json:"seconds"`
	Lines          uint64  `json:"lines"`
	LinesPerSecond float64 `json:"lines_per_s"`
	Ratio          float64 `json:"ratio_vs_requested,omitempty"`
	Bytes          uint64  `json:"bytes"`
	BytesPerSecond float64 `json:"bytes_per_s"`
	MeanLineBytes  float64 `json:"mean_line_bytes,omitempty"`
	Reads          uint64  `json:"reads"`
	ReadsPerSecond float64 `json:"reads_per_s"`
	Gaps           uint64  `json:"gaps"`
	CPUSeconds     float64 `json:"cpu_seconds"`
	CPUPercent     float64 `json:"cpu_pct_of_one_core"`
	MicrosPerLine  float64 `json:"cpu_us_per_line"`
	PeakHeapMB     float64 `json:"peak_heap_mb"`
	EndHeapMB      float64 `json:"end_heap_mb"`
	PeakGoroutines int64   `json:"peak_goroutines"`
	State          string  `json:"state"`
	OverflowBytes  uint64  `json:"rx_overflow_bytes"`
	DroppedBytes   uint64  `json:"rx_dropped_bytes"`
}

// measurePort runs a port for warmup, then for d, and reports the delta.
func measurePort(tb testing.TB, label string, hz int, s *serial.Session, p *countingPort, gaps *atomic.Uint64, d, warmup time.Duration) rateResult {
	tb.Helper()
	time.Sleep(warmup)

	by0, ln0, rd0 := p.snapshot()
	gap0 := gaps.Load()
	// 200 ms, not 10 ms: runtime.ReadMemStats stops the world, and at 10 ms it
	// cost about 5% of a core, which would be charged to the scenario's CPU.
	hp := startHeapSampler(200 * time.Millisecond)
	cpu0 := cpuSeconds()
	t0 := time.Now()

	time.Sleep(d)

	elapsed := time.Since(t0)
	cpu := cpuSeconds() - cpu0
	by1, ln1, rd1 := p.snapshot()
	peak, goro := hp.finish()
	stats := s.Stats()

	secs := elapsed.Seconds()
	res := rateResult{
		Scenario:       label,
		Hz:             hz,
		Seconds:        secs,
		Lines:          ln1 - ln0,
		LinesPerSecond: float64(ln1-ln0) / secs,
		Bytes:          by1 - by0,
		BytesPerSecond: float64(by1-by0) / secs,
		Reads:          rd1 - rd0,
		ReadsPerSecond: float64(rd1-rd0) / secs,
		Gaps:           gaps.Load() - gap0,
		CPUSeconds:     cpu,
		CPUPercent:     cpu / secs * 100,
		PeakHeapMB:     float64(peak) / (1 << 20),
		EndHeapMB:      float64(heapObjects()) / (1 << 20),
		PeakGoroutines: goro,
		State:          stats.State.String(),
		OverflowBytes:  stats.OverflowBytes,
		DroppedBytes:   stats.DroppedBytes,
	}
	if res.Lines > 0 {
		res.MeanLineBytes = float64(res.Bytes) / float64(res.Lines)
		res.MicrosPerLine = cpu / float64(res.Lines) * 1e6
	}
	if hz > 0 {
		res.Ratio = res.LinesPerSecond / float64(hz)
	}
	return res
}

// ---------------------------------------------------------------- tests

// TestRuntimeEnvironment records what this run is and whether hardware exists.
func TestRuntimeEnvironment(t *testing.T) {
	ports, err := serial.NewRealBackend().Ports()
	if err != nil {
		t.Fatalf("enumerate: %v", err)
	}
	names := make([]string, 0, len(ports))
	for _, p := range ports {
		names = append(names, p.Name)
	}
	// Host clock granularity bounds every per-sample latency number below.
	res := make([]time.Duration, 0, 500)
	prev := time.Now()
	for i := 0; i < 500; i++ {
		now := time.Now()
		for now.Equal(prev) {
			now = time.Now()
		}
		res = append(res, now.Sub(prev))
		prev = now
	}
	sort.Slice(res, func(i, j int) bool { return res[i] < res[j] })
	emit(map[string]any{
		"scenario":     "environment",
		"go":           runtime.Version(),
		"os":           runtime.GOOS,
		"arch":         runtime.GOARCH,
		"gomaxprocs":   runtime.GOMAXPROCS(0),
		"numcpu":       runtime.NumCPU(),
		"real_ports":   len(ports),
		"port_names":   names,
		"clock_min_us": res[0].Seconds() * 1e6,
		"clock_p50_us": res[len(res)/2].Seconds() * 1e6,
		"clock_max_us": res[len(res)-1].Seconds() * 1e6,
	})
}

// TestRuntimeLoopbackCeiling measures the software path ceiling: reader
// goroutine -> onData -> callback -> ring clear, with no generator, timer or
// hardware in the way.
func TestRuntimeLoopbackCeiling(t *testing.T) {
	block := synthBlock()
	for _, chunk := range []int{serial.DefaultReadChunk, 65536} {
		s := serial.NewSession(streamBackend{block: block}, serial.WithReadChunk(chunk))
		var gotBytes, gotReads atomic.Uint64
		s.OnRXWithGap(func(data []byte, _ bool, _ byte, _ uint64) {
			gotBytes.Add(uint64(len(data)))
			gotReads.Add(1)
			// The app empties the polling ring on every read (receive.go);
			// doing the same keeps the 1 MiB ring from overflowing and lets
			// the counters describe bytes the app would have displayed.
			s.ClearRX()
		})
		if err := s.Open(serial.Settings{Port: "SYNTH", BaudRate: 3000000, DataBits: 8, StopBits: 1}); err != nil {
			t.Fatal(err)
		}
		waitConnected(t, s, 2*time.Second)

		time.Sleep(300 * time.Millisecond)
		b0, r0 := gotBytes.Load(), gotReads.Load()
		cpu0 := cpuSeconds()
		t0 := time.Now()
		time.Sleep(3 * time.Second)
		elapsed := time.Since(t0)
		cpu := cpuSeconds() - cpu0
		b1, r1 := gotBytes.Load(), gotReads.Load()
		stats := s.Stats()
		_ = s.Close()

		secs := elapsed.Seconds()
		mib := float64(b1-b0) / (1 << 20)
		emit(map[string]any{
			"scenario":       "loopback_ceiling",
			"read_chunk":     chunk,
			"seconds":        secs,
			"mib_per_s":      mib / secs,
			"reads_per_s":    float64(r1-r0) / secs,
			"cpu_pct":        cpu / secs * 100,
			"cpu_us_per_mib": cpu / mib * 1e6,
			"rx_bytes":       stats.RXBytes,
			"overflow_bytes": stats.OverflowBytes,
			"note":           "software path only; no UART, driver, baud or cable",
		})
	}
}

// TestRuntimeWriteCeiling measures the send path: Session.Write through the
// write slot, counters and a port that accepts instantly. No driver, no baud.
func TestRuntimeWriteCeiling(t *testing.T) {
	for _, size := range []int{16, 1024} {
		s := serial.NewSession(streamBackend{block: synthBlock()}, serial.WithReadChunk(4096))
		s.OnRXWithGap(func(_ []byte, _ bool, _ byte, _ uint64) { s.ClearRX() })
		if err := s.Open(serial.Settings{Port: "SYNTH", BaudRate: 3000000, DataBits: 8, StopBits: 1}); err != nil {
			t.Fatal(err)
		}
		waitConnected(t, s, 2*time.Second)
		payload := bytes.Repeat([]byte("A"), size)

		for i := 0; i < 100; i++ {
			if _, err := s.Write(payload); err != nil {
				t.Fatal(err)
			}
		}
		cpu0 := cpuSeconds()
		t0 := time.Now()
		var writes int
		for time.Since(t0) < 2*time.Second {
			if _, err := s.Write(payload); err != nil {
				t.Fatal(err)
			}
			writes++
		}
		elapsed := time.Since(t0)
		cpu := cpuSeconds() - cpu0
		_ = s.Close()
		secs := elapsed.Seconds()
		mib := float64(writes*size) / (1 << 20)
		emit(map[string]any{
			"scenario":     "write_ceiling",
			"payload":      size,
			"seconds":      secs,
			"writes":       writes,
			"writes_per_s": float64(writes) / secs,
			"mib_per_s":    mib / secs,
			"cpu_pct":      cpu / secs * 100,
			"note":         "send path only; port accepts instantly, no driver or baud",
		})
	}
}

// TestRuntimeEchoLatency measures write -> driver read -> onData -> callback
// round-trip latency through a loopback port. This is scheduler + plumbing
// latency, not USB/UART latency.
func TestRuntimeEchoLatency(t *testing.T) {
	s := serial.NewSession(echoBackend{}, serial.WithReadChunk(4096))
	recv := make(chan time.Time, 1024)
	s.OnRXWithGap(func(_ []byte, _ bool, _ byte, _ uint64) {
		select {
		case recv <- time.Now():
		default:
		}
	})
	if err := s.Open(serial.Settings{Port: "ECHO", BaudRate: 3000000, DataBits: 8, StopBits: 1}); err != nil {
		t.Fatal(err)
	}
	waitConnected(t, s, 2*time.Second)
	defer s.Close()

	payload := []byte("AT+VERSION\r\n")
	for i := 0; i < 300; i++ {
		if _, err := s.Write(payload); err != nil {
			t.Fatal(err)
		}
		select {
		case <-recv:
		case <-time.After(2 * time.Second):
			t.Fatal("warmup echo lost")
		}
	}

	samples := make([]time.Duration, 0, 3000)
	misses := 0
	for i := 0; i < 3000; i++ {
		t0 := time.Now()
		if _, err := s.Write(payload); err != nil {
			t.Fatal(err)
		}
		select {
		case t1 := <-recv:
			samples = append(samples, t1.Sub(t0))
		case <-time.After(2 * time.Second):
			misses++
		}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	pick := func(q float64) float64 {
		if len(samples) == 0 {
			return 0
		}
		idx := int(q * float64(len(samples)-1))
		return samples[idx].Seconds() * 1e6
	}
	var sum time.Duration
	for _, d := range samples {
		sum += d
	}
	mean := sum.Seconds() * 1e6 / float64(len(samples))

	// A batched ping-pong is not limited by the host clock: the whole loop is
	// timed once and divided, so a sub-millisecond round trip is resolvable.
	const batch = 20000
	tb0 := time.Now()
	for i := 0; i < batch; i++ {
		if _, err := s.Write(payload); err != nil {
			t.Fatal(err)
		}
		select {
		case <-recv:
		case <-time.After(2 * time.Second):
			t.Fatal("batch echo lost")
		}
	}
	batchMean := time.Since(tb0).Seconds() * 1e6 / float64(batch)

	emit(map[string]any{
		"scenario":      "echo_latency",
		"samples":       len(samples),
		"misses":        misses,
		"mean_us":       mean,
		"batch_samples": batch,
		"batch_mean_us": batchMean,
		"p50_us":        pick(0.50),
		"p90_us":        pick(0.90),
		"p95_us":        pick(0.95),
		"p99_us":        pick(0.99),
		"p999_us":       pick(0.999),
		"max_us":        pick(1.0),
		"payload":       string(payload),
		"note":          "in-process loopback; excludes UART/USB/driver latency",
	})
}

// TestRuntimeVirtualSession measures achieved delivery of the bundled
// VIRTUAL_IOT generator through a real Session at four requested rates.
func TestRuntimeVirtualSession(t *testing.T) {
	for _, hz := range []int{10, 50, 500, 1000} {
		hz := hz
		t.Run(fmt.Sprintf("%dHz", hz), func(t *testing.T) {
			be := &countingBackend{}
			s := serial.NewSession(be)
			var gaps atomic.Uint64
			s.OnRXWithGap(func(_ []byte, gap bool, _ byte, _ uint64) {
				if gap {
					gaps.Add(1)
				}
				// Same as the app: the view drains the polling ring per read,
				// so an overflow here means bytes really went missing.
				s.ClearRX()
			})
			if err := s.Open(serial.Settings{Port: serial.VirtualIOTPortName, BaudRate: 3000000, DataBits: 8, StopBits: 1}); err != nil {
				t.Fatal(err)
			}
			waitConnected(t, s, 2*time.Second)
			p := be.port()
			if p == nil {
				t.Fatal("no port")
			}
			if setter, ok := p.Port.(serial.IntervalSetter); ok {
				setter.SetInterval(time.Duration(float64(time.Second) / float64(hz)))
			}
			res := measurePort(t, "virtual_session", hz, s, p, &gaps, 5*time.Second, 700*time.Millisecond)
			_ = s.Close()
			emit(res)
		})
	}
}

// measureApp opens a full app.Model on VIRTUAL_IOT, sets the rate through the
// same entry point the sidebar uses, and measures the whole receive pipeline:
// terminal append, telemetry decode, chart.
func measureApp(tb testing.TB, hz int, d, warmup time.Duration) (rateResult, *app.Model, *countingBackend) {
	tb.Helper()
	be := &countingBackend{}
	m := app.New(be, func(fn func()) { fn() })
	m.SelectedPort = serial.VirtualIOTPortName
	if err := m.Open(); err != nil {
		tb.Fatalf("open: %v", err)
	}
	waitAppConnected(tb, m, 3*time.Second)
	m.SetStreamingRate(fmt.Sprintf("%d Hz (自定义)", hz))
	p := be.port()
	if p == nil {
		tb.Fatal("no virtual port")
	}
	want := time.Duration(float64(time.Second) / float64(hz))
	if got := p.Interval(); got != want {
		tb.Fatalf("streaming rate not applied: interval=%v want %v", got, want)
	}
	var gaps atomic.Uint64
	return measurePort(tb, "app_pipeline", hz, m.Session, p, &gaps, d, warmup), m, be
}

func waitAppConnected(tb testing.TB, m *app.Model, d time.Duration) {
	tb.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if m.CurrentState() == serial.StateConnected {
			return
		}
		time.Sleep(time.Millisecond)
	}
	tb.Fatalf("app did not connect: %v", m.Session.LastError())
}

// TestRuntimeAppPipeline is the integrated measurement: full model, no window.
// The updater is called synchronously, the stricter variant of win.Update.
func TestRuntimeAppPipeline(t *testing.T) {
	for _, hz := range []int{50, 500, 1000} {
		hz := hz
		t.Run(fmt.Sprintf("%dHz", hz), func(t *testing.T) {
			res, m, _ := measureApp(t, hz, 8*time.Second, time.Second)
			_ = m.Close()
			emit(res)
		})
	}
}

// TestRuntimeAppSoak holds 500 Hz for 45 s and records heap over time, to see
// whether retained memory plateaus (capacity-bounded terminal and chart).
func TestRuntimeAppSoak(t *testing.T) {
	be := &countingBackend{}
	m := app.New(be, func(fn func()) { fn() })
	m.SelectedPort = serial.VirtualIOTPortName
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	waitAppConnected(t, m, 3*time.Second)
	m.SetStreamingRate("500 Hz (自定义)")
	p := be.port()

	start := time.Now()
	cpu0 := cpuSeconds()
	const total = 45 * time.Second
	type point struct {
		At     float64 `json:"at_s"`
		HeapMB float64 `json:"heap_mb"`
		Lines  uint64  `json:"lines"`
	}
	points := make([]point, 0, 16)
	by0, ln0, _ := p.snapshot()
	for at := 5 * time.Second; at <= total; at += 5 * time.Second {
		time.Sleep(5 * time.Second)
		_, ln, _ := p.snapshot()
		points = append(points, point{
			At:     time.Since(start).Seconds(),
			HeapMB: float64(heapObjects()) / (1 << 20),
			Lines:  ln - ln0,
		})
	}
	elapsed := time.Since(start)
	cpu := cpuSeconds() - cpu0
	by1, ln1, _ := p.snapshot()
	emit(map[string]any{
		"scenario":    "app_soak",
		"hz":          500,
		"seconds":     elapsed.Seconds(),
		"lines":       ln1 - ln0,
		"lines_per_s": float64(ln1-ln0) / elapsed.Seconds(),
		"bytes":       by1 - by0,
		"mean_line":   float64(by1-by0) / float64(ln1-ln0),
		"cpu_pct":     cpu / elapsed.Seconds() * 100,
		"heap_points": points,
		"goroutines":  runtime.NumGoroutine(),
		"note":        "no window, synchronous updater; UI frame build excluded",
	})
}

// TestRuntimeViewFrame measures the integrated app view build (terminal tab
// and 20-channel chart tab) with ui.NewTester: CPU frame processing only, no
// D3D11/GPU submission.
func TestRuntimeViewFrame(t *testing.T) {
	res, m, _ := measureApp(t, 500, 4*time.Second, 500*time.Millisecond)
	emit(map[string]any{"scenario": "view_warmup", "lines": res.Lines})
	defer m.Close()

	// A fresh tester per tab measures the tab as it is first opened in a
	// window. Entering it after another tab is TestRuntimeViewTabSwitch.
	for _, tab := range []int{0, 1} {
		m.Tab = tab
		tt := ui.NewTester(m.View, 1120, 760)
		for i := 0; i < 10; i++ { // warm
			tt.Frame()
		}
		const frames = 60
		durs := make([]time.Duration, 0, frames)
		for i := 0; i < frames; i++ {
			t0 := time.Now()
			tt.Frame()
			durs = append(durs, time.Since(t0))
		}
		sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
		var sum time.Duration
		for _, d := range durs {
			sum += d
		}
		emit(map[string]any{
			"scenario": "view_frame_cpu_first_open",
			"tab":      tab,
			"frames":   frames,
			"mean_ms":  float64(sum.Microseconds()) / float64(frames) / 1000,
			"p50_ms":   float64(durs[len(durs)/2].Microseconds()) / 1000,
			"p95_ms":   float64(durs[int(0.95*float64(len(durs)-1))].Microseconds()) / 1000,
			"max_ms":   float64(durs[len(durs)-1].Microseconds()) / 1000,
			"note":     "ui.Tester CPU frame build at 1120x760; no GPU submission",
		})
	}
}

// TestRuntimeViewTabSwitch measures the same window after a tab switch:
// terminal first, then the chart, in one tester. The numbers are reported as
// observed; the cause (retained tester state versus a real viewport/layout
// issue) is not established by this harness.
func TestRuntimeViewTabSwitch(t *testing.T) {
	_, m, _ := measureApp(t, 500, 4*time.Second, 500*time.Millisecond)
	defer m.Close()
	tt := ui.NewTester(m.View, 1120, 760)
	measure := func(tab int) (mean, p50 float64) {
		m.Tab = tab
		for i := 0; i < 10; i++ {
			tt.Frame()
		}
		const frames = 30
		durs := make([]time.Duration, 0, frames)
		for i := 0; i < frames; i++ {
			t0 := time.Now()
			tt.Frame()
			durs = append(durs, time.Since(t0))
		}
		sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
		var sum time.Duration
		for _, d := range durs {
			sum += d
		}
		return float64(sum.Microseconds()) / float64(frames) / 1000, float64(durs[len(durs)/2].Microseconds()) / 1000
	}
	heap0 := heapObjects()
	t0Mean, t0P50 := measure(0)
	heap1 := heapObjects()
	t1Mean, t1P50 := measure(1)
	heap2 := heapObjects()
	emit(map[string]any{
		"scenario":           "view_frame_after_tab_switch",
		"terminal_mean_ms":   t0Mean,
		"terminal_p50_ms":    t0P50,
		"chart_mean_ms":      t1Mean,
		"chart_p50_ms":       t1P50,
		"heap_after_tab0_mb": float64(heap1) / (1 << 20),
		"heap_after_tab1_mb": float64(heap2) / (1 << 20),
		"heap_before_mb":     float64(heap0) / (1 << 20),
		"note":               "single tester, tab 0 then tab 1; fresh-tester cost is in view_frame_cpu_first_open",
	})
}

// TestRuntimeChartAttribution separates the chart component's own frame cost
// from the app chrome around it, at the default window size.
func TestRuntimeChartAttribution(t *testing.T) {
	ch := uikit.NewChart(20, 2000)
	vals := make([]float64, 20)
	for i := 0; i < 2000; i++ {
		for k := range vals {
			vals[k] = float64(k) + float64((i*7+k*13)%50)/10
		}
		ch.Push(vals...)
	}
	tt := ui.NewTester(func(c *ui.Context) { ch.View(c) }, 1120, 760)
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	const frames = 30
	durs := make([]time.Duration, 0, frames)
	for i := 0; i < frames; i++ {
		t0 := time.Now()
		tt.Frame()
		durs = append(durs, time.Since(t0))
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
	var sum time.Duration
	for _, d := range durs {
		sum += d
	}
	emit(map[string]any{
		"scenario": "chart_component_frame",
		"channels": 20,
		"points":   2000,
		"window":   "1120x760",
		"mean_ms":  float64(sum.Microseconds()) / float64(frames) / 1000,
		"p50_ms":   float64(durs[len(durs)/2].Microseconds()) / 1000,
		"max_ms":   float64(durs[len(durs)-1].Microseconds()) / 1000,
		"note":     "ui.Tester CPU frame build; no GPU submission",
	})
}

// ---------------------------------------------------------------- replay port

// replayBackend serves VIRTUAL_IOT-formatted lines from a precomputed buffer
// on a ticker. The app sees the same port name and the same bytes; only the
// generator's own CPU (20 fmt.Sprintf per line) is removed, so the result is
// the host cost a real device's bytes would pay.
type replayBackend struct {
	lines [][]byte
	last  *countingPort
}

func (b *replayBackend) Ports() ([]serial.PortInfo, error) {
	return []serial.PortInfo{serial.VirtualIOTPortInfo()}, nil
}

func (b *replayBackend) Open(s serial.Settings) (serial.Port, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	p := &countingPort{Port: newReplayPort(s, b.lines)}
	b.last = p
	return p, nil
}

type replayPort struct {
	settings serial.Settings
	lines    [][]byte
	stream   chan []byte
	closed   chan struct{}
	once     sync.Once
	mu       sync.Mutex
	interval time.Duration
}

func newReplayPort(s serial.Settings, lines [][]byte) *replayPort {
	interval := serial.BaudToVirtualInterval(s.BaudRate)
	p := &replayPort{
		settings: s,
		lines:    lines,
		stream:   make(chan []byte, 1024),
		closed:   make(chan struct{}),
		interval: interval,
	}
	go p.run()
	return p
}

func (p *replayPort) run() {
	cur := p.Interval()
	t := time.NewTicker(cur)
	defer t.Stop()
	i := 0
	for {
		select {
		case <-p.closed:
			return
		case <-t.C:
			if d := p.Interval(); d != cur {
				cur = d
				t.Reset(d)
			}
			select {
			case p.stream <- p.lines[i%len(p.lines)]:
				i++
			default:
			}
		}
	}
}

func (p *replayPort) Settings() serial.Settings { return p.settings }

func (p *replayPort) Read(b []byte) (int, error) {
	select {
	case <-p.closed:
		return 0, serial.ErrClosed
	case data := <-p.stream:
		return copy(b, data), nil
	case <-time.After(p.settings.Timeout()):
		return 0, nil
	}
}

func (p *replayPort) Write(b []byte) (int, error) { return len(b), nil }
func (p *replayPort) SetDTR(bool) (bool, error)   { return true, nil }
func (p *replayPort) SetRTS(bool) (bool, error)   { return true, nil }
func (p *replayPort) Close() error {
	p.once.Do(func() { close(p.closed) })
	return nil
}

func (p *replayPort) SetInterval(d time.Duration) {
	p.mu.Lock()
	p.interval = d
	p.mu.Unlock()
}

func (p *replayPort) Interval() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.interval
}

// TestRuntimeAppReplay measures the app pipeline with generated-at-startup
// bytes, so the simulator's own CPU is not charged to the app.
func TestRuntimeAppReplay(t *testing.T) {
	lines := make([][]byte, 64)
	for i := range lines {
		lines[i] = []byte(serial.GenerateVirtualSensorPayload(int64(i)))
	}
	for _, hz := range []int{50, 500, 1000} {
		hz := hz
		t.Run(fmt.Sprintf("%dHz", hz), func(t *testing.T) {
			be := &replayBackend{lines: lines}
			m := app.New(be, func(fn func()) { fn() })
			m.SelectedPort = serial.VirtualIOTPortName
			if err := m.Open(); err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			waitAppConnected(t, m, 3*time.Second)
			m.SetStreamingRate(fmt.Sprintf("%d Hz (自定义)", hz))
			p := be.last
			if p == nil {
				t.Fatal("no port")
			}
			var gaps atomic.Uint64
			res := measurePort(t, "app_replay", hz, m.Session, p, &gaps, 8*time.Second, time.Second)
			emit(res)
		})
	}
}
