package serial

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	driver "go.bug.st/serial"
	"go.bug.st/serial/enumerator"
)

// This file is the hardware half of the package: the Backend that talks to
// real serial ports through go.bug.st/serial v1.8.0.
//
// Two facts about that driver shape everything below, and both were read out
// of the module source rather than assumed:
//
//  1. serial.Mode has no flow-control field. There is no public switch, and
//     both platform backends actively DISABLE hardware handshake when they
//     open a port. See the flowControlApplier doc comment for the exact
//     constants and the exact follow-up work.
//
//  2. The driver's Port interface does have SetReadTimeout(time.Duration),
//     which is what makes our bounded Read contract reachable at all. See
//     driverReadTimeout for the one sharp edge in it.

// ErrFlowControlUnsupported reports that a handshake was asked for which this
// backend cannot program. Callers test for it with errors.Is to grey the
// RTS/CTS and XON/XOFF choices out of a settings form; opening the port
// without the requested handshake would be worse than refusing, because the
// driver leaves hardware flow control off and the peer then stalls the link
// (assessment risk R2).
var ErrFlowControlUnsupported = errors.New("serial: hardware flow control is not implemented by the go.bug.st/serial backend")

// driverReadTimeoutFloor is the smallest read bound handed to the driver.
//
// WHY: the driver's Windows timeout path truncates to whole milliseconds
// (serial_windows.go:320-331, `ms := timeout.Milliseconds()`), and a zero
// ReadTotalTimeoutConstant makes ReadFile return immediately. A sub-millisecond
// Settings.ReadTimeout would therefore turn a read loop into a spin that never
// yields. One millisecond is the smallest bound that still behaves like a wait.
const driverReadTimeoutFloor = time.Millisecond

// RealBackend enumerates and opens real serial ports.
//
// The zero value is usable: it talks to go.bug.st/serial. The unexported
// function fields are seams so a test can drive the whole Open and Ports path
// — including the port wrapper — with no hardware present. Production code
// should use NewRealBackend and leave the fields alone.
type RealBackend struct {
	list func(...func(vid, pid string) bool) ([]*enumerator.PortDetails, error)
	open func(portName string, mode *driver.Mode) (driver.Port, error)
	flow flowControlApplier
}

// NewRealBackend returns a backend driving the real go.bug.st/serial driver.
func NewRealBackend() *RealBackend { return &RealBackend{} }

func (b *RealBackend) listPorts() func(...func(vid, pid string) bool) ([]*enumerator.PortDetails, error) {
	if b.list != nil {
		return b.list
	}
	return enumerator.GetDetailedPortsList
}

func (b *RealBackend) openPort() func(string, *driver.Mode) (driver.Port, error) {
	if b.open != nil {
		return b.open
	}
	return driver.Open
}

func (b *RealBackend) flowApplier() flowControlApplier {
	if b.flow != nil {
		return b.flow
	}
	return unavailableFlowControl{}
}

// Ports returns the serial ports this machine has, ordered for display.
//
// A machine with no serial ports yields an empty list and a nil error: that
// is a fact about the machine, not a failure, and the Enumerator contract says
// so. Only a driver-level failure is reported as an error.
func (b *RealBackend) Ports() ([]PortInfo, error) {
	// NOTE (assessment risk R6): GetDetailedPortsList takes variadic
	// "active USB probe filters". Passing none is the safe default and is
	// deliberate — active probing talks to a device over USB control
	// transfers to read its iProduct/iManufacturer strings, which can make
	// some adapters misbehave while it happens. The library's own doc says
	// "Active USB probing is disabled by default" (enumerator.go:41-47), and
	// with probing off Manufacturer and Product stay empty. PortInfo.Describe
	// is written for exactly that: it falls back to the VID:PID of a USB port
	// and to the port name otherwise, so no row is ever blank.
	details, err := b.listPorts()()
	if err != nil {
		return nil, fmt.Errorf("serial: enumerate ports: %w", err)
	}
	return portInfos(details), nil
}

// SupportsFlowControl reports whether the driver's applier can program the mode.
func (b *RealBackend) SupportsFlowControl(_ string, flow FlowControl) bool {
	return b.flowApplier().Supports(flow)
}

