package serial

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// This file owns a connection's whole lifecycle: which state the app is in,
// the goroutine that drains the port into the visible buffer, the counters
// the status bar shows, and every rule about what may be done from where.
// The UI only ever reads; every mutation goes through a method here, so the
// state machine in this file is the single source of truth.

// State is where a session is in its lifecycle. The states are the ones the
// status line names, and they are the only places a session may be.
type State int

// The lifecycle. The legal moves are:
//
//	Disconnected --Open--> Opening --(open ok)--> Connected
//	Opening      --(open failed)--> Error
//	Error        --Open--> Opening            (a retry after a failure)
//	Connected    --(read failed, AutoReconnect)--> Reconnecting --(found)--> Connected
//	Connected    --(read failed, no AutoReconnect)--> Error
//	any of Connected, Opening, Error, Reconnecting --Close--> Disconnected
//
// Closing is a real, observable state rather than a flag: Close waits for the
// reader to leave, so a UI that closes during Opening sees the attempt end
// instead of a port opening behind its back.
const (
	// StateDisconnected is the resting state: no port, no reader.
	StateDisconnected State = iota
	// StateOpening means a connection attempt is under way.
	StateOpening
	// StateConnected means bytes can flow.
	StateConnected
	// StateError means the last attempt or the running connection failed;
	// LastError says why.
	StateError
	// StateReconnecting means a read error dropped the connection and the
	// session is polling for the same physical port to come back.
	StateReconnecting
	// StateClosing means a close is in progress.
	StateClosing
)

// String names the state the way the status line does.
func (s State) String() string {
	switch s {
	case StateDisconnected:
		return "Disconnected"
	case StateOpening:
		return "Opening"
	case StateConnected:
		return "Connected"
	case StateError:
		return "Error"
	case StateReconnecting:
		return "Reconnecting"
	case StateClosing:
		return "Closing"
	default:
		return fmt.Sprintf("State(%d)", int(s))
	}
}

// ErrIllegalTransition reports a move the lifecycle does not have, such as a
// second Open while a connection is up. The wrapped message names both the
// move and the state that refused it.
var ErrIllegalTransition = errors.New("serial: illegal state transition")

// ErrNoBackend reports a session built without a driver to open ports with.
var ErrNoBackend = errors.New("serial: session has no backend")

// ErrEmptySend reports a send with nothing in the box.
var ErrEmptySend = errors.New("serial: nothing to send")

// DefaultReadChunk is how much a reader asks for per read. It is larger than
// a typical frame so a burst arrives in few reads, and small enough that a
// snapshot of the ring is cheap.
const DefaultReadChunk = 4096

// RateWindow is the shortest span a Stats rate is measured over. A view
// draws once per frame and polls Stats more than once per frame — the
// sidebar reads the counters and the traffic meter samples the rates — so
// measuring "since the previous call" would compare two counters a few
// milliseconds apart. That window is mostly empty, which is how a busy line
// ends up reported as 0 B/s, and when it does contain a byte the division
// turns one frame's worth of traffic into a huge spike. Rates are therefore
// measured over at least this window and held between samples, so the
// readout is stable at whatever frequency the UI happens to poll.
const RateWindow = 250 * time.Millisecond

// connection is one live attempt: the port, the context that ends its
// reader, and the channel that says the reader has left. Keeping the three
// together means a Close, a failure and a reconnect all talk about the same
// attempt, and a stale reader can tell that it is stale.
type connection struct {
	generation uint64
	port       Port
	ctx        context.Context
	cancel     context.CancelFunc
	done       chan struct{} // closed by the reader as it exits
	writeSlot  chan struct{}
	// stableID is the physical port identifier captured when this connection
	// opened, used to find the device again after a renumbering reconnect.
	stableID string
}

