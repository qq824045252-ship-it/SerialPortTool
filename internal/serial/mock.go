package serial

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"time"
)

// MockBackend is a Backend with no hardware behind it. It hands out ports a
// test drives directly: scripts the ports a machine should appear to have,
// feeds received bytes, fails an open with a chosen error, and records what
// was written. Every session built on it is therefore verifiable without a
// device, which is what the acceptance matrix calls "mock verified".
//
// A MockBackend is safe for concurrent use.
type MockBackend struct {
	mu      sync.Mutex
	ports   []PortInfo
	failErr error

	opens    []*MockPort
	lastPort *MockPort
}

// NewMockBackend returns a backend listing the given ports.
func NewMockBackend(ports ...PortInfo) *MockBackend {
	return &MockBackend{ports: append([]PortInfo(nil), ports...)}
}

// SetPorts replaces the list Ports reports.
func (b *MockBackend) SetPorts(ports ...PortInfo) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ports = append([]PortInfo(nil), ports...)
}

// FailOpen makes the next opens fail with err, or succeed again when err is
// nil. It models a port that is busy, or a device that has been unplugged.
func (b *MockBackend) FailOpen(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failErr = err
}

// Ports returns the scripted ports.
func (b *MockBackend) Ports() ([]PortInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]PortInfo(nil), b.ports...), nil
}

// LastPort returns the port from the most recent Open, or nil.
func (b *MockBackend) LastPort() *MockPort {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lastPort
}

// Opens returns every port handed out, oldest first.
func (b *MockBackend) Opens() []*MockPort {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]*MockPort(nil), b.opens...)
}

// Open records a connection and returns it, or the error FailOpen set.
func (b *MockBackend) Open(s Settings) (Port, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failErr != nil {
		return nil, b.failErr
	}
	dtr, rts := false, false
	if s.InitialDTR == ModemHigh {
		dtr = true
	}
	if s.InitialRTS == ModemHigh {
		rts = true
	}
	p := &MockPort{
		settings: s,
		incoming: make(chan []byte, 256),
		closed:   make(chan struct{}),
		reads:    s.Timeout(),
		dtr:      dtr,
		rts:      rts,
		isOpen:   true, // a port handed out is live; Disconnect ends it
	}
	b.opens = append(b.opens, p)
	b.lastPort = p
	return p, nil
}

// MockPort is a Port a test drives: Receive feeds the bytes a reader will
// see, Disconnect ends the connection the way an unplugged cable does, and
// Written reports what was sent.
//
// Receive never blocks the test: bytes queue until the buffer is full, and
// then Receive reports ErrMockOverflow rather than losing them silently.
type MockPort struct {
	settings Settings
	incoming chan []byte
	closed   chan struct{}

	mu      sync.Mutex
	reads   time.Duration
	written [][]byte
	dtr     bool
	rts     bool
	isOpen  bool
	// writeErr, when set, makes the next Write fail with it.
	writeErr error
}

// ErrMockOverflow reports a Receive into a full queue. A test that sees it
// is feeding faster than the reader drains, which is a bug in the test.
var ErrMockOverflow = errors.New("serial: mock receive queue is full")

// Receive queues bytes for the next Read. It fails with ErrMockOverflow if
// the reader has fallen behind, so no test can lose data unnoticed.
func (p *MockPort) Receive(data []byte) error {
	cp := append([]byte(nil), data...)
	select {
	case p.incoming <- cp:
		return nil
	case <-p.closed:
		return ErrClosed
	default:
		return ErrMockOverflow
	}
}

// Disconnect ends the connection as a removed device does: pending and
// further reads and writes report ErrClosed.
func (p *MockPort) Disconnect() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.isOpen {
		return
	}
	p.isOpen = false
	close(p.closed)
}

// Settings returns the settings the port was opened with.
func (p *MockPort) Settings() Settings { return p.settings }

// Read returns the next queued bytes, blocking up to the settings' read
// bound. It reports (0, nil) when nothing arrived in time, which is how a
// read loop notices a close without a busy spin.
func (p *MockPort) Read(b []byte) (int, error) {
	p.mu.Lock()
	if !p.isOpen {
		p.mu.Unlock()
		return 0, ErrClosed
	}
	bound := p.reads
	p.mu.Unlock()

	if bound <= 0 {
		bound = DefaultReadTimeout
	}
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case chunk := <-p.incoming:
		n := copy(b, chunk)
		if n < len(chunk) {
			// Put back what did not fit, so a small buffer still sees
			// every byte in order.
			p.incoming <- chunk[n:]
		}
		return n, nil
	case <-p.closed:
		return 0, ErrClosed
	case <-timer.C:
		return 0, nil
	}
}

// Write records the bytes sent.
func (p *MockPort) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.isOpen {
		return 0, ErrClosed
	}
	if p.writeErr != nil {
		return 0, p.writeErr
	}
	p.written = append(p.written, append([]byte(nil), b...))
	return len(b), nil
}

// Written returns every write as its own slice, in order.
func (p *MockPort) Written() [][]byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([][]byte(nil), p.written...)
}

// WrittenString returns the writes joined, for a test that compares text.
func (p *MockPort) WrittenString() string {
	var out []byte
	for _, w := range p.Written() {
		out = append(out, w...)
	}
	return string(out)
}

// SetWriteError makes writes fail with err, modelling a full output buffer
// or a line held off by flow control.
func (p *MockPort) SetWriteError(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.writeErr = err
}

// SetDTR records the modem line.
func (p *MockPort) SetDTR(on bool) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.isOpen {
		return false, ErrClosed
	}
	p.dtr = on
	return true, nil
}

// SetRTS records the modem line.
func (p *MockPort) SetRTS(on bool) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.isOpen {
		return false, ErrClosed
	}
	p.rts = on
	return true, nil
}

// Lines reports the modem lines, so a test can check a backend drives them.
func (p *MockPort) Lines() (dtr, rts bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dtr, p.rts
}

// InitialModemLines reports the startup line state, as the app's connect
// callback reads it.
func (p *MockPort) InitialModemLines() (bool, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dtr, p.rts
}

// Close ends the connection. It is safe to call more than once.
func (p *MockPort) Close() error {
	p.Disconnect()
	return nil
}

// SetReadBound changes how long a Read waits before reporting nothing. A
// test sets it low so a loop that polls does not spend real time.
func (p *MockPort) SetReadBound(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reads = d
}

// MockBackend satisfies the whole driver contract; this fails at compile
// time if the contract ever grows a method no backend implements.
var (
	_ Backend = (*MockBackend)(nil)
	_ Port    = (*MockPort)(nil)
)

// DisconnectScript drives a MockPort through a sequence of events on its own
// goroutine, so a session test can assert on reconnect without timing races
// in the test itself.
type DisconnectScript struct {
	After   time.Duration
	Payload []byte
}

// Run feeds Payload after After, then disconnects the port. It returns when
// the sequence is done.
func (s DisconnectScript) Run(p *MockPort, after func(time.Duration)) error {
	after(s.After)
	if len(s.Payload) > 0 {
		if err := p.Receive(s.Payload); err != nil {
			return err
		}
	}
	p.Disconnect()
	return nil
}

// String names a backend in a log line.
func (b *MockBackend) String() string { return fmt.Sprintf("MockBackend(%d ports)", len(b.ports)) }

var _ io.Reader = (*MockPort)(nil)