// Open connects to the port named by the settings.
//
// It refuses, in this order: settings that do not Validate (the error is
// returned unchanged, because the settings form parses it), a handshake this
// backend cannot program, then whatever the driver says. The handshake check
// runs BEFORE the driver is touched so a refused request never briefly opens a
// port in the wrong mode.
func (b *RealBackend) Open(s Settings) (Port, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}

	applier := b.flowApplier()
	if !applier.Supports(s.FlowControl) {
		return nil, fmt.Errorf("serial: open %s: %w", s.Port, ErrFlowControlUnsupported)
	}

	sp, err := b.openPort()(s.Port, toDriverMode(s))
	if err != nil {
		return nil, fmt.Errorf("serial: open %s at %d baud: %w", s.Port, s.EffectiveBaudRate(), err)
	}

	if err := sp.SetReadTimeout(driverReadTimeout(s)); err != nil {
		// The port is open but unusable at our read bound; drop it rather
		// than hand back a connection whose Read would block forever.
		_ = sp.Close()
		return nil, fmt.Errorf("serial: set read timeout on %s: %w", s.Port, err)
	}

	if err := applier.Apply(sp, s.FlowControl); err != nil {
		_ = sp.Close()
		return nil, fmt.Errorf("serial: open %s: %w", s.Port, err)
	}

	initialDTR, initialRTS := runtime.GOOS == "windows", runtime.GOOS == "windows"
	if s.InitialDTR != ModemKeep {
		initialDTR = s.InitialDTR == ModemHigh
		if err := sp.SetDTR(initialDTR); err != nil {
			_ = sp.Close()
			return nil, fmt.Errorf("serial: set initial DTR on %s: %w", s.Port, driverError(err))
		}
	}
	if s.InitialRTS != ModemKeep {
		initialRTS = s.InitialRTS == ModemHigh
		if err := sp.SetRTS(initialRTS); err != nil {
			_ = sp.Close()
			return nil, fmt.Errorf("serial: set initial RTS on %s: %w", s.Port, driverError(err))
		}
	}

	return &realPort{settings: s, port: sp, flow: applier, initialDTR: initialDTR, initialRTS: initialRTS}, nil
}

// String names the backend in a log line.
func (b *RealBackend) String() string { return "RealBackend(go.bug.st/serial v1.8.0)" }

// The whole driver contract and the port contract, checked at compile time so
// this file cannot drift from port.go unnoticed.
var (
	_ Backend = (*RealBackend)(nil)
	_ Port    = (*realPort)(nil)
)

// ---------------------------------------------------------------------------
// Flow control: the gap, and the seam that will close it
// ---------------------------------------------------------------------------

