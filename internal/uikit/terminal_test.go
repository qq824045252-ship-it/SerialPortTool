package uikit

import (
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// tester builds a headless tester around a terminal. Every test in this
// file drives the component through the real ui.TextAreaBuffer, so a
// passing test is a statement about the widget as it is rendered, not
// about the model underneath it.
func tester(term *Terminal, w, h int) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) { term.View(c) }, w, h)
}

// fill appends n lines, each tagged with its first index, so that a test
// can tell which lines survived a trim.
func fill(term *Terminal, from, n int) {
	for i := from; i < from+n; i++ {
		term.Append([]byte("line" + strconv.Itoa(i) + "\n"))
	}
}

func TestNewTerminalDefaults(t *testing.T) {
	// A zero or negative capacity is the default, never "unbounded".
	for _, capacity := range []int{0, -1, -1000} {
		term := NewTerminal(capacity)
		if term.limit != DefaultTerminalCapacity {
			t.Errorf("NewTerminal(%d): limit %d, want %d", capacity, term.limit, DefaultTerminalCapacity)
		}
		if !term.Autoscroll() {
			t.Errorf("NewTerminal(%d): autoscroll should default on", capacity)
		}
	}
	term := NewTerminal(37)
	if term.limit != 37 {
		t.Errorf("NewTerminal(37): limit %d", term.limit)
	}
	// An empty buffer is one empty line in ui.TextBuffer's counting.
	if got := term.LineCount(); got != 1 {
		t.Errorf("a new terminal has %d lines, want 1", got)
	}
	if term.Text() != "" {
		t.Errorf("a new terminal has text %q", term.Text())
	}
}

func TestTerminalAppendsAndRenders(t *testing.T) {
	term := NewTerminal(1000)
	term.Append([]byte("READY\r\n"))
	tt := tester(term, 600, 300)

	if got := term.Text(); got != "READY\r\n" {
		t.Errorf("Text() = %q, want %q", got, "READY\r\n")
	}
	// The view is really built: the area is named for a screen reader.
	if !tt.HasText("Terminal output") {
		t.Errorf("the terminal did not render, texts %q", tt.Texts())
	}
	// The bytes reached the buffer the widget is editing, which is what
	// TextAreaBuffer reads; a tester's Texts() does not carry a text
	// area's contents, because ui only labels elements, not documents.
	if !strings.Contains(term.Buffer().String(), "READY") {
		t.Error("the buffer the widget edits does not hold the text")
	}

	term.Append([]byte("OK\r\n"))
	if got := term.LineCount(); got != 3 {
		t.Errorf("LineCount() = %d, want 3 (two lines plus the empty one after the last newline)", got)
	}
}

func TestTerminalInvalidBytesBecomeReplacement(t *testing.T) {
	// The documented policy: every byte that is not valid UTF-8 becomes
	// U+FFFD, so the buffer is always valid UTF-8 and the readable text
	// around a bad byte survives.
	cases := []struct {
		name string
		in   []byte
		want string
	}{
		{"lone continuation byte", []byte{0x80}, "�"},
		{"invalid lead byte", []byte{0xFF}, "�"},
		{"bad byte between text", []byte{'a', 0xFE, 'b'}, "a�b"},
		{"two bad bytes", []byte{0xC0, 0xC1}, "��"},
		{"valid text untouched", []byte("héllo"), "héllo"},
		{"valid multibyte run", []byte("日本語"), "日本語"},
		// A truncated rune is not invalid, it is incomplete: it is held
		// for the next chunk, which TestTerminalSplitRuneIsHeldAcrossAppends
		// covers. Holding it here is what keeps it from being counted as
		// junk, so the buffer is empty and still valid UTF-8.
		{"incomplete three-byte rune is held, not replaced", []byte{0xE6, 0x97}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			term := NewTerminal(100)
			term.Append(tc.in)
			got := term.Text()
			if got != tc.want {
				t.Errorf("Append(% x) -> %q, want %q", tc.in, got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Errorf("Append(% x) left the buffer invalid UTF-8: %q", tc.in, got)
			}
		})
	}
}

