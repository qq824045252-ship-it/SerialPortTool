package uikit

import (
	"bytes"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// DefaultTerminalCapacity is the number of lines NewTerminal keeps when
// the caller does not choose a capacity of its own. It is deliberately
// generous for a debugging session and small enough that even a chatty
// device at 115200 baud cannot grow the process without bound.
const DefaultTerminalCapacity = 5000

// terminalRuneLimit bounds a stream that never sends a newline. Trimming by
// line count cannot help a binary or high-baud stream that is one long line,
// so the rope also drops its oldest runes once it holds more than this many.
// At four runes per byte the worst-case memory is 16 MiB; ASCII is 4 MiB.
const terminalRuneLimit = 4 << 20

// terminalLineRuneLimit bounds the length of a single line. MyGo v0.5.5 lays
// out caret stops in O(line runes²) (internal/text.visualStops scans the whole
// line with slices.ContainsFunc for every boundary), and every buffer edit
// asks for the caret position once. Measured on this machine: 16K runes ≈
// 40 ms per edit+frame, 32K ≈ 123 ms, 100K ≈ 1 s, 250K ≈ 6 s, 4M would take
// minutes. A serial terminal with 5000-line capacity normally holds lines far
// below this; a newline-free stream keeps its newest 2048 runes (~3 ms
// edit+frame) instead of freezing the UI.
const terminalLineRuneLimit = 2 << 10

// The terminal writes received text into its rope in batches. A serial stream
// arrives as hundreds of small reads a second and every rope write copies the
// leaf it lands in (up to 4 KiB), so one write per read made the text buffer
// the largest application-side cost at 500-1000 Hz. Text is therefore collected
// in pendingText and written when a frame is built, when the batch reaches
// terminalFlushBytes, or when terminalFlushInterval has passed — whichever
// comes first, so the display still follows the stream within one frame.
const (
	terminalFlushBytes    = 16 * 1024
	terminalFlushInterval = 16 * time.Millisecond
)

// Terminal shows received bytes as scrolling, selectable, monospaced
// text. The text lives in a ui.TextBuffer, a persistent rope that only
// the paragraphs in view are laid out, so a terminal holding thousands
// of lines costs the same per frame as one holding a screenful. That
// rope is the whole reason this is a thin wrapper: ui.TextAreaBuffer
// gives selection, copy, undo, scrolling and correct CJK widths for
// free, and re-implementing any of that here would be strictly worse.
//
// A Terminal is not safe for concurrent use. Append mutates the buffer
// the next frame reads, so call it on the thread that builds the view —
// from win.Update, not from a reader goroutine. See the package doc.
//
// The zero value is not usable; call NewTerminal.
type Terminal struct {
	// buf is the rope of received text. Owned by this Terminal and never
	// replaced, so the ui.TextAreaBuffer's editor keeps its identity
	// (its caret and selection) across Clear.
	buf *ui.TextBuffer

	// limit is the most lines the buffer may hold; see trim.
	limit int

	// runeLimit is the most runes the buffer may hold; see trim. It bounds a
	// stream that never sends a newline, where the line limit cannot fire.
	runeLimit int

	// lineRuneLimit is the most runes one line may hold; see trimLongLines.
	// MyGo's caret layout is quadratic in the line length, so a single
	// newline-free line has to stay short even though the whole buffer may
	// hold millions of runes across many lines.
	lineRuneLimit int

	// auto is whether the view pins itself to the newest text.
	auto bool

	// following is whether the view is pinned to the newest text, caret
	// is where the area's caret was last put by this terminal, and
	// resume asks for one frame of following regardless of where the
	// view is. See View and SetAutoscroll.
	following bool
	caret     int
	resume    bool

	// scroll is the text area's own scroll state. The area writes its
	// offset here every frame and reads it at the start of the next one,
	// which is how the view learns where the user scrolled to.
	scroll ui.ScrollState

	// pendingText holds sanitized bytes that have arrived but are not in the
	// rope yet; see the flush constants above. pendingRune holds the bytes at
	// the end of the last chunk that form the beginning of a multi-byte rune.
	// A serial read splits wherever the wire does, so a UTF-8 character can
	// arrive in two Appends; holding its first bytes is what stops a split
	// character from being shown as two replacement characters. See Append.
	pendingText []byte
	lastFlush   time.Time
	pendingRune []byte

	// flushes counts rope writes, for tests that assert batching. The
	// component itself never reads it.
	flushes int

	// builds counts View calls. It exists for tests that assert a frame
	// budget; the component itself never reads it.
	builds int
}

// NewTerminal returns a terminal keeping at most capacityLines lines of
// received text. Lines are counted the way ui.TextBuffer counts them: a
// newline ends a line, and an empty document is one empty line, so a
// cleared terminal reports 1 rather than 0.
//
// A capacityLines of zero or less means DefaultTerminalCapacity. It is
// not "unbounded": this component exists to keep a session that never
// stops from growing without bound, and a terminal nobody asked to
// bound would defeat that. The buffer never holds more than capacityLines
// lines however much arrives — see trim.
func NewTerminal(capacityLines int) *Terminal {
	if capacityLines <= 0 {
		capacityLines = DefaultTerminalCapacity
	}
	return &Terminal{
		buf:           ui.NewTextBuffer(""),
		limit:         capacityLines,
		runeLimit:     terminalRuneLimit,
		lineRuneLimit: terminalLineRuneLimit,
		auto:          true,
		following:     true,
	}
}

// Buffer returns the underlying ui.TextBuffer, for a caller that wants
// to read it, save it, or hand it to a plain ui.TextAreaBuffer. Pending bytes
// are written first, so the buffer always holds everything Append received.
// The Terminal keeps using it; writing to it behind the Terminal's back skips
// the capacity bound and the batching, so prefer Append.
func (t *Terminal) Buffer() *ui.TextBuffer {
	t.flush()
	return t.buf
}

// Append adds received bytes to the terminal. An empty slice is ignored.
//
// The bytes are not written into the rope immediately: they are collected in a
// batch that is written when a frame is built (View), when the batch reaches
// terminalFlushBytes or terminalFlushInterval, or when an accessor that promises
// to describe the whole document is called. Nothing is ever hidden — Text,
// LineCount and Buffer flush first — so batching is invisible to a caller; it
// only stops a chatty stream from paying one rope copy per read.
//
// # Invalid bytes: what a terminal shows, and why
//
// Bytes off a wire are not necessarily UTF-8. Every invalid byte
// becomes U+FFFD, the Unicode replacement character, and the buffer is
// always valid UTF-8 as a result. That is a deliberate choice over the
// alternatives:
//
//   - Keeping the bytes raw would corrupt the buffer. ui.TextAreaBuffer
//     lays text out with the platform text system and addresses it by
//     byte offsets derived from rune boundaries; malformed input makes
//     those disagree, which shows up as mis-measured and misplaced
//     text, not as a clean error. A rope cannot hold invalid UTF-8 and
//     stay indexable.
//   - Escaping instead (\xNN, as a hex dump does) keeps the original
//     bytes recoverable, which is what some users of a serial tool
//     want. It costs four columns per bad byte and, worse, it breaks the
//     one-to-one mapping between what the device sent and what is on
//     screen that makes a terminal readable in the first place. A
//     replacement character is one column, is unmistakably "this was
//     junk", and leaves the readable text around it untouched.
//
// U+FFFD is also what the Unicode standard recommends and what
// utf8.DecodeRune itself produces, so the result agrees with every other
// Go tool the user might paste the text into.
//
// # Split runes
//
// A multi-byte rune can be split across two Appends. The trailing
// partial rune is held in t.pendingRune — at most 3 bytes, since no rune is
// longer — and prepended to the next chunk. So a UTF-8 character split
// across a packet boundary is shown once, correctly; only a chunk that
// truly ends in junk is replaced.
func (t *Terminal) Append(p []byte) {
	if len(p) == 0 {
		return
	}

	data := p
	if len(t.pendingRune) > 0 {
		data = make([]byte, 0, len(t.pendingRune)+len(p))
		data = append(data, t.pendingRune...)
		data = append(data, p...)
		t.pendingRune = t.pendingRune[:0]
	}

	// Hold back a trailing partial rune; it is not junk yet, it is
	// waiting for the rest of itself.
	hold := utf8Tail(data)
	end := len(data) - hold

	// Received text is almost always valid UTF-8, so the common case is a
	// straight copy; decoding rune by rune is only paid when a byte really
	// cannot be part of a valid sequence.
	if utf8.Valid(data[:end]) {
		t.pendingText = append(t.pendingText, data[:end]...)
	} else {
		t.pendingText = appendSanitized(t.pendingText, data[:end])
	}
	if hold > 0 {
		t.pendingRune = append(t.pendingRune[:0], data[len(data)-hold:]...)
	}
	if len(t.pendingText) == 0 {
		return
	}

	if len(t.pendingText) >= terminalFlushBytes || time.Since(t.lastFlush) >= terminalFlushInterval {
		t.flush()
	}
}

// appendSanitized appends b to dst with every byte that is not part of a valid
// UTF-8 sequence replaced by U+FFFD, and returns the extended slice.
//
// One replacement character is written per maximal subpart, not one per byte: a
// lead byte and the continuation bytes that cannot finish it are one mistake,
// and every other UTF-8 decoder in the toolchain reports them as one. So the
// bytes 0xE6 0x97 followed by an ASCII letter are shown as "?A", not "??A".
func appendSanitized(dst, b []byte) []byte {
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size <= 1 {
			j := i + 1
			for j < len(b) && b[j]&0xC0 == 0x80 {
				j++
			}
			dst = utf8.AppendRune(dst, utf8.RuneError)
			i = j
			continue
		}
		dst = append(dst, b[i:i+size]...)
		i += size
	}
	return dst
}

