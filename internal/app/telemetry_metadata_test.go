package app

import (
	"reflect"
	"testing"
)

func TestExplicitTelemetryMetadata(t *testing.T) {
	d := NewTelemetryDecoder(",")
	if err := d.ConfigureMetadata(&TelemetryMetadataConfig{SequenceField: "seq", SequenceBits: 8, TimestampField: "clock", TimestampSecondsPerUnit: .001}); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"seq:7,clock:1250,value:3\n", "{\"seq\":7,\"clock\":1250,\"value\":3}\n"} {
		p := d.Feed(line)
		if len(p) != 1 || !reflect.DeepEqual(p[0].Names, []string{"value"}) || !reflect.DeepEqual(p[0].Values, []float64{3}) || p[0].Metadata != (TelemetryMetadata{Sequence: 7, HasSequence: true, TimestampSeconds: 1.25, HasTimestamp: true}) {
			t.Fatalf("%q: %+v", line, p)
		}
	}
	for _, line := range []string{"seq:256,clock:2,value:3\n", "seq:1,seq:2,clock:2,value:3\n", "clock:2,value:3\n"} {
		p := d.Feed(line)
		if len(p) != 1 || !p[0].Metadata.Invalid || p[0].Metadata.HasSequence {
			t.Fatalf("%q: %+v", line, p)
		}
	}
	if err := d.ConfigureMetadata(nil); err != nil {
		t.Fatal(err)
	}
	p := d.Feed("seq:7,value:3\n")
	if len(p) != 1 || len(p[0].Values) != 2 || p[0].Metadata.HasSequence {
		t.Fatal(p)
	}
}

func TestSequenceTrackerEvents(t *testing.T) {
	s, err := NewSequenceTracker(8)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		n           uint64
		reset, wrap bool
		want        SequenceEvent
	}{
		{250, false, false, SequenceEvent{First: true}},
		{251, false, false, SequenceEvent{}},
		{254, false, false, SequenceEvent{Missing: 2, Discontinuity: true}},
		{254, false, false, SequenceEvent{Duplicate: true, Discontinuity: true}},
		{253, false, false, SequenceEvent{OutOfOrder: true, Discontinuity: true}},
		{0, false, true, SequenceEvent{Wrap: true, Missing: 1, Discontinuity: true}},
		{5, true, false, SequenceEvent{Reset: true, Discontinuity: true}},
		{6, false, false, SequenceEvent{}},
	}
	for _, c := range cases {
		got, e := s.Observe(c.n, c.reset, c.wrap)
		if e != nil || got != c.want {
			t.Fatalf("%+v: got %+v, %v", c, got, e)
		}
	}
	if _, e := s.Observe(256, false, false); e == nil {
		t.Fatal("accepted out of range")
	}
	if _, e := s.Observe(7, false, true); e == nil {
		t.Fatal("accepted invalid wrap")
	}
	s.Reset()
	got, e := s.Observe(1, false, false)
	if e != nil || !got.First {
		t.Fatal(got, e)
	}
}
