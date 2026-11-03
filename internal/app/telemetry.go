package app

import (
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
)

// TelemetryDecoder buffers streaming serial text and extracts multi-channel
// numerical samples from line-oriented protocols (CSV, key-value, JSON).
type TelemetryDecoder struct {
	buf       string
	Delimiter string
}

// NewTelemetryDecoder creates a decoder with the specified delimiter (defaults to ",").
func NewTelemetryDecoder(delimiter string) *TelemetryDecoder {
	if delimiter == "" {
		delimiter = ","
	}
	return &TelemetryDecoder{
		Delimiter: delimiter,
	}
}

// TelemetryPacket holds parsed numerical values and any channel names discovered.
type TelemetryPacket struct {
	Values []float64
	Names  []string
}

// Feed appends incoming text chunk and extracts all completed telemetry lines.
func (td *TelemetryDecoder) Feed(chunk string) []TelemetryPacket {
	td.buf += chunk
	var packets []TelemetryPacket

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
			packets = append(packets, pkt)
		}
	}

	// Keep buffer within reasonable bounds if no newline arrives for 32KB
	if len(td.buf) > 32768 {
		td.buf = td.buf[len(td.buf)-4096:]
	}

	return packets
}

// Reset clears any buffered partial line.
func (td *TelemetryDecoder) Reset() {
	td.buf = ""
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
	delim := td.Delimiter
	if delim == "\\t" {
		delim = "\t"
	}
	parts := strings.Split(trimmed, delim)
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

	// Try JSON object with float values
	var obj map[string]interface{}
	if err := json.Unmarshal([]byte(s), &obj); err == nil && len(obj) > 0 {
		var values []float64
		var names []string
		for k, v := range obj {
			if _, ok := v.(float64); ok {
				names = append(names, k)
			}
		}
		sort.Strings(names)
		for _, name := range names {
			values = append(values, obj[name].(float64))
		}
		if len(values) > 0 {
			return TelemetryPacket{Values: values, Names: names}, true
		}
	}

	return TelemetryPacket{}, false
}
