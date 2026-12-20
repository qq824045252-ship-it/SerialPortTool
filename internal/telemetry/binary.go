package telemetry

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Binary protocol identifiers stored in the config JSON (docs/DATA_FORMAT.md).
const (
	ProtocolJustFloat = "justfloat"
	ProtocolModbusRTU = "modbus-rtu"
	ProtocolTemplate  = "template"
)

// justFloatTail is the VOFA+ JustFloat frame tail: little-endian bytes of
// 0x7F800000 (+Inf).
var justFloatTail = []byte{0x00, 0x00, 0x80, 0x7F}

// JustFloatConfig configures the VOFA+ JustFloat decoder.
type JustFloatConfig struct {
	Names       []string `json:"names,omitempty"`
	MaxChannels int      `json:"max_channels,omitempty"`
}

// ModbusConfig configures Modbus RTU response register extraction (function
// 03 read holding registers / 04 read input registers).
type ModbusConfig struct {
	Slave    byte     `json:"slave,omitempty"`     // 0 accepts any slave id
	Function byte     `json:"function,omitempty"`  // 0 defaults to 3; only 3 and 4 are decoded
	Start    uint16   `json:"start,omitempty"`     // informational start register
	Count    int      `json:"count,omitempty"`     // 0 uses the response byte count
	DataType string   `json:"data_type,omitempty"` // u16 (default), i16, u32, i32, f32
	Scale    float64  `json:"scale,omitempty"`     // default 1
	Offset   float64  `json:"offset,omitempty"`
	Names    []string `json:"names,omitempty"`
}

// BinaryField describes one channel inside a declarative binary frame.
// ByteOffset is measured from the start of the frame (including its header).
type BinaryField struct {
	Name       string  `json:"name"`
	ByteOffset int     `json:"byte_offset"`
	Type       string  `json:"type"`             // u8, i8, u16, i16, u32, i32, f32
	Endian     string  `json:"endian,omitempty"` // little (default) or big
	Scale      float64 `json:"scale,omitempty"`  // default 1
	Offset     float64 `json:"offset,omitempty"`
}

// BinaryLength locates an optional length field inside a template frame.
type BinaryLength struct {
	Offset         int    `json:"offset"`           // byte offset of the length field from frame start
	Size           int    `json:"size"`             // 1 or 2 bytes
	Endian         string `json:"endian,omitempty"` // little (default) or big
	IncludesHeader bool   `json:"includes_header,omitempty"`
}

// BinaryChecksum describes a trailing checksum in a template frame.
type BinaryChecksum struct {
	Kind  string `json:"kind"`            // CRC16-Modbus, CRC8, XOR, Sum8
	Start int    `json:"start,omitempty"` // first byte covered (default 0)
}

// BinaryTemplate describes a declarative fixed or length-prefixed binary frame.
type BinaryTemplate struct {
	Name      string          `json:"name,omitempty"`
	Header    string          `json:"header,omitempty"` // hex, e.g. "AA 55"
	FrameSize int             `json:"frame_size,omitempty"`
	Length    *BinaryLength   `json:"length,omitempty"`
	Checksum  *BinaryChecksum `json:"checksum,omitempty"`
	Channels  []BinaryField   `json:"channels"`
}

// BinaryConfig selects one binary protocol and its parameters.
type BinaryConfig struct {
	Protocol  string          `json:"protocol"`
	JustFloat JustFloatConfig `json:"justfloat,omitempty"`
	Modbus    ModbusConfig    `json:"modbus,omitempty"`
	Template  BinaryTemplate  `json:"template,omitempty"`
}

// BinaryDecoder turns a raw serial byte stream into telemetry packets. It is
// not safe for concurrent use.
type BinaryDecoder struct {
	protocol string
	buf      []byte
	just     JustFloatConfig
	modbus   ModbusConfig
	tmpl     parsedTemplate
}

type parsedTemplate struct {
	name      string
	header    []byte
	frameSize int
	length    *BinaryLength
	checksum  *BinaryChecksum
	fields    []parsedField
	fieldEnd  int
}

type parsedField struct {
	field  BinaryField
	typ    string
	big    bool
	size   int
	scale  float64
	offset float64
}

