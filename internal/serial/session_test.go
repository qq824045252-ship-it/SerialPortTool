package serial

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests are the acceptance evidence for the state machine and the data
// path: every case the lifecycle and the codecs can hit is driven through
// MockBackend, so the whole layer is verifiable with no hardware attached.

var testSettings = Settings{
	Port:        "COM3",
	BaudRate:    115200,
	DataBits:    DataBits(8),
	Parity:      ParityNone,
	StopBits:    StopBits(1),
	FlowControl: FlowNone,
	ReadTimeout: 20 * time.Millisecond, // keep the reader polling briskly
}

// gatedBackend holds an open attempt until the test releases it, so a test
// can act while the session really is in StateOpening.
type gatedBackend struct {
	*MockBackend
	entered chan struct{} // buffered: signalled when an attempt starts
	release chan struct{} // closed to let attempts finish
}

func newGatedBackend(ports ...PortInfo) *gatedBackend {
	return &gatedBackend{
		MockBackend: NewMockBackend(ports...),
		entered:     make(chan struct{}, 8),
		release:     make(chan struct{}),
	}
}

func (g *gatedBackend) Open(s Settings) (Port, error) {
	select {
	case g.entered <- struct{}{}:
	default:
	}
	<-g.release
	return g.MockBackend.Open(s)
}

// connectedSession returns a session already in StateConnected, along with
// the port it drives.
func connectedSession(t *testing.T, opts ...Option) (*Session, *MockPort) {
	t.Helper()
	be := NewMockBackend(PortInfo{Name: "COM3", Description: "Mock adapter"})
	s := NewSession(be, opts...)
	if err := s.Open(testSettings); err != nil {
		t.Fatalf("Open: %v", err)
	}
	waitForState(t, s, StateConnected)
	return s, be.LastPort()
}

func TestBoundWriterCannotWriteAfterReconnect(t *testing.T) {
	backend := NewMockBackend()
	s := NewSession(backend)
	t.Cleanup(func() { _ = s.Close() })
	if err := s.Open(testSettings); err != nil {
		t.Fatal(err)
	}
	waitForState(t, s, StateConnected)
	old := backend.LastPort()
	write, err := s.BindWriter()
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	oldSlot := s.conn.writeSlot
	s.mu.Unlock()
	oldSlot <- struct{}{} // Keep the old driver's write slot occupied through reconnect.
	defer func() { <-oldSlot }()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := write(ctx, []byte("cancelled")); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled write returned %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Open(testSettings); err != nil {
		t.Fatal(err)
	}
	waitForState(t, s, StateConnected)
	if _, err := write(context.Background(), []byte("stale")); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("stale write returned %v", err)
	}
	fresh, err := s.BindWriter()
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if _, err := fresh(ctx, []byte("fresh")); err != nil {
		t.Fatalf("new connection was affected by the occupied slot: %v", err)
	}
	got := backend.LastPort().Written()
	if len(old.Written()) != 0 || len(got) != 1 || string(got[0]) != "fresh" {
		t.Fatalf("a cancelled or stale send reached a port: %q", got)
	}
}

func TestFileIntervalStartsAfterThePacketWasWritten(t *testing.T) {
	interval := 20 * time.Millisecond
	var firstCompleted time.Time
	write := Writer(func(_ context.Context, data []byte) (int, error) {
		if firstCompleted.IsZero() {
			time.Sleep(2 * interval)
			firstCompleted = time.Now()
		} else if gap := time.Since(firstCompleted); gap < interval {
			t.Errorf("next packet started after %v, want at least %v", gap, interval)
		}
		return len(data), nil
	})
	if sent, err := write.SendFile(context.Background(), []byte("ab"), 1, interval, nil); err != nil || sent != 2 {
		t.Fatalf("file sent %d bytes with error %v", sent, err)
	}
}

// waitForState blocks until the session reaches want.
func waitForState(t *testing.T, s *Session, want State) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := s.State(); got == want {
			return
		} else if time.Now().After(deadline) {
			t.Fatalf("session stayed in %s, want %s (last error: %s)", got, want, s.LastErrorString())
		}
		time.Sleep(time.Millisecond)
	}
}

// waitForCount blocks until the session has counted at least n received bytes.
func waitForCount(t *testing.T, s *Session, n uint64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := s.Stats().RXBytes; got >= n {
			return
		} else if time.Now().After(deadline) {
			t.Fatalf("session counted %d received bytes, want %d", got, n)
		}
		time.Sleep(time.Millisecond)
	}
}

