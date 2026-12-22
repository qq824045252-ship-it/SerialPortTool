package app

import "time"

// lineMergeWindow bounds how far apart two complementary log lines may arrive
// and still describe the same measurement cycle.
const lineMergeWindow = 50 * time.Millisecond

// resetMergeState forgets any pending grouped line and the schema history used
// to detect alternating device log formats.
func (m *Model) resetMergeState() {
	m.mergeMode = false
	m.mergePending = TelemetryPacket{}
	m.mergePendingAt = time.Time{}
	m.mergePendingSet = false
	m.mergeLastNames = m.mergeLastNames[:0]
	m.mergeLastAt = time.Time{}
	m.mergeLastMergedAt = time.Time{}
}

// observePacketSchema looks for alternating line schemas with disjoint field
// names (e.g. "SetVoltage: ..." followed by "DAC8563 TX: ..."). Such a device
// prints one measurement cycle across several lines; from that point on the
// complementary lines are accumulated into one logical sample.
func (m *Model) observePacketSchema(pkt TelemetryPacket, at time.Time) {
	if len(pkt.Names) < 2 {
		return
	}
	if len(m.mergeLastNames) >= 2 && !namesIntersect(m.mergeLastNames, pkt.Names) &&
		!at.IsZero() && !m.mergeLastAt.IsZero() && at.Sub(m.mergeLastAt) <= lineMergeWindow {
		m.mergeMode = true
		m.arrival.reset()
		m.rxLast = time.Time{}
		m.mergeLastMergedAt = time.Time{}
	}
	m.mergeLastNames = append(m.mergeLastNames[:0], pkt.Names...)
	m.mergeLastAt = at
}

func namesIntersect(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

// accumulateMergedPacket groups complementary lines into one packet. A packet
// sharing any channel name with the pending group starts the next cycle.
func (m *Model) accumulateMergedPacket(pkt TelemetryPacket, at time.Time) {
	if !m.mergePendingSet {
		m.mergePending = pkt
		m.mergePendingAt = at
		m.mergePendingSet = true
		return
	}
	stale := !at.IsZero() && !m.mergePendingAt.IsZero() && at.Sub(m.mergePendingAt) > lineMergeWindow
	if stale || namesIntersect(m.mergePending.Names, pkt.Names) {
		m.flushMergedPending()
		m.mergePending = pkt
		m.mergePendingAt = at
		m.mergePendingSet = true
		return
	}
	m.mergePending.Names = append(m.mergePending.Names, pkt.Names...)
	m.mergePending.Values = append(m.mergePending.Values, pkt.Values...)
	if !at.IsZero() {
		m.mergePendingAt = at
	}
}

// flushMergedPending emits the accumulated logical sample and feeds its cadence
// to the arrival tracker, so spectrumStart sees the cycle rate rather than the
// spacing between lines of one cycle.
func (m *Model) flushMergedPending() {
	if !m.mergePendingSet {
		return
	}
	pkt := m.mergePending
	sampleAt := m.mergePendingAt
	m.mergePending = TelemetryPacket{}
	m.mergePendingAt = time.Time{}
	m.mergePendingSet = false
	if !m.mergeLastMergedAt.IsZero() && !sampleAt.IsZero() && sampleAt.After(m.mergeLastMergedAt) {
		m.arrival.observe(sampleAt.Sub(m.mergeLastMergedAt))
	}
	if !sampleAt.IsZero() {
		m.mergeLastMergedAt = sampleAt
		m.rxLast = sampleAt
	}
	m.emitTelemetryPacket(pkt, sampleAt)
}
