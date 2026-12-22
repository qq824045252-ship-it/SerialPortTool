package telemetry

import (
	"math"
	"reflect"
	"testing"
)

func TestMetadataLikeNamesRemainChannels(t *testing.T) {
	td := NewDecoder(",")
	for _, input := range []string{"seq:7,timestamp:12,value:3\n", "{\"seq\":7,\"timestamp\":12,\"value\":3}\n"} {
		packets := td.Feed(input)
		if len(packets) != 1 || !reflect.DeepEqual(packets[0].Names, []string{"seq", "timestamp", "value"}) || !reflect.DeepEqual(packets[0].Values, []float64{7, 12, 3}) {
			t.Fatalf("metadata-like fields must remain channels: %q: %+v", input, packets)
		}
	}
}

func TestDecoderCSV(t *testing.T) {
	td := NewDecoder(",")

	// Partial delivery across two chunks
	pkts := td.Feed("12.5, 30.2, ")
	if len(pkts) != 0 {
		t.Fatalf("expected 0 packets for partial line, got %d", len(pkts))
	}

	pkts = td.Feed("99.1\r\n100.0, 200.0\n")
	if len(pkts) != 2 {
		t.Fatalf("expected 2 packets, got %d", len(pkts))
	}

	want1 := []float64{12.5, 30.2, 99.1}
	if !reflect.DeepEqual(pkts[0].Values, want1) {
		t.Errorf("packet 0 values = %v, want %v", pkts[0].Values, want1)
	}

	want2 := []float64{100.0, 200.0}
	if !reflect.DeepEqual(pkts[1].Values, want2) {
		t.Errorf("packet 1 values = %v, want %v", pkts[1].Values, want2)
	}
}

func TestDecoderKeyValue(t *testing.T) {
	td := NewDecoder(",")

	line := "温度:24.50, 湿度:55.20, 电压:220.00\r\n"
	pkts := td.Feed(line)
	if len(pkts) != 1 {
		t.Fatalf("expected 1 packet, got %d", len(pkts))
	}

	wantVals := []float64{24.5, 55.2, 220.0}
	wantNames := []string{"温度", "湿度", "电压"}

	if !reflect.DeepEqual(pkts[0].Values, wantVals) {
		t.Errorf("values = %v, want %v", pkts[0].Values, wantVals)
	}
	if !reflect.DeepEqual(pkts[0].Names, wantNames) {
		t.Errorf("names = %v, want %v", pkts[0].Names, wantNames)
	}
}

func TestDecoderJSON(t *testing.T) {
	td := NewDecoder(",")

	// JSON array
	pkts := td.Feed("[1.1, 2.2, 3.3]\n")
	if len(pkts) != 1 {
		t.Fatalf("expected 1 packet from JSON array, got %d", len(pkts))
	}
	wantArr := []float64{1.1, 2.2, 3.3}
	if !reflect.DeepEqual(pkts[0].Values, wantArr) {
		t.Errorf("values = %v, want %v", pkts[0].Values, wantArr)
	}

	// JSON object
	pkts = td.Feed("{\"temp\": 25.5}\n")
	if len(pkts) != 1 {
		t.Fatalf("expected 1 packet from JSON object, got %d", len(pkts))
	}
	if len(pkts[0].Values) != 1 || pkts[0].Values[0] != 25.5 {
		t.Errorf("JSON object parsed values = %v", pkts[0].Values)
	}
}