// flowControlApplier is where hardware handshake control belongs.
//
// WHY it exists at all: go.bug.st/serial v1.8.0 exposes no flow-control
// switch. serial.Mode is exactly
//
//	BaudRate int; DataBits int; Parity Parity; StopBits StopBits;
//	InitialStatusBits *ModemOutputBits      // serial.go:98-104
//
// and both platform backends explicitly turn handshake OFF while opening, so a
// port opened by this driver is always in "no hardware flow control" mode no
// matter what the caller would have liked. That is assessment gap G2, and it
// is also risk R2: the helpers that could change it are unexported, so
// reaching them is not possible from another package.
//
// A follow-up implements this interface once per platform and swaps it into
// RealBackend.flow; nothing else in the package has to change. Below is the
// exact work, with the constants as they appear in v1.8.0 source.
//
// WINDOWS — go.bug.st/serial@v1.8.0/serial_windows.go
//
// The handle is not exposed either, so this cannot be done through the driver
// at all: a platform file must open the port itself (windows.CreateFile on
// `\\.\COMx` with FILE_FLAG_OVERLAPPED, as nativeOpen does at line 370) or use
// the x/sys/windows ioctl surface, then GetCommState, OR in only these flags,
// and SetCommState back. Read the current DCB first and change nothing else:
// writing a field the driver never initialised is how a port stops opening at
// all (R2).
//
//	nativeOpen currently clears, at lines 412-417:
//	    params.Flags &^= dcbOutXCTSFlow    // 0x00000004  DCB.fOutxCtsFlow
//	    params.Flags &^= dcbOutXDSRFlow    // 0x00000008  DCB.fOutxDsrFlow
//	    params.Flags &^= dcbDSRSensitivity // 0x00000040  DCB.fDsrSensitivity
//	    params.Flags |= dcbTXContinueOnXOFF // 0x00000080  DCB.fTxContinueOnXoff
//	    params.Flags &^= dcbInX           // 0x00000200  DCB.fInX
//	    params.Flags &^= dcbOutX          // 0x00000100  DCB.fOutX
//	and at 399-400 clears the RTS control field, then sets DTR/RTS enable:
//	    params.Flags &= dcbDTRControlDisableMask // ^uint32(0x00000030)
//	    params.Flags &= dcbRTSControlDisableMask // ^uint32(0x00003000)
//	    params.Flags |= windows.DTR_CONTROL_ENABLE // 0x00000010
//	    params.Flags |= windows.RTS_CONTROL_ENABLE // 0x00001000
//
// The RTS control field constants are unexported (serial_windows.go:157-160):
//
//	dcbRTSControlDisableMask = ^uint32(0x00003000)
//	dcbRTSControlEnable      =  0x00001000   // RTS_CONTROL_ENABLE
//	dcbRTSControlHandshake   =  0x00002000   // RTS_CONTROL_HANDSHAKE
//	dcbRTSControlToggle      =  0x00003000   // RTS_CONTROL_TOGGLE
//
// So the change for RTS/CTS is: read the DCB, clear
// dcbRTSControlDisableMask then set dcbRTSControlHandshake, set dcbOutXCTSFlow,
// SetCommState, then GetCommState again and read the bits back to confirm. For
// XON/XOFF set dcbOutX and dcbInX (the driver already sets XonLim 2048,
// XoffLim 512, XonChar 17/DC1, XoffChar 19/DC3 at lines 421-424).
//
// TRAP worth writing down: once handshake is live, RealPort.SetDTR/SetRTS must
// not stay as they are. windowsPort.SetDTR and SetRTS (serial_windows.go:231
// and 269) do GetCommState, AND OUT the DTR/RTS control masks, and SetCommState
// — so the first SetRTS(true) after an RTS_CONTROL_HANDSHAKE open silently
// downgrades the port back to RTS_CONTROL_ENABLE. The applier has to own the
// DCB writes for the modem lines too, or SetRTS must refuse to touch a port
// using handshake.
//
// UNIX — go.bug.st/serial@v1.8.0/serial_unix.go
//
// Much easier, because the handle is a plain int the applier can ioctl, but
// it is still blocked: nativeOpen calls the unexported
// setTermSettingsCtsRts(false, settings) at line 242, and setRawMode clears
// unix.IXON, unix.IXOFF and unix.IXANY at lines 422-424. The applier must
// re-apply the bits after the port is open, which means the open path itself
// has to hand over the file descriptor.
//
//	setTermSettingsCtsRts (serial_unix.go:397-403, unexported):
//	    if enable { settings.Cflag |= tcCRTSCTS } else { settings.Cflag &^= tcCRTSCTS }
//
//	tcCRTSCTS is per-platform (all unexported):
//	    linux            const tcCRTSCTS uint32 = unix.CRTSCTS      // serial_linux.go:66
//	    darwin/amd64     const tcCRTSCTS uint64 = tcCCTS_OFLOW | tcCRTS_IFLOW
//	    darwin/386       const tcCRTSCTS uint32 = tcCCTS_OFLOW | tcCRTS_IFLOW
//	    freebsd, openbsd const tcCRTSCTS uint32 = tcCCTS_OFLOW
//
// So on unix: unix.IoctlGetTermios(fd, unix.TCGETS), set tcCRTSCTS in Cflag
// for RTS/CTS (or IXON|IXOFF in Iflag for XON/XOFF), unix.IoctlSetTermios.
// unixPort.Read also special-cases n == 0 as PortClosed, which matters when a
// peer holding CTS low starves the read: verify a 0-byte read still means
// "nothing yet" once handshake is on.
type flowControlApplier interface {
	// Supports reports whether Apply can program f. Open consults it before
	// touching hardware so a refused handshake never half-opens a port.
	Supports(f FlowControl) bool
	// Apply programs f onto an already-open driver port. It is only ever
	// called with a handshake Supports accepted.
	Apply(p driver.Port, f FlowControl) error
}

// unavailableFlowControl is the shipped applier: FlowNone only.
//
// FlowNone is not merely "unimplemented", it is provably already in effect —
// nativeOpen disables it on both platforms before handing the port back
// (serial_windows.go:412-417, serial_unix.go:242). So Apply is a genuine
// no-op for FlowNone and cannot be wrong.
type unavailableFlowControl struct{}