// Stats is the counter snapshot a view reads once per frame. Every field is
// plain, so a view can use it without holding anything.
type Stats struct {
	State State
	// Paused reports that received bytes are being drained but not shown.
	Paused bool
	// TXBytes and RXBytes count what crossed the port, including bytes
	// received while paused: the counters describe the line, not the view.
	TXBytes uint64
	RXBytes uint64
	// TXRate and RXRate are bytes per second over the last measurement
	// window, which is at least RateWindow long; the values are held between
	// measurements. A view can therefore poll Stats as often as it likes —
	// once per widget, once per frame — and still read one stable rate with
	// no timer of its own.
	TXRate float64
	RXRate float64
	// TXPackets counts Write calls that sent something; RXReads counts reads
	// that returned bytes. They separate many small frames from one big one.
	TXPackets uint64
	RXReads   uint64
	// DroppedBytes counts received bytes discarded because the view was
	// paused; OverflowBytes counts those the ring could not hold.
	DroppedBytes  uint64
	OverflowBytes uint64
	// RXBuffered and RXCapacity describe the ring the view is drawing from.
	RXBuffered int
	RXCapacity int
}

// Session owns one connection's lifecycle and the data path into and out of
// it. A Session is built around a Backend, so the same code drives real
// hardware and the mock in tests.
//
// A Session is safe for any mix of goroutines: a UI thread polls State,
// Stats and RXBuffer while a reader goroutine drains the port and a writer
// goroutine sends. The UI should read fields, never hold the lock: every
// accessor is cheap enough for a per-frame poll.
type Session struct {
	backend Backend
	buf     *RXBuffer
	// readChunk is how large a single Read asks for.
	readChunk int
	// now is the clock Stats samples rates from; tests replace it.
	now func() time.Time

	// mu guards the state machine below it. It is never held across a port
	// call or a wait, so a slow driver cannot stall the UI thread.
	mu         sync.Mutex
	state      State
	generation uint64
	settings   Settings // the connection's settings, or the last attempt's
	lastErr    error
	conn       *connection
	openCtx    context.Context
	openCancel context.CancelFunc
	openDone   chan struct{}
	closeDone  chan struct{}
	closeErr   error
	// Reconnect attempt fields, non-nil only in StateReconnecting.
	reconnectCtx    context.Context
	reconnectCancel context.CancelFunc
	reconnectDone   chan struct{}

	// Counters are read by the UI without the lock.
	counterEpoch   uint64 // guarded by mu
	txBytes        atomic.Uint64
	rxBytes        atomic.Uint64
	txPackets      atomic.Uint64
	rxReads        atomic.Uint64
	droppedBytes   atomic.Uint64
	paused         atomic.Bool
	pauseMu        sync.Mutex
	pauseBlocked   bool
	pausedRead     bool
	pausedLastByte byte

	// rateMu guards the sampling baseline behind Stats.
	rateMu     sync.Mutex
	rateAt     time.Time
	rateTx     uint64
	rateRx     uint64
	lastTxRate float64
	lastRxRate float64

	onMu          sync.Mutex
	onRX          func([]byte, bool, byte, uint64)
	onStateChange func(State, uint64)
}

// Option configures a Session at construction.
type Option func(*sessionConfig)

type sessionConfig struct {
	rxCapacity int
	readChunk  int
	now        func() time.Time
}

// WithRXCapacity sets how many received bytes the session keeps for the
// view. Anything at or below zero keeps the DefaultRXCapacity.
func WithRXCapacity(n int) Option {
	return func(c *sessionConfig) { c.rxCapacity = n }
}

// WithReadChunk sets how many bytes one Read asks for. Anything at or below
// zero uses the DefaultReadChunk.
func WithReadChunk(n int) Option {
	return func(c *sessionConfig) { c.readChunk = n }
}

// withClock replaces the clock Stats samples rates from. It is unexported
// because only tests need it; production reads the wall clock.
func withClock(now func() time.Time) Option {
	return func(c *sessionConfig) { c.now = now }
}

// NewSession returns a session in StateDisconnected, driving the given
// backend. The backend is injected rather than constructed, so a test can
// swap real hardware for a mock without the session knowing.
func NewSession(backend Backend, opts ...Option) *Session {
	cfg := sessionConfig{rxCapacity: DefaultRXCapacity, readChunk: DefaultReadChunk, now: time.Now}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.readChunk <= 0 {
		cfg.readChunk = DefaultReadChunk
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	return &Session{
		backend:   backend,
		buf:       NewRXBuffer(cfg.rxCapacity),
		readChunk: cfg.readChunk,
		now:       cfg.now,
		state:     StateDisconnected,
	}
}

// State returns where the session is. It is a plain read, safe to poll.
func (s *Session) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// IsConnected reports whether bytes can flow right now.
func (s *Session) IsConnected() bool { return s.State() == StateConnected }

// Settings returns the settings of the open connection, or of the last
// attempt when there is none, so a failure can name what was tried.
func (s *Session) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// LastError returns why the session is in StateError, or nil.
func (s *Session) LastError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}

