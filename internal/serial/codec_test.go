package serial

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseHexDecodesPairs(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []byte
	}{
		{"lowercase", "aabbcc", []byte{0xAA, 0xBB, 0xCC}},
		{"uppercase", "AABBCC", []byte{0xAA, 0xBB, 0xCC}},
		{"mixed case", "AaBbCc", []byte{0xAA, 0xBB, 0xCC}},
		{"single byte", "00", []byte{0x00}},
		{"all bytes", "0001027f80ff", []byte{0, 1, 2, 0x7F, 0x80, 0xFF}},
		{"spaces separated", "AA BB CC", []byte{0xAA, 0xBB, 0xCC}},
		{"no separators", "AABBCC", []byte{0xAA, 0xBB, 0xCC}},
		{"colon separated", "AA:BB:CC", []byte{0xAA, 0xBB, 0xCC}},
		{"dash separated", "AA-BB-CC", []byte{0xAA, 0xBB, 0xCC}},
		{"tab and newline", "AA\tBB\r\nCC", []byte{0xAA, 0xBB, 0xCC}},
		{"padded hex dump", "  AA BB : CC  ", []byte{0xAA, 0xBB, 0xCC}},
		{"leading 0x", "0xAABBCC", []byte{0xAA, 0xBB, 0xCC}},
		{"leading 0X", "0XAABB", []byte{0xAA, 0xBB}},
		{"0x behind separators", "  0xAA BB", []byte{0xAA, 0xBB}},
		{"0x alone is empty", "0x", nil},
		{"long payload", strings.Repeat("AB", 1000), bytes.Repeat([]byte{0xAB}, 1000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseHex(tt.in)
			if tt.want == nil {
				if !errors.Is(err, ErrEmptyHex) {
					t.Fatalf("ParseHex(%q) = %v, %v; want ErrEmptyHex", tt.in, got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseHex(%q) error = %v", tt.in, err)
			}
			if !bytes.Equal(got, tt.want) {
				t.Fatalf("ParseHex(%q) = % X, want % X", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseHexRejectsEmpty(t *testing.T) {
	for _, in := range []string{"", " ", "\t\r\n", "::", "--", "0x", " 0x "} {
		got, err := ParseHex(in)
		if !errors.Is(err, ErrEmptyHex) {
			t.Errorf("ParseHex(%q) = % X, %v; want ErrEmptyHex", in, got, err)
		}
		if got != nil {
			t.Errorf("ParseHex(%q) returned bytes % X with an error", in, got)
		}
	}
}

func TestParseHexRejectsOddLengthNamingPosition(t *testing.T) {
	tests := []struct {
		in   string
		pos  int
		want string
	}{
		{"A", 0, "'A'"},
		{"ABC", 2, "'C'"},
		{"0A0", 2, "'0'"},
		{"AA B", 3, "'B'"},
		{"AA:BB:C", 6, "'C'"},
		{"0x0", 2, "'0'"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			_, err := ParseHex(tt.in)
			if !errors.Is(err, ErrOddHexLength) {
				t.Fatalf("ParseHex(%q) error = %v; want ErrOddHexLength", tt.in, err)
			}
			if msg := err.Error(); !strings.Contains(msg, "position "+itoa(tt.pos)) {
				t.Fatalf("ParseHex(%q) error = %q; want the position %d of the original string", tt.in, msg, tt.pos)
			}
			if msg := err.Error(); !strings.Contains(msg, tt.want) {
				t.Fatalf("ParseHex(%q) error = %q; want it to quote the dangling digit %s", tt.in, msg, tt.want)
			}
		})
	}
}

func TestParseHexRejectsBadCharacterNamingPosition(t *testing.T) {
	tests := []struct {
		in   string
		char string
		pos  int
	}{
		{"ZZ", "'Z'", 0},
		{"GG", "'G'", 0},
		{"AA G", "'G'", 3},    // the position counts the original string, not the cleaned one
		{"AA:0xBB", "'x'", 4}, // a 0x that is not leading is a typo
		{"A?B", "'?'", 1},
		{"AB0x", "'x'", 3},
		{"AA,BB", "','", 2},
		{"AA..BB", "'.'", 2},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ParseHex(tt.in)
			if !errors.Is(err, ErrInvalidHex) {
				t.Fatalf("ParseHex(%q) = % X, %v; want ErrInvalidHex", tt.in, got, err)
			}
			if msg := err.Error(); !strings.Contains(msg, "position "+itoa(tt.pos)) {
				t.Fatalf("ParseHex(%q) error = %q; want the position %d of the original string", tt.in, msg, tt.pos)
			}
			if msg := err.Error(); !strings.Contains(msg, tt.char) {
				t.Fatalf("ParseHex(%q) error = %q; want it to quote %s", tt.in, msg, tt.char)
			}
		})
	}
}

func TestParseHexToleratesLeadingWhitespace(t *testing.T) {
	// A leading newline is a separator, not a bad character: a payload pasted
	// with a stray blank line still decodes.
	if _, err := ParseHex("\nAA BB\r\n"); err != nil {
		t.Fatalf("ParseHex with surrounding whitespace: %v", err)
	}
}

func TestParseHexErrorsAreDistinct(t *testing.T) {
	// The UI tells "nothing typed" from "bad digit" from "half byte", so the
	// three sentinels must not be the same error.
	if errors.Is(ErrEmptyHex, ErrOddHexLength) || errors.Is(ErrEmptyHex, ErrInvalidHex) ||
		errors.Is(ErrOddHexLength, ErrInvalidHex) {
		t.Fatal("the hex errors collapse into one another")
	}
}

func TestParseHexResultIsOwnedByCaller(t *testing.T) {
	got, err := ParseHex("AABB")
	if err != nil {
		t.Fatal(err)
	}
	got[0] = 0xFF
	if again, _ := ParseHex("AABB"); again[0] != 0xAA {
		t.Fatal("ParseHex shares its result between calls")
	}
}

func TestEncodeASCII(t *testing.T) {
	tests := []struct {
		in      string
		newline bool
		want    string
	}{
		{"hello", false, "hello"},
		{"hello", true, "hello\r\n"},
		{"", false, ""},
		{"", true, "\r\n"},
		{"AT+GMR\r", true, "AT+GMR\r\r\n"},
		{"日本語", true, "日本語\r\n"},
	}
	for _, tt := range tests {
		if got := string(EncodeASCII(tt.in, tt.newline)); got != tt.want {
			t.Errorf("EncodeASCII(%q, %v) = %q, want %q", tt.in, tt.newline, got, tt.want)
		}
	}
}

func TestAppendNewline(t *testing.T) {
	if got := string(AppendNewline([]byte("AT"))); got != "AT\r\n" {
		t.Fatalf("AppendNewline = %q", got)
	}
	if got := string(AppendNewline(nil)); got != "\r\n" {
		t.Fatal("AppendNewline(nil) should give the newline alone")
	}
	// With spare capacity the newline lands in the caller's array, which is
	// what lets a hot path append without allocating.
	spare := make([]byte, 2, 16)
	copy(spare, "AT")
	if got := AppendNewline(spare); string(got) != "AT\r\n" {
		t.Fatalf("AppendNewline with room = %q", got)
	}
	if string(spare[:4]) != "AT\r\n" {
		t.Fatalf("AppendNewline did not reuse the spare capacity: %q", spare)
	}
}

func TestFormatHex(t *testing.T) {
	tests := []struct {
		in   []byte
		want string
	}{
		{nil, ""},
		{[]byte{}, ""},
		{[]byte{0xAA}, "AA"},
		{[]byte{0xAA, 0x0B, 0xFF}, "AA 0B FF"},
	}
	for _, tt := range tests {
		if got := FormatHex(tt.in); got != tt.want {
			t.Errorf("FormatHex(% X) = %q, want %q", tt.in, got, tt.want)
		}
	}
	if got := FormatHex([]byte("AABB")); got != "41 41 42 42" {
		t.Fatalf("FormatHex of text = %q", got)
	}
}

func TestSplitPackets(t *testing.T) {
	tests := []struct {
		name string
		data string
		size int
		want []string
	}{
		{"even split", "0123456789", 4, []string{"0123", "4567", "89"}},
		{"exact multiple", "01234567", 4, []string{"0123", "4567"}},
		{"one byte packets", "abc", 1, []string{"a", "b", "c"}},
		{"size zero sends whole", "0123456789", 0, []string{"0123456789"}},
		{"negative size sends whole", "0123456789", -5, []string{"0123456789"}},
		{"size past end sends whole", "abc", 99, []string{"abc"}},
		{"empty data", "", 4, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chunks := SplitPackets([]byte(tt.data), tt.size)
			if len(chunks) != len(tt.want) {
				t.Fatalf("SplitPackets(%q, %d) gave %d chunks, want %d", tt.data, tt.size, len(chunks), len(tt.want))
			}
			var joined string
			for i, chunk := range chunks {
				if string(chunk) != tt.want[i] {
					t.Errorf("chunk %d = %q, want %q", i, chunk, tt.want[i])
				}
				joined += string(chunk)
			}
			if joined != tt.data {
				t.Errorf("chunks joined = %q, want the whole payload %q", joined, tt.data)
			}
		})
	}
}

func TestChunkPacketStreamsInOrder(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var got []string
	for packet := range ChunkPacket(ctx, []byte("0123456789"), 4, 0) {
		got = append(got, string(packet))
	}
	want := []string{"0123", "4567", "89"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestChunkPacketSizeZeroSendsWhole(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	count := 0
	for packet := range ChunkPacket(ctx, []byte("abcdef"), 0, 0) {
		count++
		if string(packet) != "abcdef" {
			t.Fatalf("packet = %q", packet)
		}
	}
	if count != 1 {
		t.Fatalf("got %d packets, want 1", count)
	}
}

func TestChunkPacketEmptyDataSendsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	count := 0
	for range ChunkPacket(ctx, nil, 4, time.Millisecond) {
		count++
	}
	if count != 0 {
		t.Fatalf("empty data produced %d packets", count)
	}
}

func TestChunkPacketWaitsBetweenPackets(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	const (
		size     = 2
		interval = 15 * time.Millisecond
		packets  = 4 // three gaps between them
	)
	data := bytes.Repeat([]byte{'x'}, size*packets)
	start := time.Now()
	count := 0
	for range ChunkPacket(ctx, data, size, interval) {
		count++
	}
	elapsed := time.Since(start)

	if count != packets {
		t.Fatalf("got %d packets, want %d", count, packets)
	}
	// Timers never fire early, so three gaps cannot take less than 3*interval.
	if min := time.Duration(packets-1) * interval; elapsed < min {
		t.Fatalf("sent %d packets of %v in %v, want at least %v", packets, interval, elapsed, min)
	}
	// The first packet must not wait, so the whole run is well under
	// packets*interval even on a loaded machine.
	if max := time.Duration(packets) * interval * 5; elapsed > max {
		t.Fatalf("sending %d packets of %v took %v, want well under %v", packets, interval, elapsed, max)
	}
}

func TestChunkPacketStopsOnCancel(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	before := runtime.NumGoroutine()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // so every early exit still stops the sender
	data := bytes.Repeat([]byte{'y'}, 100)
	count := 0
	for range ChunkPacket(ctx, data, 1, time.Millisecond) {
		count++
		if count == 3 {
			cancel() // the UI closed mid-file
		}
	}
	if count >= 100 {
		t.Fatalf("cancellation stopped at packet %d of 100", count)
	}
	waitForGoroutines(t, before, "ChunkPacket")
}

func TestRXBufferAppendAndSnapshot(t *testing.T) {
	buf := NewRXBuffer(8)
	if buf.Cap() != 8 || buf.Len() != 0 {
		t.Fatalf("fresh buffer = %s", buf)
	}
	if got := buf.Snapshot(); got != nil {
		t.Fatalf("empty snapshot = %v, want nil", got)
	}
	if got := buf.SnapshotInto(make([]byte, 8)); got != 0 {
		t.Fatalf("empty SnapshotInto = %d, want 0", got)
	}

	buf.Append([]byte("abc"))
	buf.Append([]byte("de"))
	if got := string(buf.Snapshot()); got != "abcde" {
		t.Fatalf("snapshot = %q", got)
	}
	if buf.Len() != 5 || buf.OverflowCount() != 0 || buf.Total() != 5 {
		t.Fatalf("after 5 bytes: len=%d overflow=%d total=%d", buf.Len(), buf.OverflowCount(), buf.Total())
	}
	if got := buf.String(); got != "RXBuffer(5/8, overflow 0)" {
		t.Fatalf("String = %q", got)
	}

	buf.Append(nil)
	buf.Append([]byte{})
	if buf.Len() != 5 {
		t.Fatalf("an empty append changed the buffer: len=%d", buf.Len())
	}
}

func TestRXBufferOverflowKeepsNewest(t *testing.T) {
	buf := NewRXBuffer(4)
	buf.Append([]byte("abcdefgh"))

	if got := string(buf.Snapshot()); got != "efgh" {
		t.Fatalf("snapshot = %q, want the newest four bytes %q", got, "efgh")
	}
	if buf.Len() != 4 {
		t.Fatalf("len = %d, want the capacity", buf.Len())
	}
	if got := buf.OverflowCount(); got != 4 {
		t.Fatalf("overflow = %d, want the four bytes dropped", got)
	}
	if got := buf.Total(); got != 8 {
		t.Fatalf("total = %d, want every byte accepted", got)
	}
}

func TestRXBufferWrapsAround(t *testing.T) {
	buf := NewRXBuffer(6)
	// Step one byte at a time so start moves and the copy crosses the end of
	// the array repeatedly.
	for i := 0; i < 12; i++ {
		buf.Append([]byte{byte('a' + i)})
	}
	if got := string(buf.Snapshot()); got != "ghijkl" {
		t.Fatalf("snapshot = %q, want %q", got, "ghijkl")
	}
	if buf.OverflowCount() != 6 {
		t.Fatalf("overflow = %d, want 6", buf.OverflowCount())
	}
	if buf.Total() != 12 {
		t.Fatalf("total = %d, want 12", buf.Total())
	}
}

func TestRXBufferAppendLargerThanCapacity(t *testing.T) {
	buf := NewRXBuffer(4)
	buf.Append([]byte("0123456789"))
	if got := string(buf.Snapshot()); got != "6789" {
		t.Fatalf("snapshot = %q, want the newest four %q", got, "6789")
	}
	if got := buf.OverflowCount(); got != 6 {
		t.Fatalf("overflow = %d, want 6", got)
	}

	big := NewRXBuffer(64)
	big.Append(bytes.Repeat([]byte{'z'}, 10_000))
	if big.Len() != 64 || big.OverflowCount() != 10_000-64 {
		t.Fatalf("len=%d overflow=%d", big.Len(), big.OverflowCount())
	}
}

func TestRXBufferCapacityOne(t *testing.T) {
	buf := NewRXBuffer(1)
	buf.Append([]byte("ab"))
	if got := string(buf.Snapshot()); got != "b" {
		t.Fatalf("snapshot = %q, want %q", got, "b")
	}
	if got := buf.OverflowCount(); got != 1 {
		t.Fatalf("overflow = %d, want 1", got)
	}
}

func TestRXBufferDefaultCapacity(t *testing.T) {
	for _, capacity := range []int{0, -1} {
		if got := NewRXBuffer(capacity).Cap(); got != DefaultRXCapacity {
			t.Errorf("NewRXBuffer(%d).Cap() = %d, want %d", capacity, got, DefaultRXCapacity)
		}
	}
}

func TestRXBufferSnapshotInto(t *testing.T) {
	buf := NewRXBuffer(8)
	buf.Append([]byte("abcdefghij")) // wraps: keeps "cdefghij"

	dst := make([]byte, buf.Len())
	if n := buf.SnapshotInto(dst); n != 8 {
		t.Fatalf("SnapshotInto = %d, want 8", n)
	}
	if string(dst) != "cdefghij" {
		t.Fatalf("SnapshotInto = %q", dst)
	}
	// A short buffer yields the oldest bytes it can hold.
	short := make([]byte, 3)
	if n := buf.SnapshotInto(short); n != 3 || string(short) != "cde" {
		t.Fatalf("short SnapshotInto = %d %q", n, short)
	}
}

func TestRXBufferClearKeepsHistory(t *testing.T) {
	buf := NewRXBuffer(4)
	buf.Append([]byte("abcdef"))
	buf.Clear()

	if buf.Len() != 0 || buf.Snapshot() != nil {
		t.Fatalf("clear left %d bytes", buf.Len())
	}
	if got := buf.OverflowCount(); got != 2 {
		t.Fatalf("clear reset the overflow count to %d", got)
	}
	if got := buf.Total(); got != 6 {
		t.Fatalf("clear reset the total to %d", got)
	}
	buf.Append([]byte("xy"))
	if got := string(buf.Snapshot()); got != "xy" {
		t.Fatalf("after clear and append: %q", got)
	}
}

func TestRXBufferConcurrentAccess(t *testing.T) {
	buf := NewRXBuffer(1024)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 500; i++ {
			buf.Append([]byte("0123456789"))
		}
	}()
	for i := 0; i < 500; i++ {
		buf.Snapshot()
		buf.Len()
		buf.Total()
		buf.OverflowCount()
	}
	<-done
	if buf.Len() > buf.Cap() {
		t.Fatalf("len %d exceeds capacity %d", buf.Len(), buf.Cap())
	}
}

// itoa keeps position assertions readable without pulling in strconv.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// waitForGoroutines fails the test if the goroutine count does not come back
// to before, which is how a leaked reader or sender shows up.
func waitForGoroutines(t *testing.T, before int, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		after := runtime.NumGoroutine()
		if after <= before {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s leaked goroutines: %d before, %d now", what, before, after)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