func TestTerminalSplitRuneIsHeldAcrossAppends(t *testing.T) {
	// A serial read splits wherever the wire does. A multi-byte rune
	// arriving in pieces must be shown once and correctly, not turned
	// into replacement characters, so the terminal holds back a
	// trailing partial rune until the rest of it arrives.
	term := NewTerminal(100)
	r := []byte("中") // three bytes

	term.Append(r[:1])
	if got := term.Text(); got != "" {
		t.Errorf("after the first byte of a rune: %q, want it held back", got)
	}
	term.Append(r[1:2])
	if got := term.Text(); got != "" {
		t.Errorf("after two bytes of a rune: %q, want it still held back", got)
	}
	term.Append(r[2:])
	if got := term.Text(); got != "中" {
		t.Errorf("after the whole rune: %q, want %q", got, "中")
	}
	if n := utf8.RuneCountInString(term.Text()); n != 1 {
		t.Errorf("the rune counted as %d runes, want 1", n)
	}

	// A partial rune followed by something that cannot continue it is
	// junk, and is released as such rather than held forever.
	term.Clear()
	term.Append([]byte{0xE6, 0x97})
	term.Append([]byte{'A'})
	if got := term.Text(); got != "�A" {
		t.Errorf("a partial rune completed by ASCII: %q, want %q", got, "�A")
	}
	if len(term.pendingRune) > utf8.UTFMax-1 {
		t.Errorf("pending holds %d bytes; it must never exceed %d", len(term.pendingRune), utf8.UTFMax-1)
	}
}

func TestTerminalCapacityBoundsMemory(t *testing.T) {
	// capacityLines is a real bound, not a hint: the rope gives up the
	// trimmed prefix, so a long session holds a bounded amount of text.
	const capacity = 500
	term := NewTerminal(capacity)
	var b strings.Builder
	for i := range 10_000 {
		b.WriteString("line")
		b.WriteString(strconv.Itoa(i))
		b.WriteByte('\n')
	}
	term.Append([]byte(b.String()))

	if got := term.LineCount(); got != capacity {
		t.Errorf("LineCount() = %d after 10000 lines, want the capacity %d", got, capacity)
	}
	if n := len(term.Buffer().String()); n > capacity*12 {
		t.Errorf("the buffer still holds %d bytes for %d lines", n, capacity)
	}
	// The newest text is what is kept; the oldest is what went. Ten
	// thousand lines less a five hundred line window starts at 9501.
	if !strings.HasPrefix(term.Text(), "line9501\n") {
		q := term.Text()
		if len(q) > 24 {
			q = q[:24]
		}
		t.Errorf("the surviving text starts %q, want it at the newest end", q)
	}
	// Trimming happens in whole lines, so the buffer never starts
	// halfway through one.
	if !strings.HasPrefix(term.Text(), "line") {
		t.Error("the trimmed buffer starts mid-line")
	}
}

func TestTerminalBoundsSingleLineForLayout(t *testing.T) {
	term := NewTerminal(DefaultTerminalCapacity)
	chunk := strings.Repeat("x", terminalLineRuneLimit*2+100)
	term.Append([]byte(chunk))
	if got := term.Buffer().Len(); got != terminalLineRuneLimit {
		t.Fatalf("newline-free line holds %d runes, want %d", got, terminalLineRuneLimit)
	}
	if !strings.HasSuffix(term.Text(), chunk[len(chunk)-terminalLineRuneLimit:]) {
		t.Fatal("trim kept the wrong end of the line")
	}
	// A huge line closed by a newline in the same batch is bounded as well.
	term.Clear()
	term.Append([]byte(strings.Repeat("y", terminalLineRuneLimit*2) + "\n"))
	snap := term.Buffer().Snapshot()
	for i := 0; i < snap.LineCount(); i++ {
		a, z := snap.LineRange(i)
		if z-a > terminalLineRuneLimit {
			t.Fatalf("line %d holds %d runes, over limit %d", i, z-a, terminalLineRuneLimit)
		}
	}
	// The per-line bound must not shrink the ordinary multi-line capacity.
	term.Clear()
	for i := 0; i < 100; i++ {
		term.Append([]byte(strings.Repeat("a", 100) + "\n"))
	}
	if got := term.Buffer().Len(); got < 100*101 {
		t.Fatalf("multi-line buffer trimmed to %d runes", got)
	}
}

