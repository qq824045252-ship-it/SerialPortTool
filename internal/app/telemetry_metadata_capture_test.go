package app

import (
	"testing"
	"time"
)

func TestMetadataCaptureBoundaries(t *testing.T) {
	m := New(nil, nil)
	if err := m.ConfigureTelemetryMetadata(&TelemetryMetadataConfig{SequenceField: "seq", SequenceBits: 8, TimestampField: "t", TimestampSecondsPerUnit: 1}); err != nil {
		t.Fatal(err)
	}
	feed := func(line string) {
		for _, p := range m.Decoder.Feed(line + "\n") {
			m.receiveTelemetryPacket(p, time.Now())
		}
	}
	feed("seq:1,t:1,x:1")
	feed("seq:2,t:2,x:2")
	if m.selection.Count() != 2 {
		t.Fatalf("contiguous: %d", m.selection.Count())
	}
	feed("seq:5,t:3,x:3")
	if m.selection.Count() != 1 || m.capture.metadata.missing < 2 {
		t.Fatalf("gap: retained=%d missing=%d", m.selection.Count(), m.capture.metadata.missing)
	}
	feed("seq:6,x:4")
	feed("seq:7,t:5,x:5")
	if m.selection.Count() != 1 || !m.capture.metadata.uncertain {
		t.Fatalf("invalid: retained=%d uncertain=%v", m.selection.Count(), m.capture.metadata.uncertain)
	}
	feed("seq:8,t:4,x:6")
	if m.selection.Count() != 1 {
		t.Fatalf("timestamp rollback: %d", m.selection.Count())
	}
}

func TestMetadataTimestampAloneCannotBridge(t *testing.T) {
	m := New(nil, nil)
	if err := m.ConfigureTelemetryMetadata(&TelemetryMetadataConfig{TimestampField: "t", TimestampSecondsPerUnit: 1}); err != nil {
		t.Fatal(err)
	}
	for _, p := range m.Decoder.Feed("t:1,x:1\nt:2,x:2\n") {
		m.receiveTelemetryPacket(p, time.Now())
	}
	if m.selection.Count() != 1 {
		t.Fatalf("timestamp only bridged %d frames", m.selection.Count())
	}
}
