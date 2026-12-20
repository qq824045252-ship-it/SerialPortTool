// Package serial defines the hardware-independent contract the serial
// assistant is built on: the settings that describe a connection, the
// information a port list carries, the states a session moves through, and
// the Port interface every backend implements.
//
// Nothing in this package touches hardware. A backend wraps a real driver
// (go.bug.st/serial) or a mock, so the UI, the protocol codecs and the tests
// all depend on this contract instead of a driver.
package serial

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// FlowControl names the handshake a connection asks for. The go.bug.st/serial
// driver exposes no flow-control switch, so a backend applies these itself;
// see the flowcontrol package.
type FlowControl int

const (
	FlowNone FlowControl = iota
	FlowRTSCTS
	FlowXonXoff
)

func (f FlowControl) String() string {
	switch f {
	case FlowRTSCTS:
		return "RTS/CTS"
	case FlowXonXoff:
		return "XON/XOFF"
	default:
		return "None"
	}
}

// FlowControls lists the choices a settings form offers, in a stable order.
var FlowControls = []FlowControl{FlowNone, FlowRTSCTS, FlowXonXoff}

// Parity names the parity check a connection applies to each frame.
type Parity int

const (
	ParityNone Parity = iota
	ParityOdd
	ParityEven
)

func (p Parity) String() string {
	switch p {
	case ParityOdd:
		return "Odd"
	case ParityEven:
		return "Even"
	default:
		return "None"
	}
}

// Parities lists the choices a settings form offers, in a stable order.
var Parities = []Parity{ParityNone, ParityOdd, ParityEven}

// DataBits is the number of data bits per frame: 5, 6, 7 or 8.
type DataBits int

// StopBits is the number of stop bits per frame: 1 or 2.
type StopBits int

// ModemLineInitial selects the level a backend drives DTR or RTS to when it
// opens a port. ModemKeep leaves the driver's own startup behaviour alone.
type ModemLineInitial int

const (
	ModemKeep ModemLineInitial = iota
	ModemLow
	ModemHigh
)

func (m ModemLineInitial) String() string {
	switch m {
	case ModemLow:
		return "Low"
	case ModemHigh:
		return "High"
	default:
		return "Keep"
	}
}

// Settings are the connection parameters a user chooses before opening a
// port. The zero value is not a valid connection; Validate reports why.
type Settings struct {
	Port        string
	BaudRate    int
	DataBits    DataBits
	Parity      Parity
	StopBits    StopBits
	FlowControl FlowControl
	// InitialDTR and InitialRTS set the modem lines right after open. Keep
	// leaves the driver's default (asserted on Windows, unchanged elsewhere),
	// which may glitch some USB adapters on the open edge.
	InitialDTR ModemLineInitial
	InitialRTS ModemLineInitial
	// AutoReconnect lets a session enter StateReconnecting after an unexpected
	// read error and reopen the same physical port (matched by StableID).
	AutoReconnect bool
	// ReadTimeout bounds a single blocking Read, so a read loop can notice a
	// close or a cancelled context. Zero means DefaultReadTimeout.
	ReadTimeout time.Duration
}

// DefaultReadTimeout bounds a read when Settings leaves ReadTimeout unset.
const DefaultReadTimeout = 300 * time.Millisecond

// CommonBaudRates are the rates a settings form offers first.
var CommonBaudRates = []int{
	1200, 2400, 4800, 9600, 19200, 38400,
	57600, 115200, 230400, 460800, 921600, 1000000,
	1500000, 2000000, 3000000,
}

// IntervalSetter is an optional interface implemented by ports that support
// dynamic telemetry emission rates (such as VirtualPort).
type IntervalSetter interface {
	SetInterval(d time.Duration)
	Interval() time.Duration
}

// ErrNoPort reports an attempt to use a session that names no port.
var ErrNoPort = errors.New("serial: no port selected")

// ErrNotOpen reports use of a connection that is not open.
var ErrNotOpen = errors.New("serial: port is not open")

// ErrClosed reports use of a connection that has been closed.
var ErrClosed = errors.New("serial: port is closed")

