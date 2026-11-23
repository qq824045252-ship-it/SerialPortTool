package serial

import (
	"fmt"
	"math"
	"sync"
	"time"
)

// VirtualIOTPortName is the well-known identifier for the simulated sensor device.
const VirtualIOTPortName = "VIRTUAL_IOT"

// VirtualIOTDescription is the descriptive label shown in the port list.
const VirtualIOTDescription = "虚拟物联网设备 (20通道遥测仿真)"

// VirtualIOTPortInfo returns the PortInfo for the simulated sensor device.
func VirtualIOTPortInfo() PortInfo {
	return PortInfo{
		Name:         VirtualIOTPortName,
		Description:  VirtualIOTDescription,
		IsUSB:        false,
		Manufacturer: "Virtual Simulation",
		Product:      "20-Channel IoT Sensor Array",
	}
}

// channelNames matches the 20 telemetric sensor names from the original assistant.
var channelNames = [20]string{
	"温度", "湿度", "压力", "风速", "光照",
	"电压", "电流", "功率", "频率", "相位",
	"CO2", "PM25", "噪音", "振动", "液位",
	"流量", "转速", "扭矩", "位移", "应变",
}

// channelBases provides baseline values for realistic continuous telemetry.
var channelBases = [20]float64{
	24.5, 55.0, 101.3, 3.2, 450.0,
	220.0, 4.5, 990.0, 50.0, 12.0,
	420.0, 18.0, 45.0, 0.25, 68.0,
	15.5, 1450.0, 25.0, 1.2, 85.0,
}

// GenerateVirtualSensorPayload retains the original tick-based API, interpreting
// each tick as 100 ms (the default 10 Hz cadence).
func GenerateVirtualSensorPayload(tick int64) string {
	return virtualSensorPayloadAt(time.Duration(tick) * 100 * time.Millisecond)
}

// virtualSensorPayloadAt samples a continuous waveform at elapsed real time.
// At the default 10 Hz cadence its phases match the original generator.
func virtualSensorPayloadAt(elapsed time.Duration) string {
	var buf [512]byte
	b := buf[:0]
	t := elapsed.Seconds()
	for i := 0; i < len(channelNames); i++ {
		base := channelBases[i]
		wave := math.Sin(t*0.8+float64(i)*0.5) * (base * 0.1)
		// A second deterministic continuous component provides texture, not random noise.
		noise := (math.Sin(t*3.7+float64(i)*1.3) * 0.5) * (base * 0.03)
		val := base + wave + noise
		if val < 0 {
			val = 0
		}
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, channelNames[i]...)
		b = append(b, ':')
		b = append(b, fmt.Sprintf("%.2f", val)...)
	}
	b = append(b, '\r', '\n')
	return string(b)
}

// VirtualPort simulates a live serial device. When connected to VirtualIOTPortName,
// it produces 20-channel periodic sensor data at the interval it was opened
// with (derived from the baud rate) and at whatever rate SetInterval later
// selects — the UI's 数据传输/采样速率 control.
type VirtualPort struct {
	settings Settings
	stream   chan []byte
	closed   chan struct{}
	closeMu  sync.Mutex
	isClosed bool
	dtr      bool
	rts      bool
	written  [][]byte
	writeMu  sync.Mutex
	interval time.Duration
	rateMu   sync.RWMutex
}

// BaudToVirtualInterval estimates an appropriate telemetry interval based on baud rate.
func BaudToVirtualInterval(baud int) time.Duration {
	switch {
	case baud >= 3000000:
		return 2 * time.Millisecond // 500 Hz
	case baud >= 2000000:
		return 3 * time.Millisecond // ~333 Hz
	case baud >= 1000000:
		return 5 * time.Millisecond // 200 Hz
	case baud >= 460800:
		return 10 * time.Millisecond // 100 Hz
	case baud >= 230400:
		return 20 * time.Millisecond // 50 Hz
	case baud >= 115200:
		return 20 * time.Millisecond // 50 Hz (standard fast rate)
	case baud >= 57600:
		return 50 * time.Millisecond // 20 Hz
	default:
		return 100 * time.Millisecond // 10 Hz
	}
}

// NewVirtualPort creates a running virtual port for the given settings.
func NewVirtualPort(s Settings) *VirtualPort {
	initialInterval := BaudToVirtualInterval(s.BaudRate)
	vp := &VirtualPort{
		settings: s,
		stream:   make(chan []byte, 1024),
		closed:   make(chan struct{}),
		interval: initialInterval,
	}
	if s.Port == VirtualIOTPortName {
		go vp.runGenerator()
	}
	return vp
}

