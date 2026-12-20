package serial

import (
	"bytes"
	"encoding/binary"
	"math"
	"strconv"
	"sync"
	"time"
)

// VirtualIOTPortName is the well-known identifier for the simulated sensor device.
const VirtualIOTPortName = "VIRTUAL_IOT"

// VirtualIOTBinPortName is the simulated binary device speaking VOFA+ JustFloat.
const VirtualIOTBinPortName = "VIRTUAL_IOT_BIN"

// VirtualIOTDescription is the descriptive label shown in the port list.
const VirtualIOTDescription = "虚拟物联网设备 (20通道遥测仿真)"

// VirtualIOTBinDescription is the descriptive label for the binary simulator.
const VirtualIOTBinDescription = "虚拟物联网二进制设备 (JustFloat 20通道仿真)"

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

// VirtualIOTBinPortInfo returns the PortInfo for the JustFloat simulator.
func VirtualIOTBinPortInfo() PortInfo {
	return PortInfo{
		Name:         VirtualIOTBinPortName,
		Description:  VirtualIOTBinDescription,
		IsUSB:        false,
		Manufacturer: "Virtual Simulation",
		Product:      "20-Channel JustFloat Sensor Array",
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

// channelSpec is the time-independent half of one channel's waveform: its
// baseline, the two phase offsets as cos/sin pairs, the per-component scales
// and the printable label.
//
// The generator used to call math.Sin twice per channel — forty calls to
// evaluate twenty channels at one instant. Since a channel's phase differs from
// channel zero's by a constant, angle addition
// sin(a+φ) = sin(a)cos(φ) + cos(a)sin(φ) replaces them with one sine and one
// cosine per component per line (four calls for the whole line), multiplied by
// these precomputed constants.
type channelSpec struct {
	base       float64
	waveScale  float64 // base * 0.1, the main wave's amplitude
	noiseScale float64 // base * 0.03, the texture component's amplitude
	label      []byte  // "温度:" — name and separator, built once
	waveCos    float64
	waveSin    float64
	noiseCos   float64
	noiseSin   float64
}

var channelSpecs = func() (specs [20]channelSpec) {
	for i, base := range channelBases {
		specs[i] = channelSpec{
			base:       base,
			waveScale:  base * 0.1,
			noiseScale: base * 0.03,
			label:      []byte(channelNames[i] + ":"),
			waveCos:    math.Cos(float64(i) * 0.5),
			waveSin:    math.Sin(float64(i) * 0.5),
			noiseCos:   math.Cos(float64(i) * 1.3),
			noiseSin:   math.Sin(float64(i) * 1.3),
		}
	}
	return specs
}()

// GenerateVirtualSensorPayload retains the original tick-based API, interpreting
// each tick as 100 ms (the default 10 Hz cadence).
func GenerateVirtualSensorPayload(tick int64) string {
	return virtualSensorPayloadAt(time.Duration(tick) * 100 * time.Millisecond)
}

// virtualSensorPayloadAt samples a continuous waveform at elapsed real time.
// At the default 10 Hz cadence its phases match the original generator.
func virtualSensorPayloadAt(elapsed time.Duration) string {
	var buf [512]byte
	return string(appendVirtualSensorPayload(buf[:0], elapsed))
}

// appendVirtualSensorPayload appends one 20-channel line to dst and returns it.
// It formats straight into the caller's bytes instead of building a string per
// channel: at 1000 Hz this runs 20 000 times a second, so the 20 fmt.Sprintf
// calls per line (41 allocations) were a measurable share of the process CPU.
//
// The waveform itself is still sampled at the caller's time: the phase of each
// channel is derived from that time by angle addition, not from a counter, so
// a dropped or late batch cannot bend it.
func appendVirtualSensorPayload(dst []byte, elapsed time.Duration) []byte {
	t := elapsed.Seconds()
	waveSin, waveCos := math.Sincos(t * 0.8)
	noiseSin, noiseCos := math.Sincos(t * 3.7)
	for i := range channelSpecs[:] {
		c := &channelSpecs[i]
		wave := (waveSin*c.waveCos + waveCos*c.waveSin) * c.waveScale
		// A second deterministic continuous component provides texture, not random noise.
		noise := ((noiseSin*c.noiseCos + noiseCos*c.noiseSin) * 0.5) * c.noiseScale
		val := c.base + wave + noise
		if val < 0 {
			val = 0
		}
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = append(dst, c.label...)
		dst = appendFixed2(dst, val)
	}
	return append(dst, '\r', '\n')
}

// appendFixed2 appends val with exactly two decimals, the format "%.2f"
// produces for the non-negative magnitudes the simulated device emits.
//
// It exists because strconv's general fixed-point formatter (ftoa64 plus
// decimal) was a third of the generator's CPU: it handles every precision and
// magnitude, while this needs two decimals of a value below 1500. The value is
// rounded half-to-even, which is what strconv does.
//
// The multiplication by 100 is itself rounded, so a value sitting on a rounding
// boundary could land on the wrong side of it. Values within 1e-9 of the half
// step are therefore handed to strconv, whose result is exact by construction;
// that band is thousands of times wider than the multiplication's error and is
// reached once in billions of samples, so the fast path still covers the
// stream. Anything outside the fixed-point range, including NaN, takes the
// strconv path too rather than printing a wrong number (see
// TestAppendFixed2MatchesStrconv).
func appendFixed2(dst []byte, val float64) []byte {
	if !(val >= 0 && val < 1e9) {
		return strconv.AppendFloat(dst, val, 'f', 2, 64)
	}
	scaled := val * 100
	rounded := math.RoundToEven(scaled)
	if math.Abs(scaled-rounded) > 0.5-1e-9 {
		return strconv.AppendFloat(dst, val, 'f', 2, 64)
	}
	whole, frac := int64(rounded)/100, int64(rounded)%100
	if whole == 0 {
		dst = append(dst, '0')
	} else {
		var digits [20]byte
		i := len(digits)
		for whole > 0 {
			i--
			digits[i] = byte('0' + whole%10)
			whole /= 10
		}
		dst = append(dst, digits[i:]...)
	}
	return append(dst, '.', byte('0'+frac/10), byte('0'+frac%10))
}

// VirtualPort simulates a live serial device. When connected to VirtualIOTPortName,
// it produces 20-channel periodic sensor data at the interval it was opened
// with (derived from the baud rate) and at whatever rate SetInterval later
// selects — the UI's 数据传输/采样速率 control.
//
// Samples are generated in batches: see runGenerator and virtualBatchTick.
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

	// partial holds the tail of a delivered batch that did not fit into the
	// caller's Read buffer; the next Read returns it first. It is only touched
	// by the one goroutine reading the port, like the stream channel itself.
	partial []byte

	// readTimer is the wait bound of Read, reused across calls. A port has one
	// reader (Session.readLoop), and while the device streams a read usually
	// waits for the next batch: allocating a timer and its channel per wait was
	// a megabyte of garbage per nine seconds at 1000 Hz. As of Go 1.23 a timer
	// may be Reset without draining its channel, so the same timer is safe here.
	readTimer *time.Timer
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
	} else if s.Port == VirtualIOTBinPortName {
		go vp.runBinaryGenerator()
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

// The generator wakes on its own fixed cadence and emits every sample that has
// come due, instead of running one timer per line. At 1000 Hz that turns 1000
// wakeups a second into 200; measured on this host (producer and consumer, no
// other work) 5 lines per 5 ms wake took about a third of the CPU of 1 line per
// 1 ms wake. The waveform is unchanged: each line is still evaluated at its own
// due time, never at the (later) time the wake happened.
//
// This batching is a property of this deterministic periodic simulator, not of
// the receive path. A real port keeps its own arrival times: Session calls the
// app once per Read and nothing coalesces those reads. If this virtual device
// ever has to model irregular (event-driven) arrivals, each event must be
// delivered on its own instead of being folded into a batch.
const (
	virtualBatchTick     = 5 * time.Millisecond
	virtualBatchMaxLines = 64
)

// virtualBatchPeriod is how often the generator wakes: often enough that a
// due sample is never more than virtualBatchTick late, and no more often than
// the sample interval itself when that is slower, so a 10 Hz stream does not
// pay 200 wakeups a second for nothing.
func virtualBatchPeriod(interval time.Duration) time.Duration {
	if interval < virtualBatchTick {
		return virtualBatchTick
	}
	return interval
}

func (vp *VirtualPort) runGenerator() {
	// Waveform phase follows elapsed monotonic time, never the number of wakes
	// or lines, so a late or dropped batch cannot bend it.
	start := time.Now()
	next := start // the instant the next sample is due
	interval := vp.Interval()
	period := virtualBatchPeriod(interval)
	ticker := time.NewTicker(period)
	defer ticker.Stop()
	line := make([]byte, 0, 512)
	batch := make([]byte, 0, 512*virtualBatchMaxLines)

	for {
		select {
		case <-vp.closed:
			return
		case <-ticker.C:
		}
		// SetInterval may have moved the rate since the last wake; re-arm here
		// rather than in a second goroutine. A wake period of the sample
		// interval itself is the slow-rate case, where there is nothing to batch.
		if d := vp.Interval(); d != interval {
			interval = d
			if p := virtualBatchPeriod(interval); p != period {
				period = p
				ticker.Reset(p)
			}
		}
		if interval < time.Millisecond {
			interval = time.Millisecond // SetInterval's floor; also guards the divides below
		}

		now := time.Now()
		batch = batch[:0]
		produced := 0
		for ; produced < virtualBatchMaxLines && !next.After(now); produced++ {
			line = appendVirtualSensorPayload(line[:0], next.Sub(start))
			batch = append(batch, line...)
			next = next.Add(interval)
		}
		if len(batch) == 0 {
			continue
		}
		if produced == virtualBatchMaxLines && !next.After(now) {
			// The wake was capped, not merely a little late: the samples still
			// due would flood the next wake. Skip them, exactly as the
			// one-tick-one-line generator dropped the ticks it could not keep up
			// with, and stay on the interval grid.
			missed := int64(now.Sub(next)/interval) + 1
			next = next.Add(time.Duration(missed) * interval)
		}
		// The channel carries bytes, not a string, so the payload is built
		// straight into the batch the reader receives. One allocation per batch
		// for the copy the reader owns; the builders themselves are reused.
		select {
		case vp.stream <- append([]byte(nil), batch...):
		default:
			// Ring drops if consumer is lagging
		}
	}
}

// appendVirtualBinaryFrame appends one 20-channel JustFloat frame
// (little-endian float32 values + 00 00 80 7F tail) to dst.
func appendVirtualBinaryFrame(dst []byte, elapsed time.Duration) []byte {
	t := elapsed.Seconds()
	waveSin, waveCos := math.Sincos(t * 0.8)
	noiseSin, noiseCos := math.Sincos(t * 3.7)
	var scratch [4]byte
	for i := range channelSpecs[:] {
		c := &channelSpecs[i]
		wave := (waveSin*c.waveCos + waveCos*c.waveSin) * c.waveScale
		noise := ((noiseSin*c.noiseCos + noiseCos*c.noiseSin) * 0.5) * c.noiseScale
		val := c.base + wave + noise
		if val < 0 {
			val = 0
		}
		binary.LittleEndian.PutUint32(scratch[:], math.Float32bits(float32(val)))
		dst = append(dst, scratch[:]...)
	}
	return append(dst, 0x00, 0x00, 0x80, 0x7F)
}

// runBinaryGenerator mirrors runGenerator for VIRTUAL_IOT_BIN, emitting
// JustFloat frames on the same configured grid.
func (vp *VirtualPort) runBinaryGenerator() {
	start := time.Now()
	next := start
	interval := vp.Interval()
	period := virtualBatchPeriod(interval)
	ticker := time.NewTicker(period)
	defer ticker.Stop()
	frame := make([]byte, 0, 20*4+4)
	batch := make([]byte, 0, (20*4+4)*virtualBatchMaxLines)

	for {
		select {
		case <-vp.closed:
			return
		case <-ticker.C:
		}
		if d := vp.Interval(); d != interval {
			interval = d
			if p := virtualBatchPeriod(interval); p != period {
				period = p
				ticker.Reset(p)
			}
		}
		if interval < time.Millisecond {
			interval = time.Millisecond
		}

		now := time.Now()
		batch = batch[:0]
		produced := 0
		for ; produced < virtualBatchMaxLines && !next.After(now); produced++ {
			frame = appendVirtualBinaryFrame(frame[:0], next.Sub(start))
			batch = append(batch, frame...)
			next = next.Add(interval)
		}
		if len(batch) == 0 {
			continue
		}
		if produced == virtualBatchMaxLines && !next.After(now) {
			missed := int64(now.Sub(next)/interval) + 1
			next = next.Add(time.Duration(missed) * interval)
		}
		select {
		case vp.stream <- append([]byte(nil), batch...):
		default:
		}
	}
}

// Settings returns the configuration this port was opened with.
func (vp *VirtualPort) Settings() Settings {
	return vp.settings
}

// Read reads the next queued batch, or waits until one arrives or the read
// bound passes. A batch can be larger than p: whatever does not fit is kept for
// the next Read instead of being dropped, so a caller with a small buffer still
// receives every byte, in order.
func (vp *VirtualPort) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	// Closed first, so a closed port never looks readable again.
	select {
	case <-vp.closed:
		return 0, ErrClosed
	default:
	}
	if len(vp.partial) > 0 {
		return vp.consume(p, vp.partial), nil
	}
	// Hot path first: when a batch is already queued (the usual case while the
	// device streams) the read must not wait at all. The wait below reuses one
	// timer; the original code allocated a fresh timer and channel per call, and
	// at 1000 Hz that was one per received batch for a wait that never happened.
	select {
	case data, ok := <-vp.stream:
		if !ok {
			return 0, ErrClosed
		}
		return vp.consume(p, data), nil
	default:
	}
	timer := vp.readTimer
	if timer == nil {
		timer = time.NewTimer(vp.settings.Timeout())
		vp.readTimer = timer
	} else {
		timer.Reset(vp.settings.Timeout())
	}
	select {
	case <-vp.closed:
		timer.Stop()
		return 0, ErrClosed
	case data, ok := <-vp.stream:
		timer.Stop()
		if !ok {
			return 0, ErrClosed
		}
		return vp.consume(p, data), nil
	case <-timer.C:
		return 0, nil
	}
}

// consume copies as much of data into p as fits and keeps the tail in partial
// for the next Read. A batch holds several lines (up to virtualBatchMaxLines),
// which can be more than a caller's read buffer, so dropping the tail would
// tear a line in half and lose received bytes.
func (vp *VirtualPort) consume(p, data []byte) int {
	n := copy(p, data)
	if n < len(data) {
		vp.partial = append(vp.partial[:0], data[n:]...)
	} else {
		vp.partial = vp.partial[:0]
	}
	return n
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

	// If echo requested or command received. Comparing bytes avoids the
	// string conversion this hot path used to allocate per send.
	if bytes.Equal(p, []byte("AT\r\n")) || bytes.Equal(p, []byte("AT\n")) {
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

// Ports returns all real ports plus VIRTUAL_IOT and VIRTUAL_IOT_BIN at the top.
func (ab *AppBackend) Ports() ([]PortInfo, error) {
	realPorts, err := ab.real.Ports()
	return append([]PortInfo{VirtualIOTPortInfo(), VirtualIOTBinPortInfo()}, realPorts...), err
}

// SupportsFlowControl reports flow control options for the selected backend.
func (ab *AppBackend) SupportsFlowControl(port string, flow FlowControl) bool {
	if port == VirtualIOTPortName || port == VirtualIOTBinPortName {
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
	if s.Port == VirtualIOTPortName || s.Port == VirtualIOTBinPortName {
		if !ab.SupportsFlowControl(s.Port, s.FlowControl) {
			return nil, ErrFlowControlUnsupported
		}
		return NewVirtualPort(s), nil
	}
	return ab.real.Open(s)
}

var _ Backend = (*AppBackend)(nil)
var _ Port = (*VirtualPort)(nil)
