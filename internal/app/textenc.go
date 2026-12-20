package app

import (
	"errors"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

// textDecoder converts incoming line bytes to UTF-8 for display and text
// telemetry parsing. UTF-8 is the default and passes bytes through unchanged.
// A multi-byte character split across two reads is held in pending until the
// rest arrives.
type textDecoder struct {
	enc     string
	t       transform.Transformer
	pending []byte
}

func (d *textDecoder) SetEncoding(enc string) {
	d.enc = enc
	d.pending = d.pending[:0]
	switch enc {
	case "GBK":
		d.t = simplifiedchinese.GBK.NewDecoder()
	case "Latin-1":
		d.t = charmap.ISO8859_1.NewDecoder()
	default:
		d.t = nil
	}
}

func (d *textDecoder) Reset() {
	d.pending = d.pending[:0]
	if d.t != nil {
		d.t.Reset()
	}
}

// Decode converts one chunk to UTF-8. For UTF-8 (or an unknown encoding) the
// input slice is returned unchanged, which keeps the receive path allocation
// free in the common case.
func (d *textDecoder) Decode(data []byte) []byte {
	if d.t == nil || len(data) == 0 {
		return data
	}
	if len(d.pending) > 0 {
		joined := make([]byte, 0, len(d.pending)+len(data))
		joined = append(joined, d.pending...)
		joined = append(joined, data...)
		d.pending = d.pending[:0]
		data = joined
	}
	out := make([]byte, 0, len(data)*2)
	dst := make([]byte, len(data)*4+16)
	src := data
	for len(src) > 0 {
		nDst, nSrc, err := d.t.Transform(dst, src, false)
		out = append(out, dst[:nDst]...)
		src = src[nSrc:]
		switch {
		case err == nil:
			if nSrc == 0 {
				// No progress and no error: stop rather than spin.
				return out
			}
		case errors.Is(err, transform.ErrShortDst):
			continue
		case errors.Is(err, transform.ErrShortSrc):
			d.pending = append(d.pending[:0], src...)
			return out
		default:
			// Malformed input: emit one replacement rune and skip a byte so
			// the stream stays aligned and the UI never freezes.
			out = utf8.AppendRune(out, utf8.RuneError)
			if nSrc == 0 {
				if len(src) > 0 {
					src = src[1:]
				}
			}
		}
	}
	return out
}
