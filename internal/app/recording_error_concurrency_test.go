package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/recording"
)

func TestReplayOpenFailureReportsQueuedCommands(t *testing.T) {
	m, updates := recordingTestModel()
	m.spectrum.Size, m.spectrum.Rate = "8", "100"
	m.spectrumApply()
	ctx, cancel := context.WithCancel(context.Background())
	r := &replayRun{cancel: make(chan struct{}), commands: make(chan replayCommand, 4), ctx: ctx, cancelScan: cancel}
	m.recording.replay = r
	if err := m.ReplaySeek(1); err != nil {
		t.Fatal(err)
	}
	if err := m.ReplayPause(true); err != nil {
		t.Fatal(err)
	}
	go m.replayWorker(r, filepath.Join(t.TempDir(), "missing"), 0, func(recording.Metadata, recording.Sample) {})
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	if msg := m.RecordingMessage(); !strings.Contains(msg, "2 queued replay command(s) not executed") {
		t.Fatal(msg)
	}
	if err := m.ReplaySeek(0); err == nil {
		t.Fatal("accepted command after failure")
	}
}

func TestReplaySeekFailureReportsRemainingCommandsAndKeepsPlot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture")
	w, err := recording.Start(path, recording.Metadata{Channels: []recording.Channel{{Name: "x"}}, TimeBase: "host"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	m, updates := recordingTestModel()
	m.spectrum.Size, m.spectrum.Rate = "8", "100"
	m.spectrumApply()
	ctx, cancel := context.WithCancel(context.Background())
	r := &replayRun{cancel: make(chan struct{}), commands: make(chan replayCommand, 4), ctx: ctx, cancelScan: cancel}
	m.recording.replay = r
	value := 3.0
	m.recordingReplaySample(recording.Metadata{Channels: []recording.Channel{{Name: "x"}}}, recording.Sample{Time: time.Unix(1, 0), Values: []*float64{&value}})
	before := len(m.selection.Frames())
	if before == 0 {
		t.Fatal("failed to seed the selection capture")
	}
	if err := m.ReplaySeek(10); err != nil {
		t.Fatal(err)
	}
	if err := m.ReplayPause(true); err != nil {
		t.Fatal(err)
	}
	go m.replayWorker(r, path, 0, func(recording.Metadata, recording.Sample) {})
	waitRecording(t, updates, func() bool { return m.recording.replay == nil })
	if msg := m.RecordingMessage(); !strings.Contains(msg, "seek command failed") || !strings.Contains(msg, "1 queued replay command(s) not executed") {
		t.Fatal(msg)
	}
	if len(m.selection.Frames()) != before {
		t.Fatal("failed seek cleared plot")
	}
}

func TestReplayCancellationDiscardsQueuedDelivery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "capture")
	w, err := recording.Start(path, recording.Metadata{Channels: []recording.Channel{{Name: "x"}}, TimeBase: "host"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	value := 1.0
	if err := w.Append(recording.Sample{Time: time.Unix(1, 0), Values: []*float64{&value}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	m, updates := recordingTestModel()
	delivered := false
	if err := m.ReplayRecording(path, func(recording.Metadata, recording.Sample) { delivered = true }); err != nil {
		t.Fatal(err)
	}
	var callback func()
	select {
	case callback = <-updates:
	case <-time.After(5 * time.Second):
		t.Fatal("no queued delivery")
	}
	m.ReplayStop()
	callback()
	if delivered {
		t.Fatal("delivery ran after cancellation")
	}
	if !strings.Contains(m.RecordingMessage(), "回放已停止") {
		t.Fatal(m.RecordingMessage())
	}
}
