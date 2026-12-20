// Package framing turns a raw serial byte stream into frames. It has no UI
// or driver dependency so the app, tests and future protocol decoders share
// one definition of a frame boundary.
package framing

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Mode names how a byte stream is split into frames.
type Mode string

const (
	// RawChunk keeps the existing behaviour: every read is one frame.
	RawChunk Mode = "raw"
	// IdleTimeout completes a frame when the line stays silent for the
	// configured interval (e.g. Modbus RTU 3.5T or binary protocols).
	IdleTimeout Mode = "idle"
	// Delimiter splits on a byte sequence (newline, CRLF, or a custom frame
	// marker such as hex:AA55).
	Delimiter Mode = "delimiter"
)

// Config selects a framing mode and its parameters.
type Config struct {
	Mode             Mode    `json:"mode"`
	IdleTimeoutMs    float64 `json:"idle_timeout_ms,omitempty"`
	Delimiter        string  `json:"delimiter,omitempty"`
	IncludeDelimiter bool    `json:"include_delimiter,omitempty"`
	MaxFrameBytes    int     `json:"max_frame_bytes,omitempty"`
}

// DefaultMaxFrameBytes bounds the pending buffer of IdleTimeout/Delimiter
// framing so a stream that never produces a boundary cannot grow without end.
const DefaultMaxFrameBytes = 64 << 10

// Frame is one completed unit of the byte stream and the time it completed.
type Frame struct {
	Data []byte
	At   time.Time
}

// Framer is a streaming frame splitter. It is not safe for concurrent use.
type Framer struct {
	cfg     Config
	mode    Mode
	delim   []byte
	idle    time.Duration
	max     int
	pending []byte
	last    time.Time
}

// New validates cfg and returns a framer for it.
func New(cfg Config) (*Framer, error) {
	f := &Framer{cfg: cfg, mode: cfg.Mode, max: cfg.MaxFrameBytes}
	if f.mode == "" {
		f.mode = RawChunk
	}
	if f.max <= 0 {
		f.max = DefaultMaxFrameBytes
	}
	switch f.mode {
	case RawChunk:
	case IdleTimeout:
		if cfg.IdleTimeoutMs <= 0 || cfg.IdleTimeoutMs != cfg.IdleTimeoutMs {
			return nil, errors.New("framing: idle timeout must be a positive number of milliseconds")
		}
		f.idle = time.Duration(cfg.IdleTimeoutMs * float64(time.Millisecond))
	case Delimiter:
		delim, err := ParseDelimiter(cfg.Delimiter)
		if err != nil {
			return nil, err
		}
		f.delim = delim
	default:
		return nil, fmt.Errorf("framing: unknown mode %q", cfg.Mode)
	}
	return f, nil
}

// ParseDelimiter parses the textual delimiter used in config and UI. Plain
// text supports the escapes \r \n \t \0 \xNN; a "hex:" prefix reads hex bytes
// (spaces, colons, dashes and underscores are ignored), so binary markers like
// "hex:AA 55" or "hex:0D0A" are expressible.
func ParseDelimiter(s string) ([]byte, error) {
	if s == "" {
		return nil, errors.New("framing: delimiter is empty")
	}
	if strings.HasPrefix(strings.ToLower(s), "hex:") {
		raw := s[4:]
		var cleaned strings.Builder
		for _, r := range raw {
			switch r {
			case ' ', '\t', ':', '-', '_':
				continue
			default:
				cleaned.WriteRune(r)
			}
		}
		if cleaned.Len() == 0 {
			return nil, errors.New("framing: hex delimiter is empty")
		}
		b, err := hex.DecodeString(cleaned.String())
		if err != nil {
			return nil, fmt.Errorf("framing: invalid hex delimiter: %w", err)
		}
		return b, nil
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			out = append(out, s[i])
			continue
		}
		if i+1 >= len(s) {
			return nil, errors.New("framing: trailing backslash in delimiter")
		}
		i++
		switch s[i] {
		case 'r':
			out = append(out, '\r')
		case 'n':
			out = append(out, '\n')
		case 't':
			out = append(out, '\t')
		case '0':
			out = append(out, 0)
		case '\\':
			out = append(out, '\\')
		case 'x':
			if i+2 >= len(s) {
				return nil, errors.New("framing: \\x needs two hex digits")
			}
			v, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if err != nil {
				return nil, fmt.Errorf("framing: invalid \\x escape: %w", err)
			}
			out = append(out, byte(v))
			i += 2
		default:
			return nil, fmt.Errorf("framing: unknown escape \\%c", s[i])
		}
	}
	if len(out) == 0 {
		return nil, errors.New("framing: delimiter is empty")
	}
	return out, nil
}