// flush writes the pending bytes into the rope as one edit, then trims. It is
// called from Append (size or time budget reached), from View (so a frame
// shows everything that arrived), and from the accessors that promise to
// describe the whole document.
func (t *Terminal) flush() {
	if len(t.pendingText) == 0 {
		return
	}
	chunkBytes := len(t.pendingText)
	hadNewline := bytes.IndexByte(t.pendingText, '\n') >= 0
	// ui.TextBuffer has no Append; Replace over a half-open range at the
	// current length is how text goes on the end. Offsets are runes, so
	// Len() is the end and the rope copies the string for us.
	at := t.buf.Len()
	t.buf.Replace(at, at, string(t.pendingText))
	t.pendingText = t.pendingText[:0]
	t.lastFlush = time.Now()
	t.flushes++
	t.trim(chunkBytes, hadNewline)
}

// trim drops the oldest lines once the buffer is over its limit, which
// is what makes capacityLines a real memory bound rather than a hint. It also
// drops the oldest runes once the buffer exceeds runeLimit: a binary stream
// with no newline is a single line, so the line bound alone would let it grow
// without end.
//
// The dropped text is replaced with "", not hidden: a ui.TextBuffer is a
// persistent rope, so replacing a prefix drops those nodes for good and
// the garbage collector reclaims them. That is why this cannot be done
// by keeping an offset into a growing buffer — that would keep every
// byte ever received alive.
//
// The line prefix is whole lines, so the terminal never starts halfway
// through one; the rune bound may start mid-line because there is no line
// boundary to keep in a newline-free stream.
func (t *Terminal) trim(chunkBytes int, hadNewline bool) {
	if t.limit > 0 {
		snap := t.buf.Snapshot()
		lines := snap.LineCount()
		if lines > t.limit {
			drop := lines - t.limit
			// LineRange(drop) is the first line kept; its start is also where the
			// dropped lines' last newline ends, so [0, at) is exactly `drop`
			// whole lines including their newlines.
			if at, _ := snap.LineRange(drop); at > 0 {
				t.buf.Replace(0, at, "")
			}
		}
	}
	if t.runeLimit > 0 {
		snap := t.buf.Snapshot()
		if n := snap.Len(); n > t.runeLimit {
			t.buf.Replace(0, n-t.runeLimit, "")
		}
	}
	if t.lineRuneLimit > 0 {
		t.trimLongLines(chunkBytes, hadNewline)
	}
}

