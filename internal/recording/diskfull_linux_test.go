//go:build linux

package recording

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestDiskFullAbortPreservesCommittedRows simulates a full disk by running a
// child process with a small RLIMIT_FSIZE: SQLite writes start failing with
// EFBIG after the committed batches have already been fsynced. Reopening the
// database must return the committed rows and then ErrIncomplete, and the
// writer must surface the write error instead of reporting success.
func TestDiskFullAbortPreservesCommittedRows(t *testing.T) {
	if os.Getenv("RECORDING_FSIZE_HELPER") == "1" {
		t.Skip("helper process")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "full.db")
	status := filepath.Join(dir, "status")
	cmd := exec.Command(os.Args[0], "-test.run=^TestDiskFullHelper$")
	cmd.Env = append(os.Environ(),
		"RECORDING_FSIZE_HELPER=1",
		"RECORDING_FSIZE_PATH="+path,
		"RECORDING_FSIZE_STATUS="+status,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("helper failed: %v\n%s", err, out)
	}
	statusData, err := os.ReadFile(status)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(statusData), "close: <nil>") {
		t.Fatalf("writer reported success after write failures: %s", statusData)
	}
	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	rows := 0
	for {
		_, err := r.Next()
		if errors.Is(err, ErrIncomplete) {
			break
		}
		if err != nil {
			t.Fatalf("after %d rows: %v", rows, err)
		}
		rows++
	}
	if rows == 0 || rows >= 20000 {
		t.Fatalf("recovered %d committed rows, want between 1 and 19999", rows)
	}
}

// TestDiskFullHelper is run in a child process by
// TestDiskFullAbortPreservesCommittedRows.
func TestDiskFullHelper(t *testing.T) {
	if os.Getenv("RECORDING_FSIZE_HELPER") != "1" {
		t.Skip("only the disk-full parent runs this helper")
	}
	path := os.Getenv("RECORDING_FSIZE_PATH")
	status := os.Getenv("RECORDING_FSIZE_STATUS")
	signal.Ignore(syscall.SIGXFSZ)
	var lim unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_FSIZE, &lim); err != nil {
		t.Fatal(err)
	}
	lim.Cur = 64 * 1024
	if err := unix.Setrlimit(unix.RLIMIT_FSIZE, &lim); err != nil {
		t.Fatal(err)
	}
	w, err := StartWithOptions(path, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"},
		Options{QueueSize: 64, BatchRows: 10, BatchInterval: 5 * time.Millisecond})
	if err != nil {
		if writeErr := os.WriteFile(status, []byte("start: "+err.Error()), 0600); writeErr != nil {
			t.Fatal(writeErr)
		}
		return
	}
	at := time.Unix(1700000000, 0)
	var appendErr error
	for i := 0; i < 20000; i++ {
		v := float64(i)
		if appendErr = w.Append(Sample{Time: at.Add(time.Duration(i) * time.Millisecond), Values: []*float64{&v}}); appendErr != nil {
			break
		}
		if i%20 == 0 {
			time.Sleep(time.Millisecond)
		}
	}
	closeErr := w.Close()
	msg := "append: " + errText(appendErr) + "\nclose: " + errText(closeErr)
	if err := os.WriteFile(status, []byte(msg), 0600); err != nil {
		t.Fatal(err)
	}
}

func errText(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}
