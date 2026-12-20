//go:build linux

package serial

import (
	"fmt"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// openPTY returns a pseudo-terminal master and the path of its slave. The
// slave is a real tty device that go.bug.st/serial can open with termios, so
// the real backend and the Session reader/writer can be exercised without a
// physical UART.
func openPTY(t *testing.T) (*os.File, string) {
	t.Helper()
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("no /dev/ptmx: %v", err)
	}
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		unix.Close(fd)
		t.Skipf("unlock pty: %v", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		unix.Close(fd)
		t.Skipf("pty number: %v", err)
	}
	return os.NewFile(uintptr(fd), "ptmx"), fmt.Sprintf("/dev/pts/%d", n)
}

func ptySettings(path string) Settings {
	return Settings{
		Port:        path,
		BaudRate:    115200,
		DataBits:    8,
		Parity:      ParityNone,
		StopBits:    1,
		ReadTimeout: 50 * time.Millisecond,
	}
}

func TestRealBackendLoopbackOverPTY(t *testing.T) {
	master, slave := openPTY(t)
	defer master.Close()

	port, err := NewRealBackend().Open(ptySettings(slave))
	if err != nil {
		t.Skipf("real backend cannot open pty %s: %v", slave, err)
	}
	defer port.Close()

	if _, err := port.Write([]byte("hello")); err != nil {
		t.Fatalf("port write: %v", err)
	}
	buf := make([]byte, 5)
	_ = master.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(master, buf); err != nil {
		t.Fatalf("master read: %v", err)
	}
	if string(buf) != "hello" {
		t.Fatalf("master got %q, want hello", buf)
	}

	if _, err := master.Write([]byte("world")); err != nil {
		t.Fatalf("master write: %v", err)
	}
	got := make([]byte, 5)
	deadline := time.Now().Add(2 * time.Second)
	for {
		n, err := port.Read(got)
		if err != nil {
			t.Fatalf("port read: %v", err)
		}
		if n == len(got) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("port read timed out after %d bytes", n)
		}
	}
	if string(got) != "world" {
		t.Fatalf("port got %q, want world", got)
	}
}

func TestSessionWithRealBackendOverPTY(t *testing.T) {
	master, slave := openPTY(t)
	defer master.Close()

	backend := NewRealBackend()
	s := NewSession(backend)
	var mu sync.Mutex
	var received []byte
	done := make(chan struct{})
	s.OnRX(func(data []byte) {
		mu.Lock()
		received = append(received, data...)
		mu.Unlock()
		select {
		case <-done:
		default:
			close(done)
		}
	})
	if err := s.Open(ptySettings(slave)); err != nil {
		t.Skipf("session open pty %s: %v", slave, err)
	}
	defer s.Close()
	deadline := time.Now().Add(2 * time.Second)
	for s.State() != StateConnected && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.State() != StateConnected {
		t.Fatalf("state = %v, err = %v", s.State(), s.LastError())
	}

	if _, err := s.Write([]byte("ping")); err != nil {
		t.Fatalf("session write: %v", err)
	}
	buf := make([]byte, 4)
	_ = master.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := io.ReadFull(master, buf); err != nil {
		t.Fatalf("master read: %v", err)
	}
	if string(buf) != "ping" {
		t.Fatalf("master got %q", buf)
	}

	if _, err := master.Write([]byte("pong")); err != nil {
		t.Fatalf("master write: %v", err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("session did not deliver pong")
	}
	mu.Lock()
	defer mu.Unlock()
	if string(received) != "pong" {
		t.Fatalf("session received %q, want pong", received)
	}
}
