// Package commands encodes user-defined quick command presets and their
// optional checksums. It has no UI or serial dependency beyond the shared HEX
// parser contract.
package commands

import (
	"errors"
	"fmt"
	"strings"

	"github.com/qq824045252-ship-it/SerialPortTool/internal/serial"
)

// Checksum kinds appended to a preset payload.
const (
	ChecksumNone        = "None"
	ChecksumCRC16Modbus = "CRC16-Modbus"
	ChecksumCRC8        = "CRC8"
	ChecksumXOR         = "XOR"
	ChecksumSum8        = "Sum8"
)

// ChecksumOptions lists the selectable checksum kinds in UI order.
var ChecksumOptions = []string{ChecksumNone, ChecksumCRC16Modbus, ChecksumCRC8, ChecksumXOR, ChecksumSum8}

// NewlineOptions lists the selectable line endings.
var NewlineOptions = []string{"None", "CRLF", "LF", "CR"}

// FormatOptions lists the payload encodings.
var FormatOptions = []string{"ASCII", "HEX"}

// Preset is one quick command. JSON field names are part of the cross-version
// data contract documented in docs/DATA_FORMAT.md.
type Preset struct {
	Group    string `json:"group,omitempty"`
	Name     string `json:"name"`
	Payload  string `json:"payload"`
	Format   string `json:"format,omitempty"`   // ASCII (default) or HEX
	Newline  string `json:"newline,omitempty"`  // None (default), CRLF, LF, CR
	Checksum string `json:"checksum,omitempty"` // None (default), CRC16-Modbus, CRC8, XOR, Sum8
}

// Validate reports whether the preset can be encoded.
func (p Preset) Validate() error {
	if strings.TrimSpace(p.Name) == "" {
		return errors.New("命令预设名称不能为空")
	}
	switch p.Format {
	case "", "ASCII", "HEX":
	default:
		return fmt.Errorf("命令预设 %q 的格式无效：%q", p.Name, p.Format)
	}
	switch p.Newline {
	case "", "None", "CRLF", "LF", "CR":
	default:
		return fmt.Errorf("命令预设 %q 的换行符无效：%q", p.Name, p.Newline)
	}
	switch p.Checksum {
	case "", ChecksumNone, ChecksumCRC16Modbus, ChecksumCRC8, ChecksumXOR, ChecksumSum8:
	default:
		return fmt.Errorf("命令预设 %q 的校验方式无效：%q", p.Name, p.Checksum)
	}
	if _, err := p.PayloadBytes(); err != nil {
		return fmt.Errorf("命令预设 %q：%w", p.Name, err)
	}
	return nil
}

// PayloadBytes decodes the preset payload according to Format.
func (p Preset) PayloadBytes() ([]byte, error) {
	if p.Format == "HEX" {
		return serial.ParseHex(p.Payload)
	}
	return []byte(p.Payload), nil
}

// Encode returns the wire bytes: payload, checksum (if any), then newline.
// The checksum covers the payload bytes only.
func (p Preset) Encode() ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	payload, err := p.PayloadBytes()
	if err != nil {
		return nil, err
	}
	out := append([]byte(nil), payload...)
	if sum, err := ChecksumBytes(p.Checksum, payload); err != nil {
		return nil, err
	} else {
		out = append(out, sum...)
	}
	switch p.Newline {
	case "CRLF":
		out = append(out, '\r', '\n')
	case "LF":
		out = append(out, '\n')
	case "CR":
		out = append(out, '\r')
	}
	if len(out) == 0 {
		return nil, errors.New("命令预设内容为空")
	}
	return out, nil
}

// ChecksumBytes computes the selected checksum over data. Unknown kinds and
// empty kinds return nil, nil; the caller normally validates first.
func ChecksumBytes(kind string, data []byte) ([]byte, error) {
	switch kind {
	case "", ChecksumNone:
		return nil, nil
	case ChecksumCRC16Modbus:
		crc := CRC16Modbus(data)
		return []byte{byte(crc), byte(crc >> 8)}, nil
	case ChecksumCRC8:
		return []byte{CRC8(data)}, nil
	case ChecksumXOR:
		var x byte
		for _, b := range data {
			x ^= b
		}
		return []byte{x}, nil
	case ChecksumSum8:
		var sum byte
		for _, b := range data {
			sum += b
		}
		return []byte{sum}, nil
	default:
		return nil, fmt.Errorf("未知校验方式：%q", kind)
	}
}

// CRC16Modbus computes CRC-16/Modbus (poly 0xA001 reflected, init 0xFFFF).
func CRC16Modbus(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range data {
		crc ^= uint16(b)
		for i := 0; i < 8; i++ {
			if crc&1 != 0 {
				crc = (crc >> 1) ^ 0xA001
			} else {
				crc >>= 1
			}
		}
	}
	return crc
}

// CRC8 computes CRC-8/SMBUS (poly 0x07, init 0x00).
func CRC8(data []byte) byte {
	var crc byte
	for _, b := range data {
		crc ^= b
		for i := 0; i < 8; i++ {
			if crc&0x80 != 0 {
				crc = (crc << 1) ^ 0x07
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// ValidateAll validates every preset in a configuration list.
func ValidateAll(presets []Preset) error {
	seen := map[string]bool{}
	for i, p := range presets {
		if err := p.Validate(); err != nil {
			return fmt.Errorf("第 %d 条：%w", i+1, err)
		}
		if seen[p.Name] {
			return fmt.Errorf("命令预设名称重复：%q", p.Name)
		}
		seen[p.Name] = true
	}
	return nil
}