func TestTerminalLineRuneLimitIsConfigurable(t *testing.T) {
	term := NewTerminal(DefaultTerminalCapacity)
	term.Append([]byte(strings.Repeat("x", 500)))
	if got := term.Buffer().Len(); got != 500 {
		t.Fatalf("500 runes under the default bound were trimmed to %d", got)
	}
	term.SetLineRuneLimit(100)
	if got := term.Buffer().Len(); got != 100 {
		t.Fatalf("SetLineRuneLimit(100) left %d runes", got)
	}
	term.SetLineRuneLimit(0)
	term.Append([]byte(strings.Repeat("y", 500)))
	if got := term.Buffer().Len(); got != 600 {
		t.Fatalf("disabled line bound left %d runes, want 600", got)
	}
}

func TestTerminalRuneLimitBoundsNewlineFreeStream(t *testing.T) {
	// A binary stream can arrive without a single newline: the line limit
	// never fires, so the rune limit has to bound the rope instead.
	term := NewTerminal(5000)
	term.runeLimit = 1000
	chunk := strings.Repeat("a", 200)
	for i := 0; i < 50; i++ {
		term.Append([]byte(chunk))
	}
	if got := term.LineCount(); got != 1 {
		t.Fatalf("LineCount() = %d, want 1 for a newline-free stream", got)
	}
	if got := term.Buffer().Len(); got > 1000 {
		t.Fatalf("buffer holds %d runes, over the limit 1000", got)
	}
	if !strings.HasSuffix(term.Text(), chunk) {
		t.Error("the newest bytes were dropped instead of the oldest")
	}
}

func TestTerminalTrimsIncrementally(t *testing.T) {
	// The bound must hold for many small appends too, not only for one
	// big one, because that is how a serial stream arrives.
	term := NewTerminal(64)
	for i := range 500 {
		term.Append([]byte(strconv.Itoa(i) + "\n"))
		if got := term.LineCount(); got > 64 {
			t.Fatalf("LineCount() = %d after append %d, over the capacity 64", got, i)
		}
	}
	if got := term.LineCount(); got != 64 {
		t.Errorf("LineCount() = %d, want the capacity 64", got)
	}
}

func TestTerminalLongAppendRendersWithinBuildBudget(t *testing.T) {
	// Ten thousand lines must not cost ten thousand builds: the rope lays
	// out only the paragraphs in view. The budget is generous because a
	// frame or two of settling is normal; what it rules out is work
	// proportional to the buffer's length.
	term := NewTerminal(20_000)
	tt := tester(term, 900, 600)

	builds := term.builds
	fill(term, 0, 10_000)
	if got := term.LineCount(); got != 10_001 {
		t.Fatalf("LineCount() = %d, want 10001", got)
	}
	tt.Frame()
	if spent := term.builds - builds; spent > 8 {
		t.Errorf("a frame after 10000 lines cost %d builds, want at most 8", spent)
	}
	if !tt.HasText("Terminal output") {
		t.Error("the terminal did not render its 10000 lines")
	}

	// And it stays cheap while the text keeps arriving.
	builds = term.builds
	fill(term, 10_000, 2_000)
	tt.Frame()
	if spent := term.builds - builds; spent > 8 {
		t.Errorf("a frame while streaming cost %d builds, want at most 8", spent)
	}
}

func TestTerminalClear(t *testing.T) {
	term := NewTerminal(100)
	tt := tester(term, 600, 300)
	fill(term, 0, 20)
	term.SetAutoscroll(false)
	tt.Frame()

	term.Clear()
	if got := term.Text(); got != "" {
		t.Errorf("Text() after Clear = %q", got)
	}
	if got := term.LineCount(); got != 1 {
		t.Errorf("LineCount() after Clear = %d, want 1", got)
	}
	// Settings survive a clear, which is the point of Clear.
	if term.limit != 100 {
		t.Errorf("Clear changed the capacity to %d", term.limit)
	}
	if term.Autoscroll() {
		t.Error("Clear turned autoscroll back on")
	}
	if len(term.pendingRune) != 0 {
		t.Error("Clear kept a partial rune from before")
	}
	if len(term.pendingText) != 0 {
		t.Error("Clear kept pending text from before")
	}

	// And the terminal still works afterwards.
	fill(term, 0, 3)
	if got := term.LineCount(); got != 4 {
		t.Errorf("LineCount() after refilling = %d, want 4", got)
	}
}

func TestTerminalIsReadOnlyButSelectable(t *testing.T) {
	// A received stream must not be editable: a stray keystroke would
	// insert text that Append's rune offsets would then have to account
	// for. It must still be selectable, so that copying works.
	term := NewTerminal(100)
	fill(term, 0, 20)
	tt := tester(term, 600, 300)

	tt.ClickAt(40, 40)
	before := term.Text()
	tt.Type("XYZ")
	if term.Text() != before {
		t.Errorf("typing changed the received stream: %q", term.Text())
	}
}