// LastErrorString returns LastError as text for a status line, empty when
// there is nothing to report.
func (s *Session) LastErrorString() string {
	if err := s.LastError(); err != nil {
		return err.Error()
	}
	return ""
}

// Ports lists the ports the backend sees now. It is a plain delegate: the
// session owns the backend, so a view needs no second handle on it.
func (s *Session) Ports() ([]PortInfo, error) {
	if s.backend == nil {
		return nil, ErrNoBackend
	}
	return s.backend.Ports()
}

// Stats returns the counters, with rates measured over the last RateWindow.
func (s *Session) Stats() Stats {
	tx, rx := s.txBytes.Load(), s.rxBytes.Load()
	txRate, rxRate := s.sampleRates(s.now(), tx, rx)
	return Stats{
		State:         s.State(),
		Paused:        s.paused.Load(),
		TXBytes:       tx,
		RXBytes:       rx,
		TXRate:        txRate,
		RXRate:        rxRate,
		TXPackets:     s.txPackets.Load(),
		RXReads:       s.rxReads.Load(),
		DroppedBytes:  s.droppedBytes.Load(),
		OverflowBytes: s.buf.OverflowCount(),
		RXBuffered:    s.buf.Len(),
		RXCapacity:    s.buf.Cap(),
	}
}

// sampleRates turns the byte counters into bytes per second over the last
// measurement window. The window opens the first time Stats is called and
// closes once it is at least RateWindow long; until then, and between
// measurements, the previous rate is returned rather than a fresh division
// over an almost-empty slice of time. That is what makes the value
// independent of how often the UI polls.
func (s *Session) sampleRates(now time.Time, tx, rx uint64) (float64, float64) {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	if s.rateAt.IsZero() {
		s.rateAt, s.rateTx, s.rateRx = now, tx, rx
		return s.lastTxRate, s.lastRxRate
	}
	elapsed := now.Sub(s.rateAt)
	if elapsed <= 0 {
		return s.lastTxRate, s.lastRxRate
	}
	if elapsed < RateWindow {
		return s.lastTxRate, s.lastRxRate
	}
	seconds := elapsed.Seconds()
	txRate := float64(tx-s.rateTx) / seconds
	rxRate := float64(rx-s.rateRx) / seconds

	s.rateAt, s.rateTx, s.rateRx = now, tx, rx
	s.lastTxRate, s.lastRxRate = txRate, rxRate
	return txRate, rxRate
}

// Port returns the underlying open Port, or nil if not connected.
func (s *Session) Port() Port {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return nil
	}
	return s.conn.port
}

// resetRateBaseline makes the next Stats call start a fresh window, so a
// reconnect does not report the idle time before it as a burst.
func (s *Session) resetRateBaseline() {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	s.rateAt = time.Time{}
	s.lastTxRate, s.lastRxRate = 0, 0
}

