package serial

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// This file holds the pure data path: how a send box becomes bytes, how a
// file becomes a stream of packets, and where received bytes live until the
// UI draws them. Nothing here touches a port or starts a goroutine that
// outlives its caller, so every function is testable on its own.

// Newline is what appendNewline adds to a send. The web app this tool
// replaces sent CRLF, so the native one does too; a device that wants a bare
// LF gets it by sending "0A" in HEX mode.
const Newline = "\r\n"

// NewlineBytes is Newline as bytes, for appends that must not allocate.
var NewlineBytes = []byte(Newline)

// Hex errors. Every ParseHex failure wraps one of these, so a form can tell
// "you typed nothing" from "you typed a bad digit" without matching on text;
// the wrapped message adds the position.
var (
	// ErrEmptyHex reports a payload that held no hex digit at all.
	ErrEmptyHex = errors.New("serial: hex payload is empty")
	// ErrOddHexLength reports a dangling half byte, such as "ABC".
	ErrOddHexLength = errors.New("serial: hex payload has an odd number of digits")
	// ErrInvalidHex reports a character that is neither a hex digit nor a
	// separator.
	ErrInvalidHex = errors.New("serial: hex payload has a non-hex character")
)

// hexPrefix is the optional marker ParseHex strips from the front of a
// payload, so "0xAABB" is the two bytes AA BB.
const hexPrefix = "0x"

// ParseHex decodes a HEX-mode send payload.
//
// The documented rules, in order:
//
//  1. ASCII whitespace, ':' and '-' are separators and are removed, so a
//     pasted "AA BB:CC-DD" decodes to four bytes.
//  2. One leading "0x" or "0X" is removed, even behind separators, so
//     "0xAABB" and "  0xAA BB" both decode. A "0x" anywhere else is not a
//     separator and is reported as a bad character.
//  3. Every remaining character must be a hex digit. The first that is not
//     gives ErrInvalidHex, quoting the character and its index in the
//     original string, counted in bytes from 0.
//  4. What is left must hold an even number of digits. A dangling half byte
//     gives ErrOddHexLength naming the index of the last digit in the
//     original string. Unlike the web app this replaces, ParseHex does not
//     pad a half byte with a zero: "ABC" is a typo, not the byte 0xA0.
//  5. A payload with no digit at all, such as "" or "  ", gives ErrEmptyHex.
//
// The returned slice is freshly allocated and owned by the caller.
func ParseHex(s string) ([]byte, error) {
	// Short payloads — nearly all of them — decode without allocating the
	// scratch the index bookkeeping needs.
	var idxScratch [128]int
	var hexScratch [128]byte
	var idx []int
	var digits []byte
	if len(s) <= len(idxScratch) && len(s) <= len(hexScratch) {
		idx, digits = idxScratch[:0], hexScratch[:0]
	} else {
		idx, digits = make([]int, 0, len(s)), make([]byte, 0, len(s))
	}

	start := skipHexPrefix(s)
	for i := start; i < len(s); i++ {
		c := s[i]
		switch {
		case isHexSeparator(c):
			continue
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
			digits = append(digits, c)
			idx = append(idx, i)
		default:
			return nil, fmt.Errorf("%w: %q at position %d", ErrInvalidHex, rune(c), i)
		}
	}
	if len(digits) == 0 {
		return nil, ErrEmptyHex
	}
	if len(digits)%2 != 0 {
		last := idx[len(digits)-1]
		return nil, fmt.Errorf("%w: %q at position %d", ErrOddHexLength, rune(digits[len(digits)-1]), last)
	}

	out := make([]byte, len(digits)/2)
	for i := range out {
		hi, _ := hexValue(digits[2*i])
		lo, _ := hexValue(digits[2*i+1])
		out[i] = hi<<4 | lo
	}
	return out, nil
}

// isHexSeparator reports whether c is punctuation ParseHex steps over. It
// covers ASCII whitespace so the rule is stated in bytes and positions stay
// byte positions.
func isHexSeparator(c byte) bool {
	switch c {
	case ' ', '\t', '\r', '\n', '\v', '\f', ':', '-':
		return true
	}
	return false
}