func (unavailableFlowControl) Supports(f FlowControl) bool { return f == FlowNone }

func (unavailableFlowControl) Apply(_ driver.Port, f FlowControl) error {
	if f == FlowNone {
		return nil
	}
	return fmt.Errorf("%w: %s", ErrFlowControlUnsupported, f)
}

// ---------------------------------------------------------------------------
// Settings translation
// ---------------------------------------------------------------------------

// toDriverMode translates our Settings into the driver's Mode.
//
// It is total over the values Settings.Validate accepts, so Open can call it
// straight after Validate without a second error path. Anything outside that
// set falls back to the driver's own defaults (8-N-1) rather than producing an
// invalid Mode.
func toDriverMode(s Settings) *driver.Mode {
	return &driver.Mode{
		BaudRate: s.EffectiveBaudRate(),
		DataBits: int(s.DataBits),
		Parity:   toDriverParity(s.Parity),
		StopBits: toDriverStopBits(s.StopBits),
		// InitialStatusBits stays nil on purpose. The driver then opens with
		// DTR and RTS asserted on Windows (serial_windows.go:401-403). Many
		// boards (ESP32, CH340, FTDI in Arduino-bootloader mode) drop out of
		// the bootloader on the DTR/RTS edge, so asserting them is the useful
		// default; realPort.SetDTR/SetRTS let a caller change them afterwards.
		InitialStatusBits: nil,
	}
}

// EffectiveBaudRate resolves Settings.BaudRate onto a rate the driver can
// actually program.
//
// Validate accepts -1 as "ask the driver for its default". That has no direct
// translation and is a trap if passed through: the driver casts it straight to
// uint32 for the Windows DCB (serial_windows.go:196), so -1 becomes
// 4294967295 and SetCommState fails; on Linux 0 is absent from baudrateMap, so
// it is treated as a "special" rate and set to Ispeed/Ospeed 0, which the
// kernel rejects. 9600 is the driver's own Windows default (CBR_9600, applied
// when Mode.BaudRate is 0 at line 193-197) and is valid on every platform, so
// that is what -1 means here.
//
// Settings() still reports the settings as asked for; this only decides what
// the wire is configured to.
func (s Settings) EffectiveBaudRate() int {
	if s.BaudRate < 0 {
		return 9600
	}
	return s.BaudRate
}

// toDriverParity maps our parity onto the driver's. Our contract has no
// mark/space, so those driver values are unreachable.
func toDriverParity(p Parity) driver.Parity {
	switch p {
	case ParityOdd:
		return driver.OddParity
	case ParityEven:
		return driver.EvenParity
	default:
		return driver.NoParity
	}
}

// toDriverStopBits maps our stop bits onto the driver's. The driver's
// OnePointFiveStopBits has no counterpart in our contract.
func toDriverStopBits(b StopBits) driver.StopBits {
	switch b {
	case 1:
		return driver.OneStopBit
	case 2:
		return driver.TwoStopBits
	default:
		return driver.OneStopBit
	}
}

// driverReadTimeout returns the bound to program into the driver: the
// settings' read timeout with the default filled in, never below
// driverReadTimeoutFloor.
func driverReadTimeout(s Settings) time.Duration {
	d := s.Timeout()
	if d < driverReadTimeoutFloor {
		return driverReadTimeoutFloor
	}
	return d
}

// ---------------------------------------------------------------------------
// Port enumeration
// ---------------------------------------------------------------------------

// portInfos maps driver details onto our port list, dropping the nil entries
// the driver can return and ordering the result.
//
// The mapping is deliberately thin: enumerator.PortDetails has no Description
// field, so Description is left empty and PortInfo.Describe does the rest,
// degrading to VID:PID for a USB port and to the port name otherwise. That is
// the behaviour R6 asks for when USB probing is off.
func portInfos(details []*enumerator.PortDetails) []PortInfo {
	out := make([]PortInfo, 0, len(details))
	for _, d := range details {
		if d == nil {
			continue
		}
		out = append(out, PortInfo{
			Name:         d.Name,
			Description:  "",
			IsUSB:        d.IsUSB,
			VID:          d.VID,
			PID:          d.PID,
			Manufacturer: d.Manufacturer,
			Product:      d.Product,
			SerialNumber: d.SerialNumber,
			StableID:     stableIDForPort(d.Name),
		})
	}
	sortPortInfos(out)
	return out
}