// Open starts a connection attempt with settings and returns without waiting
// for the hardware: the session sits in StateOpening, which the UI can draw,
// until the driver answers. Use State to follow it and LastError to see why
// an attempt ended in StateError.
//
// Open is refused with ErrIllegalTransition unless the session is
// StateDisconnected or StateError, so a double click cannot open a second
// port. Settings that Validate rejects are refused the same way a UI should:
// the state does not move and the error comes back to the caller.
func (s *Session) Open(settings Settings) error {
	if err := settings.Validate(); err != nil {
		s.mu.Lock()
		s.lastErr = err
		s.mu.Unlock()
		return err
	}
	if s.backend == nil {
		err := ErrNoBackend
		s.mu.Lock()
		s.lastErr = err
		s.mu.Unlock()
		return err
	}

	s.mu.Lock()
	switch s.state {
	case StateDisconnected, StateError:
	default:
		state := s.state
		s.mu.Unlock()
		return fmt.Errorf("%w: cannot open %s from %s", ErrIllegalTransition, settings.Port, state)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.generation++
	generation := s.generation
	s.state = StateOpening
	s.settings = settings
	s.lastErr = nil
	s.conn = nil
	s.openCtx, s.openCancel, s.openDone = ctx, cancel, done
	s.closeDone, s.closeErr = nil, nil
	s.reconnectCtx, s.reconnectCancel, s.reconnectDone = nil, nil, nil
	s.mu.Unlock()
	s.notifyState(StateOpening, generation)

	s.resetRateBaseline()
	go s.runOpen(ctx, settings, done, generation)
	return nil
}

// lookupStableID returns the stable physical identifier for a port name when
// the backend reports one. It runs off the lock on the open goroutine.
func (s *Session) lookupStableID(portName string) string {
	if s.backend == nil {
		return ""
	}
	ports, err := s.backend.Ports()
	if err != nil {
		return ""
	}
	for _, p := range ports {
		if p.Name == portName {
			return p.StableID
		}
	}
	return ""
}

// runOpen performs the open attempt off the caller's goroutine. It settles
// the outcome under the lock and closes any port a cancelled Close made
// pointless, which is what makes Close during Opening leak-free.
func (s *Session) runOpen(ctx context.Context, settings Settings, done chan struct{}, generation uint64) {
	defer close(done)

	port, err := s.backend.Open(settings)
	stableID := ""
	if err == nil {
		stableID = s.lookupStableID(settings.Port)
	}

	s.mu.Lock()
	switch {
	case err != nil:
		notify := false
		if s.state == StateOpening && ctx.Err() == nil {
			s.state = StateError
			s.lastErr = fmt.Errorf("serial: open %s: %w", settings.Port, err)
			notify = true
		}
		s.clearOpen()
		s.mu.Unlock()
		if notify {
			s.notifyState(StateError, generation)
		}
	case s.state != StateOpening || ctx.Err() != nil:
		// A Close arrived while the driver was opening: the port must not
		// outlive the attempt.
		s.clearOpen()
		s.mu.Unlock()
		_ = port.Close()
	default:
		connCtx, cancel := context.WithCancel(ctx)
		conn := &connection{generation: generation, port: port, ctx: connCtx, cancel: cancel, done: make(chan struct{}), writeSlot: make(chan struct{}, 1), stableID: stableID}
		s.pauseMu.Lock()
		s.pausedRead, s.pausedLastByte = false, 0
		s.pauseMu.Unlock()
		s.conn = conn
		s.state = StateConnected
		s.lastErr = nil
		s.clearOpen()
		s.mu.Unlock()
		s.notifyState(StateConnected, generation)
		go s.readLoop(conn)
	}
}

// clearOpen forgets the in-flight attempt fields. The caller holds s.mu;
// waiters hold their own copy of the channel, so clearing here does not
// strand them.
func (s *Session) clearOpen() {
	s.openCtx, s.openCancel, s.openDone = nil, nil, nil
}

// readLoop is the one reader a connection has. It blocks on the port until
// the port's read bound passes, appends what arrived, and stops the moment
// its context ends or the port reports the connection is gone.
//
// A bounded read that returns (0, nil) is a quiet line, not a failure: the
// loop goes straight round and the state is untouched. Only a real error
// ends the reader, and even then onReadError decides whether that error was a
// disconnect or a deliberate shutdown.
func (s *Session) readLoop(conn *connection) {
	defer close(conn.done)
	buf := make([]byte, s.readChunk)
	for {
		select {
		case <-conn.ctx.Done():
			return
		default:
		}
		n, err := conn.port.Read(buf)
		if n > 0 {
			s.onData(buf[:n], conn.generation)
		}
		if err != nil {
			s.onReadError(conn, err)
			return
		}
	}
}

// onData counts what arrived and decides whether the view sees it. The
// reader keeps draining while the view is paused, so the hardware buffer
// never backs up; only the visible ring is skipped.
func (s *Session) onData(p []byte, generation uint64) {
	s.rxBytes.Add(uint64(len(p)))
	s.rxReads.Add(1)
	s.pauseMu.Lock()
	if s.paused.Load() {
		s.droppedBytes.Add(uint64(len(p)))
		if len(p) > 0 {
			s.pausedRead, s.pausedLastByte = true, p[len(p)-1]
		}
		s.pauseMu.Unlock()
		return
	}
	gap, last := s.pausedRead, s.pausedLastByte
	s.pausedRead, s.pausedLastByte = false, 0
	s.pauseMu.Unlock()
	s.buf.Append(p)
	s.onMu.Lock()
	cb := s.onRX
	s.onMu.Unlock()
	if cb != nil {
		// The callback may keep the slice: the app hands it to win.Update,
		// which runs on the UI thread later, while this reader reuses its
		// buffer for the next read. Handing over the reader's own slice
		// would let the next read overwrite bytes the view has not drawn
		// yet — a garbled terminal or chart, and a real data race (found
		// by the race detector on the virtual device at 500 Hz).
		cb(append([]byte(nil), p...), gap, last, generation)
	}
}

// onReadError turns a failed read into StateError.
//
// Two guards come before the classification, because an error is only a
// failure if nobody asked for it:
//
//   - the connection identity: a reader whose connection is no longer the
//     session's current one was superseded by a close or a reconnect, and the
//     state belongs to whoever is current now;
//   - the connection's context: a read that came back ErrClosed because Close
//     called port.Close() is a deliberate shutdown, which lands in
//     Disconnected, not in Error.
//
// Only a genuine failure of the current, still-wanted connection reaches the
// state change below. A bounded read that returned (0, nil) never gets here
// at all: readLoop only calls this when the port reported an error.
func (s *Session) onReadError(conn *connection, err error) {
	if conn.ctx.Err() != nil {
		// Deliberately stopped: Close owns the state from here.
		return
	}
	s.mu.Lock()
	if s.conn != conn || s.state != StateConnected {
		s.mu.Unlock()
		return
	}
	name := s.settings.Port
	var readErr error
	if errors.Is(err, ErrClosed) || errors.Is(err, io.EOF) {
		readErr = fmt.Errorf("serial: %s disconnected: %w", name, err)
	} else {
		readErr = fmt.Errorf("serial: read %s: %w", name, err)
	}
	if s.settings.AutoReconnect {
		// conn stays recorded on purpose: Close arriving from Reconnecting
		// waits on its done channel, so the old reader is joined too.
		s.state = StateReconnecting
		s.lastErr = readErr
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		s.reconnectCtx, s.reconnectCancel, s.reconnectDone = ctx, cancel, done
		s.mu.Unlock()
		s.notifyState(StateReconnecting, conn.generation)
		conn.cancel()
		_ = conn.port.Close()
		go s.reconnectLoop(ctx, done, conn)
		return
	}
	// conn stays recorded on purpose: a Close arriving from StateError waits
	// on its done channel, so the reader is joined even on a failure.
	s.state = StateError
	s.lastErr = readErr
	s.mu.Unlock()
	s.notifyState(StateError, conn.generation)

	conn.cancel()
	_ = conn.port.Close()
}

// reconnectLoop polls the backend with 500 ms -> 1 s -> 2 s backoff until the
// physical device (matched by StableID, or by name when no stable ID was
// reported) comes back. It stops at once when Close cancels its context.
func (s *Session) reconnectLoop(ctx context.Context, done chan struct{}, old *connection) {
	defer close(done)
	backoff := []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second}
	for attempt := 0; ; attempt++ {
		delay := backoff[len(backoff)-1]
		if attempt < len(backoff) {
			delay = backoff[attempt]
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		s.mu.Lock()
		if s.state != StateReconnecting || s.reconnectCtx != ctx {
			s.mu.Unlock()
			return
		}
		settings := s.settings
		stableID := old.stableID
		s.mu.Unlock()

		info, ok := s.findReconnectPort(stableID, settings.Port)
		if !ok {
			continue
		}
		next := settings
		next.Port = info.Name
		port, err := s.backend.Open(next)
		if err != nil {
			s.mu.Lock()
			if s.state == StateReconnecting && s.reconnectCtx == ctx {
				s.lastErr = fmt.Errorf("serial: reconnect %s: %w", next.Port, err)
			}
			s.mu.Unlock()
			continue
		}

		s.mu.Lock()
		if s.state != StateReconnecting || s.reconnectCtx != ctx || ctx.Err() != nil {
			s.mu.Unlock()
			_ = port.Close()
			return
		}
		s.generation++
		generation := s.generation
		connCtx, cancel := context.WithCancel(context.Background())
		conn := &connection{generation: generation, port: port, ctx: connCtx, cancel: cancel, done: make(chan struct{}), writeSlot: make(chan struct{}, 1), stableID: stableID}
		s.pauseMu.Lock()
		s.pausedRead, s.pausedLastByte = false, 0
		s.pauseMu.Unlock()
		s.conn = conn
		s.settings = next
		s.state = StateConnected
		s.lastErr = nil
		s.reconnectCtx, s.reconnectCancel, s.reconnectDone = nil, nil, nil
		s.clearOpen()
		s.mu.Unlock()
		s.resetRateBaseline()
		s.notifyState(StateConnected, generation)
		go s.readLoop(conn)
		return
	}
}

// findReconnectPort locates the port to reopen. A stable ID must match exactly
// when one was known: falling back to the old name could open a different
// device that inherited ttyUSB0.
func (s *Session) findReconnectPort(stableID, name string) (PortInfo, bool) {
	if s.backend == nil {
		return PortInfo{}, false
	}
	ports, err := s.backend.Ports()
	if err != nil {
		return PortInfo{}, false
	}
	if stableID != "" {
		for _, p := range ports {
			if p.StableID == stableID {
				return p, true
			}
		}
		return PortInfo{}, false
	}
	for _, p := range ports {
		if p.Name == name {
			return p, true
		}
	}
	return PortInfo{}, false
}

// Close ends the connection and returns once nothing of it is left running:
// the reader has left, and an open attempt still in flight has either
// finished or had its port closed. Closing from StateOpening therefore waits
// for the driver, which is the price of not leaking a port.
//
// Close is idempotent and safe to call from several goroutines: the first
// caller does the work, the others wait for it and report the same result.
// From StateDisconnected it returns nil at once.
func (s *Session) Close() error {
	s.mu.Lock()
	switch s.state {
	case StateDisconnected:
		s.mu.Unlock()
		return nil
	case StateClosing:
		// Another goroutine is closing; join it rather than closing twice.
		done := s.closeDone
		s.mu.Unlock()
		if done != nil {
			<-done
		}
		s.mu.Lock()
		err := s.closeErr
		s.mu.Unlock()
		return err
	}

	name := s.settings.Port
	generation := s.generation
	s.state = StateClosing
	conn := s.conn
	openCancel, openDone := s.openCancel, s.openDone
	s.openCancel, s.openDone = nil, nil
	reconnectCancel, reconnectDone := s.reconnectCancel, s.reconnectDone
	s.reconnectCancel, s.reconnectDone = nil, nil
	done := make(chan struct{})
	s.closeDone = done
	s.mu.Unlock()
	s.notifyState(StateClosing, generation)

	var err error
	if reconnectCancel != nil {
		reconnectCancel()
	}
	if conn != nil {
		conn.cancel() // the reader stops after the read in flight
		if cerr := conn.port.Close(); cerr != nil {
			err = fmt.Errorf("serial: close %s: %w", name, cerr)
		}
		<-conn.done // the reader has left
	} else {
		// Nothing is connected: cancel an attempt still in flight and wait
		// for it, so a late open cannot slip in behind the close.
		if openCancel != nil {
			openCancel()
		}
		if openDone != nil {
			<-openDone
		}
	}
	if reconnectDone != nil {
		<-reconnectDone
	}

	s.mu.Lock()
	s.state = StateDisconnected
	if err == nil {
		s.lastErr = nil
	}
	s.closeErr = err
	s.closeDone = nil
	s.reconnectCtx = nil
	s.mu.Unlock()
	s.notifyState(StateDisconnected, generation)
	close(done)
	return err
}

// Pause stops appending received bytes to the visible buffer. The reader
// keeps draining the port, so nothing backs up in hardware, and the bytes it
// drains are counted in Stats.DroppedBytes.
func (s *Session) Pause() bool { return s.SetPause(true) }

// Resume appends received bytes to the visible buffer again.
func (s *Session) Resume() { s.SetPause(false) }

// Paused reports whether the visible buffer is being skipped.
func (s *Session) Paused() bool { return s.paused.Load() }

// TogglePause flips the pause flag and reports the new value.
func (s *Session) TogglePause() bool {
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	if !s.paused.Load() && s.pauseBlocked {
		return false
	}
	on := !s.paused.Load()
	s.paused.Store(on)
	return on
}

// SetPause reports whether the requested state was accepted.
func (s *Session) SetPause(on bool) bool {
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	if on && s.pauseBlocked {
		return false
	}
	s.paused.Store(on)
	return true
}

// BlockPause atomically prevents reception pause, unless already paused.
func (s *Session) BlockPause() bool {
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	if s.paused.Load() || s.pauseBlocked {
		return false
	}
	s.pauseBlocked = true
	return true
}

// UnblockPause permits reception pause again.
func (s *Session) UnblockPause() {
	s.pauseMu.Lock()
	s.pauseBlocked = false
	s.pauseMu.Unlock()
}

// ClearCounters resets the TX and RX byte and packet counters.
func (s *Session) ClearCounters() {
	s.mu.Lock()
	s.counterEpoch++
	s.txBytes.Store(0)
	s.rxBytes.Store(0)
	s.txPackets.Store(0)
	s.rxReads.Store(0)
	s.droppedBytes.Store(0)
	s.mu.Unlock()
	s.resetRateBaseline()
}

// DrainRX returns all buffered bytes and empties the ring buffer.
func (s *Session) DrainRX() []byte {
	return s.buf.Drain()
}

// SetDTR drives the DTR modem line on the active connection.
func (s *Session) SetDTR(on bool) (bool, error) {
	s.mu.Lock()
	conn := s.conn
	if s.state != StateConnected || conn == nil {
		s.mu.Unlock()
		return false, ErrNotOpen
	}
	s.mu.Unlock()
	return conn.port.SetDTR(on)
}

// SetRTS drives the RTS modem line on the active connection.
func (s *Session) SetRTS(on bool) (bool, error) {
	s.mu.Lock()
	conn := s.conn
	if s.state != StateConnected || conn == nil {
		s.mu.Unlock()
		return false, ErrNotOpen
	}
	s.mu.Unlock()
	return conn.port.SetRTS(on)
}

// OnRX sets a listener callback invoked when new bytes arrive on the line.
func (s *Session) OnRX(fn func([]byte)) {
	if fn == nil {
		s.OnRXWithGap(nil)
		return
	}
	s.OnRXWithGap(func(data []byte, _ bool, _ byte, _ uint64) { fn(data) })
}

// OnRXWithGap marks the first delivered read after bytes were skipped while paused.
// last is the final skipped byte and is meaningful only when gap is true.
func (s *Session) OnRXWithGap(fn func(data []byte, gap bool, last byte, generation uint64)) {
	s.onMu.Lock()
	defer s.onMu.Unlock()
	s.onRX = fn
}

// OnStateChange sets a listener callback invoked on state transitions.
func (s *Session) OnStateChange(fn func(State)) {
	if fn == nil {
		s.OnStateChangeWithGeneration(nil)
		return
	}
	s.OnStateChangeWithGeneration(func(state State, _ uint64) { fn(state) })
}

// OnStateChangeWithGeneration identifies the open attempt that produced a state change.
func (s *Session) OnStateChangeWithGeneration(fn func(State, uint64)) {
	s.onMu.Lock()
	defer s.onMu.Unlock()
	s.onStateChange = fn
}

// Generation identifies the current connection attempt.
func (s *Session) Generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generation
}