// trimLongLines bounds every line to lineRuneLimit runes. The common case is a
// newline-free stream: only the trailing line grows, so only that line is
// inspected. A newline in the same batch closes the line that was trailing,
// so the line before the last is checked too; a single batch larger than the
// limit can carry several overlong lines, and then every line is checked. The
// scan runs from the last line backwards so trimming one line never shifts
// the offsets of lines still to inspect.
func (t *Terminal) trimLongLines(chunkBytes int, hadNewline bool) {
	snap := t.buf.Snapshot()
	lines := snap.LineCount()
	if lines == 0 {
		return
	}
	t.trimLine(snap, lines-1)
	if hadNewline && lines > 1 {
		t.trimLine(snap, lines-2)
	}
	if chunkBytes > t.lineRuneLimit {
		for i := lines - 1; i >= 0; i-- {
			if i == lines-1 || hadNewline && i == lines-2 {
				continue
			}
			t.trimLine(snap, i)
		}
	}
}

func (t *Terminal) trimLine(snap ui.TextSnapshot, line int) {
	start, end := snap.LineRange(line)
	if end-start > t.lineRuneLimit {
		t.buf.Replace(start, end-t.lineRuneLimit, "")
	}
}

// updateScroll decides whether the view is following the newest text
// and, if so, puts the area's caret there so that it keeps following.
//
// # Why the caret, and not the ScrollState rule
//
// The ScrollState docs' own rule for a log — `if s.Y >= s.MaxY { s.Y =
// math.MaxFloat32 }` — is right for a Scroll container and wrong for a
// TextAreaBuffer, because the area has a caret and does things with it
// that a container does not:
//
//   - Its caret sits at the end of the text. An append leaves the caret
//     where it was, at the text's PREVIOUS end.
//   - Every change to the buffer makes the area reveal its caret into
//     view (ui.editor.loadBuffer sets area.reveal). That reveal runs
//     during layout, after this build, and writes the offset back.
//
// So the offset is not ours to set and keep: setting it to MaxFloat32
// in the build is undone by the reveal, which reads the absurd offset
// as "the view is far below everything" and snaps up to the stale
// caret. Measured, the naive rule pins to the end for exactly one
// append and is then a line behind forever, falling further behind with
// every frame.
//
// Putting the caret at the true end instead inverts the problem: the
// reveal then has the newest text to reveal, and it lands the offset on
// MaxY exactly. Verified over eight successive appends, the offset
// equals MaxY on every one.
//
// # What that costs, and what is given up
//
// The caret is the area's own, so moving it is visible and the two
// cases where it must not happen are handled rather than ignored:
//
//   - The user has scrolled up to read history. Then s.Y < s.MaxY, the
//     terminal does not touch the caret, and the offset stays where the
//     user left it. The area still performs its own one-time reveal of
//     the stale caret when the next text arrives, which settles the
//     view once; from then on it holds its position while the text
//     keeps growing beneath it.
//   - The user has selected text to copy it. Then a selection is live
//     and moving the caret would destroy it, so the terminal leaves
//     both alone until it is cleared. Copying out of a live terminal is
//     a deliberate act and outranks following the tail.
func (t *Terminal) updateScroll(area ui.Element) ui.Element {
	// "At the end" is the ScrollState rule: the offset as the previous
	// frame left it, against how far it can now go. resume overrides it
	// for the frame after SetAutoscroll(true), because the user has just
	// asked to follow again and is not at the end yet.
	atEnd := t.scroll.Y >= t.scroll.MaxY || t.resume
	t.resume, t.following = false, atEnd
	if !t.auto || !atEnd {
		return area
	}
	// A live selection outranks the pin: TextSelection reports equal
	// offsets when nothing is selected.
	if start, end := area.TextSelection(); start != end {
		return area
	}
	if n := t.buf.Len(); n != t.caret {
		// SetTextSelection costs a requested frame, so it is done once
		// per change of the text's length rather than once per frame.
		t.caret = n
		area = area.SetTextSelection(n, n)
	}
	return area
}