// Mode returns the framer's active mode.
func (f *Framer) Mode() Mode { return f.mode }

// Idle returns the idle timeout for IdleTimeout mode, or zero.
func (f *Framer) Idle() time.Duration { return f.idle }

// Pending reports whether bytes are waiting for a boundary.
func (f *Framer) Pending() bool { return len(f.pending) > 0 }

// PendingSince returns the arrival time of the newest pending byte.
func (f *Framer) PendingSince() time.Time { return f.last }

// Reset drops any pending bytes and returns the framer to its initial state.
func (f *Framer) Reset() {
	f.pending = f.pending[:0]
	f.last = time.Time{}
}

func clone(b []byte) []byte { return append([]byte(nil), b...) }

// Feed consumes bytes arriving at time at and returns every frame completed by
// them. Bytes that do not yet form a complete frame stay pending.
func (f *Framer) Feed(data []byte, at time.Time) []Frame {
	if len(data) == 0 {
		return nil
	}
	switch f.mode {
	case RawChunk:
		return []Frame{{Data: clone(data), At: at}}
	case IdleTimeout:
		var frames []Frame
		if len(f.pending) > 0 && !f.last.IsZero() && at.Sub(f.last) >= f.idle {
			frames = append(frames, Frame{Data: clone(f.pending), At: f.last})
			f.pending = f.pending[:0]
		}
		f.pending = append(f.pending, data...)
		f.last = at
		for len(f.pending) >= f.max {
			frames = append(frames, Frame{Data: clone(f.pending[:f.max]), At: at})
			f.pending = append(f.pending[:0], f.pending[f.max:]...)
		}
		return frames
	case Delimiter:
		f.pending = append(f.pending, data...)
		var frames []Frame
		for {
			i := indexBytes(f.pending, f.delim)
			if i < 0 {
				break
			}
			end := i + len(f.delim)
			emitEnd := end
			if !f.cfg.IncludeDelimiter {
				emitEnd = i
			}
			if emitEnd > 0 {
				frames = append(frames, Frame{Data: clone(f.pending[:emitEnd]), At: at})
			}
			f.pending = append(f.pending[:0], f.pending[end:]...)
		}
		for len(f.pending) >= f.max {
			frames = append(frames, Frame{Data: clone(f.pending[:f.max]), At: at})
			f.pending = append(f.pending[:0], f.pending[f.max:]...)
		}
		return frames
	default:
		return nil
	}
}

// Flush emits bytes still pending. In IdleTimeout mode it only emits once the
// configured silence has elapsed (or at is zero, meaning "now"). Delimiter
// mode flushes the incomplete tail; RawChunk has nothing pending.
func (f *Framer) Flush(at time.Time) []Frame {
	if len(f.pending) == 0 {
		return nil
	}
	switch f.mode {
	case IdleTimeout:
		if !at.IsZero() && !f.last.IsZero() && at.Sub(f.last) < f.idle {
			return nil
		}
		frame := Frame{Data: clone(f.pending), At: f.last}
		if frame.At.IsZero() {
			frame.At = at
		}
		f.pending = f.pending[:0]
		return []Frame{frame}
	case Delimiter:
		frame := Frame{Data: clone(f.pending), At: at}
		f.pending = f.pending[:0]
		return []Frame{frame}
	default:
		return nil
	}
}

func indexBytes(haystack, needle []byte) int {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return -1
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if string(haystack[i:i+len(needle)]) == string(needle) {
			return i
		}
	}
	return -1
}