// Validate reports whether the settings can open a connection, naming the
// first field that cannot. It is the single rule both the UI form and a
// backend consult, so a form that accepts settings always opens them.
func (s Settings) Validate() error {
	if strings.TrimSpace(s.Port) == "" {
		return ErrNoPort
	}
	switch s.BaudRate {
	case 0:
		return fmt.Errorf("serial: baud rate is not set for %s", s.Port)
	case -1:
		return nil // -1 asks the driver for its default rate.
	default:
		if s.BaudRate < 50 || s.BaudRate > 12000000 {
			return fmt.Errorf("serial: baud rate %d is out of range 50..12000000", s.BaudRate)
		}
	}
	switch s.DataBits {
	case 5, 6, 7, 8:
	default:
		return fmt.Errorf("serial: data bits %d must be 5, 6, 7 or 8", int(s.DataBits))
	}
	switch s.StopBits {
	case 1, 2:
	default:
		return fmt.Errorf("serial: stop bits %d must be 1 or 2", int(s.StopBits))
	}
	switch s.FlowControl {
	case FlowNone, FlowRTSCTS, FlowXonXoff:
	default:
		return fmt.Errorf("serial: unknown flow control %d", int(s.FlowControl))
	}
	switch s.InitialDTR {
	case ModemKeep, ModemLow, ModemHigh:
	default:
		return fmt.Errorf("serial: unknown initial DTR level %d", int(s.InitialDTR))
	}
	switch s.InitialRTS {
	case ModemKeep, ModemLow, ModemHigh:
	default:
		return fmt.Errorf("serial: unknown initial RTS level %d", int(s.InitialRTS))
	}
	return nil
}

// Timeout is the read bound a backend applies, filling in the default.
func (s Settings) Timeout() time.Duration {
	if s.ReadTimeout <= 0 {
		return DefaultReadTimeout
	}
	return s.ReadTimeout
}

// String names the settings the way a status line shows them.
func (s Settings) String() string {
	return fmt.Sprintf("%s %d %d%s%d %s",
		s.Port, s.BaudRate, int(s.DataBits), s.Parity, int(s.StopBits), s.FlowControl)
}

// PortInfo describes one serial port for a port list. Fields a platform
// cannot supply stay empty; Describe falls back to what is known.
type PortInfo struct {
	Name string
	// Description is the human label, such as a USB product string.
	Description string
	// IsUSB reports a USB serial adapter rather than an onboard port.
	IsUSB bool
	// VID and PID are the USB identifiers, hex without a prefix, empty when
	// the port is not USB or the platform does not report them.
	VID string
	PID string
	// Manufacturer and Product come from the USB descriptors.
	Manufacturer string
	Product      string
	// SerialNumber is the adapter's own serial, empty when not reported.
	SerialNumber string
	// StableID identifies the physical device across renumbering. On Linux it
	// is the /dev/serial/by-id link when one exists, else the resolved
	// /sys/class/tty/<name>/device path; other platforms leave it empty and
	// callers fall back to Name.
	StableID string
}

// Describe returns the label a port list shows: the USB description when
// there is one, the VID:PID of a USB port without one, and the port name
// itself otherwise, so no row is ever blank.
func (p PortInfo) Describe() string {
	for _, s := range []string{p.Description, p.Product} {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	if p.IsUSB && p.VID != "" && p.PID != "" {
		return strings.ToUpper(p.VID) + ":" + strings.ToUpper(p.PID)
	}
	return p.Name
}

// Port is one open connection, read and written through. Read blocks until
// at least one byte arrives or the read bound passes, and returns an error
// only when the connection is gone; a timeout that returns no bytes is
// reported as (0, nil) so a read loop can poll without treating a quiet line
// as a failure.
//
// Implementations are used by one reader and any number of writers, and
// must be safe for that use. Close is idempotent.
type Port interface {
	// Settings returns the settings the connection was opened with.
	Settings() Settings
	// Read fills p with received bytes. It returns (0, nil) when the bound
	// passes with nothing received.
	Read(p []byte) (int, error)
	// Write sends p and returns how many bytes went out.
	Write(p []byte) (int, error)
	// SetDTR and SetRTS drive the modem control lines. They report whether
	// the line was driven; a backend whose hardware ignores them may report
	// false with no error, so a UI need not show a control it cannot set.
	SetDTR(on bool) (ok bool, err error)
	SetRTS(on bool) (ok bool, err error)
	// Close releases the port. It is safe to call more than once.
	Close() error
}

// Enumerator lists the ports a machine has.
type Enumerator interface {
	// Ports returns the ports available now. A machine with none returns an
	// empty slice, not an error: an empty list is a fact, not a failure.
	Ports() ([]PortInfo, error)
}

// Opener opens a connection from Settings.
type Opener interface {
	Open(Settings) (Port, error)
}

// Backend is a whole driver: it enumerates ports and opens them.
type Backend interface {
	Enumerator
	Opener
}
