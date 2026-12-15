package app

import (
	"testing"
	"time"
)

func TestMetadataRejectedReceptionDoesNotAdvanceSequence(t *testing.T) {
	m := New(nil, nil)
	if err := m.ConfigureTelemetryMetadata(&TelemetryMetadataConfig{SequenceField: "seq", SequenceBits: 8}); err != nil {
		t.Fatal(err)
	}
	base := time.Unix(100, 0)
	feed := func(line string, at time.Time) {
		for _, p := range m.Decoder.Feed(line + "\n") {
			m.receiveTelemetryPacket(p, at)
		}
	}
	feed("seq:1,x:1", base)
	feed("seq:2,x:2", base.Add(-time.Second))
	feed("seq:3,x:3", base.Add(time.Second))
	if m.capture.metadata.missing != 1 || m.selection.Count() != 1 {
		t.Fatalf("missing=%d frames=%d", m.capture.metadata.missing, m.selection.Count())
	}
}

func TestMetadataDuplicateJSONKeysAreAmbiguous(t *testing.T) {
	d := NewTelemetryDecoder(",")
	if err := d.ConfigureMetadata(&TelemetryMetadataConfig{SequenceField: "seq", SequenceBits: 8}); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{`{"seq":1,"seq":2,"x":3}`, `{"seq":null,"seq":2,"x":3}`} {
		p := d.Feed(line + "\n")
		if len(p) != 1 || !p[0].Metadata.Invalid || p[0].Metadata.HasSequence {
			t.Fatalf("%s: %+v", line, p)
		}
	}
}

func TestMetadataReconfigurationResetsChannelMapping(t *testing.T) {
	m := New(nil, nil)
	m.HandleRX([]byte("seq:1,x:5\n"))
	if m.Chart.Channel(0).Name() != "seq" {
		t.Fatal(m.Chart.Channel(0).Name())
	}
	if err := m.ConfigureTelemetryMetadata(&TelemetryMetadataConfig{SequenceField: "seq", SequenceBits: 8}); err != nil {
		t.Fatal(err)
	}
	m.HandleRX([]byte("seq:2,x:6\n"))
	if _, stale := m.captureNames["seq"]; m.Chart.Samples() != 1 || m.Chart.Channel(0).Name() != "x" || m.captureNames["x"] != 0 || stale {
		t.Fatalf("samples=%d chart=%s mapping=%v", m.Chart.Samples(), m.Chart.Channel(0).Name(), m.captureNames)
	}
}
