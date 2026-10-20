package app

import (
	"reflect"
	"testing"
)

func TestTelemetryDecoderCSV(t *testing.T) {
	td := NewTelemetryDecoder(",")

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

func TestTelemetryDecoderKeyValue(t *testing.T) {
	td := NewTelemetryDecoder(",")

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

func TestTelemetryDecoderJSON(t *testing.T) {
	td := NewTelemetryDecoder(",")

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

func TestTelemetryDecoderNoiseAndReset(t *testing.T) {
	td := NewTelemetryDecoder(",")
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