func TestDecoderJSONArrayGaps(t *testing.T) {
	td := NewDecoder(",")
	pkts := td.Feed("[null,0,1.5,\"2\",true,{},[3,4],1e999,null]\n[null,null]\n")
	if len(pkts) != 2 {
		t.Fatalf("got %d packets, want 2", len(pkts))
	}
	tests := []struct {
		names  []string
		values []float64
	}{
		{[]string{"CH1", "CH2", "CH3", "CH4", "CH5", "CH6", "CH7", "CH8", "CH9"}, []float64{math.NaN(), 0, 1.5, math.NaN(), math.NaN(), math.NaN(), math.NaN(), math.NaN(), math.NaN()}},
		{[]string{"CH1", "CH2"}, []float64{math.NaN(), math.NaN()}},
	}
	for i, want := range tests {
		if !reflect.DeepEqual(pkts[i].Names, want.names) || len(pkts[i].Values) != len(want.values) {
			t.Fatalf("packet %d = %+v, want names %v and %d values", i, pkts[i], want.names, len(want.values))
		}
		for j, v := range want.values {
			got := pkts[i].Values[j]
			if got != v && !(math.IsNaN(got) && math.IsNaN(v)) {
				t.Errorf("packet %d value %d = %v, want %v", i, j, got, v)
			}
		}
	}
}

func TestDecoderDelimiterBoundaries(t *testing.T) {
	// The decoder scans fields in place instead of calling strings.Split first.
	// The field boundaries must be exactly Split's: empty fields are kept, a
	// trailing delimiter yields an empty last field, and a separator can be more
	// than one byte or longer than the line itself.
	nan := math.NaN()
	tests := []struct {
		delim  string
		line   string
		names  []string
		values []float64
	}{
		{",", "1,2,", []string{"CH1", "CH2", "CH3"}, []float64{1, 2, nan}},
		{";", "1;;2", []string{"CH1", "CH2", "CH3"}, []float64{1, nan, 2}},
		{"|", "1|2|3", []string{"CH1", "CH2", "CH3"}, []float64{1, 2, 3}},
		{"::", "1::2::", []string{"CH1", "CH2", "CH3"}, []float64{1, 2, nan}},
		{"--", "1--2", []string{"CH1", "CH2"}, []float64{1, 2}},
		{"|||", "1", []string{"CH1"}, []float64{1}},
	}
	for _, tc := range tests {
		td := NewDecoder(",")
		td.Delimiter = tc.delim
		packets := td.Feed(tc.line + "\n")
		if len(packets) != 1 {
			t.Fatalf("%q with %q: got %d packets, want 1", tc.line, tc.delim, len(packets))
		}
		pkt := packets[0]
		if !reflect.DeepEqual(pkt.Names, tc.names) || len(pkt.Values) != len(tc.values) {
			t.Fatalf("%q with %q: packet = %+v, want names %v and %d values", tc.line, tc.delim, pkt, tc.names, len(tc.values))
		}
		for i, want := range tc.values {
			got := pkt.Values[i]
			if got != want && !(math.IsNaN(got) && math.IsNaN(want)) {
				t.Errorf("%q with %q: value %d = %v, want %v", tc.line, tc.delim, i, got, want)
			}
		}
	}
}

func TestDecoderEmptyDelimiterKeepsRuneSplit(t *testing.T) {
	// Assigning Delimiter directly to "" used to reach strings.Split, whose empty
	// separator splits into runes. That slow path is kept; the in-place scan must
	// not take it over and report one field.
	td := NewDecoder(",")
	td.Delimiter = ""
	packets := td.Feed("1,2\n")
	if len(packets) != 1 {
		t.Fatalf("got %d packets, want 1", len(packets))
	}
	pkt := packets[0]
	if want := []float64{1, math.NaN(), 2}; len(pkt.Values) != len(want) {
		t.Fatalf("values = %v, want 3 rune fields", pkt.Values)
	} else {
		for i := range want {
			if got, w := pkt.Values[i], want[i]; got != w && !(math.IsNaN(got) && math.IsNaN(w)) {
				t.Errorf("value %d = %v, want %v", i, got, w)
			}
		}
	}
	if !reflect.DeepEqual(pkt.Names, []string{"CH1", "CH2", "CH3"}) {
		t.Errorf("names = %v, want CH1..CH3", pkt.Names)
	}
}

