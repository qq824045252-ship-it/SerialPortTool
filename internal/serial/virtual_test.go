package serial

import (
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
