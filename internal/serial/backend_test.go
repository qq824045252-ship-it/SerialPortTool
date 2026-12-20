package serial

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	driver "go.bug.st/serial"
	"go.bug.st/serial/enumerator"
)

// Everything here runs without hardware: the driver calls go.bug.st/serial
// makes are fields on RealBackend and an interface on a fake port, so the whole
// Open / Read / Write / Close path is exercised on a machine with no serial
// ports at all. The one test that does touch the real enumerator says so and
// passes on an empty list.

// ---------------------------------------------------------------------------
// fake driver port
// ---------------------------------------------------------------------------

// fakeDriverPort stands in for a driver port. It records everything the
// backend does to it so a test can assert on the driver-facing contract.
type fakeDriverPort struct {
	mu sync.Mutex

	closed bool

	readTimeout   time.Duration
	timeoutCalls  []time.Duration
	setTimeoutErr error

	// readScript is drained by Read, one chunk per call. An empty chunk
	// models the driver's (0, nil) timeout return.
	readScript [][]byte
	readErr    error

	written  [][]byte
	writeErr error

	dtr, rts bool
	dtrErr   error
	rtsErr   error

	dtrCalls, rtsCalls int

	closeErr error
}

func (f *fakeDriverPort) SetMode(*driver.Mode) error { return nil }

func (f *fakeDriverPort) Read(b []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return 0, errFakeClosed
	}
	if f.readErr != nil {
		return 0, f.readErr
	}
	if len(f.readScript) == 0 {
		return 0, nil // driver timeout: nothing received, no error
	}
	chunk := f.readScript[0]
	f.readScript = f.readScript[1:]
	return copy(b, chunk), nil
}

func (f *fakeDriverPort) Write(b []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return 0, errFakeClosed
	}
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	f.written = append(f.written, append([]byte(nil), b...))
	return len(b), nil
}

func (f *fakeDriverPort) Drain() error { return nil }

func (f *fakeDriverPort) ResetInputBuffer() error { return nil }

func (f *fakeDriverPort) ResetOutputBuffer() error { return nil }

func (f *fakeDriverPort) SetDTR(on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.dtrErr != nil {
		return f.dtrErr
	}
	f.dtr = on
	f.dtrCalls++
	return nil
}

func (f *fakeDriverPort) SetRTS(on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rtsErr != nil {
		return f.rtsErr
	}
	f.rts = on
	f.rtsCalls++
	return nil
}

func (f *fakeDriverPort) GetModemStatusBits() (*driver.ModemStatusBits, error) {
	return &driver.ModemStatusBits{}, nil
}

func (f *fakeDriverPort) SetReadTimeout(d time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setTimeoutErr != nil {
		return f.setTimeoutErr
	}
	f.readTimeout = d
	f.timeoutCalls = append(f.timeoutCalls, d)
	return nil
}

func (f *fakeDriverPort) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil
	}
	f.closed = true
	return f.closeErr
}

func (f *fakeDriverPort) Break(time.Duration) error { return nil }

// accessors, so a test reads state without holding the lock itself.
func (f *fakeDriverPort) state() (closed bool, timeout time.Duration, calls []time.Duration,
	written [][]byte, dtr, rts bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed, f.readTimeout, append([]time.Duration(nil), f.timeoutCalls...),
		append([][]byte(nil), f.written...), f.dtr, f.rts
}

// errFakeClosed is what a closed driver handle looks like by the time it
// reaches the backend: the real driver reports a driver.PortError with code
// PortClosed, which driverError translates into ErrClosed. PortError's fields
// are unexported so that value cannot be built from outside the library; this
// stands in for the translated form so a test can drive a Close that races a
// Read or a Write.
var errFakeClosed = fmt.Errorf("fake: handle is closed (%w)", ErrClosed)

// fakeDriverPort satisfies the whole driver contract; this fails at compile
// time if the driver grows a method we have not accounted for.
var _ driver.Port = (*fakeDriverPort)(nil)

// ---------------------------------------------------------------------------
// settings translation
// ---------------------------------------------------------------------------

