package recording

import (
	"encoding/csv"
	"errors"
	"io"
	"sort"
	"strconv"
	"time"

	"github.com/parquet-go/parquet-go"
)

// ExportCSV streams a telemetry recording to w as CSV. The header carries the
// sample index, host receive time (Unix nanoseconds and RFC 3339 UTC), gap and
// device metadata columns, then one column per channel in schema order.
//
// A clean recording returns nil. An aborted, incomplete or crashed recording
// writes its committed rows and then returns ErrIncomplete; a corrupt row
// returns ErrCorrupt. Raw recordings return ErrRawRecording before writing.
func ExportCSV(path string, w io.Writer) error {
	r, err := Open(path)
	if err != nil {
		return err
	}
	defer r.Close()
	if r.IsRaw() {
		return ErrRawRecording
	}
	cw := csv.NewWriter(w)
	header := make([]string, 0, 5+len(r.Metadata.Channels))
	header = append(header, "sample_index", "sample_time_ns", "sample_time_utc", "gap", "device")
	for _, ch := range r.Metadata.Channels {
		header = append(header, ch.Name)
	}
	if err := cw.Write(header); err != nil {
		return err
	}
	var index uint64
	var exportErr error
	for {
		sample, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			exportErr = err
			break
		}
		record := make([]string, 0, len(header))
		record = append(record,
			strconv.FormatUint(index, 10),
			strconv.FormatInt(sample.Time.UTC().UnixNano(), 10),
			sample.Time.UTC().Format(time.RFC3339Nano),
			sample.Gap,
			string(sample.Device),
		)
		for _, v := range sample.Values {
			if v == nil {
				record = append(record, "")
				continue
			}
			record = append(record, strconv.FormatFloat(*v, 'g', -1, 64))
		}
		if err := cw.Write(record); err != nil {
			return err
		}
		index++
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return err
	}
	return exportErr
}

// ExportParquet streams a telemetry recording to w as a Parquet file. The
// schema has sample_index (INT64), sample_time_ns (INT64), sample_time_utc
// (STRING), optional gap and device (STRING), then one optional DOUBLE column
// per channel in schema order. Raw recordings return ErrRawRecording.
//
// Like ExportCSV, an incomplete recording writes its committed rows and then
// returns ErrIncomplete; corrupt rows return ErrCorrupt.
func ExportParquet(path string, w io.Writer) error {
	r, err := Open(path)
	if err != nil {
		return err
	}
	defer r.Close()
	if r.IsRaw() {
		return ErrRawRecording
	}
	fields := parquet.Group{
		"sample_index":    parquet.Leaf(parquet.Int64Type),
		"sample_time_ns":  parquet.Leaf(parquet.Int64Type),
		"sample_time_utc": parquet.String(),
		"gap":             parquet.Optional(parquet.String()),
		"device":          parquet.Optional(parquet.String()),
	}
	used := map[string]bool{"sample_index": true, "sample_time_ns": true, "sample_time_utc": true, "gap": true, "device": true}
	channelNames := make([]string, len(r.Metadata.Channels))
	for i, ch := range r.Metadata.Channels {
		name := ch.Name
		for used[name] {
			name += "_"
		}
		used[name] = true
		channelNames[i] = name
		fields[name] = parquet.Optional(parquet.Leaf(parquet.DoubleType))
	}
	schema := parquet.NewSchema("samples", fields)
	// parquet.Group sorts fields by name, so rows must be written in that
	// sorted column order rather than insertion order.
	const (
		columnIndex = iota
		columnTimeNs
		columnTimeUTC
		columnGap
		columnDevice
		columnChannel
	)
	type column struct {
		name    string
		kind    int
		channel int
	}
	columns := []column{
		{"sample_index", columnIndex, -1},
		{"sample_time_ns", columnTimeNs, -1},
		{"sample_time_utc", columnTimeUTC, -1},
		{"gap", columnGap, -1},
		{"device", columnDevice, -1},
	}
	for i, name := range channelNames {
		columns = append(columns, column{name, columnChannel, i})
	}
	sort.Slice(columns, func(i, j int) bool { return columns[i].name < columns[j].name })
	pw := parquet.NewWriter(w, schema)
	row := make(parquet.Row, 0, len(columns))
	level := func(v parquet.Value, column, definition int) parquet.Value {
		return v.Level(0, definition, column)
	}
	var index uint64
	var exportErr error
	for {
		sample, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			exportErr = err
			break
		}
		row = row[:0]
		for col, c := range columns {
			switch c.kind {
			case columnIndex:
				row = append(row, level(parquet.Int64Value(int64(index)), col, 0))
			case columnTimeNs:
				row = append(row, level(parquet.Int64Value(sample.Time.UTC().UnixNano()), col, 0))
			case columnTimeUTC:
				row = append(row, level(parquet.ValueOf(sample.Time.UTC().Format(time.RFC3339Nano)), col, 0))
			case columnGap:
				if sample.Gap == "" {
					row = append(row, level(parquet.NullValue(), col, 0))
				} else {
					row = append(row, level(parquet.ValueOf(sample.Gap), col, 1))
				}
			case columnDevice:
				if len(sample.Device) == 0 {
					row = append(row, level(parquet.NullValue(), col, 0))
				} else {
					row = append(row, level(parquet.ValueOf(string(sample.Device)), col, 1))
				}
			default:
				if c.channel >= len(sample.Values) || sample.Values[c.channel] == nil {
					row = append(row, level(parquet.NullValue(), col, 0))
				} else {
					row = append(row, level(parquet.DoubleValue(*sample.Values[c.channel]), col, 1))
				}
			}
		}
		if _, err := pw.WriteRows([]parquet.Row{row}); err != nil {
			return err
		}
		index++
	}
	if err := pw.Close(); err != nil {
		return err
	}
	return exportErr
}

// ExportRaw streams the bytes of every recorded raw chunk to w in chunk order.
// Gaps are not synthesized: the output is the concatenation of the bytes that
// were actually captured.
//
// A clean recording returns nil. An aborted, incomplete or crashed recording
// writes its committed chunks and then returns ErrIncomplete; a corrupt chunk
// returns ErrCorrupt. Telemetry recordings return ErrTelemetryRecording before
// writing.
func ExportRaw(path string, w io.Writer) error {
	r, err := Open(path)
	if err != nil {
		return err
	}
	defer r.Close()
	if !r.IsRaw() {
		return ErrTelemetryRecording
	}
	for {
		chunk, err := r.NextRaw()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if len(chunk.Data) == 0 {
			continue
		}
		if _, err := w.Write(chunk.Data); err != nil {
			return err
		}
	}
}
