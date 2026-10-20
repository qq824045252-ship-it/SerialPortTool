package serial

import (
	"strings"
	"testing"
)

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