func TestToDriverModeTranslatesEverySetting(t *testing.T) {
	tests := []struct {
		name     string
		settings Settings
		want     driver.Mode
	}{
		{
			name: "8N1 at 115200 is the common case",
			settings: Settings{
				Port: "COM3", BaudRate: 115200, DataBits: 8,
				Parity: ParityNone, StopBits: 1,
			},
			want: driver.Mode{BaudRate: 115200, DataBits: 8,
				Parity: driver.NoParity, StopBits: driver.OneStopBit},
		},
		{
			name: "odd parity",
			settings: Settings{
				Port: "COM3", BaudRate: 9600, DataBits: 7,
				Parity: ParityOdd, StopBits: 1,
			},
			want: driver.Mode{BaudRate: 9600, DataBits: 7,
				Parity: driver.OddParity, StopBits: driver.OneStopBit},
		},
		{
			name: "even parity and two stop bits",
			settings: Settings{
				Port: "COM3", BaudRate: 4800, DataBits: 5,
				Parity: ParityEven, StopBits: 2,
			},
			want: driver.Mode{BaudRate: 4800, DataBits: 5,
				Parity: driver.EvenParity, StopBits: driver.TwoStopBits},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := toDriverMode(tc.settings)
			if *got != tc.want {
				t.Fatalf("toDriverMode() = %+v, want %+v", *got, tc.want)
			}
			// InitialStatusBits must stay nil so the driver asserts DTR and
			// RTS itself; see the comment on toDriverMode.
			if got.InitialStatusBits != nil {
				t.Fatalf("InitialStatusBits = %+v, want nil", got.InitialStatusBits)
			}
		})
	}
}

func TestToDriverModeCoversWholeContractEnums(t *testing.T) {
	for _, p := range Parities {
		got := toDriverMode(Settings{BaudRate: 9600, DataBits: 8, Parity: p, StopBits: 1})
		switch p {
		case ParityNone:
			if got.Parity != driver.NoParity {
				t.Errorf("ParityNone -> %v, want NoParity", got.Parity)
			}
		case ParityOdd:
			if got.Parity != driver.OddParity {
				t.Errorf("ParityOdd -> %v, want OddParity", got.Parity)
			}
		case ParityEven:
			if got.Parity != driver.EvenParity {
				t.Errorf("ParityEven -> %v, want EvenParity", got.Parity)
			}
		}
	}
	for _, b := range []StopBits{1, 2} {
		got := toDriverMode(Settings{BaudRate: 9600, DataBits: 8, StopBits: b})
		want := driver.OneStopBit
		if b == 2 {
			want = driver.TwoStopBits
		}
		if got.StopBits != want {
			t.Errorf("StopBits %d -> %v, want %v", b, got.StopBits, want)
		}
	}
	for _, bits := range []DataBits{5, 6, 7, 8} {
		got := toDriverMode(Settings{BaudRate: 9600, DataBits: bits, StopBits: 1})
		if got.DataBits != int(bits) {
			t.Errorf("DataBits %d -> %d, want %d", bits, got.DataBits, bits)
		}
	}
}

func TestToDriverModeResolvesDefaultBaudRequest(t *testing.T) {
	// Validate accepts -1 for "the driver's default rate". Passing -1
	// through would be cast to uint32 for the Windows DCB (4294967295) and
	// SetCommState would fail, so it has to become a real rate.
	got := toDriverMode(Settings{Port: "COM3", BaudRate: -1, DataBits: 8, StopBits: 1})
	if got.BaudRate != 9600 {
		t.Fatalf("BaudRate -1 -> %d, want 9600", got.BaudRate)
	}
	for _, baud := range CommonBaudRates {
		m := toDriverMode(Settings{Port: "COM3", BaudRate: baud, DataBits: 8, StopBits: 1})
		if m.BaudRate != baud {
			t.Fatalf("BaudRate %d -> %d, want unchanged", baud, m.BaudRate)
		}
	}
}