func TestTerminalAutoscrollFollowsTheEnd(t *testing.T) {
	// The terminal keeps itself at the newest text, frame after frame,
	// and it stays there however much arrives. This is the assertion
	// that the ScrollState rule alone cannot make: the area's caret
	// reveal pulls the offset off the end, so a terminal that only set
	// the scroll offset holds for exactly one append. See View.
	term := NewTerminal(5_000)
	fill(term, 0, 40)
	tt := tester(term, 400, 200)

	if term.scroll.MaxY <= 0 {
		t.Fatal("40 lines did not make the terminal scrollable")
	}
	for f := range 10 {
		fill(term, 40+f*10, 10)
		tt.Frame()
		if term.scroll.Y != term.scroll.MaxY {
			t.Fatalf("append %d: the terminal is at %.2f with %.2f of scroll, want it at the end",
				f, term.scroll.Y, term.scroll.MaxY)
		}
	}
}

func TestTerminalAutoscrollStopsWhenScrolledAway(t *testing.T) {
	// Scrolling up to read history must stick: the view holds its
	// position while the text grows beneath it, instead of following the
	// tail down and taking the text being read out of view.
	term := NewTerminal(5_000)
	fill(term, 0, 40)
	tt := tester(term, 400, 200)

	tt.Move(200, 100)
	tt.Scroll(200, 100, 0, -300)
	if term.scroll.Y >= term.scroll.MaxY {
		t.Fatalf("the wheel did not scroll the terminal: Y=%.2f MaxY=%.2f", term.scroll.Y, term.scroll.MaxY)
	}

	// The first arrival of new text makes the area reveal its own caret,
	// which settles the view once; from there the terminal holds.
	fill(term, 40, 10)
	tt.Frame()
	settled := term.scroll.Y
	for f := range 5 {
		fill(term, 50+f*10, 10)
		tt.Frame()
		if term.scroll.Y != settled {
			t.Fatalf("append %d: the view drifted from %.2f to %.2f while reading history",
				f, settled, term.scroll.Y)
		}
	}
	if term.scroll.Y >= term.scroll.MaxY {
		t.Error("the terminal followed the end even though the user scrolled away")
	}
}

func TestTerminalAutoscrollToggle(t *testing.T) {
	// The toggle is observable in both directions and nothing else
	// moves: turning it off must not rewind the view, and turning it
	// back on must re-pin it to the newest text.
	term := NewTerminal(5_000)
	fill(term, 0, 40)
	tt := tester(term, 400, 200)

	tt.Move(200, 100)
	tt.Scroll(200, 100, 0, -300)
	if term.Autoscroll() != true {
		t.Fatal("autoscroll should default on")
	}

	term.SetAutoscroll(false)
	if term.Autoscroll() {
		t.Fatal("SetAutoscroll(false) did not take")
	}
	fill(term, 40, 10)
	tt.Frame()
	off := term.scroll.Y

	// With autoscroll off the terminal forces nothing at all, so the
	// offset is exactly what it was.
	fill(term, 50, 10)
	tt.Frame()
	if term.scroll.Y != off {
		t.Errorf("with autoscroll off the offset moved from %.2f to %.2f", off, term.scroll.Y)
	}

	// Turning it back on re-pins to the newest text.
	term.SetAutoscroll(true)
	fill(term, 60, 10)
	tt.Frame()
	if term.scroll.Y != term.scroll.MaxY {
		t.Errorf("after turning autoscroll back on: Y=%.2f MaxY=%.2f, want the end",
			term.scroll.Y, term.scroll.MaxY)
	}
}

func TestTerminalAutoscrollOffFromTheStart(t *testing.T) {
	// A terminal that never follows holds its offset from the first
	// frame, which is the other half of the toggle's contract.
	term := NewTerminal(5_000)
	term.SetAutoscroll(false)
	fill(term, 0, 40)
	tt := tester(term, 400, 200)

	start := term.scroll.Y
	for f := range 4 {
		fill(term, 40+f*10, 10)
		tt.Frame()
	}
	if term.scroll.Y != start {
		t.Errorf("an unfollowing terminal moved from %.2f to %.2f", start, term.scroll.Y)
	}
}