// NewBinaryDecoder validates cfg and returns a decoder for it.
func NewBinaryDecoder(cfg BinaryConfig) (*BinaryDecoder, error) {
	d := &BinaryDecoder{protocol: strings.ToLower(strings.TrimSpace(cfg.Protocol))}
	switch d.protocol {
	case ProtocolJustFloat:
		d.just = cfg.JustFloat
		if d.just.MaxChannels <= 0 {
			d.just.MaxChannels = 20
		}
	case ProtocolModbusRTU:
		d.modbus = cfg.Modbus
		if d.modbus.Function == 0 {
			d.modbus.Function = 3
		}
		if d.modbus.Function != 3 && d.modbus.Function != 4 {
			return nil, fmt.Errorf("telemetry: modbus function %d is not a register read response", d.modbus.Function)
		}
		switch d.modbus.DataType {
		case "", "u16", "i16", "u32", "i32", "f32":
		default:
			return nil, fmt.Errorf("telemetry: unknown modbus data type %q", d.modbus.DataType)
		}
		if d.modbus.Count < 0 {
			return nil, errors.New("telemetry: modbus count must not be negative")
		}
	case ProtocolTemplate:
		tmpl, err := parseTemplate(cfg.Template)
		if err != nil {
			return nil, err
		}
		d.tmpl = tmpl
	default:
		return nil, fmt.Errorf("telemetry: unknown binary protocol %q", cfg.Protocol)
	}
	return d, nil
}

func parseTemplate(t BinaryTemplate) (parsedTemplate, error) {
	var p parsedTemplate
	p.name = t.Name
	p.frameSize = t.FrameSize
	if t.Header != "" {
		h, err := parseHexBytes(t.Header)
		if err != nil {
			return p, fmt.Errorf("telemetry: template header: %w", err)
		}
		p.header = h
	}
	if t.FrameSize < 0 {
		return p, errors.New("telemetry: template frame_size must not be negative")
	}
	if t.FrameSize == 0 && t.Length == nil {
		return p, errors.New("telemetry: template needs frame_size or length")
	}
	if t.Length != nil {
		l := *t.Length
		if l.Offset < 0 || (l.Size != 1 && l.Size != 2) {
			return p, errors.New("telemetry: template length must be 1 or 2 bytes at a non-negative offset")
		}
		switch strings.ToLower(l.Endian) {
		case "", "little", "big":
		default:
			return p, fmt.Errorf("telemetry: template length endian %q", l.Endian)
		}
		p.length = &l
	}
	if t.Checksum != nil && t.Checksum.Kind != "" && t.Checksum.Kind != "None" {
		c := *t.Checksum
		switch c.Kind {
		case "CRC16-Modbus", "CRC8", "XOR", "Sum8":
		default:
			return p, fmt.Errorf("telemetry: template checksum kind %q", c.Kind)
		}
		if c.Start < 0 {
			return p, errors.New("telemetry: template checksum start must not be negative")
		}
		p.checksum = &c
	}
	if len(t.Channels) == 0 {
		return p, errors.New("telemetry: template has no channels")
	}
	for i, f := range t.Channels {
		if f.ByteOffset < 0 {
			return p, fmt.Errorf("telemetry: template channel %d has negative byte_offset", i+1)
		}
		typ := strings.ToLower(f.Type)
		var size int
		switch typ {
		case "u8", "i8":
			size = 1
		case "u16", "i16":
			size = 2
		case "u32", "i32", "f32":
			size = 4
		default:
			return p, fmt.Errorf("telemetry: template channel %q has unknown type %q", f.Name, f.Type)
		}
		big := false
		switch strings.ToLower(f.Endian) {
		case "", "little":
		case "big":
			big = true
		default:
			return p, fmt.Errorf("telemetry: template channel %q has unknown endian %q", f.Name, f.Endian)
		}
		scale := f.Scale
		if scale == 0 {
			scale = 1
		}
		p.fields = append(p.fields, parsedField{field: f, typ: typ, big: big, size: size, scale: scale, offset: f.Offset})
		if end := f.ByteOffset + size; end > p.fieldEnd {
			p.fieldEnd = end
		}
	}
	if t.FrameSize > 0 && p.fieldEnd > t.FrameSize {
		return p, fmt.Errorf("telemetry: template channel ends at byte %d, past frame_size %d", p.fieldEnd, t.FrameSize)
	}
	return p, nil
}

