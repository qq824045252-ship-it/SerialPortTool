package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/recording"
)

func TestRawReplayFeedsTerminal(t *testing.T) {
	m, updates := recordingTestModel()
	path := filepath.Join(t.TempDir(), "raw.db")
	w, err := recording.StartRaw(path, 8)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.AppendRaw([]byte("raw bytes\n"), time.Unix(1, 0), false, 0); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := m.ReplayRecording(path, m.recordingReplaySample); err != nil {
		t.Fatal(err)
	}
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	if !strings.Contains(m.Term.Text(), "raw bytes") {
		t.Fatalf("terminal missing replayed bytes: %q", m.Term.Text())
	}
	if !strings.Contains(m.RecordingMessage(), "校验通过") {
		t.Fatalf("message = %q", m.RecordingMessage())
	}
}

func TestRawRecordingCapturesBytesFromPort(t *testing.T) {
	m, port, queue := connectedTestTerminal(t)
	m.RecordingRaw = true
	path := filepath.Join(t.TempDir(), "raw.db")
	if err := m.RecordingStart(path); err != nil {
		t.Fatal(err)
	}
	if m.RecordingMessage() != "录制原始字节中" {
		t.Fatalf("message = %q", m.RecordingMessage())
	}
	if err := port.Receive([]byte("hello raw\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		r, err := recording.Open(path)
		if err == nil {
			if r.IsRaw() {
				chunk, nextErr := r.NextRaw()
				r.Close()
				if nextErr == nil && string(chunk.Data) == "hello raw\n" {
					break
				}
			} else {
				r.Close()
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("raw chunk was not recorded")
		}
		time.Sleep(5 * time.Millisecond)
	}
	m.RecordingStop()
	for m.recording.rawClosing != nil && time.Now().Before(deadline) {
		queue.drain()
		time.Sleep(time.Millisecond)
	}
	if m.RecordingMessage() != "录制已保存" {
		t.Fatalf("message = %q", m.RecordingMessage())
	}
	if err := m.ReplayRecording(path, m.recordingReplaySample); err != nil {
		t.Fatal(err)
	}
	for m.recording.replay != nil && time.Now().Before(deadline) {
		queue.drain()
		time.Sleep(time.Millisecond)
	}
	if m.recording.replay != nil {
		t.Fatal("raw replay did not finish")
	}
	if !strings.Contains(m.Term.Text(), "hello raw") {
		t.Fatalf("terminal missing replayed raw bytes: %q", m.Term.Text())
	}
}

func TestRawReplayPacingFollowsRecordedTimestamps(t *testing.T) {
	m, updates := recordingTestModel()
	path := filepath.Join(t.TempDir(), "raw.db")
	w, err := recording.StartRaw(path, 8)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(100, 0)
	for i := 0; i < 4; i++ {
		if err := w.AppendRaw([]byte{'a' + byte(i)}, at.Add(time.Duration(i)*30*time.Millisecond), false, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	m.ShowTimestamp = false
	m.recording.replayPaced = true
	started := time.Now()
	if err := m.ReplayRecording(path, m.recordingReplaySample); err != nil {
		t.Fatal(err)
	}
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	if elapsed := time.Since(started); elapsed < 60*time.Millisecond {
		t.Fatalf("paced replay finished in %v, want the 90ms recorded cadence", elapsed)
	}
	if got := m.Term.Text(); got != "abcd" {
		t.Fatalf("terminal = %q, want abcd", got)
	}
}

func TestRawReplayPacingCanBeDisabledMidWait(t *testing.T) {
	m, updates := recordingTestModel()
	path := filepath.Join(t.TempDir(), "raw.db")
	w, err := recording.StartRaw(path, 8)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(100, 0)
	for i := 0; i < 3; i++ {
		if err := w.AppendRaw([]byte{'a' + byte(i)}, at.Add(time.Duration(i)*time.Second), false, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	m.ShowTimestamp = false
	m.recording.replayPaced = true
	started := time.Now()
	if err := m.ReplayRecording(path, m.recordingReplaySample); err != nil {
		t.Fatal(err)
	}
	var first func()
	select {
	case first = <-updates:
	case <-time.After(5 * time.Second):
		t.Fatal("no first delivery")
	}
	first()
	if err := m.ReplaySetPaced(false); err != nil {
		t.Fatal(err)
	}
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatalf("disabling pacing did not interrupt the wait: %v", elapsed)
	}
	if got := m.Term.Text(); got != "abc" {
		t.Fatalf("terminal = %q, want abc", got)
	}
}