// sortPortInfos orders a port list by port name, in place.
//
// WHY not plain string order: a lexicographic sort puts COM10 before COM3 and
// /dev/ttyUSB10 before /dev/ttyUSB2, because '1' < '3' and < '9'. Every one of
// those names ends in a number, so comparing digit runs as numbers and
// everything else as text is what "sorted by name" means to a person looking at
// a dropdown. Case is folded so a mixed-case name does not jump the queue, and
// names that tie ignoring case fall back to raw byte order so the comparison
// stays total and the result does not depend on the driver's order.
func sortPortInfos(infos []PortInfo) {
	slices.SortFunc(infos, func(a, b PortInfo) int {
		if c := portRank(a) - portRank(b); c != 0 {
			return c
		}
		if c := comparePortNames(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
}

// portRank puts likely physical USB/Bluetooth adapters and by-id devices ahead
// of the onboard ttyS* range, so a Linux dropdown opens on the port a user
// actually plugged in. Ties keep numeric name order.
func portRank(p PortInfo) int {
	if strings.HasPrefix(p.StableID, "/dev/serial/by-id/") {
		return 0
	}
	base := p.Name
	if i := strings.LastIndexAny(base, "/\\"); i >= 0 {
		base = base[i+1:]
	}
	for _, prefix := range []string{"ttyUSB", "ttyACM", "rfcomm"} {
		if strings.HasPrefix(base, prefix) {
			return 0
		}
	}
	return 1
}

// comparePortNames returns -1, 0 or 1 for port name a versus b.
func comparePortNames(a, b string) int {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if isASCIIDigit(a[i]) && isASCIIDigit(b[j]) {
			si, sj := i, j
			for i < len(a) && isASCIIDigit(a[i]) {
				i++
			}
			for j < len(b) && isASCIIDigit(b[j]) {
				j++
			}
			if c := compareDigitRuns(a[si:i], b[sj:j]); c != 0 {
				return c
			}
			continue
		}
		if c := compareASCIIFolded(a[i], b[j]); c != 0 {
			return c
		}
		i++
		j++
	}
	// Whatever is left decides: a name that ran out first sorts first.
	switch {
	case len(a)-i < len(b)-j:
		return -1
	case len(a)-i > len(b)-j:
		return 1
	default:
		return 0
	}
}

// compareDigitRuns compares two runs of digits as numbers without parsing
// them, so a pathologically long run cannot overflow an int.
func compareDigitRuns(x, y string) int {
	x = strings.TrimLeft(x, "0")
	y = strings.TrimLeft(y, "0")
	if len(x) != len(y) {
		if len(x) < len(y) {
			return -1
		}
		return 1
	}
	return strings.Compare(x, y)
}

func isASCIIDigit(c byte) bool { return c >= '0' && c <= '9' }

func compareASCIIFolded(a, b byte) int {
	if a >= 'A' && a <= 'Z' {
		a += 'a' - 'A'
	}
	if b >= 'A' && b <= 'Z' {
		b += 'a' - 'A'
	}
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// ---------------------------------------------------------------------------
// The open port
// ---------------------------------------------------------------------------

// realPort adapts a driver port to our Port contract.
//
// One reader and any number of writers is the intended use, matching the
// driver's own concurrency guarantees: the driver serialises its handle and
// its mode changes internally, and the only state this struct adds is the
// close latch.
type realPort struct {
	settings   Settings
	port       driver.Port
	flow       flowControlApplier
	initialDTR bool
	initialRTS bool

	closed   atomic.Bool
	closeOne sync.Once
	closeErr error
}

// Settings returns the settings the connection was opened with, including a
// BaudRate of -1 if that is what was asked for. See EffectiveBaudRate for what
// the hardware was actually set to.
func (p *realPort) Settings() Settings { return p.settings }

// InitialModemLines reports the startup line state this port was opened with.
func (p *realPort) InitialModemLines() (bool, bool) {
	return p.initialDTR, p.initialRTS
}

// Read fills p with received bytes, returning (0, nil) when the read bound
// passes with nothing received.
//
// The bound comes from the driver's own SetReadTimeout, which realPort's
// constructor path programs at Open. On Windows that is
// SetCommTimeouts/ReadTotalTimeoutConstant in whole milliseconds and the
// driver reports expiry as a zero-byte success (serial_windows.go:102-113); on
// unix it is a select(2) deadline with the same zero-byte outcome
// (serial_unix.go:72-94). So the driver's timeout is genuinely a bound, not a
// fake one — but it is the driver's timeout, so a read only returns early when
// the line is genuinely quiet. Do not "fix" this with a watchdog goroutine:
// that leaks a goroutine per abandoned read and swallows bytes.
func (p *realPort) Read(b []byte) (int, error) {
	if p.isClosed() {
		return 0, ErrClosed
	}
	if len(b) == 0 {
		return 0, nil
	}
	n, err := p.port.Read(b)
	if err != nil {
		return n, driverError(err)
	}
	return n, nil
}

// Write sends p and returns how many bytes went out.
func (p *realPort) Write(b []byte) (int, error) {
	if p.isClosed() {
		return 0, ErrClosed
	}
	if len(b) == 0 {
		return 0, nil
	}
	n, err := p.port.Write(b)
	if err != nil {
		return n, driverError(err)
	}
	return n, nil
}

// SetDTR drives Data Terminal Ready.
//
// It reports true when the driver accepted the request. See the flow-control
// doc comment: on Windows the driver implements this by rewriting the DTR
// control bits in the DCB, which is why a future handshake implementation must
// take these lines over too.
func (p *realPort) SetDTR(on bool) (bool, error) {
	if p.isClosed() {
		return false, ErrClosed
	}
	if err := p.port.SetDTR(on); err != nil {
		return false, driverError(err)
	}
	return true, nil
}

// SetRTS drives Request To Send. See SetDTR.
func (p *realPort) SetRTS(on bool) (bool, error) {
	if p.isClosed() {
		return false, ErrClosed
	}
	if err := p.port.SetRTS(on); err != nil {
		return false, driverError(err)
	}
	return true, nil
}

// Close releases the port. It is safe to call more than once and reports the
// same result each time.
func (p *realPort) Close() error {
	p.closeOne.Do(func() {
		p.closed.Store(true)
		p.closeErr = p.port.Close()
	})
	return p.closeErr
}

func (p *realPort) isClosed() bool { return p.closed.Load() }

// SetFlowControl changes the handshake of an open port.
//
// It is the runtime half of the seam Open uses, and today it reports
// ErrFlowControlUnsupported for anything but FlowNone, so a UI can ask "may I
// switch this line to RTS/CTS?" and get a truthful no instead of a port that
// silently disagrees with the settings form.
//
// It is not part of the Port contract, so it is reached through a type
// assertion on *realPort.
//
// When a platform applier lands, this is the method that has to re-assert the
// handshake after a modem-line change: the driver's Windows SetDTR/SetRTS
// rewrite the DCB control bits (see the flowControlApplier doc comment) and
// would otherwise drop a live RTS_CONTROL_HANDSHAKE back to RTS_CONTROL_ENABLE
// the first time a UI toggles RTS.
func (p *realPort) SetFlowControl(f FlowControl) error {
	if p.isClosed() {
		return ErrClosed
	}
	if err := p.flow.Apply(p.port, f); err != nil {
		return fmt.Errorf("serial: %s: %w", p.settings.Port, err)
	}
	return nil
}

// driverError translates a driver error into ours. A port the driver considers
// closed becomes ErrClosed, so callers test one error for a connection that is
// gone however it ended. Anything else keeps the driver's own error as the
// wrapped cause, because its PortError text names the specific failure
// (busy, not found, invalid speed) that a UI should show.
func driverError(err error) error {
	if err == nil {
		return nil
	}
	if code, ok := driverErrorCode(err); ok && code == driver.PortClosed {
		return ErrClosed
	}
	return fmt.Errorf("serial: driver: %w", err)
}

// driverErrorCode reports the driver's own error classification. The library
// returns PortError both by value and by pointer depending on the site, so
// both shapes have to be recognised.
func driverErrorCode(err error) (driver.PortErrorCode, bool) {
	var ptr *driver.PortError
	if errors.As(err, &ptr) && ptr != nil {
		return ptr.Code(), true
	}
	var val driver.PortError
	if errors.As(err, &val) {
		return val.Code(), true
	}
	return 0, false
}
