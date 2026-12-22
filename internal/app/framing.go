package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/framing"
	"github.com/qq824045252-ship-it/SerialPortTool/internal/uikit"
)

// FramingModeOptions are the UI labels shown for the three framing modes.
var FramingModeOptions = []string{"原始块 (RawChunk)", "静默超时 (IdleTimeout)", "定界符 (Delimiter)"}

// TerminalEncodingOptions lists the selectable receive-text encodings.
var TerminalEncodingOptions = []string{"UTF-8", "GBK", "Latin-1"}

func framingModeKey(label string) string {
	switch label {
	case "静默超时 (IdleTimeout)":
		return string(framing.IdleTimeout)
	case "定界符 (Delimiter)":
		return string(framing.Delimiter)
	default:
		return string(framing.RawChunk)
	}
}

func framingModeLabel(key string) string {
	switch key {
	case string(framing.IdleTimeout):
		return "静默超时 (IdleTimeout)"
	case string(framing.Delimiter):
		return "定界符 (Delimiter)"
	default:
		return "原始块 (RawChunk)"
	}
}

func (m *Model) framingConfig() framing.Config {
	return framing.Config{
		Mode:             framing.Mode(m.FramingMode),
		IdleTimeoutMs:    m.FramingIdleMs,
		Delimiter:        m.FramingDelimiter,
		IncludeDelimiter: m.FramingIncludeDelimiter,
	}
}

// ValidateFraming checks the current form without changing the active framer.
func (m *Model) ValidateFraming() error {
	cfg := m.framingConfig()
	if cfg.Mode == "" {
		cfg.Mode = framing.RawChunk
	}
	if cfg.Mode == framing.IdleTimeout && (cfg.IdleTimeoutMs < 5 || cfg.IdleTimeoutMs > 200) {
		return fmt.Errorf("静默超时须在 5–200 ms 之间")
	}
	_, err := framing.New(cfg)
	return err
}

// ApplyFramingSettings validates the form and installs a fresh framer. Any
// bytes pending in the old framer are flushed to the terminal first so no
// received text is lost when the mode changes.
func (m *Model) ApplyFramingSettings() error {
	if err := m.ValidateFraming(); err != nil {
		return err
	}
	m.FlushFraming(time.Now())
	m.stopFramingTimer()
	f, err := framing.New(m.framingConfig())
	if err != nil {
		return err
	}
	m.framerMu.Lock()
	m.framer = f
	m.framerMu.Unlock()
	return nil
}

// rebuildFramer installs a framer from the current fields, used at startup and
// after config import (fields already validated by validateOptions).
func (m *Model) rebuildFramer() {
	m.stopFramingTimer()
	f, err := framing.New(m.framingConfig())
	if err != nil {
		// Keep the receive path alive even if a hand-edited config slipped
		// through: fall back to raw chunks and surface the problem.
		f, _ = framing.New(framing.Config{Mode: framing.RawChunk})
		m.StatusMessage = "分帧设置无效，已回退到原始块：" + err.Error()
		m.StatusIsError = true
	}
	m.framerMu.Lock()
	m.framer = f
	m.framerMu.Unlock()
}

// resetFraming drops pending bytes at a connection boundary.
func (m *Model) resetFraming() {
	m.stopFramingTimer()
	m.framerMu.Lock()
	if m.framer != nil {
		m.framer.Reset()
	}
	m.framerMu.Unlock()
}

func (m *Model) stopFramingTimer() {
	m.framingMu.Lock()
	m.framingSeq++
	if m.framingTimer != nil {
		m.framingTimer.Stop()
		m.framingTimer = nil
	}
	m.framingMu.Unlock()
}

func (m *Model) framingFeed(data []byte, at time.Time) []framing.Frame {
	m.framerMu.Lock()
	if m.framer == nil {
		m.framerMu.Unlock()
		m.rebuildFramer()
		m.framerMu.Lock()
	}
	frames := m.framer.Feed(data, at)
	needFlush := m.framer.Mode() == framing.IdleTimeout && m.framer.Pending()
	idle := m.framer.Idle()
	m.framerMu.Unlock()
	if needFlush {
		m.scheduleFramingFlush(idle)
	}
	return frames
}

func (m *Model) scheduleFramingFlush(d time.Duration) {
	if d <= 0 {
		return
	}
	m.framingMu.Lock()
	m.framingSeq++
	seq := m.framingSeq
	if m.framingTimer != nil {
		m.framingTimer.Stop()
	}
	m.framingTimer = time.AfterFunc(d, func() {
		m.Updater(func() {
			m.framingMu.Lock()
			current := seq == m.framingSeq
			m.framingMu.Unlock()
			if !current {
				return
			}
			m.FlushFraming(time.Now())
		})
	})
	m.framingMu.Unlock()
}

// FlushFraming emits any pending bytes when their framing condition is met.
// It is called by the idle timer and on connection changes; tests can call it
// with a chosen timestamp.
func (m *Model) FlushFraming(at time.Time) {
	m.framerMu.Lock()
	if m.framer == nil {
		m.framerMu.Unlock()
		return
	}
	frames := m.framer.Flush(at)
	pending := m.framer.Pending()
	m.framerMu.Unlock()
	if !pending {
		m.stopFramingTimer()
	}
	for _, f := range frames {
		m.handleFrame(f.Data, f.At)
	}
}

// SetTerminalEncoding switches the receive-text encoding and resets any
// half-decoded character from the previous encoding.
func (m *Model) SetTerminalEncoding(enc string) error {
	valid := false
	for _, opt := range TerminalEncodingOptions {
		if opt == enc {
			valid = true
			break
		}
	}
	if !valid {
		return fmt.Errorf("不支持的终端编码：%q", enc)
	}
	m.TerminalEncoding = enc
	m.textDecoder.SetEncoding(enc)
	return nil
}

// applyTerminalSearch pushes the search/filter fields into the terminal.
func (m *Model) applyTerminalSearch() {
	err := m.Term.SetSearch(m.TerminalSearch, m.TerminalSearchRegex)
	if err != nil {
		m.TerminalSearchError = err.Error()
	} else {
		m.TerminalSearchError = ""
	}
	m.Term.SetFilter(m.TerminalFilter)
}

// applyTerminalHighlights pushes the configured highlight keywords into the
// terminal. Colors are fixed so the UI needs no color picker.
func (m *Model) applyTerminalHighlights() {
	colors := []ui.Color{
		ui.Hex("#e06c75"),
		ui.Hex("#e5c07b"),
		ui.Hex("#98c379"),
		ui.Hex("#61afef"),
	}
	var terms []uikit.Highlight
	for i, pattern := range m.TerminalHighlights {
		if pattern == "" {
			continue
		}
		terms = append(terms, uikit.Highlight{Pattern: pattern, Color: colors[i%len(colors)]})
	}
	_ = m.Term.SetHighlights(terms)
}