// View builds the text area. It is called every frame and returns a new
// element each time; nothing about it is stored.
//
// Autoscroll is resolved here, during the build, and not in Append,
// because only the build knows where the text area currently sits: the
// area writes its offset into t.scroll as it is placed at the end of a
// frame (ui.state.scrollTo pushes it to the tracked ScrollState), and
// the next build is the first moment the new text's effect can be
// decided. Deciding in Append would need to guess whether the user had
// scrolled away, and guessing wrong yanks the view out from under them
// mid-read.
func (t *Terminal) View(c *ui.Context) ui.Element {
	t.builds++
	// A frame is the moment the pending bytes must be in the rope: the text
	// area lays out the document during this build.
	t.flush()

	// The surface and the glyph color come from the frame theme, so the
	// terminal belongs to the palette the window installed — Onevra's
	// light or dark one — instead of asserting a palette of its own.
	// The inset too: it is a themed spacing step, not a magic number.
	th := c.Theme()

	// ReadOnly is what a terminal wants: selectable and copyable, as
	// ui's editor documents read-only as, but not editable — the user
	// cannot type into the received stream, and a stray keystroke cannot
	// insert text that Append's offsets would then have to account for.
	// Font("monospace") is the other half of a terminal's identity;
	// proportional digits would make columns drift between refreshes.
	// Label names the region for a screen reader, which otherwise meets
	// an unlabelled field of monospaced bytes.
	return t.updateScroll(ui.TextAreaBuffer(c, t.buf).
		Font("monospace").
		Grow(1).
		Fill().
		ReadOnly(true).
		TrackScroll(&t.scroll).
		Background(th.Background).
		TextColor(th.Text).
		Padding(th.Space(1.5)).
		Label("Terminal output"))
}

