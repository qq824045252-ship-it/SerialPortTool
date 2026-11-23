package app

import (
	"bytes"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
)

// TelemetryDecoder buffers streaming serial text and extracts multi-channel
// numerical samples from line-oriented protocols (CSV, key-value, JSON).
type TelemetryDecoder struct {
	buf              string
	skipUntilNewline bool
	Delimiter        string
	metadata         *TelemetryMetadataConfig
}

// NewTelemetryDecoder creates a decoder with the specified delimiter (defaults to ",").
func NewTelemetryDecoder(delimiter string) *TelemetryDecoder {
	switch delimiter {
	case "":
		delimiter = ","
	case "\\t":
		delimiter = "\t"
	}
	return &TelemetryDecoder{
		Delimiter: delimiter,
	}
}

// TelemetryPacket holds parsed numerical values and any channel names discovered.
type TelemetryPacket struct {
	Values   []float64
	Names    []string
	Metadata TelemetryMetadata
}

// Feed appends incoming text chunk and extracts all completed telemetry lines.
func (td *TelemetryDecoder) Feed(chunk string) []TelemetryPacket {
	packets, _ := td.feedChecked(chunk)
	return packets
}

// feedChecked reports discarded nonempty lines and buffer overflow.
func (td *TelemetryDecoder) feedChecked(chunk string) ([]TelemetryPacket, bool) {
	if td.skipUntilNewline {
		end := strings.IndexByte(chunk, '\n')
		if end < 0 {
			return nil, false
		}
		td.skipUntilNewline = false
		chunk = chunk[end+1:]
	}
	td.buf += chunk
	var packets []TelemetryPacket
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
			if td.metadata != nil {
				pkt = extractTelemetryMetadata(pkt, *td.metadata)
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
func (td *TelemetryDecoder) Reset() {
	td.buf = ""
	td.skipUntilNewline = false
}

func (td *TelemetryDecoder) discardPartialLine() {
	td.buf = ""
	td.skipUntilNewline = true
}

func (td *TelemetryDecoder) parseLine(line string) (TelemetryPacket, bool) {
	trimmed := strings.TrimSpace(line)
	if len(trimmed) == 0 {
		return TelemetryPacket{}, false
	}

	// 1. Try JSON
	if (strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]")) ||
		(strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}")) {
		if pkt, ok := td.tryParseJSON(trimmed); ok {
			return pkt, true
		}
	}

	// 2. Delimiter separated values (e.g. CSV or key:value pairs)
	parts := strings.Split(trimmed, td.Delimiter)
	values := make([]float64, len(parts))
	names := make([]string, len(parts))
	valid := false

	for i, part := range parts {
		token := strings.TrimSpace(part)
		values[i] = math.NaN()
		names[i] = "CH" + strconv.Itoa(i+1)

		// A named field retains its name even when its value is missing or invalid.
		if sepIdx := strings.IndexAny(token, ":="); sepIdx > 0 {
			if name := strings.TrimSpace(token[:sepIdx]); name != "" {
				names[i] = name
				token = strings.TrimSpace(token[sepIdx+1:])
			}
		}
		if val, err := strconv.ParseFloat(token, 64); err == nil {
			values[i] = val
			valid = true
		}
	}

	if valid {
		return TelemetryPacket{Values: values, Names: names}, true
	}

	return TelemetryPacket{}, false
}

func (td *TelemetryDecoder) tryParseJSON(s string) (TelemetryPacket, bool) {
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
			names[i] = "CH" + strconv.Itoa(i+1)
		}
		return TelemetryPacket{Values: values, Names: names}, true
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
				return TelemetryPacket{}, false
			}
			var raw json.RawMessage
			if err := dec.Decode(&raw); err != nil {
				return TelemetryPacket{}, false
			}
			value := math.NaN()
			var number float64
			if string(raw) != "null" && json.Unmarshal(raw, &number) == nil {
				value = number
			}
			fields = append(fields, field{key.(string), value})
		}
		if _, err := dec.Token(); err != nil {
			return TelemetryPacket{}, false
		}
		sort.SliceStable(fields, func(i, j int) bool { return fields[i].name < fields[j].name })
		var pkt TelemetryPacket
		valid := false
		for _, f := range fields {
			if math.IsNaN(f.value) && (td.metadata == nil || (f.name != td.metadata.SequenceField && f.name != td.metadata.TimestampField)) {
				continue
			}
			pkt.Names = append(pkt.Names, f.name)
			pkt.Values = append(pkt.Values, f.value)
			valid = valid || !math.IsNaN(f.value)
		}
		return pkt, valid
	}

	return TelemetryPacket{}, false
}
