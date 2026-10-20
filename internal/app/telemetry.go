package app

import (
	"encoding/json"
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
	var values []float64
	var names []string

	for i, part := range parts {
		token := strings.TrimSpace(part)
		if len(token) == 0 {
			continue
		}

		// Check for "name:value" or "name=value"
		sepIdx := strings.IndexAny(token, ":=")
		if sepIdx > 0 && sepIdx < len(token)-1 {
			name := strings.TrimSpace(token[:sepIdx])
			valStr := strings.TrimSpace(token[sepIdx+1:])
			if val, err := strconv.ParseFloat(valStr, 64); err == nil {
				values = append(values, val)
				names = append(names, name)
				continue
			}
		}

		// Direct float
		if val, err := strconv.ParseFloat(token, 64); err == nil {
			values = append(values, val)
			names = append(names, "CH"+strconv.Itoa(i+1))
		}
	}

	if len(values) > 0 {
		return TelemetryPacket{Values: values, Names: names}, true
	}

	return TelemetryPacket{}, false
}

func (td *TelemetryDecoder) tryParseJSON(s string) (TelemetryPacket, bool) {
	// Try JSON array first
	var arr []float64
	if err := json.Unmarshal([]byte(s), &arr); err == nil && len(arr) > 0 {
		names := make([]string, len(arr))
		for i := range arr {
			names[i] = "CH" + strconv.Itoa(i+1)
		}
		return TelemetryPacket{Values: arr, Names: names}, true
	}

	// Try JSON object with float values
	var obj map[string]interface{}
	if err := json.Unmarshal([]byte(s), &obj); err == nil && len(obj) > 0 {
		var values []float64
		var names []string
		for k, v := range obj {
			if f, ok := v.(float64); ok {
				values = append(values, f)
				names = append(names, k)
			}
		}
		if len(values) > 0 {
			return TelemetryPacket{Values: values, Names: names}, true
		}
	}

	return TelemetryPacket{}, false
}