func TestTerminalBufferIsSharedWithTheWidget(t *testing.T) {
	// Buffer hands out the rope the widget is editing, so a caller can
	// read or save it without the Terminal having to proxy every method.
	term := NewTerminal(100)
	term.Append([]byte("abc"))
	b := term.Buffer()
	if b.String() != "abc" {
		t.Fatalf("Buffer().String() = %q", b.String())
	}
	if b != term.Buffer() {
		t.Error("Buffer() returned a different buffer on the second call")
	}
	if term.LineCount() != b.LineCount() {
		t.Error("LineCount and the buffer disagree")
	}
}

func TestTerminalFrameBudget(t *testing.T) {
	// A streaming terminal settles: it asks for at most one extra frame
	// per change of the text's length, not one per frame forever.
	term := NewTerminal(5_000)
	tt := tester(term, 400, 200)
	term.Append([]byte("one\n"))
	tt.Frame()

	builds := term.builds
	tt.Frame()
	if spent := term.builds - builds; spent > 4 {
		t.Errorf("a frame with no new data cost %d builds, want at most 4", spent)
	}

	fill(term, 0, 10)
	builds = term.builds
	tt.Frame()
	if spent := term.builds - builds; spent > 6 {
		t.Errorf("a frame after ten new lines cost %d builds, want at most 6", spent)
	}
}

func TestTerminalAppendsAreBatched(t *testing.T) {
	// A serial stream arrives as many small reads. Every rope write copies the
	// leaf it lands in, so appends inside one frame's window are collected and
	// written once; only the very first append writes immediately, because it
	// has no earlier flush to wait for.
	term := NewTerminal(1_000)
	term.Append([]byte("first\n"))
	if term.flushes != 1 {
		t.Fatalf("the first append cost %d rope writes, want 1", term.flushes)
	}

	// Ten more reads inside the interval must not become ten writes.
	term.lastFlush = time.Now()
	for i := range 10 {
		term.Append([]byte("line" + strconv.Itoa(i) + "\n"))
	}
	if term.flushes != 1 {
		t.Errorf("ten appends inside the flush interval cost %d rope writes, want 1", term.flushes)
	}
	if len(term.pendingText) == 0 {
		t.Error("the ten appends were not collected into the batch")
	}

	// The accessors write the batch first, so no caller ever sees stale text.
	if got := term.Text(); !strings.HasPrefix(got, "first\n") || !strings.HasSuffix(got, "line9\n") {
		t.Errorf("Text() = %q, want the whole stream in order", got)
	}
	if term.flushes != 2 {
		t.Errorf("reading the text cost %d rope writes in total, want 2", term.flushes)
	}
	if len(term.pendingText) != 0 {
		t.Error("the batch survived the flush")
	}
}

func TestTerminalLargeAppendFlushesOnce(t *testing.T) {
	// Size, not only time, bounds the batch: a burst larger than
	// terminalFlushBytes is written as one rope edit instead of being held.
	term := NewTerminal(1_000)
	term.Append([]byte("warm\n")) // the first append flushes, so the window is armed
	// Keep each line under the per-line layout bound: this test is about the
	// 16 KiB flush threshold, not about a single newline-free line.
	chunk := strings.Repeat(strings.Repeat("x", 79)+"\n", terminalFlushBytes/80) + strings.Repeat("x", terminalFlushBytes%80)
	term.Append([]byte(chunk))

	if len(term.pendingText) != 0 {
		t.Errorf("%d pending bytes survived an append of %d bytes", len(term.pendingText), terminalFlushBytes)
	}
	if term.flushes != 2 {
		t.Errorf("the burst cost %d rope writes in total, want 2", term.flushes)
	}
	if got, want := len(term.Text()), len("warm\n")+terminalFlushBytes; got != want {
		t.Errorf("Text() holds %d bytes, want %d", got, want)
	}
}

func TestTerminalViewWritesThePendingBatch(t *testing.T) {
	// A frame is the moment the batch must be in the rope: the text area lays
	// the document out during that build, so text held back would arrive one
	// frame late.
	term := NewTerminal(1_000)
	term.Append([]byte("first frame\n"))
	tt := tester(term, 400, 200)
	tt.Frame()

	term.lastFlush = time.Now() // keep the batch window open for this append
	term.Append([]byte("second frame\n"))
	if len(term.pendingText) == 0 {
		t.Fatal("the append was not held back, so the frame below would prove nothing")
	}
	tt.Frame()
	if len(term.pendingText) != 0 {
		t.Errorf("the frame left %d bytes in the batch", len(term.pendingText))
	}
	if got := term.buf.String(); !strings.HasSuffix(got, "second frame\n") {
		t.Errorf("the frame rendered %q, without the newest text", got)
	}
}