// waitForBuffered blocks until the view holds at least n bytes. The counters
// and the ring are updated in separate steps, so a test that wants to see what
// was drawn waits for the ring, not for the count.
func waitForBuffered(t *testing.T, s *Session, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := s.Stats().RXBuffered; got >= n {
			return
		} else if time.Now().After(deadline) {
			t.Fatalf("the view holds %d bytes, want %d", got, n)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestStateString(t *testing.T) {
	tests := []struct {
		state State
		want  string
	}{
		{StateDisconnected, "Disconnected"},
		{StateOpening, "Opening"},
		{StateConnected, "Connected"},
		{StateError, "Error"},
		{StateClosing, "Closing"},
		{State(99), "State(99)"},
	}
	for _, tt := range tests {
		if got := tt.state.String(); got != tt.want {
			t.Errorf("State(%d).String() = %q, want %q", int(tt.state), got, tt.want)
		}
	}
}

func TestSessionStartsDisconnected(t *testing.T) {
	be := NewMockBackend(PortInfo{Name: "COM3"})
	s := NewSession(be)

	if got := s.State(); got != StateDisconnected {
		t.Fatalf("fresh session is in %s, want Disconnected", got)
	}
	if s.IsConnected() {
		t.Fatal("fresh session claims to be connected")
	}
	if got := len(be.Opens()); got != 0 {
		t.Fatalf("fresh session opened %d ports", got)
	}
	stats := s.Stats()
	if stats.State != StateDisconnected || stats.RXBytes != 0 || stats.TXBytes != 0 ||
		stats.RXBuffered != 0 || stats.OverflowBytes != 0 || stats.DroppedBytes != 0 {
		t.Fatalf("fresh stats = %+v", stats)
	}
	if stats.RXCapacity != DefaultRXCapacity {
		t.Fatalf("default RX capacity = %d, want %d", stats.RXCapacity, DefaultRXCapacity)
	}
	if s.LastError() != nil || s.LastErrorString() != "" {
		t.Fatalf("fresh session carries an error: %v", s.LastError())
	}
	if !strings.Contains(s.String(), "Disconnected") {
		t.Fatalf("String = %q", s.String())
	}
}

func TestSessionOptionsShapeDefaults(t *testing.T) {
	s := NewSession(NewMockBackend(), WithRXCapacity(0), WithReadChunk(0), withClock(nil), nil)
	if got := s.Stats().RXCapacity; got != DefaultRXCapacity {
		t.Errorf("RXCapacity = %d, want %d", got, DefaultRXCapacity)
	}
	if got := s.readChunk; got != DefaultReadChunk {
		t.Errorf("readChunk = %d, want %d", got, DefaultReadChunk)
	}
	s = NewSession(NewMockBackend(), WithRXCapacity(64), WithReadChunk(16))
	if got := s.Stats().RXCapacity; got != 64 {
		t.Errorf("RXCapacity = %d, want 64", got)
	}
	if got := s.readChunk; got != 16 {
		t.Errorf("readChunk = %d, want 16", got)
	}
}

func TestOpenConnectsAndRemembersSettings(t *testing.T) {
	be := NewMockBackend(PortInfo{Name: "COM3", Description: "Mock adapter"})
	s := NewSession(be)

	if err := s.Open(testSettings); err != nil {
		t.Fatalf("Open: %v", err)
	}
	waitForState(t, s, StateConnected)

	if !s.IsConnected() {
		t.Fatal("session is not connected after Open")
	}
	if got := s.Settings(); got != testSettings {
		t.Fatalf("Settings = %+v, want %+v", got, testSettings)
	}
	port := be.LastPort()
	if port == nil || port.Settings() != testSettings {
		t.Fatal("the backend did not get the settings the session was given")
	}
	if got := len(be.Opens()); got != 1 {
		t.Fatalf("backend opened %d ports, want 1", got)
	}
	if s.LastError() != nil {
		t.Fatalf("a successful connection carries an error: %v", s.LastError())
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestOpenReturnsBeforeTheDriverAnswers(t *testing.T) {
	be := newGatedBackend(PortInfo{Name: "COM3"})
	s := NewSession(be)

	start := time.Now()
	if err := s.Open(testSettings); err != nil {
		t.Fatalf("Open: %v", err)
	}
	<-be.entered // the attempt is under way and still blocked

	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("Open blocked for %v; the UI thread must not wait on the driver", elapsed)
	}
	if got := s.State(); got != StateOpening {
		t.Fatalf("state = %s, want Opening while the driver works", got)
	}

	close(be.release)
	waitForState(t, s, StateConnected)
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestOpenRefusesInvalidSettings(t *testing.T) {
	be := NewMockBackend(PortInfo{Name: "COM3"})
	s := NewSession(be)

	bad := []Settings{
		{},
		{Port: "COM3"},                 // no baud rate
		{Port: "COM3", BaudRate: 9600}, // no data bits
		{Port: "COM3", BaudRate: 9600, DataBits: DataBits(8)},                      // no stop bits
		{Port: "COM3", BaudRate: 10, DataBits: DataBits(8), StopBits: StopBits(1)}, // baud out of range
	}
	for _, settings := range bad {
		if err := s.Open(settings); err == nil {
			t.Errorf("Open(%+v) was accepted", settings)
		} else if got := s.State(); got != StateDisconnected {
			t.Errorf("Open(%+v) moved the state to %s; a refused form must not", settings, got)
		}
		if got := len(be.Opens()); got != 0 {
			t.Fatalf("a refused Open still reached the backend (%d opens)", got)
		}
	}
	if s.LastError() == nil {
		t.Fatal("a refused Open left no error for the UI to show")
	}
}

func TestOpenWithoutBackend(t *testing.T) {
	s := NewSession(nil)
	if err := s.Open(testSettings); !errors.Is(err, ErrNoBackend) {
		t.Fatalf("Open without a backend = %v, want ErrNoBackend", err)
	}
	if _, err := s.Ports(); !errors.Is(err, ErrNoBackend) {
		t.Fatalf("Ports without a backend = %v, want ErrNoBackend", err)
	}
	if got := s.State(); got != StateDisconnected {
		t.Fatalf("state = %s, want Disconnected", got)
	}
}

func TestOpenFailureLandsInErrorAndRetryWorks(t *testing.T) {
	be := NewMockBackend(PortInfo{Name: "COM3"})
	s := NewSession(be)
	be.FailOpen(errors.New("port is busy"))

	if err := s.Open(testSettings); err != nil {
		t.Fatalf("Open: %v", err)
	}
	waitForState(t, s, StateError)

	err := s.LastError()
	if err == nil || !strings.Contains(err.Error(), "busy") || !strings.Contains(err.Error(), "COM3") {
		t.Fatalf("last error = %v, want it to name the port and the cause", err)
	}
	if !strings.Contains(s.LastErrorString(), "busy") {
		t.Fatalf("LastErrorString = %q", s.LastErrorString())
	}
	if s.IsConnected() {
		t.Fatal("a failed open claims to be connected")
	}

	// Error is one of the two states a retry may start from.
	be.FailOpen(nil)
	if err := s.Open(testSettings); err != nil {
		t.Fatalf("retry Open: %v", err)
	}
	waitForState(t, s, StateConnected)
	if s.LastError() != nil {
		t.Fatalf("a successful retry left the error %v behind", s.LastError())
	}
	if got := len(be.Opens()); got != 1 {
		t.Fatalf("backend opened %d ports, want the one that succeeded", got)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestDoubleOpenIsRejected(t *testing.T) {
	t.Run("while connected", func(t *testing.T) {
		s, _ := connectedSession(t)
		defer s.Close()

		err := s.Open(testSettings)
		if !errors.Is(err, ErrIllegalTransition) {
			t.Fatalf("second Open = %v, want ErrIllegalTransition", err)
		}
		if !strings.Contains(err.Error(), "Connected") {
			t.Fatalf("error %q should name the state that refused it", err)
		}
		if s.State() != StateConnected {
			t.Fatalf("state = %s, want the first connection untouched", s.State())
		}
	})

	t.Run("while opening", func(t *testing.T) {
		be := newGatedBackend(PortInfo{Name: "COM3"})
		s := NewSession(be)
		if err := s.Open(testSettings); err != nil {
			t.Fatalf("first Open: %v", err)
		}
		<-be.entered

		err := s.Open(testSettings)
		if !errors.Is(err, ErrIllegalTransition) {
			t.Fatalf("second Open = %v, want ErrIllegalTransition", err)
		}
		if !strings.Contains(err.Error(), "Opening") {
			t.Fatalf("error %q should name the state that refused it", err)
		}
		close(be.release)
		waitForState(t, s, StateConnected)
		if err := s.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})

	t.Run("while closing", func(t *testing.T) {
		be := newGatedBackend(PortInfo{Name: "COM3"})
		s := NewSession(be)
		if err := s.Open(testSettings); err != nil {
			t.Fatalf("Open: %v", err)
		}
		<-be.entered

		closed := make(chan error, 1)
		go func() { closed <- s.Close() }()
		waitForState(t, s, StateClosing)

		if err := s.Open(testSettings); !errors.Is(err, ErrIllegalTransition) {
			t.Fatalf("Open while closing = %v, want ErrIllegalTransition", err)
		}
		if _, err := s.Write([]byte("x")); !errors.Is(err, ErrNotOpen) {
			t.Fatalf("Write while closing = %v, want ErrNotOpen", err)
		}

		close(be.release)
		if err := <-closed; err != nil {
			t.Fatalf("Close: %v", err)
		}
		waitForState(t, s, StateDisconnected)
	})
}

func TestCloseDuringOpeningDoesNotLeak(t *testing.T) {
	before := runtime.NumGoroutine()

	be := newGatedBackend(PortInfo{Name: "COM3"})
	s := NewSession(be)
	if err := s.Open(testSettings); err != nil {
		t.Fatalf("Open: %v", err)
	}
	<-be.entered

	// The close has to wait for the driver, so let the attempt finish from
	// another goroutine while Close is already in flight.
	go func() {
		time.Sleep(30 * time.Millisecond)
		close(be.release)
	}()
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := s.State(); got != StateDisconnected {
		t.Fatalf("state = %s, want Disconnected", got)
	}

	// The port the driver handed out must not outlive the attempt.
	opens := be.Opens()
	if len(opens) != 1 {
		t.Fatalf("the driver produced %d ports, want 1", len(opens))
	}
	if _, err := opens[0].Write([]byte("late")); !errors.Is(err, ErrClosed) {
		t.Fatalf("the port opened during the race is still live: %v", err)
	}
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn != nil {
		t.Fatal("a closed session still holds a connection")
	}
	waitForGoroutines(t, before, "close during opening")
}

func TestCloseIsIdempotent(t *testing.T) {
	s, port := connectedSession(t)

	for i := 0; i < 3; i++ {
		if err := s.Close(); err != nil {
			t.Fatalf("Close %d: %v", i, err)
		}
		if got := s.State(); got != StateDisconnected {
			t.Fatalf("Close %d left the state %s", i, got)
		}
	}
	// Closing a session that was never opened is not an error either.
	if err := s.Close(); err != nil {
		t.Fatalf("Close after close: %v", err)
	}
	if _, err := port.Write([]byte("late")); !errors.Is(err, ErrClosed) {
		t.Fatalf("the port outlived the session: %v", err)
	}
	if s.LastError() != nil {
		t.Fatalf("a clean close left the error %v", s.LastError())
	}
}

func TestConcurrentCloseCallsAgree(t *testing.T) {
	s, _ := connectedSession(t)

	const closers = 8
	var wg sync.WaitGroup
	results := make([]error, closers)
	start := make(chan struct{})
	for i := 0; i < closers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i] = s.Close()
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range results {
		if err != nil {
			t.Errorf("closer %d: %v", i, err)
		}
	}
	if got := s.State(); got != StateDisconnected {
		t.Fatalf("state = %s", got)
	}
}

func TestCloseStopsTheReader(t *testing.T) {
	before := runtime.NumGoroutine()

	be := NewMockBackend(PortInfo{Name: "COM3"})
	s := NewSession(be)
	if err := s.Open(testSettings); err != nil {
		t.Fatalf("Open: %v", err)
	}
	waitForState(t, s, StateConnected)
	port := be.LastPort()
	if err := port.Receive([]byte("hello")); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	waitForBuffered(t, s, 5)

	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := string(s.RXBuffer()); got != "hello" {
		t.Fatalf("the buffer was lost on close: %q", got)
	}

	// Nothing may reach the view after the close, whichever way the feed
	// lands. (A post-close Receive on the mock is itself racy — it picks
	// between a ready send and the closed channel — so the assertion here is
	// about the session, not about the mock's refusal.)
	_ = port.Receive([]byte("more"))
	time.Sleep(50 * time.Millisecond)
	if got := string(s.RXBuffer()); got != "hello" {
		t.Fatalf("the reader kept appending after Close: %q", got)
	}
	waitForGoroutines(t, before, "the reader")
}

func TestReceivedBytesReachTheVisibleBuffer(t *testing.T) {
	s, port := connectedSession(t)
	defer s.Close()

	var want string
	for _, payload := range []string{"AT\r", "+OK\r\n", "\n"} {
		if err := port.Receive([]byte(payload)); err != nil {
			t.Fatalf("Receive(%q): %v", payload, err)
		}
		want += payload
		waitForBuffered(t, s, len(want))
	}

	if got := string(s.RXBuffer()); got != want {
		t.Fatalf("buffer = %q, want %q", got, want)
	}
	stats := s.Stats()
	if stats.RXBytes != 9 {
		t.Fatalf("RXBytes = %d, want 9", stats.RXBytes)
	}
	if stats.RXReads != 3 {
		t.Fatalf("RXReads = %d, want 3", stats.RXReads)
	}
	if stats.RXBuffered != 9 {
		t.Fatalf("RXBuffered = %d, want 9", stats.RXBuffered)
	}
	if stats.State != StateConnected || stats.Paused {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestOverflowDropsOldestAndCounts(t *testing.T) {
	s, port := connectedSession(t, WithRXCapacity(8))
	defer s.Close()

	if err := port.Receive([]byte("abcdefgh")); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	waitForCount(t, s, 8)
	if stats := s.Stats(); stats.OverflowBytes != 0 {
		t.Fatalf("filling the buffer reported %d overflow bytes", stats.OverflowBytes)
	}

	if err := port.Receive([]byte("ijkl")); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	waitForCount(t, s, 12)

	if got, want := string(s.RXBuffer()), "efghijkl"; got != want {
		t.Fatalf("buffer = %q, want the newest eight %q", got, want)
	}
	stats := s.Stats()
	if stats.OverflowBytes != 4 {
		t.Fatalf("OverflowBytes = %d, want the four bytes dropped", stats.OverflowBytes)
	}
	if stats.RXBytes != 12 || stats.RXBuffered != 8 {
		t.Fatalf("stats = %+v, want 12 bytes seen and 8 kept", stats)
	}
}

func TestPauseKeepsDrainingButStopsAppending(t *testing.T) {
	s, port := connectedSession(t)
	defer s.Close()

	if err := port.Receive([]byte("before")); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	waitForCount(t, s, 6)

	s.Pause()
	if !s.Paused() {
		t.Fatal("Pause did not take")
	}
	// Bytes keep arriving while paused: the reader must not back up.
	if err := port.Receive([]byte("dropped")); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	waitForCount(t, s, 13)

	if got := string(s.RXBuffer()); got != "before" {
		t.Fatalf("a paused view grew to %q", got)
	}
	stats := s.Stats()
	if !stats.Paused {
		t.Fatalf("stats.Paused = false: %+v", stats)
	}
	if stats.RXBytes != 13 {
		t.Fatalf("RXBytes = %d, want the line to keep counting while paused", stats.RXBytes)
	}
	if stats.DroppedBytes != 7 {
		t.Fatalf("DroppedBytes = %d, want the 7 bytes skipped", stats.DroppedBytes)
	}

	s.Resume()
	if s.Paused() {
		t.Fatal("Resume did not take")
	}
	if err := port.Receive([]byte("after")); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	waitForCount(t, s, 18)
	if got, want := string(s.RXBuffer()), "beforeafter"; got != want {
		t.Fatalf("buffer = %q, want %q", got, want)
	}

	if s.TogglePause() != true || !s.Paused() {
		t.Fatal("TogglePause did not pause")
	}
	if s.TogglePause() != false || s.Paused() {
		t.Fatal("TogglePause did not resume")
	}
}

func TestClearRXKeepsCounters(t *testing.T) {
	s, port := connectedSession(t, WithRXCapacity(4))
	defer s.Close()

	if err := port.Receive([]byte("abcdef")); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	waitForCount(t, s, 6)
	s.ClearRX()

	if got := s.RXBuffer(); got != nil {
		t.Fatalf("ClearRX left %q", got)
	}
	if got := s.Stats().OverflowBytes; got != 2 {
		t.Fatalf("ClearRX reset the overflow count to %d", got)
	}
	if err := port.Receive([]byte("z")); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	waitForCount(t, s, 7)
	if got, want := string(s.RXBuffer()), "z"; got != want {
		t.Fatalf("buffer after clear = %q, want %q", got, want)
	}
}

func TestDisconnectMidReadLandsInError(t *testing.T) {
	s, port := connectedSession(t)

	if err := port.Receive([]byte("partial")); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	waitForCount(t, s, 7)
	if got, want := string(s.RXBuffer()), "partial"; got != want {
		t.Fatalf("buffer = %q, want %q", got, want)
	}

	port.Disconnect() // the cable is pulled
	waitForState(t, s, StateError)

	if err := s.LastError(); err == nil || !strings.Contains(err.Error(), "COM3") {
		t.Fatalf("last error = %v, want it to name the port that vanished", err)
	}
	if got, want := string(s.RXBuffer()), "partial"; got != want {
		t.Fatalf("a disconnect lost the buffer: %q", got)
	}
	if _, err := s.Write([]byte("gone")); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Write after a disconnect = %v, want ErrNotOpen", err)
	}

	// Reconnecting from Error opens a second port and clears the error.
	if err := s.Open(testSettings); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	waitForState(t, s, StateConnected)
	if s.LastError() != nil {
		t.Fatalf("reconnect left the error %v", s.LastError())
	}
	be := backendOf(t, s)
	if got := len(be.Opens()); got != 2 {
		t.Fatalf("backend opened %d ports, want 2", got)
	}
	// The buffer survives the reconnect, so a terminal view keeps history.
	if got, want := string(s.RXBuffer()), "partial"; got != want {
		t.Fatalf("buffer after reconnect = %q, want %q", got, want)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestQuietReadsKeepTheConnectionAlive(t *testing.T) {
	// A bounded read that times out reports (0, nil): a silent line, not a
	// failure. Several read bounds must pass without the state moving.
	s, _ := connectedSession(t)
	defer s.Close()

	bounds := int(5 * testSettings.Timeout() / time.Millisecond)
	deadline := time.Now().Add(time.Duration(bounds) * time.Millisecond)
	for time.Now().Before(deadline) {
		if got := s.State(); got != StateConnected {
			t.Fatalf("a quiet line moved the state to %s: %s", got, s.LastErrorString())
		}
		time.Sleep(time.Millisecond)
	}

	stats := s.Stats()
	if stats.RXBytes != 0 || stats.RXBuffered != 0 || stats.RXReads != 0 {
		t.Fatalf("a quiet line produced traffic: %+v", stats)
	}
	if stats.RXRate != 0 {
		t.Fatalf("a quiet line reported a rate of %v B/s", stats.RXRate)
	}
}

func TestDeliberateShutdownNeverLandsInError(t *testing.T) {
	// A Close racing a disappearing cable must end in Disconnected, and the
	// error a reader may have written must not survive the close.
	for i := 0; i < 25; i++ {
		s, port := connectedSession(t)
		if err := port.Receive([]byte("last words")); err != nil {
			t.Fatalf("Receive: %v", err)
		}

		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); port.Disconnect() }()
		go func() { defer wg.Done(); _ = s.Close() }()
		wg.Wait()

		if err := s.Close(); err != nil { // idempotent, and settles the race
			t.Fatalf("Close %d: %v", i, err)
		}
		if got := s.State(); got != StateDisconnected {
			t.Fatalf("run %d ended in %s, want Disconnected (last error: %s)", i, got, s.LastErrorString())
		}
		if err := s.LastError(); err != nil {
			t.Fatalf("run %d left the error %v behind a clean close", i, err)
		}
	}
}

func TestReconnectWhileOldReaderExits(t *testing.T) {
	// The reader that saw the disconnect is on its way out when the UI opens
	// again; the stale reader must not drag the new connection down.
	s, port := connectedSession(t)
	port.Disconnect()
	waitForState(t, s, StateError)

	for i := 0; i < 20; i++ {
		if err := s.Open(testSettings); err != nil {
			t.Fatalf("Open %d: %v", i, err)
		}
		waitForState(t, s, StateConnected)
		port = backendOf(t, s).LastPort()
		port.Disconnect()
		waitForState(t, s, StateError)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestWriteRefusedUnlessConnected(t *testing.T) {
	s := NewSession(NewMockBackend(PortInfo{Name: "COM3"}))

	if _, err := s.Write([]byte("x")); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Write while disconnected = %v, want ErrNotOpen", err)
	}
	if _, err := s.Send(false, "x", false); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Send while disconnected = %v, want ErrNotOpen", err)
	}

	be := backendOf(t, s)
	be.FailOpen(errors.New("busy"))
	if err := s.Open(testSettings); err != nil {
		t.Fatalf("Open: %v", err)
	}
	waitForState(t, s, StateError)
	if _, err := s.Write([]byte("x")); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("Write after a failed open = %v, want ErrNotOpen", err)
	}
}

func TestWriteCountsWhatItSends(t *testing.T) {
	s, port := connectedSession(t)
	defer s.Close()

	if _, err := s.Write([]byte("hello")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if _, err := s.Write(nil); !errors.Is(err, ErrEmptySend) {
		t.Fatalf("Write(nil) = %v, want ErrEmptySend", err)
	}
	if _, err := s.Write([]byte{}); !errors.Is(err, ErrEmptySend) {
		t.Fatalf("Write(empty) = %v, want ErrEmptySend", err)
	}

	stats := s.Stats()
	if stats.TXBytes != 5 || stats.TXPackets != 1 {
		t.Fatalf("stats = %+v, want 5 bytes in one packet", stats)
	}
	if got, want := port.WrittenString(), "hello"; got != want {
		t.Fatalf("port wrote %q, want %q", got, want)
	}
}

func TestWriteFailureIsReported(t *testing.T) {
	s, port := connectedSession(t)
	defer s.Close()

	port.SetWriteError(errors.New("output buffer full"))
	n, err := s.Write([]byte("hello"))
	if err == nil || n != 0 {
		t.Fatalf("Write = %d, %v; want the failure to surface", n, err)
	}
	if got := s.Stats().TXBytes; got != 0 {
		t.Fatalf("TXBytes = %d after a failed write, want 0", got)
	}
	if msg := s.LastErrorString(); !strings.Contains(msg, "output buffer full") {
		t.Fatalf("last error = %q", msg)
	}
	// A failed write is not a lost connection: the session stays usable.
	port.SetWriteError(nil)
	if _, err := s.Write([]byte("ok")); err != nil {
		t.Fatalf("Write after the fault cleared: %v", err)
	}
	if got := s.State(); got != StateConnected {
		t.Fatalf("state = %s after a write failure", got)
	}
}

func TestSendASCIIAndHEX(t *testing.T) {
	s, port := connectedSession(t)
	defer s.Close()

	tests := []struct {
		name      string
		hexMode   bool
		payload   string
		newline   bool
		wantBytes string
	}{
		{"ascii", false, "AT", false, "AT"},
		{"ascii with newline", false, "AT", true, "AT\r\n"},
		{"ascii newline only", false, "", true, "\r\n"},
		{"hex", true, "AA BB CC", false, "\xAA\xBB\xCC"},
		{"hex colons", true, "AA:BB:CC", false, "\xAA\xBB\xCC"},
		{"hex prefix", true, "0xAA", false, "\xAA"},
		{"hex with newline", true, "0D 0A", false, "\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, err := s.Send(tt.hexMode, tt.payload, tt.newline)
			if err != nil {
				t.Fatalf("Send: %v", err)
			}
			if n != len(tt.wantBytes) {
				t.Fatalf("Send reported %d bytes, want %d", n, len(tt.wantBytes))
			}
		})
	}
	if got := port.WrittenString(); got != "ATAT\r\n\r\n\xAA\xBB\xCC\xAA\xBB\xCC\xAA\r\n" {
		t.Fatalf("port wrote %q", got)
	}
	if got := s.Stats().TXBytes; got != uint64(len(port.WrittenString())) {
		t.Fatalf("TXBytes = %d, want %d", got, len(port.WrittenString()))
	}
}

func TestSendRejectsBadInput(t *testing.T) {
	s, port := connectedSession(t)
	defer s.Close()

	tests := []struct {
		name    string
		hexMode bool
		payload string
		want    error
	}{
		{"hex odd length", true, "ABC", ErrOddHexLength},
		{"hex bad digit", true, "ZZ", ErrInvalidHex},
		{"hex empty", true, "  ", ErrEmptyHex},
		{"hex separators only", true, "::", ErrEmptyHex},
		{"ascii empty", false, "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.Send(tt.hexMode, tt.payload, false)
			if tt.want == nil {
				if !errors.Is(err, ErrEmptySend) {
					t.Fatalf("Send(%q) = %v, want ErrEmptySend", tt.payload, err)
				}
				return
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("Send(%q) = %v, want %v", tt.payload, err, tt.want)
			}
		})
	}
	if got := port.WrittenString(); got != "" {
		t.Fatalf("a rejected send still wrote %q", got)
	}
	if got := s.Stats().TXBytes; got != 0 {
		t.Fatalf("a rejected send counted %d bytes", got)
	}
}

func TestSendFileChunksAndPaces(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	s, port := connectedSession(t)
	defer s.Close()

	const (
		size     = 4
		interval = 5 * time.Millisecond
	)
	data := []byte("0123456789") // packets "0123", "4567", "89"
	start := time.Now()
	n, err := s.SendFile(context.Background(), data, size, interval)
	if err != nil {
		t.Fatalf("SendFile: %v", err)
	}
	elapsed := time.Since(start)

	if n != len(data) {
		t.Fatalf("SendFile sent %d bytes, want %d", n, len(data))
	}
	writes := port.Written()
	if len(writes) != 3 {
		t.Fatalf("port saw %d writes, want 3", len(writes))
	}
	for i, want := range []string{"0123", "4567", "89"} {
		if string(writes[i]) != want {
			t.Errorf("packet %d = %q, want %q", i, writes[i], want)
		}
	}
	if min := 2 * interval; elapsed < min {
		t.Fatalf("3 packets took %v, want at least %v", elapsed, min)
	}
	if got := s.Stats().TXBytes; got != uint64(len(data)) {
		t.Fatalf("TXBytes = %d, want %d", got, len(data))
	}
}

func TestSendFileStopsOnCancelAndClose(t *testing.T) {
	t.Run("cancel", func(t *testing.T) {
		s, port := connectedSession(t)
		defer s.Close()

		ctx, cancel := context.WithCancel(context.Background())
		data := bytes.Repeat([]byte{'z'}, 100)
		done := make(chan struct{})
		go func() {
			defer close(done)
			if _, err := s.SendFile(ctx, data, 1, 2*time.Millisecond); !errors.Is(err, context.Canceled) {
				t.Errorf("SendFile = %v, want context.Canceled", err)
			}
		}()
		time.Sleep(20 * time.Millisecond)
		cancel()
		<-done

		if got := len(port.Written()); got == 0 || got >= 100 {
			t.Fatalf("a cancelled file send made %d writes, want a partial run", got)
		}
	})

	t.Run("close", func(t *testing.T) {
		s, port := connectedSession(t)
		defer s.Close()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		data := bytes.Repeat([]byte{'z'}, 100)
		errs := make(chan error, 1)
		go func() {
			_, err := s.SendFile(ctx, data, 1, 2*time.Millisecond)
			errs <- err
		}()
		time.Sleep(20 * time.Millisecond)
		if err := s.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		select {
		case err := <-errs:
			if !errors.Is(err, ErrNotOpen) {
				t.Fatalf("SendFile after a close = %v, want ErrNotOpen", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("SendFile did not notice the close")
		}
		if got := len(port.Written()); got == 0 {
			t.Fatal("the file send wrote nothing at all")
		}
	})
}

// fakeClock drives Stats so a rate can be asserted exactly instead of waited
// for. It is unexported on purpose: production reads the wall clock.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func TestStatsRates(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}
	s := NewSession(NewMockBackend(PortInfo{Name: "COM3"}), withClock(clock.now))
	if err := s.Open(testSettings); err != nil {
		t.Fatalf("Open: %v", err)
	}
	waitForState(t, s, StateConnected)
	port := backendOf(t, s).LastPort()
	defer s.Close()

	// The first sample only sets the baseline.
	if st := s.Stats(); st.RXRate != 0 || st.TXRate != 0 {
		t.Fatalf("first sample = %+v, want zero rates", st)
	}

	if err := port.Receive(bytes.Repeat([]byte{'a'}, 100)); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	waitForCount(t, s, 100)
	if _, err := s.Write([]byte("hello")); err != nil {
		t.Fatalf("Write: %v", err)
	}

	clock.advance(2 * time.Second)
	st := s.Stats()
	if st.RXRate != 50 {
		t.Errorf("RXRate = %v, want 50 B/s over 2 s", st.RXRate)
	}
	if st.TXRate != 2.5 {
		t.Errorf("TXRate = %v, want 2.5 B/s over 2 s", st.TXRate)
	}

	// A quiet second reports no traffic, not a negative rate.
	clock.advance(time.Second)
	st = s.Stats()
	if st.RXRate != 0 || st.TXRate != 0 {
		t.Errorf("idle rates = %v/%v, want zero", st.RXRate, st.TXRate)
	}

	// Sampling at the same instant must not divide by zero or invent a rate.
	if st = s.Stats(); st.RXRate != 0 || st.TXRate != 0 {
		t.Errorf("repeated sample at one instant = %+v", st)
	}
}

func TestStatsRatesSurviveFrameRatePolling(t *testing.T) {
	// The UI polls Stats more than once per frame — the sidebar reads the
	// counters, the traffic meter samples the rates — so a window measured
	// "since the previous call" would be a few milliseconds of mostly
	// nothing. That is what made a line carrying ~12 KB/s report 0 B/s.
	// The rate must be measured over a fixed window and held between
	// samples, whatever cadence the caller uses.
	clock := &fakeClock{t: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)}
	s := NewSession(NewMockBackend(PortInfo{Name: "COM3"}), withClock(clock.now))
	if err := s.Open(testSettings); err != nil {
		t.Fatalf("Open: %v", err)
	}
	waitForState(t, s, StateConnected)
	port := backendOf(t, s).LastPort()
	defer s.Close()

	// The first call opens the window and reports nothing yet.
	if st := s.Stats(); st.RXRate != 0 {
		t.Fatalf("first sample reported %v B/s", st.RXRate)
	}
	if err := port.Receive(make([]byte, 100)); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	waitForCount(t, s, 100)

	// Sixty polls inside the window: no spike, no invented traffic.
	for i := 0; i < 60; i++ {
		clock.advance(4 * time.Millisecond)
		if st := s.Stats(); st.RXRate != 0 {
			t.Fatalf("poll %d inside the window reported %v B/s", i, st.RXRate)
		}
	}
	// The window closes: 100 bytes over exactly 250 ms.
	clock.advance(10 * time.Millisecond)
	if st := s.Stats(); st.RXRate != 400 {
		t.Errorf("closed window reported %v B/s, want 400", st.RXRate)
	}
	// And the value is held, not recomputed over the next few milliseconds.
	for i := 0; i < 60; i++ {
		clock.advance(4 * time.Millisecond)
		if st := s.Stats(); st.RXRate != 400 {
			t.Fatalf("poll %d of the held rate reported %v B/s, want 400", i, st.RXRate)
		}
	}
	// A quiet window reports no traffic.
	clock.advance(10 * time.Millisecond)
	if st := s.Stats(); st.RXRate != 0 {
		t.Errorf("a quiet window reported %v B/s, want zero", st.RXRate)
	}
}

func TestRXCallbackOwnsTheBytesItIsGiven(t *testing.T) {
	// The app's RX callback queues the bytes for the UI thread, so the slice
	// it receives has to outlive the reader's buffer. The reader reuses one
	// buffer for every read: without a copy the next read overwrites the
	// packet before the frame that draws it runs.
	s, port := connectedSession(t)
	defer s.Close()

	got := make(chan []byte, 4)
	s.OnRX(func(p []byte) { got <- p })

	first := []byte("first packet")
	if err := port.Receive(first); err != nil {
		t.Fatalf("Receive first: %v", err)
	}
	var firstSeen []byte
	select {
	case firstSeen = <-got:
	case <-time.After(time.Second):
		t.Fatal("no callback for the first packet")
	}

	second := []byte("second packet")
	if err := port.Receive(second); err != nil {
		t.Fatalf("Receive second: %v", err)
	}
	select {
	case <-got:
	case <-time.After(time.Second):
		t.Fatal("no callback for the second packet")
	}

	if string(firstSeen) != string(first) {
		t.Errorf("the first callback's bytes became %q after the next read, want %q", firstSeen, first)
	}
}

func TestPortsDelegatesToBackend(t *testing.T) {
	be := NewMockBackend(
		PortInfo{Name: "COM3", Description: "USB Serial"},
		PortInfo{Name: "COM7", IsUSB: true, VID: "10C4", PID: "EA60"},
	)
	s := NewSession(be)

	ports, err := s.Ports()
	if err != nil {
		t.Fatalf("Ports: %v", err)
	}
	if len(ports) != 2 || ports[0].Describe() != "USB Serial" || ports[1].Describe() != "10C4:EA60" {
		t.Fatalf("Ports = %+v", ports)
	}

	be.SetPorts(PortInfo{Name: "COM9"})
	if ports, err = s.Ports(); err != nil || len(ports) != 1 || ports[0].Name != "COM9" {
		t.Fatalf("Ports after SetPorts = %+v, %v", ports, err)
	}
}

func TestConcurrentUseIsRaceFree(t *testing.T) {
	// The UI thread polls, a sender writes, a file sender streams packets and
	// the line keeps delivering while the connection is opened, closed and
	// reopened underneath all of them.
	s := NewSession(NewMockBackend(PortInfo{Name: "COM3"}), WithRXCapacity(512))
	stop := make(chan struct{})
	var wg sync.WaitGroup

	wg.Add(1)
	go func() { // the UI thread: reads every frame
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = s.State()
			_ = s.Stats()
			_ = s.Settings()
			_ = s.RXBuffer()
			_ = s.LastError()
			_ = s.LastErrorString()
			_ = s.String()
		}
	}()

	wg.Add(1)
	go func() { // the line: bytes arrive whatever the session is doing
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if be := backendOf(t, s); be != nil {
				if port := be.LastPort(); port != nil {
					_ = port.Receive([]byte("telemetry line\n"))
				}
			}
			time.Sleep(time.Millisecond)
		}
	}()

	wg.Add(1)
	go func() { // a timer sending loop
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			_, _ = s.Send(false, "PING\r\n", false)
			_, _ = s.Send(true, "AA BB", true)
			_, _ = s.Send(true, "A", false)
		}
	}()

	wg.Add(1)
	go func() { // a file send that gets interrupted
		defer wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		_, _ = s.SendFile(ctx, bytes.Repeat([]byte{'f'}, 4096), 32, time.Millisecond)
	}()

	wg.Add(1)
	go func() { // the UI toggling pause and the connection itself
		defer wg.Done()
		deadline := time.Now().Add(400 * time.Millisecond)
		for time.Now().Before(deadline) {
			s.TogglePause()
			s.Pause()
			s.Resume()
			if err := s.Open(testSettings); err != nil && !errors.Is(err, ErrIllegalTransition) {
				t.Errorf("Open: %v", err)
				return
			}
			waitForStateOrDeadline(t, s, StateConnected, 500*time.Millisecond)
			if err := s.Close(); err != nil {
				t.Errorf("Close: %v", err)
				return
			}
		}
	}()

	time.Sleep(600 * time.Millisecond)
	close(stop)
	wg.Wait()

	if err := s.Close(); err != nil {
		t.Fatalf("final Close: %v", err)
	}
	if got := s.State(); got != StateDisconnected {
		t.Fatalf("final state = %s, want Disconnected", got)
	}
	stats := s.Stats()
	if stats.RXBuffered > stats.RXCapacity {
		t.Fatalf("buffer grew past its capacity: %+v", stats)
	}
}

// waitForStateOrDeadline is waitForState with a deadline, for goroutines that
// must not hang a test.
func waitForStateOrDeadline(t *testing.T, s *Session, want State, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		if s.State() == want || time.Now().After(deadline) {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// backendOf returns the mock driving a session. It reports through tb and
// keeps going, so a helper goroutine can ask without calling t.Fatal from off
// the test's own goroutine.
func backendOf(tb testing.TB, s *Session) *MockBackend {
	tb.Helper()
	if be, ok := s.backend.(*MockBackend); ok {
		return be
	}
	tb.Errorf("the session is not running on a MockBackend")
	return nil
}