func TestDecoderFieldPositions(t *testing.T) {
	td := NewDecoder(",")
	pkts := td.Feed(",2,bad,4,\n温度:1, 湿度=bad, 电压:, 4\ninvalid,,bad\n")
	if len(pkts) != 2 {
		t.Fatalf("got %d packets, want 2", len(pkts))
	}
	tests := []struct {
		names  []string
		values []float64
	}{
		{[]string{"CH1", "CH2", "CH3", "CH4", "CH5"}, []float64{math.NaN(), 2, math.NaN(), 4, math.NaN()}},
		{[]string{"温度", "湿度", "电压", "CH4"}, []float64{1, math.NaN(), math.NaN(), 4}},
	}
	for i, want := range tests {
		if !reflect.DeepEqual(pkts[i].Names, want.names) || len(pkts[i].Values) != len(want.values) {
			t.Fatalf("packet %d = %+v, want names %v and %d values", i, pkts[i], want.names, len(want.values))
		}
		for j, v := range want.values {
			got := pkts[i].Values[j]
			if got != v && !(math.IsNaN(got) && math.IsNaN(v)) {
				t.Errorf("packet %d value %d = %v, want %v", i, j, got, v)
			}
		}
	}
}

func TestDecoderJSONObjectOrder(t *testing.T) {
	td := NewDecoder(",")
	for i := 0; i < 100; i++ {
		pkts := td.Feed("{\"z\":3,\"a\":1,\"ignored\":\"text\",\"m\":2}\n{\"m\":2,\"z\":3,\"a\":1}\n")
		if len(pkts) != 2 {
			t.Fatalf("got %d packets, want 2", len(pkts))
		}
		for _, pkt := range pkts {
			if !reflect.DeepEqual(pkt.Names, []string{"a", "m", "z"}) || !reflect.DeepEqual(pkt.Values, []float64{1, 2, 3}) {
				t.Fatalf("unexpected packet: %+v", pkt)
			}
		}
	}
}

func TestDecoderNamedLogPrefixesAndHex(t *testing.T) {
	td := NewDecoder(",")
	pkts := td.Feed("SetVoltage: CH=1, V=, Range=[, ], Ratio=, DAC=0x0E14\r\n" +
		"DAC8563 TX: CMD=0x18, DATA=0x0E14, STATUS=0\r\n" +
		"0-20V CH: V\r\n")
	if len(pkts) != 2 {
		t.Fatalf("got %d packets, want 2: %+v", len(pkts), pkts)
	}
	wantNames0 := []string{"CH", "V", "Range", "CH4", "Ratio", "DAC"}
	if !reflect.DeepEqual(pkts[0].Names, wantNames0) {
		t.Fatalf("names = %v, want %v", pkts[0].Names, wantNames0)
	}
	if pkts[0].Values[0] != 1 || !math.IsNaN(pkts[0].Values[1]) || pkts[0].Values[5] != 0x0E14 {
		t.Fatalf("values = %v", pkts[0].Values)
	}
	wantNames1 := []string{"CMD", "DATA", "STATUS"}
	if !reflect.DeepEqual(pkts[1].Names, wantNames1) {
		t.Fatalf("names = %v, want %v", pkts[1].Names, wantNames1)
	}
	if !reflect.DeepEqual(pkts[1].Values, []float64{0x18, 0x0E14, 0}) {
		t.Fatalf("values = %v", pkts[1].Values)
	}
}

func TestDecoderNoiseAndReset(t *testing.T) {
	td := NewDecoder(",")
	pkts := td.Feed("BOOTING SYSTEM...\n\n   \nREADY\n")
	if len(pkts) != 0 {
		t.Errorf("expected 0 packets for non-numerical lines, got %d", len(pkts))
	}

	td.Feed("12.3, ")
	td.Reset()
	pkts = td.Feed("45.6\n")
	if len(pkts) != 1 {
		t.Fatalf("expected 1 packet after reset, got %d", len(pkts))
	}
	if pkts[0].Values[0] != 45.6 {
		t.Errorf("got %v, want 45.6", pkts[0].Values[0])
	}
}