func (s *Session) notifyState(st State, generation uint64) {
	s.onMu.Lock()
	cb := s.onStateChange
	s.onMu.Unlock()
	if cb != nil {
		cb(st, generation)
	}
}

// Write sends p and counts what went out. It refuses anything but a
// connected session with ErrNotOpen, and it serialises concurrent writers so
// packets are never interleaved.
func (s *Session) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, ErrEmptySend
	}
	write, err := s.BindWriter()
	if err != nil {
		return 0, err
	}
	return write(context.Background(), p)
}

// Writer writes to one connection and can cancel queued writes before they reach the driver.
type Writer func(context.Context, []byte) (int, error)

// BindWriter captures the active connection for a queued send or transfer.
func (s *Session) BindWriter() (Writer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != StateConnected || s.conn == nil {
		return nil, fmt.Errorf("%w: cannot write in state %s", ErrNotOpen, s.state)
	}
	conn := s.conn
	return func(ctx context.Context, p []byte) (int, error) {
		return s.write(ctx, conn, p)
	}, nil
}

func (s *Session) write(ctx context.Context, conn *connection, p []byte) (int, error) {
	if len(p) == 0 {
		return 0, ErrEmptySend
	}
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-conn.ctx.Done():
		return 0, ErrNotOpen
	case conn.writeSlot <- struct{}{}:
	}
	defer func() { <-conn.writeSlot }()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	s.mu.Lock()
	active := s.conn == conn && s.state == StateConnected
	epoch := s.counterEpoch
	s.mu.Unlock()
	if !active {
		return 0, ErrNotOpen
	}
	n, err := conn.port.Write(p)

	s.mu.Lock()
	if s.conn == conn && s.state == StateConnected {
		if n > 0 && epoch == s.counterEpoch {
			s.txBytes.Add(uint64(n))
			s.txPackets.Add(1)
		}
		if err != nil {
			s.lastErr = fmt.Errorf("serial: write %s: %w", s.settings.Port, err)
		}
	}
	s.mu.Unlock()
	return n, err
}