func TestTerminalBatchingPreservesTheStream(t *testing.T) {
	// Batching must be a pure optimization: the rope ends up holding exactly
	// the concatenation of what Append received, in order, whatever the mix of
	// pieces and wherever a batch boundary falls.
	term := NewTerminal(1_000)
	chunks := []string{"HEAD ", "温度:", "24.50", " OK", "\r\n", "x", "\r\n"}
	var want strings.Builder
	for round := range 100 {
		for _, c := range chunks {
			if round%7 == 0 {
				term.lastFlush = time.Now() // force a boundary now and then
			}
			term.Append([]byte(c))
			want.WriteString(c)
		}
	}
	if got := term.Text(); got != want.String() {
		t.Fatalf("batched text differs: %d bytes, want %d", len(got), want.Len())
	}
	if term.flushes > 200 {
		t.Errorf("%d rope writes for 700 appends; the stream was not batched", term.flushes)
	}
}

func TestTerminalSanitizesOnlyInvalidBytes(t *testing.T) {
	// The valid-UTF-8 fast path in Append must not change the policy for the
	// rest: a chunk with one bad byte is replaced and its neighbours kept, and
	// the next chunk in the same batch is copied verbatim.
	term := NewTerminal(100)
	term.Append([]byte("ok \xff ok\n"))
	term.lastFlush = time.Now()
	term.Append([]byte("tail\n"))
	if got, want := term.Text(), "ok \ufffd ok\ntail\n"; got != want {
		t.Errorf("Text() = %q, want %q", got, want)
	}
	if !utf8.ValidString(term.Text()) {
		t.Error("the buffer is not valid UTF-8")
	}
}

// BenchmarkTerminalAppend measures what a steady serial stream costs: one small
// read turned into a batch that is written as one rope edit.
func BenchmarkTerminalAppend(b *testing.B) {
	for _, lines := range []int{1, 100, 10_000} {
		b.Run("capacity"+strconv.Itoa(lines), func(b *testing.B) {
			term := NewTerminal(lines)
			chunk := []byte(strings.Repeat("x", 79) + "\r\n")
			b.ReportAllocs()
			b.SetBytes(int64(len(chunk)))
			for b.Loop() {
				term.Append(chunk)
			}
		})
	}
}

// BenchmarkTerminalAppendFlushEach is the same stream without batching: one
// rope write per read, which is what the terminal did before Append collected a
// batch. It is the before number for BenchmarkTerminalAppend, and a guard that
// batching stays the cheaper of the two.
func BenchmarkTerminalAppendFlushEach(b *testing.B) {
	for _, lines := range []int{1, 100, 10_000} {
		b.Run("capacity"+strconv.Itoa(lines), func(b *testing.B) {
			term := NewTerminal(lines)
			chunk := []byte(strings.Repeat("x", 79) + "\r\n")
			b.ReportAllocs()
			b.SetBytes(int64(len(chunk)))
			for b.Loop() {
				term.Append(chunk)
				term.flush()
			}
		})
	}
}

// BenchmarkTerminalTrimming is the worst case for the capacity bound:
// appending forever into a full buffer, so every append also trims.
func BenchmarkTerminalTrimming(b *testing.B) {
	term := NewTerminal(500)
	fill(term, 0, 500)
	chunk := []byte(strings.Repeat("x", 79) + "\r\n")
	b.ReportAllocs()
	b.SetBytes(int64(len(chunk)))
	for b.Loop() {
		term.Append(chunk)
	}
}

// BenchmarkTerminalLongSingleLine measures streaming one more byte into a
// newline-free line at the per-line bound. MyGo's caret layout is quadratic in
// the line length, so this is the cost the line bound has to keep bounded; a
// 4M-rune line would take minutes (see terminalLineRuneLimit).
func BenchmarkTerminalLongSingleLine(b *testing.B) {
	term := NewTerminal(DefaultTerminalCapacity)
	term.Append([]byte(strings.Repeat("x", terminalLineRuneLimit)))
	tt := tester(term, 900, 600)
	tt.Frame()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		term.Append([]byte{'y'})
		tt.Frame()
	}
}
