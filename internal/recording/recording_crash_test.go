package recording

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/liustack/sqlite"
)

// TestCrashRecoveryKeepsCommittedBatches kills a writer process with
// Process.Kill (SIGKILL on Unix) after at least one batch has been committed.
// Reopening the database must recover the committed rows through SQLite's WAL
// and report the unfinished session as incomplete, never as clean EOF.
func TestCrashRecoveryKeepsCommittedBatches(t *testing.T) {
	if os.Getenv("RECORDING_CRASH_HELPER") == "1" {
		t.Skip("helper process")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "capture.db")
	ready := filepath.Join(dir, "ready")
	cmd := exec.Command(os.Args[0], "-test.run=^TestRecordingCrashHelper$")
	cmd.Env = append(os.Environ(),
		"RECORDING_CRASH_HELPER=1",
		"RECORDING_CRASH_PATH="+path,
		"RECORDING_CRASH_READY="+ready,
	)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child did not commit a batch in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()

	r, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	rows := 0
	for {
		if _, err := r.Next(); err != nil {
			if !errors.Is(err, ErrIncomplete) {
				t.Fatalf("after crash: rows=%d err=%v, want ErrIncomplete", rows, err)
			}
			break
		}
		rows++
	}
	if rows < batchRows || rows > 250 {
		t.Fatalf("recovered %d rows, want between %d and 250", rows, batchRows)
	}
}

// TestRecordingCrashHelper is run in a child test process by
// TestCrashRecoveryKeepsCommittedBatches.
func TestRecordingCrashHelper(t *testing.T) {
	if os.Getenv("RECORDING_CRASH_HELPER") != "1" {
		t.Skip("only the crash test parent runs this helper")
	}
	path := os.Getenv("RECORDING_CRASH_PATH")
	ready := os.Getenv("RECORDING_CRASH_READY")
	w, err := Start(path, Metadata{Channels: []Channel{{Name: "x"}}, TimeBase: "host"}, 256)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1700000000, 0)
	for i := 0; i < 250; i++ {
		v := float64(i)
		if err := w.Append(Sample{Time: at.Add(time.Duration(i) * time.Millisecond), Values: []*float64{&v}}); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sqlite.Open(recordingDSN(path, readerPragmas))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM samples`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n >= batchRows {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d rows committed before crash", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = db.Close()
	if err := os.WriteFile(ready, []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	select {} // wait to be killed
}