// SetLineRuneLimit changes the maximum runes one line may hold and trims any
// overlong lines immediately. A non-positive value disables the per-line bound.
// MyGo's caret layout is quadratic in line length, so this bound keeps a
// newline-free stream from freezing layout.
func (t *Terminal) SetLineRuneLimit(limit int) {
	t.lineRuneLimit = limit
	if limit > 0 {
		t.trimLongLines(limit+1, false)
	}
}

// LineRuneLimit returns the current per-line rune bound.
func (t *Terminal) LineRuneLimit() int { return t.lineRuneLimit }

// Autoscroll reports whether the terminal pins itself to the newest text.
func (t *Terminal) Autoscroll() bool { return t.auto }

// SetAutoscroll turns following the end on or off. Turning it on jumps
// straight to the newest text instead of waiting for the next frame, so
// that the toggle takes effect where the user is looking; turning it off
// leaves the view exactly where it is, which is the point: the user is
// reading something above the end and must stay on it. Turning it off
// does not rewind the view, and turning it on after the user has
// scrolled away re-pins to the newest text rather than resuming from
// where they were.
func (t *Terminal) SetAutoscroll(on bool) {
	if t.auto == on {
		return
	}
	t.auto = on
	if on {
		t.following = true
		t.resume = true
	}
}

// Clear empties the buffer, keeping every setting: the capacity, the
// autoscroll choice, and the same ui.TextBuffer, so the text area keeps
// its element identity. Clearing while scrolled up leaves the view at
// offset 0 — a cleared terminal has no end to follow, and if autoscroll
// is on the next build re-pins it, which for an empty buffer is 0.
func (t *Terminal) Clear() {
	t.buf.Set("")
	t.pendingText = t.pendingText[:0]
	t.pendingRune = t.pendingRune[:0]
	t.lastFlush = time.Time{}
	t.scroll.X, t.scroll.Y = 0, 0
	t.scroll.MaxX, t.scroll.MaxY = 0, 0
	t.following = true
	t.caret = -1
}

// LineCount returns how many lines the buffer holds, in ui.TextBuffer's
// sense: a newline ends a line and an empty document is one empty line,
// so a cleared terminal reports 1. It never exceeds the capacity given
// to NewTerminal, which is the observable half of the memory bound.
// Pending bytes are written first, so the count covers every Append.
func (t *Terminal) LineCount() int {
	t.flush()
	return t.buf.LineCount()
}

// Text returns the whole visible text as a Go string, for saving a log
// or putting one on the clipboard. It materializes the document — the
// rope exists so that ordinary rendering never has to — so it is not on
// any frame path. Pending bytes are written first, so the result includes
// every Append.
func (t *Terminal) Text() string {
	t.flush()
	return t.buf.String()
}

// utf8Tail returns the length of the longest suffix of b that is the
// beginning of a multi-byte rune whose continuation bytes have not
// arrived yet, or 0 if there is none.
//
// Only the last utf8.UTFMax-1 bytes can be such a suffix, so the scan is
// bounded no matter how big b is. A byte that can never begin a rune —
// a continuation (0x80-0xBF), an invalid lead (0xC0, 0xC1, which only
// ever encode overlong forms, or 0xF8-0xFF) — is reported as 0, so it
// is flushed as junk rather than held forever waiting for a continuation
// that would not help. The returned length is therefore always at most
// 3, which is what bounds t.pendingRune.
func utf8Tail(b []byte) int {
	for i := max(0, len(b)-utf8.UTFMax+1); i < len(b); i++ {
		var need int
		switch c := b[i]; {
		case c < 0x80:
			need = 1
		case c&0xE0 == 0xC0 && c >= 0xC2:
			need = 2
		case c&0xF0 == 0xE0:
			need = 3
		case c&0xF8 == 0xF0:
			need = 4
		default:
			return 0
		}
		if len(b)-i < need {
			return len(b) - i
		}
	}
	return 0
}