// skipHexPrefix returns where the payload really starts: past any leading
// separators, and past a single "0x" or "0X" behind them.
func skipHexPrefix(s string) int {
	i := 0
	for i < len(s) && isHexSeparator(s[i]) {
		i++
	}
	if i+1 < len(s) && s[i] == '0' && (s[i+1] == hexPrefix[1] || s[i+1] == 'X') {
		return i + 2
	}
	return i
}

// hexValue is the value of a hex digit ParseHex already screened. The ok
// result is false only for a byte that slipped through, which cannot happen.
func hexValue(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}

// FormatHex renders bytes the way a HEX-mode send box shows them: upper-case
// pairs separated by single spaces.
func FormatHex(p []byte) string {
	if len(p) == 0 {
		return ""
	}
	out := make([]byte, 0, len(p)*3-1)
	const digits = "0123456789ABCDEF"
	for i, b := range p {
		if i > 0 {
			out = append(out, ' ')
		}
		out = append(out, digits[b>>4], digits[b&0x0F])
	}
	return string(out)
}

// EncodeASCII turns an ASCII-mode send box into bytes, appending Newline
// (CRLF) when the box asks for it. The result is freshly allocated.
func EncodeASCII(s string, appendNewline bool) []byte {
	out := make([]byte, 0, len(s)+len(Newline))
	out = append(out, s...)
	if appendNewline {
		out = append(out, NewlineBytes...)
	}
	return out
}

// AppendNewline appends Newline to b, in place when b has room, and returns
// the slice holding the result.
func AppendNewline(b []byte) []byte { return append(b, NewlineBytes...) }

// EncodeSend converts input to wire bytes and appends the requested line ending.
func EncodeSend(hexMode bool, input, newline string) ([]byte, error) {
	var data []byte
	if hexMode && input != "" {
		var err error
		data, err = ParseHex(input)
		if err != nil {
			return nil, err
		}
	} else {
		data = []byte(input)
	}
	switch newline {
	case "CRLF":
		data = AppendNewline(data)
	case "LF":
		data = append(data, '\n')
	case "CR":
		data = append(data, '\r')
	}
	if len(data) == 0 {
		return nil, ErrEmptySend
	}
	return data, nil
}

// SplitPackets cuts data into chunks of at most size bytes for file sending.
// A size of zero or less sends everything in one chunk, and empty data
// yields no chunks at all. The chunks alias data, so the caller must not
// modify data while the chunks are in use.
func SplitPackets(data []byte, size int) [][]byte {
	if len(data) == 0 {
		return nil
	}
	if size <= 0 || size >= len(data) {
		return [][]byte{data}
	}
	chunks := make([][]byte, 0, (len(data)+size-1)/size)
	for i := 0; i < len(data); i += size {
		end := i + size
		if end > len(data) {
			end = len(data)
		}
		chunks = append(chunks, data[i:end])
	}
	return chunks
}

// ChunkPacket streams data as size-byte packets, pausing interval between
// packets, for the file-sending path. The rules match SplitPackets: a size
// of zero or less sends everything in one packet, and empty data produces
// no packets and an immediately closed channel.
//
// The wait happens *between* packets, never before the first, so sending
// n packets of interval d takes (n-1)*d. An interval of zero or less sends
// without pausing. Cancelling ctx stops the stream and closes the channel,
// so a UI that closes mid-file leaves no goroutine behind.
//
// The packets alias data: the caller must not modify data until the channel
// is drained or cancelled.
func ChunkPacket(ctx context.Context, data []byte, size int, interval time.Duration) <-chan []byte {
	out := make(chan []byte)
	go func() {
		defer close(out)
		if len(data) == 0 {
			return
		}
		if size <= 0 {
			size = len(data)
		}
		for i := 0; i < len(data); i += size {
			end := i + size
			if end > len(data) {
				end = len(data)
			}
			select {
			case out <- data[i:end]:
			case <-ctx.Done():
				return
			}
			if interval > 0 && end < len(data) {
				timer := time.NewTimer(interval)
				select {
				case <-timer.C:
				case <-ctx.Done():
					timer.Stop()
					return
				}
			}
		}
	}()
	return out
}

// DefaultRXCapacity is how many received bytes a session keeps for the UI
// when no other capacity is asked for. At 921600 baud a second of traffic is
// about 92 KB, so this holds several seconds of a busy line.
const DefaultRXCapacity = 1 << 20

