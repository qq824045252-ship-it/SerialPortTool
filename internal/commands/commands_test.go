package commands

import (
	"bytes"
	"testing"
)

func TestChecksumVectors(t *testing.T) {
	// Standard check value for "123456789".
	if got := CRC16Modbus([]byte("123456789")); got != 0x4B37 {
		t.Fatalf("CRC16Modbus = %04X, want 4B37", got)
	}
	if got := CRC8([]byte("123456789")); got != 0xF4 {
		t.Fatalf("CRC8 = %02X, want F4", got)
	}
	if got, _ := ChecksumBytes(ChecksumXOR, []byte{1, 2, 3}); !bytes.Equal(got, []byte{0}) {
		t.Fatalf("XOR = %x, want 00", got)
	}
	if got, _ := ChecksumBytes(ChecksumSum8, []byte{1, 2, 3, 4}); !bytes.Equal(got, []byte{10}) {
		t.Fatalf("Sum8 = %x, want 0a", got)
	}
	crc, _ := ChecksumBytes(ChecksumCRC16Modbus, []byte("123456789"))
	if !bytes.Equal(crc, []byte{0x37, 0x4B}) {
		t.Fatalf("CRC16 bytes = %x, want 374b (low byte first)", crc)
	}
}

func TestEncodePreset(t *testing.T) {
	p := Preset{Name: "read", Payload: "01 03 00 00 00 02", Format: "HEX", Newline: "CRLF", Checksum: ChecksumCRC16Modbus}
	got, err := p.Encode()
	if err != nil {
		t.Fatal(err)
	}
	wantPayload := []byte{1, 3, 0, 0, 0, 2}
	crc := CRC16Modbus(wantPayload)
	want := append(append([]byte(nil), wantPayload...), byte(crc), byte(crc>>8), '\r', '\n')
	if !bytes.Equal(got, want) {
		t.Fatalf("Encode = %x, want %x", got, want)
	}

	ascii := Preset{Name: "at", Payload: "AT", Format: "ASCII", Newline: "LF", Checksum: ChecksumSum8}
	got, err = ascii.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte{'A', 'T', 'A' + 'T', '\n'}) {
		t.Fatalf("ASCII encode = %q", got)
	}
}

func TestPresetValidation(t *testing.T) {
	cases := []Preset{
		{Name: "", Payload: "AT"},
		{Name: "x", Payload: "0", Format: "HEX"},
		{Name: "x", Payload: "AT", Format: "BIN"},
		{Name: "x", Payload: "AT", Newline: "BAD"},
		{Name: "x", Payload: "AT", Checksum: "SHA"},
		{Name: "x", Payload: "", Format: "ASCII", Newline: "None"},
	}
	for _, p := range cases {
		if _, err := p.Encode(); err == nil {
			t.Errorf("Encode(%+v) succeeded", p)
		}
	}
	if err := ValidateAll([]Preset{{Name: "a", Payload: "AT"}, {Name: "a", Payload: "AT"}}); err == nil {
		t.Fatal("duplicate names accepted")
	}
}
