package serial

import (
	"bytes"
	"testing"
	"time"
)

func TestVirtualIOTBinPortListedAndEmitsJustFloat(t *testing.T) {
	backend := NewAppBackend(NewMockBackend())
	ports, err := backend.Ports()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range ports {
		if p.Name == VirtualIOTBinPortName {
			found = true
		}
	}
	if !found {
		t.Fatalf("VIRTUAL_IOT_BIN missing from port list: %+v", ports)
	}
	if !backend.SupportsFlowControl(VirtualIOTBinPortName, FlowNone) {
		t.Fatal("binary virtual port should support FlowNone")
	}
	if backend.SupportsFlowControl(VirtualIOTBinPortName, FlowRTSCTS) {
		t.Fatal("binary virtual port should refuse RTS/CTS")
	}

	port, err := backend.Open(Settings{
		Port: VirtualIOTBinPortName, BaudRate: 115200, DataBits: 8, StopBits: 1,
		ReadTimeout: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer port.Close()
	if setter, ok := port.(IntervalSetter); ok {
		setter.SetInterval(2 * time.Millisecond)
	}

	tail := []byte{0x00, 0x00, 0x80, 0x7F}
	var stream []byte
	buf := make([]byte, 4096)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && bytes.Count(stream, tail) < 2 {
		n, err := port.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		stream = append(stream, buf[:n]...)
	}
	if got := bytes.Count(stream, tail); got < 2 {
		t.Fatalf("got %d JustFloat frames, want at least 2 (%d bytes)", got, len(stream))
	}
	// First frame: 20 little-endian float32 values + 4-byte tail.
	if len(stream) < 20*4+4 {
		t.Fatalf("stream too short: %d", len(stream))
	}
	if !bytes.Equal(stream[20*4:20*4+4], tail) {
		t.Fatalf("first frame tail = %x, want %x", stream[20*4:20*4+4], tail)
	}
}