// Send encodes a send box and writes it. In HEX mode the payload goes through
// ParseHex, so separators are accepted and a typo is named; in ASCII mode the
// payload is its own bytes. appendNewline then adds exactly one Newline in
// either mode, which is the two bytes 0x0D 0x0A in HEX mode too.
func (s *Session) Send(hexMode bool, payload string, appendNewline bool) (int, error) {
	if hexMode && payload == "" {
		return 0, ErrEmptyHex
	}
	newline := ""
	if appendNewline {
		newline = "CRLF"
	}
	data, err := EncodeSend(hexMode, payload, newline)
	if err != nil {
		return 0, err
	}
	return s.Write(data)
}

// SendFile writes data in size-byte packets, pausing interval between them,
// which is what a file send needs. A size at or below zero sends the file in
// one packet and an interval at or below zero sends without pausing. A
// cancelled ctx stops the file where it is.
func (s *Session) SendFile(ctx context.Context, data []byte, size int, interval time.Duration) (int, error) {
	if len(data) == 0 {
		return 0, ctx.Err()
	}
	write, err := s.BindWriter()
	if err != nil {
		return 0, err
	}
	return write.SendFile(ctx, data, size, interval, nil)
}

// SendFile sends paced packets and reports bytes written after each packet.
func (write Writer) SendFile(ctx context.Context, data []byte, size int, interval time.Duration, progress func(int)) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if size <= 0 {
		size = max(len(data), 1)
	}
	total := 0
	for packet := range slices.Chunk(data, size) {
		n, err := write(ctx, packet)
		total += n
		if progress != nil && n > 0 {
			progress(n)
		}
		if err != nil {
			return total, err
		}
		if n != len(packet) {
			return total, io.ErrShortWrite
		}
		if err := ctx.Err(); err != nil {
			return total, err
		}
		if interval > 0 && total < len(data) {
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return total, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return total, nil
}

// RXBuffer returns the bytes waiting to be drawn, oldest first, in a slice
// the caller owns. It is nil while nothing is buffered.
func (s *Session) RXBuffer() []byte { return s.buf.Snapshot() }

// ClearRX empties the visible buffer without touching the counters, so a
// cleared view can still report what overflowed.
func (s *Session) ClearRX() { s.buf.Clear() }

// String names the session for a log line.
func (s *Session) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return fmt.Sprintf("Session(%s, %s)", s.state, s.settings)
}