func parseHexBytes(s string) ([]byte, error) {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case ' ', '\t', ':', '-', '_':
			continue
		default:
			b.WriteRune(r)
		}
	}
	if strings.HasPrefix(strings.ToLower(b.String()), "0x") {
		cleaned := b.String()[2:]
		b.Reset()
		b.WriteString(cleaned)
	}
	if b.Len() == 0 || b.Len()%2 != 0 {
		return nil, fmt.Errorf("invalid hex bytes %q", s)
	}
	out, err := hex.DecodeString(b.String())
	if err != nil {
		return nil, fmt.Errorf("invalid hex bytes %q: %w", s, err)
	}
	return out, nil
}

// Protocol returns the decoder's protocol identifier.
func (d *BinaryDecoder) Protocol() string { return d.protocol }

// Buffered reports how many bytes are waiting for a complete frame.
func (d *BinaryDecoder) Buffered() int { return len(d.buf) }

// Reset drops any buffered partial frame.
func (d *BinaryDecoder) Reset() { d.buf = d.buf[:0] }

// Feed appends data and returns every packet completed by it. discarded
// reports malformed bytes or frames that were skipped.
func (d *BinaryDecoder) Feed(data []byte) ([]Packet, bool) {
	d.buf = append(d.buf, data...)
	switch d.protocol {
	case ProtocolJustFloat:
		return d.feedJustFloat()
	case ProtocolModbusRTU:
		return d.feedModbus()
	case ProtocolTemplate:
		return d.feedTemplate()
	default:
		return nil, false
	}
}

func (d *BinaryDecoder) names(i int, configured []string) string {
	if i < len(configured) && configured[i] != "" {
		return configured[i]
	}
	return defaultChannelName(i)
}

func (d *BinaryDecoder) feedJustFloat() ([]Packet, bool) {
	var packets []Packet
	discarded := false
	for {
		idx := bytes.Index(d.buf, justFloatTail)
		if idx < 0 {
			// No tail yet: keep every byte. A JustFloat frame can be split
			// anywhere, and dropping payload bytes while waiting for the tail
			// would corrupt the frame. Only an unbounded garbage stream is
			// trimmed (keeping the newest bytes).
			const maxJustFloatBuffer = 1 << 20
			if len(d.buf) > maxJustFloatBuffer {
				d.buf = append(d.buf[:0], d.buf[len(d.buf)-maxJustFloatBuffer:]...)
				discarded = true
			}
			break
		}
		payload := d.buf[:idx]
		d.buf = append(d.buf[:0], d.buf[idx+len(justFloatTail):]...)
		if len(payload)%4 != 0 {
			discarded = true
			payload = payload[len(payload)%4:]
		}
		n := len(payload) / 4
		if n > d.just.MaxChannels {
			n = d.just.MaxChannels
		}
		if n == 0 {
			continue
		}
		values := make([]float64, n)
		names := make([]string, n)
		for i := 0; i < n; i++ {
			bits := binary.LittleEndian.Uint32(payload[i*4:])
			values[i] = float64(math.Float32frombits(bits))
			names[i] = d.names(i, d.just.Names)
		}
		packets = append(packets, Packet{Values: values, Names: names})
	}
	return packets, discarded
}

// AppendJustFloatFrame appends values as little-endian float32 followed by
// the JustFloat tail. It is exported so the virtual binary device and tests
// share one encoder.
func AppendJustFloatFrame(dst []byte, values []float32) []byte {
	var scratch [4]byte
	for _, v := range values {
		binary.LittleEndian.PutUint32(scratch[:], math.Float32bits(v))
		dst = append(dst, scratch[:]...)
	}
	return append(dst, justFloatTail...)
}