// RXBuffer is the fixed-capacity ring a session appends received bytes to.
// It never grows: once it is full, an arriving byte overwrites the oldest
// one and the overflow counter goes up, so a line faster than the UI can
// drain loses history instead of memory. The UI shows the counter as a
// warning rather than pretending nothing was lost.
//
// An RXBuffer is safe for one writer and any number of readers, which is how
// a session uses it. The zero value is not usable; call NewRXBuffer.
type RXBuffer struct {
	mu       sync.Mutex
	buf      []byte
	start    int
	n        int
	overflow uint64
	total    uint64
}

// NewRXBuffer returns a ring holding up to capacity bytes. A capacity of
// zero or less falls back to DefaultRXCapacity, so a caller that computes a
// capacity from a setting can pass it through unchecked.
func NewRXBuffer(capacity int) *RXBuffer {
	if capacity <= 0 {
		capacity = DefaultRXCapacity
	}
	return &RXBuffer{buf: make([]byte, capacity)}
}

// Append adds p, keeping the most recent capacity bytes. Bytes dropped to
// make room are counted by OverflowCount.
func (b *RXBuffer) Append(p []byte) {
	if len(p) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.total += uint64(len(p))
	if len(b.buf) == 0 {
		b.overflow += uint64(len(p))
		return
	}
	for len(p) > 0 {
		if b.n == len(b.buf) {
			// Full: the incoming byte takes the oldest one's place.
			b.overflow++
			b.start++
			if b.start >= len(b.buf) {
				b.start = 0
			}
			b.n--
		}
		pos := b.start + b.n
		if pos >= len(b.buf) {
			pos -= len(b.buf)
		}
		n := len(p)
		if n > len(b.buf)-b.n {
			n = len(b.buf) - b.n // free slots
		}
		if n > len(b.buf)-pos {
			n = len(b.buf) - pos // room before the array wraps
		}
		copy(b.buf[pos:pos+n], p)
		b.n += n
		p = p[n:]
	}
}

// Snapshot returns the buffered bytes oldest first, in a fresh slice the
// caller owns. It is nil when nothing is buffered.
func (b *RXBuffer) Snapshot() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.n == 0 {
		return nil
	}
	out := make([]byte, b.n)
	b.copyLocked(out)
	return out
}

// SnapshotInto copies the buffered bytes into dst, oldest first, and returns
// how many were copied. A dst shorter than the buffer yields its oldest
// bytes. A view that repaints every frame sizes dst with Len once and
// allocates nothing after that.
func (b *RXBuffer) SnapshotInto(dst []byte) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.n == 0 {
		return 0
	}
	return b.copyLocked(dst[:min(len(dst), b.n)])
}

// copyLocked fills dst from the ring, oldest first. The caller holds b.mu.
func (b *RXBuffer) copyLocked(dst []byte) int {
	first := b.n
	if first > len(b.buf)-b.start {
		first = len(b.buf) - b.start
	}
	n := copy(dst, b.buf[b.start:b.start+first])
	return n + copy(dst[n:], b.buf[:b.n-first])
}

// Len returns how many bytes are buffered.
func (b *RXBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.n
}

// Cap returns how many bytes the ring holds before it overwrites.
func (b *RXBuffer) Cap() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.buf)
}

// OverflowCount returns how many bytes were dropped because the ring was
// full. It only grows; a Clear does not reset it.
func (b *RXBuffer) OverflowCount() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.overflow
}

// Total returns how many bytes were ever appended, dropped ones included. It
// grows monotonically, so a view can tell new traffic from old by comparing
// it between frames.
func (b *RXBuffer) Total() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.total
}

// Clear empties the visible bytes. The overflow and total counters stand, so
// a cleared buffer still reports what was lost.
func (b *RXBuffer) Clear() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.start, b.n = 0, 0
}

// Drain returns all buffered bytes and empties the buffer.
func (b *RXBuffer) Drain() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.n == 0 {
		return nil
	}
	out := make([]byte, b.n)
	b.copyLocked(out)
	b.start, b.n = 0, 0
	return out
}

// String names the buffer the way a status line does.
func (b *RXBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return fmt.Sprintf("RXBuffer(%d/%d, overflow %d)", b.n, len(b.buf), b.overflow)
}
