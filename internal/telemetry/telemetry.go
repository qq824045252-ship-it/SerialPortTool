// Package telemetry decodes line-oriented serial telemetry (CSV, key:value,
// JSON) and extracts optional device metadata. It has no UI dependency.
package telemetry

import (
	"bytes"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Decoder buffers streaming serial text and extracts multi-channel numerical
// samples from line-oriented protocols (CSV, key-value, JSON).
type Decoder struct {
	buf              string
	skipUntilNewline bool
	Delimiter        string
	Metadata         *MetadataConfig
}

// NewDecoder creates a decoder with the specified delimiter (defaults to ",").
func NewDecoder(delimiter string) *Decoder {
	switch delimiter {
	case "":
		delimiter = ","
	case "\\t":
		delimiter = "\t"
	}
	return &Decoder{
		Delimiter: delimiter,
	}
}

// Packet holds parsed numerical values and any channel names discovered.
type Packet struct {
	Values   []float64
	Names    []string
	Metadata Metadata
}

// defaultChannelNames caches the "CHn" labels given to unnamed fields. A
// streaming line repeats the same handful of labels thousands of times a
// second; building them with "CH" + strconv.Itoa per field was twenty
// allocations for every line, most of which a named line immediately
// overwrote. The table is immutable and shared, so a packet's Names slice only
// holds its own slice header.
var defaultChannelNames = func() [64]string {
	var names [64]string
	for i := range names {
		names[i] = "CH" + strconv.Itoa(i+1)
	}
	return names
}()

// defaultChannelName returns the label for channel i, counting from zero.
func defaultChannelName(i int) string {
	if i < len(defaultChannelNames) {
		return defaultChannelNames[i]
	}
	return "CH" + strconv.Itoa(i+1)
}

// Feed appends incoming text chunk and extracts all completed telemetry lines.
func (td *Decoder) Feed(chunk string) []Packet {
	packets, _ := td.feedChecked(chunk)
	return packets
}

// FeedChecked is Feed that also reports whether a nonempty line was discarded
// or the 32 KiB partial-line buffer overflowed.
func (td *Decoder) FeedChecked(chunk string) ([]Packet, bool) {
	return td.feedChecked(chunk)
}

func (td *Decoder) feedChecked(chunk string) ([]Packet, bool) {
	if td.skipUntilNewline {
		end := strings.IndexByte(chunk, '\n')
		if end < 0 {
			return nil, false
		}
		td.skipUntilNewline = false
		chunk = chunk[end+1:]
	}
	td.buf += chunk
	// A read usually carries several whole lines. Sizing the result once from
	// the chunk's newline count keeps the slice from growing 1, 2, 4, 8...
	// per read; the decoded packets are appended exactly as before.
	var packets []Packet
	if n := strings.Count(td.buf, "\n"); n > 0 {
		packets = make([]Packet, 0, n)
	}
	discarded := false

	for {
		idx := strings.IndexByte(td.buf, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimRight(td.buf[:idx], "\r\t ")
		td.buf = td.buf[idx+1:]

		if len(line) == 0 {
			continue
		}

		if pkt, ok := td.parseLine(line); ok {
			if td.Metadata != nil {
				pkt = extractMetadata(pkt, *td.Metadata)
			}
			packets = append(packets, pkt)
		} else {
			discarded = true
		}
	}

	// Keep buffer within reasonable bounds if no newline arrives for 32KB
	if len(td.buf) > 32768 {
		td.buf = td.buf[len(td.buf)-4096:]
		discarded = true
	}

	return packets, discarded
}

// Reset clears any buffered partial line.
func (td *Decoder) Reset() {
	td.buf = ""
	td.skipUntilNewline = false
}

// DiscardPartialLine drops buffered partial-line bytes and skips input until
// the next newline, so the next line starts at a clean boundary.
func (td *Decoder) DiscardPartialLine() {
	td.buf = ""
	td.skipUntilNewline = true
}

// SetSkipUntilNewline skips input up to and including the next newline when on
// is true. It is used when the display leaves a line mid-stream.
func (td *Decoder) SetSkipUntilNewline(on bool) { td.skipUntilNewline = on }

// SkipUntilNewline reports whether input is being skipped to the next newline.
func (td *Decoder) SkipUntilNewline() bool { return td.skipUntilNewline }

// Buffered reports the number of bytes of an incomplete line held in the decoder.
func (td *Decoder) Buffered() int { return len(td.buf) }

func (td *Decoder) parseLine(line string) (Packet, bool) {
	trimmed := strings.TrimSpace(line)
	if len(trimmed) == 0 {
		return Packet{}, false
	}

	// 1. Try JSON
	if (strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]")) ||
		(strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}")) {
		if pkt, ok := td.tryParseJSON(trimmed); ok {
			return pkt, true
		}
	}

	// 2. Delimiter separated values (e.g. CSV or key:value pairs)
	if pkt, ok := td.parseDelimited(trimmed); ok {
		return pkt, true
	}

	return Packet{}, false
}

// parseDelimited parses one delimiter-separated line into a packet.
//
// It scans the line in place instead of calling strings.Split first: Split built
// a []string of every field (20 strings for the simulated device) only for the
// loop to walk it once, which was an allocation and a copy per line on a path
// that runs a thousand times a second. The field count is still known up front,
// so values and names are each allocated exactly once at their final length.
func (td *Decoder) parseDelimited(line string) (Packet, bool) {
	sep := td.Delimiter
	if sep == "" {
		// strings.Split's empty-separator case splits into runes; keep that
		// behaviour for a caller that assigned Delimiter directly.
		return parseFields(strings.Split(line, sep))
	}
	values := make([]float64, 0, strings.Count(line, sep)+1)
	names := make([]string, 0, cap(values))
	valid := false
	for {
		i := strings.Index(line, sep)
		part, more := line, i >= 0
		if more {
			part, line = line[:i], line[i+len(sep):]
		}
		name, value, ok := parseField(len(values), part)
		values = append(values, value)
		names = append(names, name)
		valid = valid || ok
		if !more {
			break
		}
	}
	if !valid {
		return Packet{}, false
	}
	return Packet{Values: values, Names: names}, true
}

// parseFields is parseDelimited for an already split line. It is only reached
// with an empty Delimiter, whose rune-wise split no in-place scan reproduces.
func parseFields(parts []string) (Packet, bool) {
	values := make([]float64, len(parts))
	names := make([]string, len(parts))
	valid := false
	for i, part := range parts {
		name, value, ok := parseField(i, part)
		names[i], values[i] = name, value
		valid = valid || ok
	}
	if !valid {
		return Packet{}, false
	}
	return Packet{Values: values, Names: names}, true
}

// parseField parses one field at channel position index: an optional
// "name:value" or "name=value" prefix, a value that may be missing or invalid
// (NaN in the packet), and the channel's name, which is kept even when the
// value is not a number. A "label: KEY=value" prefix uses the key after the
// label, so log-style lines keep their field names instead of the line label.
func parseField(index int, part string) (name string, value float64, valid bool) {
	token := strings.TrimSpace(part)
	value = math.NaN()
	if colon := strings.IndexByte(token, ':'); colon > 0 {
		if strings.IndexByte(token[colon+1:], '=') >= 0 {
			token = strings.TrimSpace(token[colon+1:])
		} else if named := strings.TrimSpace(token[:colon]); named != "" {
			name = named
			token = strings.TrimSpace(token[colon+1:])
		}
	}
	if name == "" {
		if eq := strings.IndexByte(token, '='); eq > 0 {
			if named := strings.TrimSpace(token[:eq]); named != "" {
				name = named
				token = strings.TrimSpace(token[eq+1:])
			}
		}
	}
	if name == "" {
		name = defaultChannelName(index)
	}
	if v, ok := parseNumeric(token); ok {
		return name, v, true
	}
	return name, value, false
}

// parseNumeric accepts decimal floating point and 0x-prefixed integers (common
// in device debug logs such as DAC register dumps).
func parseNumeric(token string) (float64, bool) {
	if v, err := strconv.ParseFloat(token, 64); err == nil {
		return v, true
	}
	if strings.HasPrefix(token, "0x") || strings.HasPrefix(token, "0X") {
		if u, err := strconv.ParseUint(token[2:], 16, 64); err == nil {
			return float64(u), true
		}
	}
	return 0, false
}

func (td *Decoder) tryParseJSON(s string) (Packet, bool) {
	// Decode each array element independently so invalid values retain their
	// channel positions as gaps, including JSON null (which otherwise becomes 0).
	var arr []json.RawMessage
	if err := json.Unmarshal([]byte(s), &arr); err == nil && len(arr) > 0 {
		values := make([]float64, len(arr))
		names := make([]string, len(arr))
		for i, item := range arr {
			values[i] = math.NaN()
			if string(item) != "null" {
				var value float64
				if err := json.Unmarshal(item, &value); err == nil {
					values[i] = value
				}
			}
			names[i] = defaultChannelName(i)
		}
		return Packet{Values: values, Names: names}, true
	}

	// Preserve repeated object keys so configured metadata cannot silently use
	// the last occurrence of an ambiguous field.
	dec := json.NewDecoder(bytes.NewBufferString(s))
	if token, err := dec.Token(); err == nil && token == json.Delim('{') {
		type field struct {
			name  string
			value float64
		}
		var fields []field
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return Packet{}, false
			}
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				return Packet{}, false
			}
			value := math.NaN()
			var number float64
			if string(raw) != "null" && json.Unmarshal(raw, &number) == nil {
				value = number
			}
			fields = append(fields, field{key.(string), value})
		}
		if _, err := dec.Token(); err != nil {
			return Packet{}, false
		}
		sort.SliceStable(fields, func(i, j int) bool { return fields[i].name < fields[j].name })
		var pkt Packet
		valid := false
		for _, f := range fields {
			if math.IsNaN(f.value) && (td.Metadata == nil || (f.name != td.Metadata.SequenceField && f.name != td.Metadata.TimestampField)) {
				continue
			}
			pkt.Names = append(pkt.Names, f.name)
			pkt.Values = append(pkt.Values, f.value)
			valid = valid || !math.IsNaN(f.value)
		}
		return pkt, valid
	}

	return Packet{}, false
}