func modbusCRC(data []byte) uint16 {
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

// EncodeModbusResponse builds a function 03/04 response with a valid trailing
// CRC-16/Modbus. It is exported for tests and simulators.
func EncodeModbusResponse(slave, function byte, registers []uint16) []byte {
	out := make([]byte, 0, 3+len(registers)*2+2)
	out = append(out, slave, function, byte(len(registers)*2))
	for _, r := range registers {
		out = append(out, byte(r>>8), byte(r))
	}
	crc := modbusCRC(out)
	return append(out, byte(crc), byte(crc>>8))
}

func (d *BinaryDecoder) feedModbus() ([]Packet, bool) {
	var packets []Packet
	discarded := false
	for len(d.buf) > 0 {
		if len(d.buf) < 3 {
			break
		}
		slave, function := d.buf[0], d.buf[1]
		if function&0x80 != 0 {
			// Exception response: slave, func|0x80, code, crc16. A CRC mismatch
			// means this is not a real exception frame (or the stream is
			// misaligned), so step one byte and resynchronise instead of
			// swallowing five bytes of the next response.
			if len(d.buf) < 5 {
				break
			}
			frame := d.buf[:5]
			if modbusCRC(frame[:3]) != binary.LittleEndian.Uint16(frame[3:]) {
				d.buf = append(d.buf[:0], d.buf[1:]...)
				discarded = true
				continue
			}
			d.buf = append(d.buf[:0], d.buf[5:]...)
			discarded = true
			continue
		}
		if function != 3 && function != 4 {
			// Not a register-read response; resynchronise one byte at a time.
			d.buf = append(d.buf[:0], d.buf[1:]...)
			discarded = true
			continue
		}
		byteCount := int(d.buf[2])
		if byteCount == 0 || byteCount%2 != 0 || byteCount > 250 {
			d.buf = append(d.buf[:0], d.buf[1:]...)
			discarded = true
			continue
		}
		frameLen := 3 + byteCount + 2
		if len(d.buf) < frameLen {
			break
		}
		frame := d.buf[:frameLen]
		wantCRC := binary.LittleEndian.Uint16(frame[frameLen-2:])
		if modbusCRC(frame[:frameLen-2]) != wantCRC {
			// The framing is still self-consistent (function + byte count), so
			// drop the whole bad frame rather than leaving its tail to poison
			// the next response.
			d.buf = append(d.buf[:0], d.buf[frameLen:]...)
			discarded = true
			continue
		}
		d.buf = append(d.buf[:0], d.buf[frameLen:]...)
		if d.modbus.Slave != 0 && slave != d.modbus.Slave {
			discarded = true
			continue
		}
		if function != d.modbus.Function {
			discarded = true
			continue
		}
		regs := make([]uint16, byteCount/2)
		for i := range regs {
			regs[i] = binary.BigEndian.Uint16(frame[3+i*2:])
		}
		if d.modbus.Count > 0 && len(regs) < d.modbus.Count*modbusWidth(d.modbus.DataType) {
			discarded = true
			continue
		}
		pkt, ok := decodeModbusRegisters(regs, d.modbus)
		if !ok {
			discarded = true
			continue
		}
		packets = append(packets, pkt)
	}
	return packets, discarded
}

func modbusWidth(typ string) int {
	switch typ {
	case "u32", "i32", "f32":
		return 2
	default:
		return 1
	}
}

func decodeModbusRegisters(regs []uint16, cfg ModbusConfig) (Packet, bool) {
	scale := cfg.Scale
	if scale == 0 {
		scale = 1
	}
	typ := cfg.DataType
	if typ == "" {
		typ = "u16"
	}
	width := modbusWidth(typ)
	count := len(regs) / width
	if cfg.Count > 0 && cfg.Count < count {
		count = cfg.Count
	}
	if count == 0 {
		return Packet{}, false
	}
	values := make([]float64, count)
	names := make([]string, count)
	for i := 0; i < count; i++ {
		var v float64
		switch typ {
		case "u16":
			v = float64(regs[i])
		case "i16":
			v = float64(int16(regs[i]))
		case "u32":
			v = float64(uint32(regs[i*2])<<16 | uint32(regs[i*2+1]))
		case "i32":
			v = float64(int32(uint32(regs[i*2])<<16 | uint32(regs[i*2+1])))
		case "f32":
			bits := uint32(regs[i*2])<<16 | uint32(regs[i*2+1])
			v = float64(math.Float32frombits(bits))
		}
		values[i] = v*scale + cfg.Offset
		if i < len(cfg.Names) && cfg.Names[i] != "" {
			names[i] = cfg.Names[i]
		} else {
			names[i] = defaultChannelName(i)
		}
	}
	return Packet{Values: values, Names: names}, true
}

func (d *BinaryDecoder) feedTemplate() ([]Packet, bool) {
	var packets []Packet
	discarded := false
	p := &d.tmpl
	for len(d.buf) > 0 {
		if len(p.header) > 0 {
			idx := bytes.Index(d.buf, p.header)
			if idx < 0 {
				keep := len(p.header) - 1
				if len(d.buf) > keep {
					d.buf = append(d.buf[:0], d.buf[len(d.buf)-keep:]...)
					discarded = true
				}
				break
			}
			if idx > 0 {
				d.buf = append(d.buf[:0], d.buf[idx:]...)
				discarded = true
			}
		}
		total := p.frameSize
		if p.length != nil {
			need := p.length.Offset + p.length.Size
			if len(d.buf) < need {
				break
			}
			var length int
			switch p.length.Size {
			case 1:
				length = int(d.buf[p.length.Offset])
			case 2:
				if strings.ToLower(p.length.Endian) == "big" {
					length = int(binary.BigEndian.Uint16(d.buf[p.length.Offset:]))
				} else {
					length = int(binary.LittleEndian.Uint16(d.buf[p.length.Offset:]))
				}
			}
			if p.length.IncludesHeader {
				total = length
			} else {
				total = len(p.header) + length
			}
			if total < need || total > 1<<20 {
				// Invalid length: resynchronise past one byte.
				d.buf = append(d.buf[:0], d.buf[1:]...)
				discarded = true
				continue
			}
		}
		if total <= 0 {
			break
		}
		if len(d.buf) < total {
			break
		}
		frame := d.buf[:total]
		if len(p.header) > 0 && !bytes.HasPrefix(frame, p.header) {
			d.buf = append(d.buf[:0], d.buf[1:]...)
			discarded = true
			continue
		}
		if p.checksum != nil {
			n := 1
			if p.checksum.Kind == "CRC16-Modbus" {
				n = 2
			}
			if total < n || p.checksum.Start > total-n {
				d.buf = append(d.buf[:0], d.buf[1:]...)
				discarded = true
				continue
			}
			data := frame[p.checksum.Start : total-n]
			stored := frame[total-n:]
			if !checksumMatches(p.checksum.Kind, data, stored) {
				d.buf = append(d.buf[:0], d.buf[1:]...)
				discarded = true
				continue
			}
		}
		values := make([]float64, len(p.fields))
		names := make([]string, len(p.fields))
		for i, f := range p.fields {
			names[i] = f.field.Name
			if names[i] == "" {
				names[i] = defaultChannelName(i)
			}
			v, ok := decodeField(f, frame)
			if !ok {
				v = math.NaN()
				discarded = true
			}
			values[i] = v
		}
		d.buf = append(d.buf[:0], d.buf[total:]...)
		packets = append(packets, Packet{Values: values, Names: names})
	}
	return packets, discarded
}

func decodeField(f parsedField, frame []byte) (float64, bool) {
	if f.field.ByteOffset < 0 || f.field.ByteOffset+f.size > len(frame) {
		return math.NaN(), false
	}
	b := frame[f.field.ByteOffset:]
	var raw uint64
	var order binary.ByteOrder = binary.LittleEndian
	if f.big {
		order = binary.BigEndian
	}
	switch f.size {
	case 1:
		raw = uint64(b[0])
	case 2:
		raw = uint64(order.Uint16(b))
	case 4:
		raw = uint64(order.Uint32(b))
	}
	var v float64
	switch f.typ {
	case "u8", "u16", "u32":
		v = float64(raw)
	case "i8":
		v = float64(int8(raw))
	case "i16":
		v = float64(int16(raw))
	case "i32":
		v = float64(int32(raw))
	case "f32":
		v = float64(math.Float32frombits(uint32(raw)))
	}
	return v*f.scale + f.offset, true
}

func checksumMatches(kind string, data, stored []byte) bool {
	switch kind {
	case "CRC16-Modbus":
		crc := modbusCRC(data)
		return len(stored) == 2 && stored[0] == byte(crc) && stored[1] == byte(crc>>8)
	case "CRC8":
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
		return len(stored) == 1 && stored[0] == crc
	case "XOR":
		var x byte
		for _, b := range data {
			x ^= b
		}
		return len(stored) == 1 && stored[0] == x
	case "Sum8":
		var sum byte
		for _, b := range data {
			sum += b
		}
		return len(stored) == 1 && stored[0] == sum
	}
	return false
}

// TemplateChannelCount returns how many channels a template declares, used by
// tests and config validation without constructing a decoder.
func (t BinaryTemplate) ChannelCount() int { return len(t.Channels) }

// String names a template for status lines.
func (t BinaryTemplate) String() string {
	name := t.Name
	if name == "" {
		name = "template"
	}
	return name + " (" + strconv.Itoa(len(t.Channels)) + " ch)"
}
