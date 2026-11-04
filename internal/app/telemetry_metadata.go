package app

import (
	"errors"
	"math"
)

// TelemetryMetadataConfig maps exact channel names (including CH1, CH2 for
// positional formats) to metadata. TimestampSecondsPerUnit defines the device
// timestamp's unit; it does not imply an epoch or synchronization with the host.
// SequenceBits limits exact integer sequences to 1..53 bits (the decoder uses float64).
type TelemetryMetadataConfig struct {
	SequenceField           string  `json:"sequence_field,omitempty"`
	SequenceBits            uint    `json:"sequence_bits,omitempty"`
	TimestampField          string  `json:"timestamp_field,omitempty"`
	TimestampSecondsPerUnit float64 `json:"timestamp_seconds_per_unit,omitempty"`
}

type TelemetryMetadata struct {
	Sequence         uint64
	HasSequence      bool
	TimestampSeconds float64
	HasTimestamp     bool
	// Invalid indicates a configured field was missing, ambiguous, or invalid.
	Invalid bool
}

// ConfigureMetadata enables a mapping, or disables it when config is nil.
// Configuration is copied; invalid configurations leave the existing mapping intact.
func (td *TelemetryDecoder) ConfigureMetadata(config *TelemetryMetadataConfig) error {
	if config == nil {
		td.metadata = nil
		return nil
	}
	c := *config
	if c.SequenceField == "" && c.TimestampField == "" {
		return errors.New("metadata mapping is empty")
	}
	if c.SequenceField != "" && (c.SequenceBits < 1 || c.SequenceBits > 53) {
		return errors.New("sequence bits must be between 1 and 53")
	}
	if c.SequenceField != "" && c.SequenceField == c.TimestampField {
		return errors.New("metadata fields must be distinct")
	}
	if c.TimestampField != "" && (c.TimestampSecondsPerUnit <= 0 || math.IsNaN(c.TimestampSecondsPerUnit) || math.IsInf(c.TimestampSecondsPerUnit, 0)) {
		return errors.New("timestamp unit must be positive and finite")
	}
	td.metadata = &c
	return nil
}

func extractTelemetryMetadata(pkt TelemetryPacket, c TelemetryMetadataConfig) TelemetryPacket {
	counts := map[string]int{}
	for _, name := range pkt.Names {
		counts[name]++
	}
	names := make([]string, 0, len(pkt.Names))
	values := make([]float64, 0, len(pkt.Values))
	for i, name := range pkt.Names {
		value := pkt.Values[i]
		if name == c.SequenceField && c.SequenceField != "" {
			if counts[name] == 1 && !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value < math.Exp2(float64(c.SequenceBits)) && math.Trunc(value) == value {
				pkt.Metadata.Sequence = uint64(value)
				pkt.Metadata.HasSequence = true
			} else {
				pkt.Metadata.Invalid = true
			}
		} else if name == c.TimestampField && c.TimestampField != "" {
			seconds := value * c.TimestampSecondsPerUnit
			if counts[name] == 1 && !math.IsNaN(seconds) && !math.IsInf(seconds, 0) {
				pkt.Metadata.TimestampSeconds = seconds
				pkt.Metadata.HasTimestamp = true
			} else {
				pkt.Metadata.Invalid = true
			}
		} else {
			names = append(names, name)
			values = append(values, value)
		}
	}
	if c.SequenceField != "" && counts[c.SequenceField] != 1 || c.TimestampField != "" && counts[c.TimestampField] != 1 {
		pkt.Metadata.Invalid = true
	}
	pkt.Names, pkt.Values = names, values
	return pkt
}

// SequenceEvent describes an observation; lost-frame origin is always unknown.
type SequenceEvent struct {
	First, Duplicate, OutOfOrder, Wrap, Reset, Discontinuity bool
	Missing                                                  uint64
}

// SequenceTracker requires the caller to explicitly identify resets and wraps
// according to the actual protocol. Backward values otherwise mean out-of-order;
// out-of-order and duplicate observations do not advance the baseline.
type SequenceTracker struct {
	bits        uint
	last        uint64
	initialized bool
}

func NewSequenceTracker(bits uint) (*SequenceTracker, error) {
	if bits < 1 || bits > 53 {
		return nil, errors.New("sequence bits must be between 1 and 53")
	}
	return &SequenceTracker{bits: bits}, nil
}

// Observe consumes a trusted sequence. reset and wrap are mutually exclusive
// protocol indications; wrap is accepted only when the value decreased.
func (s *SequenceTracker) Observe(value uint64, reset, wrap bool) (SequenceEvent, error) {
	if value >= uint64(1)<<s.bits || reset && wrap {
		return SequenceEvent{}, errors.New("invalid sequence or flags")
	}
	if !s.initialized {
		if wrap {
			return SequenceEvent{}, errors.New("wrap needs a previous sequence")
		}
		s.initialized = true
		s.last = value
		return SequenceEvent{First: true, Reset: reset, Discontinuity: reset}, nil
	}
	if reset {
		s.last = value
		return SequenceEvent{Reset: true, Discontinuity: true}, nil
	}
	if wrap {
		if value >= s.last {
			return SequenceEvent{}, errors.New("wrap requires a decreasing sequence")
		}
		missing := (uint64(1) << s.bits) - s.last - 1 + value
		s.last = value
		return SequenceEvent{Wrap: true, Missing: missing, Discontinuity: missing > 0}, nil
	}
	if value == s.last {
		return SequenceEvent{Duplicate: true, Discontinuity: true}, nil
	}
	if value < s.last {
		return SequenceEvent{OutOfOrder: true, Discontinuity: true}, nil
	}
	missing := value - s.last - 1
	s.last = value
	return SequenceEvent{Missing: missing, Discontinuity: missing > 0}, nil
}

// Reset forgets the current baseline; it does not infer a device reset.
func (s *SequenceTracker) Reset() { s.initialized = false; s.last = 0 }
