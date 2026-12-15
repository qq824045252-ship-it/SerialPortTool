package serial

import (
	"bytes"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"
)

func virtualTemperature(t *testing.T, elapsed time.Duration) float64 {
	t.Helper()
	field := strings.SplitN(virtualSensorPayloadAt(elapsed), ",", 2)[0]
	value, err := strconv.ParseFloat(strings.TrimPrefix(field, "温度:"), 64)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestVirtualWaveFrequencyAcrossSampleRates(t *testing.T) {
	// Estimate the dominant frequency from the serialized, rounded samples.
	// The weaker 3.7 rad/s component is deliberately retained in the input.
	want := 0.8 / (2 * math.Pi)
	for _, interval := range []time.Duration{100 * time.Millisecond, 20 * time.Millisecond, 5 * time.Millisecond} {
		t.Run(interval.String(), func(t *testing.T) {
			const duration = 60 * time.Second
			var samples []float64
			for elapsed := time.Duration(0); elapsed < duration; elapsed += interval {
				samples = append(samples, virtualTemperature(t, elapsed)-channelBases[0])
			}
			bestFrequency, bestPower := 0.0, -1.0
			for step := 200; step <= 320; step++ {
				frequency := float64(step) / 2000
				var re, im float64
				for i, sample := range samples {
					phase := 2 * math.Pi * frequency * (time.Duration(i) * interval).Seconds()
					re += sample * math.Cos(phase)
					im += sample * math.Sin(phase)
				}
				if power := re*re + im*im; power > bestPower {
					bestFrequency, bestPower = frequency, power
				}
			}
			if math.Abs(bestFrequency-want) > 0.002 {
				t.Fatalf("dominant frequency = %.4f Hz, want near %.4f Hz", bestFrequency, want)
			}
		})
	}
}

func TestVirtualWavePhasesMatchDirectSine(t *testing.T) {
	// The generator derives each channel's two phases by angle addition from one
	// sine/cosine pair per component instead of evaluating two sines per channel.
	// Compare the emitted, two-decimal values with the direct definition: the
	// difference is below 1e-10, far inside the rounding step, so anything larger
	// means the rotation or the phase constants are wrong.
	const tolerance = 0.0051
	for ms := int64(0); ms < 10000; ms += 3 {
		elapsed := time.Duration(ms) * time.Millisecond
		fields := strings.Split(virtualSensorPayloadAt(elapsed), ",")
		if len(fields) != len(channelNames) {
			t.Fatalf("payload at %v has %d fields, want %d", elapsed, len(fields), len(channelNames))
		}
		tsec := elapsed.Seconds()
		for i, field := range fields {
			name, text, ok := strings.Cut(field, ":")
			if !ok || name != channelNames[i] {
				t.Fatalf("field %d at %v = %q, want name %q", i, elapsed, field, channelNames[i])
			}
			got, err := strconv.ParseFloat(strings.TrimRight(text, "\r\n"), 64)
			if err != nil {
				t.Fatalf("field %d at %v: %v", i, elapsed, err)
			}
			base := channelBases[i]
			want := base + math.Sin(tsec*0.8+float64(i)*0.5)*(base*0.1) +
				(math.Sin(tsec*3.7+float64(i)*1.3)*0.5)*(base*0.03)
			if want < 0 {
				want = 0
			}
			if delta := math.Abs(got - want); delta > tolerance {
				t.Fatalf("channel %d at %v = %v, want %v (delta %v)", i, elapsed, got, want, delta)
			}
		}
	}
}

func TestAppendFixed2MatchesStrconv(t *testing.T) {
	// The fast formatter is only allowed to shortcut the cases strconv would
	// print identically. Check two-decimal values, the halfway points between
	// them and both neighbours, the generator's own values, and the inputs that
	// must take the strconv fallback.
	var got, want [32]byte
	check := func(val float64) {
		t.Helper()
		g := appendFixed2(got[:0], val)
		w := strconv.AppendFloat(want[:0], val, 'f', 2, 64)
		if string(g) != string(w) {
			t.Fatalf("appendFixed2(%v) = %q, want %q", val, g, w)
		}
	}
	for n := 0; n <= 20000; n++ {
		base := float64(n) / 100
		mid := float64(2*n+1) / 200
		check(base)
		check(math.Nextafter(base, math.Inf(1)))
		check(math.Nextafter(base, math.Inf(-1)))
		check(mid)
		check(math.Nextafter(mid, math.Inf(1)))
		check(math.Nextafter(mid, math.Inf(-1)))
	}
	for ms := int64(0); ms < 60000; ms += 7 {
		tsec := (time.Duration(ms) * time.Millisecond).Seconds()
		for i, base := range channelBases {
			val := base + math.Sin(tsec*0.8+float64(i)*0.5)*(base*0.1) +
				(math.Sin(tsec*3.7+float64(i)*1.3)*0.5)*(base*0.03)
			if val < 0 {
				val = 0
			}
			check(val)
		}
	}
	check(math.NaN())
	check(math.Inf(1))
	check(-1.5)
	check(1e12)
}

func TestVirtualWaveTimeContinuity(t *testing.T) {
	// Skipped samples and a cadence change cannot change the value at a given time.
	at := 13*time.Second + 250*time.Millisecond
	want := virtualSensorPayloadAt(at)
	for elapsed := time.Duration(0); elapsed < at; elapsed += 100 * time.Millisecond {
		_ = virtualSensorPayloadAt(elapsed)
	}
	for elapsed := 12 * time.Second; elapsed < at; elapsed += 5 * time.Millisecond {
		_ = virtualSensorPayloadAt(elapsed)
	}
	if got := virtualSensorPayloadAt(at); got != want {
		t.Fatalf("waveform depends on sampling history: %q != %q", got, want)
	}
	if delta := math.Abs(virtualTemperature(t, at+time.Millisecond) - virtualTemperature(t, at)); delta > 0.02 {
		t.Fatalf("unexpected discontinuity over 1 ms: %v", delta)
	}
	for _, tick := range []int64{0, 1, 17, 100} {
		if GenerateVirtualSensorPayload(tick) != virtualSensorPayloadAt(time.Duration(tick)*100*time.Millisecond) {
			t.Fatalf("legacy tick %d differs from default cadence", tick)
		}
	}
}

func TestAppBackendEnumeratesVirtualPort(t *testing.T) {
	mb := NewMockBackend()
	ab := NewAppBackend(mb)

	ports, err := ab.Ports()
	if err != nil {
		t.Fatalf("Ports() unexpected error: %v", err)
	}
	if len(ports) == 0 {
		t.Fatal("Ports() expected at least VIRTUAL_IOT")
	}
	if ports[0].Name != VirtualIOTPortName {
		t.Errorf("expected first port to be %q, got %q", VirtualIOTPortName, ports[0].Name)
	}
}

func TestVirtualPortProducesTelemetryStream(t *testing.T) {
	s := Settings{
		Port:     VirtualIOTPortName,
		BaudRate: 115200,
		DataBits: 8,
		StopBits: 1,
	}
	vp := NewVirtualPort(s)
	defer vp.Close()

	buf := make([]byte, 1024)
	// Read should receive generated sensor data
	n, err := vp.Read(buf)
	if err != nil {
		t.Fatalf("Read() failed: %v", err)
	}
	if n == 0 {
		t.Fatal("Read() got 0 bytes")
	}
	text := string(buf[:n])
	if !strings.Contains(text, "温度:") {
		t.Errorf("expected payload to contain '温度:', got: %s", text)
	}
	if !strings.Contains(text, "应变:") {
		t.Errorf("expected payload to contain '应变:', got: %s", text)
	}
}

func TestVirtualPortHandlesCommands(t *testing.T) {
	s := Settings{
		Port:     "VIRTUAL_DEVICE",
		BaudRate: 115200,
		DataBits: 8,
		StopBits: 1,
	}
	vp := NewVirtualPort(s)
	defer vp.Close()

	n, err := vp.Write([]byte("AT\r\n"))
	if err != nil || n == 0 {
		t.Fatalf("Write() failed: n=%d, err=%v", n, err)
	}

	buf := make([]byte, 64)
	rn, rerr := vp.Read(buf)
	if rerr != nil {
		t.Fatalf("Read() reply failed: %v", rerr)
	}
	reply := string(buf[:rn])
	if reply != "OK\r\n" {
		t.Errorf("expected 'OK\\r\\n', got %q", reply)
	}
}

func TestVirtualPortReadTimeoutReusesTheWaitTimer(t *testing.T) {
	// Read waits on a single reused timer rather than allocating a timer and a
	// channel per wait. Every wait must still last its own full bound: a stale
	// firing left over from the previous timeout would return early.
	const bound = 5 * time.Millisecond
	vp := NewVirtualPort(Settings{
		Port:        "VIRTUAL_DEVICE", // no generator: only the timeout can complete a read
		BaudRate:    115200,
		DataBits:    8,
		StopBits:    1,
		ReadTimeout: bound,
	})
	defer vp.Close()

	buf := make([]byte, 64)
	for i := 0; i < 3; i++ {
		start := time.Now()
		n, err := vp.Read(buf)
		elapsed := time.Since(start)
		if err != nil || n != 0 {
			t.Fatalf("read %d: n=%d err=%v, want a quiet timeout", i, n, err)
		}
		if elapsed < bound {
			t.Fatalf("read %d returned after %v, want at least %v", i, elapsed, bound)
		}
	}
}

func TestVirtualPortReadKeepsTheTailOfABatch(t *testing.T) {
	// A batch holds several lines, and a caller's buffer may hold less than one.
	// Every byte must still come out, in order: dropping the tail would tear a
	// line in half and lose received text.
	data := []byte("first\r\nsecond\r\n")
	vp := &VirtualPort{}
	buf := make([]byte, 8)

	got := append([]byte(nil), buf[:vp.consume(buf, data)]...)
	for len(vp.partial) > 0 {
		got = append(got, buf[:vp.consume(buf, vp.partial)]...)
	}
	if string(got) != string(data) {
		t.Fatalf("read %q through an 8-byte buffer, want %q", got, data)
	}

	// A buffer that fits the whole batch consumes it in one call and leaves
	// nothing behind for the next read.
	vp = &VirtualPort{}
	big := make([]byte, 64)
	if n := vp.consume(big, data); n != len(data) || len(vp.partial) != 0 {
		t.Fatalf("a large buffer: n=%d partial=%d, want %d and 0", n, len(vp.partial), len(data))
	}
}

func TestVirtualPortBatchesLinesAtTheRequestedRate(t *testing.T) {
	// Batching changes when bytes are delivered, not how many are produced: a
	// wake hands over several lines, and the number of lines per second still
	// follows SetInterval rather than the wake period.
	vp := NewVirtualPort(Settings{
		Port:        VirtualIOTPortName,
		BaudRate:    3000000,
		DataBits:    8,
		StopBits:    1,
		ReadTimeout: time.Second,
	})
	defer vp.Close()
	vp.SetInterval(2 * time.Millisecond) // 500 Hz: several samples per 5 ms wake

	buf := make([]byte, 64*1024)
	n, err := vp.Read(buf)
	if err != nil {
		t.Fatalf("Read() failed: %v", err)
	}
	if lines := bytes.Count(buf[:n], []byte("\n")); lines < 2 {
		t.Fatalf("the first delivery held %d lines, want the %v batch", lines, virtualBatchTick)
	}

	start := time.Now()
	lines := 0
	for time.Since(start) < 250*time.Millisecond {
		n, err := vp.Read(buf)
		if err != nil {
			t.Fatalf("Read() failed: %v", err)
		}
		lines += bytes.Count(buf[:n], []byte("\n"))
	}
	if hz := float64(lines) / time.Since(start).Seconds(); hz < 350 || hz > 650 {
		t.Errorf("delivered %.0f lines/s at a 2 ms interval, want about 500", hz)
	}
}

func TestVirtualBatchesKeepEverySampleAtItsDueTime(t *testing.T) {
	// A batch is several samples delivered together, not several samples merged
	// into one. With a non-5 ms interval every line must still be the waveform
	// evaluated at k*interval, in order and without a gap: the batch only
	// changes when bytes are handed over, not which samples exist.
	const interval = 3 * time.Millisecond
	vp := NewVirtualPort(Settings{
		Port:        VirtualIOTPortName,
		BaudRate:    2000000, // BaudToVirtualInterval gives the 3 ms interval directly
		DataBits:    8,
		StopBits:    1,
		ReadTimeout: time.Second,
	})
	defer vp.Close()

	buf := make([]byte, 64*1024)
	var got []string
	for deadline := time.Now().Add(150 * time.Millisecond); time.Now().Before(deadline); {
		n, err := vp.Read(buf)
		if err != nil {
			t.Fatalf("Read() failed: %v", err)
		}
		for _, line := range bytes.Split(buf[:n], []byte{'\n'}) {
			line = bytes.TrimSuffix(line, []byte{'\r'})
			if len(line) > 0 {
				got = append(got, string(line))
			}
		}
	}
	if len(got) < 20 {
		t.Fatalf("received %d lines in 150 ms at %v, want about 50", len(got), interval)
	}
	for i, line := range got {
		want := strings.TrimSuffix(virtualSensorPayloadAt(time.Duration(i)*interval), "\r\n")
		if line != want {
			t.Fatalf("line %d is not the waveform at %v:\n got %q\nwant %q", i, time.Duration(i)*interval, line, want)
		}
	}
}

func TestAppBackendRoutesVirtualAndReal(t *testing.T) {
	mb := NewMockBackend(PortInfo{Name: "COM1", Description: "Real Port 1"})
	ab := NewAppBackend(mb)

	// Virtual
	vp, err := ab.Open(Settings{Port: VirtualIOTPortName, BaudRate: 9600, DataBits: 8, StopBits: 1})
	if err != nil {
		t.Fatalf("Open(VIRTUAL_IOT) error: %v", err)
	}
	if _, ok := vp.(*VirtualPort); !ok {
		t.Errorf("expected *VirtualPort, got %T", vp)
	}
	vp.Close()

	// Real
	rp, err := ab.Open(Settings{Port: "COM1", BaudRate: 9600, DataBits: 8, StopBits: 1})
	if err != nil {
		t.Fatalf("Open(COM1) error: %v", err)
	}
	if _, ok := rp.(*MockPort); !ok {
		t.Errorf("expected *MockPort, got %T", rp)
	}
	rp.Close()
}
