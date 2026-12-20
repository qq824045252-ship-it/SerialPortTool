package framing

import (
	"bytes"
	"testing"
	"time"
)

func TestRawChunkReturnsEachRead(t *testing.T) {
	f, err := New(Config{Mode: RawChunk})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1, 0)
	frames := f.Feed([]byte("abc"), at)
	if len(frames) != 1 || string(frames[0].Data) != "abc" || !frames[0].At.Equal(at) {
		t.Fatalf("frames = %+v", frames)
	}
	if frames := f.Feed(nil, at); frames != nil {
		t.Fatalf("empty feed returned %+v", frames)
	}
	if f.Pending() {
		t.Fatal("raw mode should never hold pending bytes")
	}
}

func TestIdleTimeoutSplitsOnSilence(t *testing.T) {
	f, err := New(Config{Mode: IdleTimeout, IdleTimeoutMs: 20})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Unix(10, 0)
	if frames := f.Feed([]byte("AB"), t0); len(frames) != 0 {
		t.Fatalf("partial feed emitted %+v", frames)
	}
	if !f.Pending() || !f.PendingSince().Equal(t0) {
		t.Fatalf("pending=%v since=%v", f.Pending(), f.PendingSince())
	}
	// Bytes within the idle window belong to the same frame.
	if frames := f.Feed([]byte("CD"), t0.Add(10*time.Millisecond)); len(frames) != 0 {
		t.Fatalf("short gap split the frame: %+v", frames)
	}
	// A gap completes the previous frame at its last arrival time.
	frames := f.Feed([]byte("EF"), t0.Add(30*time.Millisecond))
	if len(frames) != 1 || string(frames[0].Data) != "ABCD" {
		t.Fatalf("frames = %+v, want ABCD", frames)
	}
	if !frames[0].At.Equal(t0.Add(10 * time.Millisecond)) {
		t.Fatalf("frame timestamp = %v, want last byte time", frames[0].At)
	}
	// Flush before the idle window does nothing; after it, emits the tail.
	at := t0.Add(30 * time.Millisecond)
	if got := f.Flush(at.Add(5 * time.Millisecond)); len(got) != 0 {
		t.Fatalf("early flush emitted %+v", got)
	}
	got := f.Flush(at.Add(20 * time.Millisecond))
	if len(got) != 1 || string(got[0].Data) != "EF" {
		t.Fatalf("flush = %+v, want EF", got)
	}
	if f.Pending() {
		t.Fatal("flush left pending bytes")
	}
}

func TestDelimiterSplitsStickyAndSplitFrames(t *testing.T) {
	f, err := New(Config{Mode: Delimiter, Delimiter: "\\r\\n"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(20, 0)
	// Sticky: two complete frames and a partial third in one read.
	frames := f.Feed([]byte("one\r\ntwo\r\nthr"), at)
	if len(frames) != 2 || string(frames[0].Data) != "one" || string(frames[1].Data) != "two" {
		t.Fatalf("sticky frames = %+v", frames)
	}
	// Split: the rest of the third frame arrives in the next read.
	frames = f.Feed([]byte("ee\r\n"), at.Add(time.Millisecond))
	if len(frames) != 1 || string(frames[0].Data) != "three" {
		t.Fatalf("split frame = %+v", frames)
	}
	// Flush emits an unterminated tail.
	f.Feed([]byte("tail"), at)
	frames = f.Flush(at)
	if len(frames) != 1 || string(frames[0].Data) != "tail" {
		t.Fatalf("flush = %+v", frames)
	}
}

func TestDelimiterIncludeAndHex(t *testing.T) {
	f, err := New(Config{Mode: Delimiter, Delimiter: "hex:AA 55", IncludeDelimiter: true})
	if err != nil {
		t.Fatal(err)
	}
	frames := f.Feed([]byte{0x01, 0xAA, 0x55, 0x02, 0xAA, 0x55}, time.Unix(1, 0))
	if len(frames) != 2 {
		t.Fatalf("frames = %+v, want 2", frames)
	}
	if !bytes.Equal(frames[0].Data, []byte{0x01, 0xAA, 0x55}) || !bytes.Equal(frames[1].Data, []byte{0x02, 0xAA, 0x55}) {
		t.Fatalf("frames = %x", frames)
	}
	// \xNN escape also works.
	d, err := ParseDelimiter("\\x00\\xff")
	if err != nil || !bytes.Equal(d, []byte{0, 0xff}) {
		t.Fatalf("ParseDelimiter(\\x00\\xff) = %x, %v", d, err)
	}
	for _, bad := range []string{"", "hex:", "hex:zz", "\\", "\\x1", "\\q"} {
		if _, err := ParseDelimiter(bad); err == nil {
			t.Errorf("ParseDelimiter(%q) succeeded", bad)
		}
	}
}

func TestFramerValidationAndMaxFrame(t *testing.T) {
	if _, err := New(Config{Mode: IdleTimeout}); err == nil {
		t.Fatal("idle mode accepted a zero timeout")
	}
	if _, err := New(Config{Mode: Delimiter}); err == nil {
		t.Fatal("delimiter mode accepted an empty delimiter")
	}
	if _, err := New(Config{Mode: "bogus"}); err == nil {
		t.Fatal("unknown mode accepted")
	}
	f, err := New(Config{Mode: IdleTimeout, IdleTimeoutMs: 50, MaxFrameBytes: 4})
	if err != nil {
		t.Fatal(err)
	}
	frames := f.Feed([]byte("abcdef"), time.Unix(1, 0))
	if len(frames) != 1 || string(frames[0].Data) != "abcd" {
		t.Fatalf("max-frame feed = %+v", frames)
	}
	if !f.Pending() {
		t.Fatal("remainder after max frame should stay pending")
	}
	f.Reset()
	if f.Pending() {
		t.Fatal("Reset left pending bytes")
	}
}
