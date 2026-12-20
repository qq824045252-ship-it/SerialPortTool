package telemetry

import (
	"bytes"
	"math"
	"testing"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/commands"
)

func TestJustFloatDecoder(t *testing.T) {
	d, err := NewBinaryDecoder(BinaryConfig{
		Protocol:  ProtocolJustFloat,
		JustFloat: JustFloatConfig{Names: []string{"温度", "压力"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	frame := AppendJustFloatFrame(nil, []float32{1.5, -2.25})
	// Split inside the frame: no bytes may be lost while waiting for the tail.
	pkts, discarded := d.Feed(frame[:5])
	if len(pkts) != 0 || discarded {
		t.Fatalf("partial feed pkts=%v discarded=%v", pkts, discarded)
	}
	pkts, discarded = d.Feed(frame[5:])
	if len(pkts) != 1 || discarded {
		t.Fatalf("complete feed pkts=%v discarded=%v", pkts, discarded)
	}
	if len(pkts[0].Values) != 2 || pkts[0].Values[0] != 1.5 || pkts[0].Values[1] != -2.25 {
		t.Fatalf("values = %v", pkts[0].Values)
	}
	if pkts[0].Names[0] != "温度" || pkts[0].Names[1] != "压力" {
		t.Fatalf("names = %v", pkts[0].Names)
	}
	// Garbage before a frame is trimmed and reported.
	garbage := append([]byte{0xde, 0xad}, frame...)
	pkts, discarded = d.Feed(garbage)
	if len(pkts) != 1 || !discarded || pkts[0].Values[0] != 1.5 {
		t.Fatalf("garbage feed pkts=%v discarded=%v", pkts, discarded)
	}
	// Two frames in one read.
	two := append(append([]byte{}, frame...), AppendJustFloatFrame(nil, []float32{3})...)
	pkts, _ = d.Feed(two)
	if len(pkts) != 2 || pkts[1].Values[0] != 3 {
		t.Fatalf("two frames = %+v", pkts)
	}
}

func TestModbusRTUDecoder(t *testing.T) {
	resp := EncodeModbusResponse(1, 3, []uint16{0x1234, 0xFFFE})
	d, err := NewBinaryDecoder(BinaryConfig{Protocol: ProtocolModbusRTU, Modbus: ModbusConfig{Slave: 1, Function: 3}})
	if err != nil {
		t.Fatal(err)
	}
	pkts, discarded := d.Feed(resp[:3])
	if len(pkts) != 0 || discarded {
		t.Fatalf("partial response pkts=%v discarded=%v", pkts, discarded)
	}
	pkts, discarded = d.Feed(resp[3:])
	if len(pkts) != 1 || discarded {
		t.Fatalf("response pkts=%v discarded=%v", pkts, discarded)
	}
	if pkts[0].Values[0] != 0x1234 || pkts[0].Values[1] != 0xFFFE {
		t.Fatalf("u16 values = %v", pkts[0].Values)
	}

	// Signed 16-bit with scale/offset.
	di, _ := NewBinaryDecoder(BinaryConfig{Protocol: ProtocolModbusRTU, Modbus: ModbusConfig{
		Slave: 1, Function: 3, DataType: "i16", Scale: 0.5, Offset: 1,
	}})
	pkts, _ = di.Feed(EncodeModbusResponse(1, 3, []uint16{0xFFFE, 0x0002}))
	want := []float64{-2*0.5 + 1, 2*0.5 + 1}
	if len(pkts) != 1 || pkts[0].Values[0] != want[0] || pkts[0].Values[1] != want[1] {
		t.Fatalf("i16 scaled = %v, want %v", pkts[0].Values, want)
	}

	// f32 over two registers, big-endian.
	df, _ := NewBinaryDecoder(BinaryConfig{Protocol: ProtocolModbusRTU, Modbus: ModbusConfig{Slave: 1, Function: 4, DataType: "f32"}})
	bits := math.Float32bits(1.5)
	pkts, _ = df.Feed(EncodeModbusResponse(1, 4, []uint16{uint16(bits >> 16), uint16(bits)}))
	if len(pkts) != 1 || pkts[0].Values[0] != 1.5 {
		t.Fatalf("f32 = %+v", pkts)
	}

	// Bad CRC is discarded and the decoder recovers on the next valid frame.
	bad := append([]byte(nil), resp...)
	bad[len(bad)-1] ^= 0xFF
	pkts, discarded = d.Feed(bad)
	if len(pkts) != 0 || !discarded {
		t.Fatalf("bad CRC pkts=%v discarded=%v", pkts, discarded)
	}
	pkts, discarded = d.Feed(resp)
	if len(pkts) != 1 || discarded {
		t.Fatalf("recovery pkts=%v discarded=%v", pkts, discarded)
	}

	// Wrong slave id is ignored.
	pkts, discarded = d.Feed(EncodeModbusResponse(2, 3, []uint16{1}))
	if len(pkts) != 0 || !discarded {
		t.Fatalf("wrong slave pkts=%v discarded=%v", pkts, discarded)
	}

	// A misaligned noise byte with the high bit set must not swallow the next
	// real response: the exception branch CRC-fails and resynchronises.
	noise := []byte{0x00, 0x80}
	pkts, discarded = d.Feed(append(noise, resp...))
	if len(pkts) != 1 || pkts[0].Values[0] != 0x1234 {
		t.Fatalf("resync after exception-like noise pkts=%v discarded=%v", pkts, discarded)
	}

	// count is a number of VALUES, so 32-bit types need count*2 registers.
	d32, err := NewBinaryDecoder(BinaryConfig{Protocol: ProtocolModbusRTU, Modbus: ModbusConfig{
		Slave: 1, Function: 3, DataType: "f32", Count: 2,
	}})
	if err != nil {
		t.Fatal(err)
	}
	short := EncodeModbusResponse(1, 3, []uint16{0x3FC0, 0x0000}) // only one f32 value
	if pkts, discarded := d32.Feed(short); len(pkts) != 0 || !discarded {
		t.Fatalf("short 32-bit response pkts=%v discarded=%v, want rejected", pkts, discarded)
	}
	full := EncodeModbusResponse(1, 3, []uint16{0x3FC0, 0x0000, 0x4000, 0x0000}) // 1.5 and 2.0
	pkts, discarded = d32.Feed(full)
	if len(pkts) != 1 || discarded || len(pkts[0].Values) != 2 || pkts[0].Values[0] != 1.5 || pkts[0].Values[1] != 2 {
		t.Fatalf("32-bit count response pkts=%v discarded=%v", pkts, discarded)
	}
}

func TestBinaryTemplateDecoder(t *testing.T) {
	// Frame: AA 55 | len=9 | u16 LE | f32 BE | CRC16-Modbus trailing.
	// len covers bytes after the header: len byte + 2 + 4 + 2 CRC = 9.
	tmpl := BinaryTemplate{
		Name:     "sensor",
		Header:   "AA 55",
		Length:   &BinaryLength{Offset: 2, Size: 1},
		Checksum: &BinaryChecksum{Kind: "CRC16-Modbus"},
		Channels: []BinaryField{
			{Name: "u16le", ByteOffset: 3, Type: "u16", Endian: "little"},
			{Name: "f32be", ByteOffset: 5, Type: "f32", Endian: "big", Scale: 2, Offset: 1},
		},
	}
	d, err := NewBinaryDecoder(BinaryConfig{Protocol: ProtocolTemplate, Template: tmpl})
	if err != nil {
		t.Fatal(err)
	}
	frame := []byte{0xAA, 0x55, 9, 0x34, 0x12}
	bits := math.Float32bits(1.5)
	frame = append(frame, byte(bits>>24), byte(bits>>16), byte(bits>>8), byte(bits))
	crc := commands.CRC16Modbus(frame)
	frame = append(frame, byte(crc), byte(crc>>8))

	pkts, discarded := d.Feed(frame[:4])
	if len(pkts) != 0 || discarded {
		t.Fatalf("partial template pkts=%v discarded=%v", pkts, discarded)
	}
	pkts, discarded = d.Feed(frame[4:])
	if len(pkts) != 1 || discarded {
		t.Fatalf("template pkts=%v discarded=%v", pkts, discarded)
	}
	if pkts[0].Values[0] != 0x1234 {
		t.Fatalf("u16 = %v, want 0x1234", pkts[0].Values[0])
	}
	if math.Abs(pkts[0].Values[1]-(1.5*2+1)) > 1e-6 {
		t.Fatalf("f32 scaled = %v, want 4", pkts[0].Values[1])
	}
	if pkts[0].Names[0] != "u16le" || pkts[0].Names[1] != "f32be" {
		t.Fatalf("names = %v", pkts[0].Names)
	}

	// Corrupt checksum is rejected.
	bad := append([]byte(nil), frame...)
	bad[len(bad)-1] ^= 0x55
	if pkts, discarded := d.Feed(bad); len(pkts) != 0 || !discarded {
		t.Fatalf("bad checksum pkts=%v discarded=%v", pkts, discarded)
	}
	// Fixed-size template with XOR checksum and header resync.
	fixed := BinaryTemplate{
		Header:    "7E",
		FrameSize: 5,
		Checksum:  &BinaryChecksum{Kind: "XOR"},
		Channels:  []BinaryField{{Name: "v", ByteOffset: 1, Type: "i8"}},
	}
	fd, err := NewBinaryDecoder(BinaryConfig{Protocol: ProtocolTemplate, Template: fixed})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte{0x7E, 0xFE, 0x00, 0x00}
	x := byte(0)
	for _, b := range body {
		x ^= b
	}
	stream := append([]byte{0x00, 0x11}, append(body, x)...)
	pkts, _ = fd.Feed(stream)
	if len(pkts) != 1 || pkts[0].Values[0] != -2 {
		t.Fatalf("fixed template = %+v", pkts)
	}
}

func TestBinaryDecoderValidation(t *testing.T) {
	if _, err := NewBinaryDecoder(BinaryConfig{Protocol: "bogus"}); err == nil {
		t.Fatal("unknown protocol accepted")
	}
	if _, err := NewBinaryDecoder(BinaryConfig{Protocol: ProtocolModbusRTU, Modbus: ModbusConfig{Function: 6}}); err == nil {
		t.Fatal("modbus function 6 accepted")
	}
	if _, err := NewBinaryDecoder(BinaryConfig{Protocol: ProtocolTemplate, Template: BinaryTemplate{}}); err == nil {
		t.Fatal("empty template accepted")
	}
	if _, err := NewBinaryDecoder(BinaryConfig{Protocol: ProtocolTemplate, Template: BinaryTemplate{FrameSize: 4}}); err == nil {
		t.Fatal("template without channels accepted")
	}
	if _, err := NewBinaryDecoder(BinaryConfig{Protocol: ProtocolTemplate, Template: BinaryTemplate{
		FrameSize: 4, Channels: []BinaryField{{Name: "x", Type: "u8", Endian: "middle"}},
	}}); err == nil {
		t.Fatal("bad endian accepted")
	}
	if _, err := NewBinaryDecoder(BinaryConfig{Protocol: ProtocolTemplate, Template: BinaryTemplate{
		FrameSize: 1, Channels: []BinaryField{{Name: "x", Type: "u16"}},
	}}); err == nil {
		t.Fatal("channel past frame_size accepted")
	}
	// JustFloat keeps an incomplete stream buffered without dropping bytes.
	d, _ := NewBinaryDecoder(BinaryConfig{Protocol: ProtocolJustFloat})
	_, discarded := d.Feed([]byte{1, 2, 3, 4, 5})
	if discarded || d.Buffered() != 5 {
		t.Fatalf("buffered=%d discarded=%v, want 5/false", d.Buffered(), discarded)
	}
	d.Reset()
	// A frame with a non-multiple-of-4 payload trims to the last whole floats.
	frame := append([]byte{0x99}, AppendJustFloatFrame(nil, []float32{7})...)
	pkts, discarded := d.Feed(frame)
	if len(pkts) != 1 || pkts[0].Values[0] != 7 || !discarded {
		t.Fatalf("misaligned frame pkts=%v discarded=%v", pkts, discarded)
	}
	if !bytes.Equal(AppendJustFloatFrame(nil, nil), justFloatTail) {
		t.Fatal("empty JustFloat frame is not the tail alone")
	}
}