// SetInterval dynamically updates the sensor telemetry emission interval.
func (vp *VirtualPort) SetInterval(d time.Duration) {
	if d < time.Millisecond {
		d = time.Millisecond
	}
	vp.rateMu.Lock()
	vp.interval = d
	vp.rateMu.Unlock()
}

// Interval returns the current telemetry emission interval.
func (vp *VirtualPort) Interval() time.Duration {
	vp.rateMu.RLock()
	defer vp.rateMu.RUnlock()
	return vp.interval
}

func (vp *VirtualPort) runGenerator() {
	// The ticker requests samples; scheduling and a full stream can drop them.
	// Waveform phase follows elapsed monotonic time, never the number of ticks.
	start := time.Now()
	interval := vp.Interval()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-vp.closed:
			return
		case <-ticker.C:
			// SetInterval may have moved the rate since the last tick;
			// re-arm here rather than in a second goroutine.
			if d := vp.Interval(); d != interval {
				interval = d
				ticker.Reset(d)
			}
			line := virtualSensorPayloadAt(time.Since(start))
			select {
			case vp.stream <- []byte(line):
			default:
				// Ring drops if consumer is lagging
			}
		}
	}
}

// Settings returns the configuration this port was opened with.
func (vp *VirtualPort) Settings() Settings {
	return vp.settings
}

// Read reads stream data or waits until available or closed.
func (vp *VirtualPort) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	select {
	case <-vp.closed:
		return 0, ErrClosed
	case data, ok := <-vp.stream:
		if !ok {
			return 0, ErrClosed
		}
		n := copy(p, data)
		return n, nil
	case <-time.After(vp.settings.Timeout()):
		return 0, nil
	}
}

// Write simulates receiving data from the host.
func (vp *VirtualPort) Write(p []byte) (int, error) {
	vp.closeMu.Lock()
	closed := vp.isClosed
	vp.closeMu.Unlock()
	if closed {
		return 0, ErrClosed
	}
	vp.writeMu.Lock()
	vp.written = append(vp.written, append([]byte(nil), p...))
	vp.writeMu.Unlock()

	// If echo requested or command received
	str := string(p)
	if str == "AT\r\n" || str == "AT\n" {
		select {
		case vp.stream <- []byte("OK\r\n"):
		default:
		}
	}
	return len(p), nil
}

// SetDTR stores modem DTR.
func (vp *VirtualPort) SetDTR(dtr bool) (bool, error) {
	vp.closeMu.Lock()
	defer vp.closeMu.Unlock()
	if vp.isClosed {
		return false, ErrClosed
	}
	vp.dtr = dtr
	return true, nil
}

// SetRTS stores modem RTS.
func (vp *VirtualPort) SetRTS(rts bool) (bool, error) {
	vp.closeMu.Lock()
	defer vp.closeMu.Unlock()
	if vp.isClosed {
		return false, ErrClosed
	}
	vp.rts = rts
	return true, nil
}

// Close terminates the virtual port.
func (vp *VirtualPort) Close() error {
	vp.closeMu.Lock()
	defer vp.closeMu.Unlock()
	if vp.isClosed {
		return nil
	}
	vp.isClosed = true
	close(vp.closed)
	return nil
}

// AppBackend wraps a real backend and injects VIRTUAL_IOT into enumeration and open.
type AppBackend struct {
	real Backend
}

// NewAppBackend creates a Backend that serves both real physical ports and VIRTUAL_IOT.
func NewAppBackend(real Backend) *AppBackend {
	if real == nil {
		real = NewRealBackend()
	}
	return &AppBackend{real: real}
}

// Ports returns all real ports plus VIRTUAL_IOT at the top.
func (ab *AppBackend) Ports() ([]PortInfo, error) {
	realPorts, err := ab.real.Ports()
	return append([]PortInfo{VirtualIOTPortInfo()}, realPorts...), err
}

// SupportsFlowControl reports flow control options for the selected backend.
func (ab *AppBackend) SupportsFlowControl(port string, flow FlowControl) bool {
	if port == VirtualIOTPortName {
		return flow == FlowNone
	}
	if backend, ok := ab.real.(interface {
		SupportsFlowControl(string, FlowControl) bool
	}); ok {
		return backend.SupportsFlowControl(port, flow)
	}
	return true
}

// Open routes VIRTUAL_IOT to VirtualPort, and other ports to the real backend.
func (ab *AppBackend) Open(s Settings) (Port, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if s.Port == VirtualIOTPortName {
		if !ab.SupportsFlowControl(s.Port, s.FlowControl) {
			return nil, ErrFlowControlUnsupported
		}
		return NewVirtualPort(s), nil
	}
	return ab.real.Open(s)
}

var _ Backend = (*AppBackend)(nil)
var _ Port = (*VirtualPort)(nil)