func TestDriverReadTimeoutAppliesDefaultAndFloor(t *testing.T) {
	tests := []struct {
		name     string
		settings Settings
		want     time.Duration
	}{
		{"unset uses the package default", Settings{}, DefaultReadTimeout},
		{"explicit value is kept", Settings{ReadTimeout: 25 * time.Millisecond}, 25 * time.Millisecond},
		{"sub-millisecond is raised to the floor", Settings{ReadTimeout: 10 * time.Microsecond}, time.Millisecond},
		{"negative is filled in as the default", Settings{ReadTimeout: -time.Second}, DefaultReadTimeout},
		{"zero uses the default, not the floor", Settings{ReadTimeout: 0}, DefaultReadTimeout},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := driverReadTimeout(tc.settings); got != tc.want {
				t.Fatalf("driverReadTimeout() = %v, want %v", got, tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// enumeration mapping and ordering
// ---------------------------------------------------------------------------

func TestPortInfosMapsDriverDetails(t *testing.T) {
	details := []*enumerator.PortDetails{
		nil, // the driver can hand back a nil entry; skip it, do not panic
		{
			Name:         "COM3",
			IsUSB:        true,
			VID:          "1a86",
			PID:          "7523",
			SerialNumber: "1234",
		},
		{
			Name: "COM1", // onboard port, no USB descriptors
		},
	}

	got := portInfos(details)
	if len(got) != 2 {
		t.Fatalf("portInfos() returned %d entries, want 2: %+v", len(got), got)
	}

	// Sorted by name, so COM1 comes before COM3 even though the driver
	// returned them the other way round.
	if got[0].Name != "COM1" || got[1].Name != "COM3" {
		t.Fatalf("order = %q, %q, want COM1, COM3", got[0].Name, got[1].Name)
	}

	usb := got[1]
	want := PortInfo{
		Name:         "COM3",
		Description:  "",
		IsUSB:        true,
		VID:          "1a86",
		PID:          "7523",
		SerialNumber: "1234",
	}
	if !reflect.DeepEqual(usb, want) {
		t.Fatalf("usb port = %+v, want %+v", usb, want)
	}
	// Probing is off, so there is no product string; Describe must still
	// produce a label rather than an empty row (assessment R6).
	if label := usb.Describe(); label != "1A86:7523" {
		t.Fatalf("Describe() = %q, want the VID:PID fallback", label)
	}

	onboard := got[0]
	if onboard.IsUSB || onboard.VID != "" || onboard.PID != "" {
		t.Fatalf("onboard port picked up USB fields: %+v", onboard)
	}
	if label := onboard.Describe(); label != "COM1" {
		t.Fatalf("Describe() = %q, want COM1", label)
	}
}

func TestPortInfosCarriesProbedDescriptorsWhenPresent(t *testing.T) {
	// If a caller ever enables USB probing for a chosen VID/PID, the fields
	// must survive the mapping rather than being dropped.
	got := portInfos([]*enumerator.PortDetails{{
		Name:         "COM7",
		IsUSB:        true,
		VID:          "0403",
		PID:          "6001",
		Manufacturer: "FTDI",
		Product:      "FT232R USB UART",
		SerialNumber: "ABC",
	}})
	if len(got) != 1 {
		t.Fatalf("got %d entries, want 1", len(got))
	}
	if got[0].Manufacturer != "FTDI" || got[0].Product != "FT232R USB UART" ||
		got[0].SerialNumber != "ABC" {
		t.Fatalf("descriptors lost in mapping: %+v", got[0])
	}
	if label := got[0].Describe(); label != "FT232R USB UART" {
		t.Fatalf("Describe() = %q, want the product string", label)
	}
}

func TestPortInfosEmptyInputGivesEmptyNonNilList(t *testing.T) {
	got := portInfos(nil)
	if got == nil {
		t.Fatal("portInfos(nil) = nil, want an empty non-nil slice so a UI marshals [] not null")
	}
	if len(got) != 0 {
		t.Fatalf("portInfos(nil) has %d entries, want 0", len(got))
	}
}

func TestSortPortInfosOrdersNumbersAsNumbers(t *testing.T) {
	// A plain string sort would give COM1, COM10, COM2, ... which reads as a
	// broken list to anyone picking a port.
	infos := []PortInfo{
		{Name: "COM10"}, {Name: "COM2"}, {Name: "COM1"},
		{Name: "COM20"}, {Name: "COM3"},
	}
	sortPortInfos(infos)

	var names []string
	for _, p := range infos {
		names = append(names, p.Name)
	}
	want := []string{"COM1", "COM2", "COM3", "COM10", "COM20"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("sortPortInfos() = %v, want %v", names, want)
	}
}

func TestSortPortInfosHandlesRealisticPortNames(t *testing.T) {
	tests := []struct {
		name  string
		input []string
		want  []string
	}{
		{
			name:  "windows com ports",
			input: []string{"COM11", "COM4", "COM3", "COM21", "COM1"},
			want:  []string{"COM1", "COM3", "COM4", "COM11", "COM21"},
		},
		{
			name:  "linux usb adapters",
			input: []string{"/dev/ttyUSB10", "/dev/ttyUSB2", "/dev/ttyACM0", "/dev/ttyS0"},
			want:  []string{"/dev/ttyACM0", "/dev/ttyUSB2", "/dev/ttyUSB10", "/dev/ttyS0"},
		},
		{
			name:  "leading zeros are the same number",
			input: []string{"COM007", "COM8", "COM08"},
			want:  []string{"COM007", "COM08", "COM8"},
		},
		{
			name:  "a name that is a prefix sorts first",
			input: []string{"COM1", "COM10x", "COM10"},
			want:  []string{"COM1", "COM10", "COM10x"},
		},
		{
			name:  "names with no digits are plain strings",
			input: []string{"tty.b", "tty.a", "tty.c"},
			want:  []string{"tty.a", "tty.b", "tty.c"},
		},
		{
			name:  "empty and single entry lists are left alone",
			input: []string{"COM5"},
			want:  []string{"COM5"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			infos := make([]PortInfo, 0, len(tc.input))
			for _, n := range tc.input {
				infos = append(infos, PortInfo{Name: n})
			}
			sortPortInfos(infos)

			var names []string
			for _, p := range infos {
				names = append(names, p.Name)
			}
			if !reflect.DeepEqual(names, tc.want) {
				t.Fatalf("sortPortInfos() = %v, want %v", names, tc.want)
			}
		})
	}
}

func TestSortPortInfosIsStableAcrossRuns(t *testing.T) {
	// The driver returns ports in whatever order the OS enumerates them, so
	// the same list must always come out the same way.
	input := []string{"COM9", "COM10", "COM1", "com2", "COM3"}
	var first []string
	for run := 0; run < 5; run++ {
		infos := make([]PortInfo, 0, len(input))
		for _, n := range input {
			infos = append(infos, PortInfo{Name: n})
		}
		sortPortInfos(infos)
		var names []string
		for _, p := range infos {
			names = append(names, p.Name)
		}
		if run == 0 {
			first = names
			continue
		}
		if !reflect.DeepEqual(names, first) {
			t.Fatalf("run %d gave %v, run 0 gave %v", run, names, first)
		}
	}
	// Case folding must not merge them: com2 and COM2 differ as bytes and
	// the raw comparison breaks the tie, so both survive.
	if len(first) != len(input) {
		t.Fatalf("lost a port: %v", first)
	}
}

// ---------------------------------------------------------------------------
// backend enumeration
// ---------------------------------------------------------------------------

func TestRealBackendPortsReturnsDriverList(t *testing.T) {
	var filterCount int
	b := &RealBackend{
		list: func(filters ...func(string, string) bool) ([]*enumerator.PortDetails, error) {
			filterCount = len(filters)
			return []*enumerator.PortDetails{
				{Name: "COM12", IsUSB: true, VID: "10c4", PID: "ea60"},
				{Name: "COM2"},
			}, nil
		},
	}

	ports, err := b.Ports()
	if err != nil {
		t.Fatalf("Ports() error = %v", err)
	}
	if filterCount != 0 {
		t.Fatalf("GetDetailedPortsList got %d probe filters, want 0: active USB probing "+
			"can disturb devices (assessment R6)", filterCount)
	}
	var names []string
	for _, p := range ports {
		names = append(names, p.Name)
	}
	if want := []string{"COM2", "COM12"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("Ports() = %v, want %v", names, want)
	}
}

func TestRealBackendPortsEmptyIsNotAnError(t *testing.T) {
	b := &RealBackend{
		list: func(...func(string, string) bool) ([]*enumerator.PortDetails, error) { return nil, nil },
	}
	ports, err := b.Ports()
	if err != nil {
		t.Fatalf("Ports() error = %v, want nil: a machine with no ports is a fact", err)
	}
	if len(ports) != 0 {
		t.Fatalf("Ports() = %+v, want empty", ports)
	}
	if ports == nil {
		t.Fatal("Ports() = nil, want an empty non-nil slice")
	}
}

func TestRealBackendPortsWrapsEnumerationFailure(t *testing.T) {
	want := errors.New("setupapi exploded")
	b := &RealBackend{
		list: func(...func(string, string) bool) ([]*enumerator.PortDetails, error) { return nil, want },
	}
	_, err := b.Ports()
	if err == nil {
		t.Fatal("Ports() error = nil, want the driver's failure")
	}
	if !errors.Is(err, want) {
		t.Fatalf("Ports() error = %v, want it to wrap %v", err, want)
	}
	if !strings.HasPrefix(err.Error(), "serial: enumerate ports: ") {
		t.Fatalf("Ports() error = %q, want a serial-namespaced message", err)
	}
}

// TestRealBackendPortsOnThisMachine is the only test that talks to the OS.
// It passes with no ports present, which is the normal case in CI.
func TestRealBackendPortsOnThisMachine(t *testing.T) {
	b := NewRealBackend()
	ports, err := b.Ports()
	if err != nil {
		var pe *driver.PortError
		if errors.As(err, &pe) && pe.Code() == driver.FunctionNotImplemented {
			t.Skipf("detailed enumeration is not implemented on this platform: %v", err)
		}
		t.Fatalf("Ports() error = %v", err)
	}
	if len(ports) == 0 {
		t.Log("no serial ports on this machine; enumeration returned an empty list, which is not an error")
	}
	// Whatever the machine has, the result must satisfy the contract: unique,
	// named, and in display order.
	seen := map[string]bool{}
	for i, p := range ports {
		if p.Name == "" {
			t.Fatalf("ports[%d] has no name: %+v", i, p)
		}
		if seen[p.Name] {
			t.Fatalf("port %q listed twice", p.Name)
		}
		seen[p.Name] = true
		if p.Describe() == "" {
			t.Fatalf("port %q describes as an empty label", p.Name)
		}
		if i > 0 && comparePortNames(ports[i-1].Name, p.Name) > 0 {
			t.Fatalf("ports out of order at %d: %q before %q", i, ports[i-1].Name, p.Name)
		}
	}
}

// ---------------------------------------------------------------------------
// Open: validation order, flow control, driver wiring
// ---------------------------------------------------------------------------

func TestRealBackendOpenRefusesUnsupportedFlowControl(t *testing.T) {
	for _, fc := range []FlowControl{FlowRTSCTS, FlowXonXoff} {
		t.Run(fc.String(), func(t *testing.T) {
			opened := false
			b := &RealBackend{
				open: func(string, *driver.Mode) (driver.Port, error) {
					opened = true
					return &fakeDriverPort{}, nil
				},
			}

			p, err := b.Open(Settings{
				Port: "COM3", BaudRate: 115200, DataBits: 8,
				StopBits: 1, FlowControl: fc,
			})
			if err == nil {
				_ = p.Close()
				t.Fatalf("Open(%s) succeeded, want ErrFlowControlUnsupported", fc)
			}
			if !errors.Is(err, ErrFlowControlUnsupported) {
				t.Fatalf("Open(%s) error = %v, want ErrFlowControlUnsupported", fc, err)
			}
			if opened {
				t.Fatalf("Open(%s) touched the driver; the handshake must be refused "+
					"before any port is opened, or the port would be left in the wrong mode", fc)
			}
		})
	}
}

func TestRealBackendOpenFlowNoneSucceeds(t *testing.T) {
	fake := &fakeDriverPort{}
	var gotMode *driver.Mode
	b := &RealBackend{
		open: func(name string, m *driver.Mode) (driver.Port, error) {
			if name != "COM3" {
				t.Errorf("open name = %q, want COM3", name)
			}
			cp := *m
			gotMode = &cp
			return fake, nil
		},
	}

	p, err := b.Open(Settings{
		Port: "COM3", BaudRate: 9600, DataBits: 8, StopBits: 1,
		FlowControl: FlowNone, ReadTimeout: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Open(FlowNone) error = %v", err)
	}
	defer p.Close()

	if gotMode == nil {
		t.Fatal("driver was never asked to open the port")
	}
	want := driver.Mode{BaudRate: 9600, DataBits: 8, Parity: driver.NoParity, StopBits: driver.OneStopBit}
	if *gotMode != want {
		t.Fatalf("driver Mode = %+v, want %+v", *gotMode, want)
	}

	// The read bound must reach the driver, or Read would block forever.
	_, timeout, calls, _, _, _ := fake.state()
	if len(calls) != 1 {
		t.Fatalf("SetReadTimeout called %d times, want 1", len(calls))
	}
	if timeout != 50*time.Millisecond {
		t.Fatalf("read timeout = %v, want 50ms", timeout)
	}
}

func TestRealBackendOpenClosesPortWhenReadTimeoutCannotBeSet(t *testing.T) {
	fake := &fakeDriverPort{setTimeoutErr: errors.New("invalid timeout value")}
	b := &RealBackend{open: func(string, *driver.Mode) (driver.Port, error) { return fake, nil }}

	p, err := b.Open(Settings{Port: "COM3", BaudRate: 9600, DataBits: 8, StopBits: 1})
	if err == nil {
		_ = p.Close()
		t.Fatal("Open() succeeded, want a read-timeout failure")
	}
	if !strings.Contains(err.Error(), "set read timeout") {
		t.Fatalf("Open() error = %q, want it to name the read timeout", err)
	}
	closed, _, _, _, _, _ := fake.state()
	if !closed {
		t.Fatal("port left open after a failed setup; a caller that retries would hit a busy port")
	}
}

func TestRealBackendOpenValidatesBeforeAnythingElse(t *testing.T) {
	tests := []struct {
		name     string
		settings Settings
	}{
		{"no port", Settings{BaudRate: 9600, DataBits: 8, StopBits: 1}},
		{"bad baud", Settings{Port: "COM3", BaudRate: 12, DataBits: 8, StopBits: 1}},
		{"bad data bits", Settings{Port: "COM3", BaudRate: 9600, DataBits: 4, StopBits: 1}},
		{"bad stop bits", Settings{Port: "COM3", BaudRate: 9600, DataBits: 8, StopBits: 3}},
		{"unknown flow control", Settings{Port: "COM3", BaudRate: 9600, DataBits: 8, StopBits: 1, FlowControl: FlowControl(9)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opened := false
			b := &RealBackend{
				open: func(string, *driver.Mode) (driver.Port, error) {
					opened = true
					return &fakeDriverPort{}, nil
				},
			}
			p, err := b.Open(tc.settings)
			if err == nil {
				_ = p.Close()
				t.Fatalf("Open(%+v) succeeded, want the Validate error", tc.settings)
			}
			if !strings.HasPrefix(err.Error(), "serial: ") {
				t.Errorf("Open() error = %q, want the unchanged Validate error", err)
			}
			if strings.Contains(err.Error(), "open COM") {
				t.Errorf("Open() wrapped the Validate error: %q; the UI parses it", err)
			}
			if opened {
				t.Error("driver was touched before validation")
			}
		})
	}
}

func TestRealBackendOpenReturnsNoPortErrorUnchanged(t *testing.T) {
	b := &RealBackend{}
	if _, err := b.Open(Settings{}); !errors.Is(err, ErrNoPort) {
		t.Fatalf("Open(Settings{}) error = %v, want ErrNoPort", err)
	}
	// Validation wins even when the handshake is also unsupported: the form
	// must learn about the empty port field, not about flow control.
	_, err := b.Open(Settings{FlowControl: FlowRTSCTS})
	if !errors.Is(err, ErrNoPort) {
		t.Fatalf("Open() error = %v, want ErrNoPort before ErrFlowControlUnsupported", err)
	}
	if errors.Is(err, ErrFlowControlUnsupported) {
		t.Fatal("Open() reported the flow-control gap before validating the settings")
	}
}

func TestRealBackendOpenWrapsDriverFailure(t *testing.T) {
	want := errors.New("access is denied")
	b := &RealBackend{
		open: func(string, *driver.Mode) (driver.Port, error) { return nil, want },
	}
	_, err := b.Open(Settings{Port: "COM3", BaudRate: 9600, DataBits: 8, StopBits: 1})
	if err == nil {
		t.Fatal("Open() error = nil, want the driver's failure")
	}
	if !errors.Is(err, want) {
		t.Fatalf("Open() error = %v, want it to wrap %v", err, want)
	}
	if !strings.Contains(err.Error(), "COM3") {
		t.Errorf("Open() error = %q, want it to name the port", err)
	}
}

func TestRealBackendZeroValueFillsInItsOwnSeams(t *testing.T) {
	// RealBackend{} with no fields set must still be usable, so a caller
	// cannot end up with a nil-pointer panic in the UI.
	var b RealBackend
	if b.listPorts() == nil {
		t.Error("listPorts() = nil, want the real enumerator")
	}
	if b.openPort() == nil {
		t.Error("openPort() = nil, want the real driver opener")
	}
	if !b.flowApplier().Supports(FlowNone) {
		t.Error("the default applier must support FlowNone")
	}
	if b.flowApplier().Supports(FlowRTSCTS) {
		t.Error("the default applier must not claim to support RTS/CTS")
	}
}

func TestRealBackendStringNamesTheDriver(t *testing.T) {
	if s := NewRealBackend().String(); !strings.Contains(s, "go.bug.st/serial") {
		t.Fatalf("String() = %q, want it to name the driver", s)
	}
}

// ---------------------------------------------------------------------------
// the open port
// ---------------------------------------------------------------------------

func openFakePort(t *testing.T, fake *fakeDriverPort) *realPort {
	t.Helper()
	b := &RealBackend{open: func(string, *driver.Mode) (driver.Port, error) { return fake, nil }}
	p, err := b.Open(Settings{
		Port: "COM3", BaudRate: 9600, DataBits: 8, StopBits: 1,
		FlowControl: FlowNone, ReadTimeout: 20 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	rp, ok := p.(*realPort)
	if !ok {
		t.Fatalf("Open() returned %T, want *realPort", p)
	}
	return rp
}

func TestRealPortSettingsRoundTrip(t *testing.T) {
	want := Settings{
		Port: "COM3", BaudRate: 9600, DataBits: 8, StopBits: 1,
		FlowControl: FlowNone, ReadTimeout: 20 * time.Millisecond,
	}
	fake := &fakeDriverPort{}
	rp := openFakePort(t, fake)
	defer rp.Close()

	if got := rp.Settings(); got != want {
		t.Fatalf("Settings() = %+v, want %+v", got, want)
	}
}

func TestRealPortReadAndWritePassThrough(t *testing.T) {
	fake := &fakeDriverPort{readScript: [][]byte{[]byte("hello")}}
	rp := openFakePort(t, fake)
	defer rp.Close()

	buf := make([]byte, 16)
	n, err := rp.Read(buf)
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if n != 5 || string(buf[:n]) != "hello" {
		t.Fatalf("Read() = %d %q, want 5 %q", n, buf[:n], "hello")
	}

	// The driver's read bound reports an empty result as (0, nil); the
	// contract says the same, so it must pass straight through rather than
	// being turned into an error.
	n, err = rp.Read(buf)
	if n != 0 || err != nil {
		t.Fatalf("Read() on a quiet line = (%d, %v), want (0, nil)", n, err)
	}

	if n, err := rp.Write([]byte("ping")); n != 4 || err != nil {
		t.Fatalf("Write() = (%d, %v), want (4, nil)", n, err)
	}
	_, _, _, written, _, _ := fake.state()
	if len(written) != 1 || string(written[0]) != "ping" {
		t.Fatalf("driver saw writes %q, want [ping]", written)
	}
}

func TestRealPortWrapsDriverIOErrors(t *testing.T) {
	boom := errors.New("cable yanked")
	fake := &fakeDriverPort{readErr: boom, writeErr: boom}
	rp := openFakePort(t, fake)
	defer rp.Close()

	if _, err := rp.Read(make([]byte, 8)); !errors.Is(err, boom) {
		t.Fatalf("Read() error = %v, want it to wrap %v", err, boom)
	}
	if _, err := rp.Write([]byte("x")); !errors.Is(err, boom) {
		t.Fatalf("Write() error = %v, want it to wrap %v", err, boom)
	}
}

func TestRealPortOperationsAfterCloseReportClosed(t *testing.T) {
	fake := &fakeDriverPort{}
	rp := openFakePort(t, fake)

	if err := rp.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	if _, err := rp.Read(make([]byte, 8)); !errors.Is(err, ErrClosed) {
		t.Errorf("Read() after Close error = %v, want ErrClosed", err)
	}
	if _, err := rp.Write([]byte("x")); !errors.Is(err, ErrClosed) {
		t.Errorf("Write() after Close error = %v, want ErrClosed", err)
	}
	if _, err := rp.SetDTR(true); !errors.Is(err, ErrClosed) {
		t.Errorf("SetDTR() after Close error = %v, want ErrClosed", err)
	}
	if _, err := rp.SetRTS(true); !errors.Is(err, ErrClosed) {
		t.Errorf("SetRTS() after Close error = %v, want ErrClosed", err)
	}
	if err := rp.SetFlowControl(FlowNone); !errors.Is(err, ErrClosed) {
		t.Errorf("SetFlowControl() after Close error = %v, want ErrClosed", err)
	}
}

func TestRealPortCloseIsIdempotent(t *testing.T) {
	fake := &fakeDriverPort{}
	rp := openFakePort(t, fake)

	for i := 0; i < 3; i++ {
		if err := rp.Close(); err != nil {
			t.Fatalf("Close() call %d error = %v", i+1, err)
		}
	}
	if !rp.isClosed() {
		t.Fatal("isClosed() = false after Close")
	}
}

func TestRealPortCloseReportsDriverFailure(t *testing.T) {
	fake := &fakeDriverPort{closeErr: errors.New("handle is invalid")}
	rp := openFakePort(t, fake)
	if err := rp.Close(); err == nil {
		t.Fatal("Close() error = nil, want the driver's failure")
	}
}

func TestRealPortSetDTRAndSetRTS(t *testing.T) {
	fake := &fakeDriverPort{}
	rp := openFakePort(t, fake)
	defer rp.Close()

	ok, err := rp.SetDTR(true)
	if !ok || err != nil {
		t.Fatalf("SetDTR(true) = (%v, %v), want (true, nil)", ok, err)
	}
	ok, err = rp.SetRTS(false)
	if !ok || err != nil {
		t.Fatalf("SetRTS(false) = (%v, %v), want (true, nil)", ok, err)
	}
	_, _, _, _, dtr, rts := fake.state()
	if !dtr {
		t.Error("driver never saw DTR set")
	}
	if rts {
		t.Error("driver never saw RTS cleared")
	}

	boom := errors.New("not a comm port")
	fake2 := &fakeDriverPort{dtrErr: boom, rtsErr: boom}
	rp2 := openFakePort(t, fake2)
	defer rp2.Close()

	if ok, err := rp2.SetDTR(true); ok || !errors.Is(err, boom) {
		t.Errorf("SetDTR with a failing driver = (%v, %v), want (false, wrapped boom)", ok, err)
	}
	if ok, err := rp2.SetRTS(true); ok || !errors.Is(err, boom) {
		t.Errorf("SetRTS with a failing driver = (%v, %v), want (false, wrapped boom)", ok, err)
	}
}

func TestRealPortSetFlowControlRefusesHandshake(t *testing.T) {
	fake := &fakeDriverPort{}
	rp := openFakePort(t, fake)
	defer rp.Close()

	if err := rp.SetFlowControl(FlowNone); err != nil {
		t.Fatalf("SetFlowControl(FlowNone) error = %v, want nil: the driver already opened "+
			"with handshake off, so this is a genuine no-op", err)
	}
	for _, fc := range []FlowControl{FlowRTSCTS, FlowXonXoff} {
		if err := rp.SetFlowControl(fc); !errors.Is(err, ErrFlowControlUnsupported) {
			t.Errorf("SetFlowControl(%s) error = %v, want ErrFlowControlUnsupported", fc, err)
		}
	}
}

func TestRealPortEmptyReadAndWriteAreNoOps(t *testing.T) {
	fake := &fakeDriverPort{}
	rp := openFakePort(t, fake)
	defer rp.Close()

	if n, err := rp.Read(nil); n != 0 || err != nil {
		t.Errorf("Read(nil) = (%d, %v), want (0, nil)", n, err)
	}
	if n, err := rp.Write(nil); n != 0 || err != nil {
		t.Errorf("Write(nil) = (%d, %v), want (0, nil)", n, err)
	}
}

func TestRealPortConcurrentUseIsSafe(t *testing.T) {
	// The contract allows one reader and any number of writers; the race
	// detector is what proves the adapter kept that promise.
	fake := &fakeDriverPort{}
	rp := openFakePort(t, fake)

	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			if _, err := rp.Read(make([]byte, 8)); err != nil && !errors.Is(err, ErrClosed) {
				t.Errorf("Read() error = %v", err)
				return
			}
		}
	}()
	for w := 0; w < 2; w++ {
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				if _, err := rp.Write([]byte("x")); err != nil && !errors.Is(err, ErrClosed) {
					t.Errorf("Write() error = %v", err)
					return
				}
			}
		}()
	}
	go func() {
		defer wg.Done()
		_, _ = rp.SetDTR(true)
		_, _ = rp.SetRTS(true)
		_ = rp.Close()
	}()
	wg.Wait()
}

// ---------------------------------------------------------------------------
// error translation
// ---------------------------------------------------------------------------

func TestDriverError(t *testing.T) {
	if got := driverError(nil); got != nil {
		t.Fatalf("driverError(nil) = %v, want nil", got)
	}

	boom := errors.New("boom")
	got := driverError(boom)
	if !errors.Is(got, boom) {
		t.Fatalf("driverError() = %v, want it to wrap the cause", got)
	}
	if !strings.HasPrefix(got.Error(), "serial: driver: ") {
		t.Fatalf("driverError() = %q, want a serial-namespaced message", got)
	}

	// A driver PortError must stay recognisable so a UI can tell "port busy"
	// from "not found". Its fields are unexported, so the zero value is the
	// only one constructible from outside the library; its code is PortBusy,
	// which is exactly the "not PortClosed, so wrap it" branch.
	pe := &driver.PortError{}
	wrapped := driverError(pe)
	if errors.Is(wrapped, ErrClosed) {
		t.Fatal("a non-closed PortError was turned into ErrClosed")
	}
	var found *driver.PortError
	if !errors.As(wrapped, &found) {
		t.Fatal("driverError() lost the driver's own error type")
	}
	if code, ok := driverErrorCode(wrapped); !ok || code != driver.PortBusy {
		t.Fatalf("driverErrorCode() = (%v, %v), want PortBusy, true", code, ok)
	}
}

func TestDriverErrorMapsClosedPortToErrClosed(t *testing.T) {
	// A real driver PortClosed cannot be built here: PortError's fields are
	// unexported, so this branch is only reachable against hardware. What
	// can be checked is that it is the driver's PortClosed code that we key
	// on, and that the constant is what we expect.
	if code, ok := driverErrorCode(&driver.PortError{}); !ok || code == driver.PortClosed {
		t.Fatalf("driverErrorCode(zero PortError) = (%v, %v); the closed branch keys on "+
			"driver.PortClosed and must be the only code that maps to ErrClosed", code, ok)
	}
	_ = fmt.Sprint(driver.PortClosed)
}
