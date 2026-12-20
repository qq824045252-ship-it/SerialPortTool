package uikit

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestTerminalSearchAndHighlight(t *testing.T) {
	term := NewTerminal(100)
	term.Append([]byte("alpha 1\nbeta 2\nalpha 3\ngamma 4\n"))

	if err := term.SetSearch("alpha", false); err != nil {
		t.Fatal(err)
	}
	if term.SearchMatchCount() != 2 || term.SearchLine() != 0 {
		t.Fatalf("matches = %d current line = %d", term.SearchMatchCount(), term.SearchLine())
	}
	if !term.SearchNext() || term.SearchLine() != 2 {
		t.Fatalf("next match line = %d, want 2", term.SearchLine())
	}
	if !term.SearchNext() || term.SearchLine() != 0 {
		t.Fatalf("next did not wrap: line = %d", term.SearchLine())
	}
	if !term.SearchPrev() || term.SearchLine() != 2 {
		t.Fatalf("prev did not wrap: line = %d", term.SearchLine())
	}

	// Case-insensitive plain keyword.
	if err := term.SetSearch("GAMMA", false); err != nil {
		t.Fatal(err)
	}
	if term.SearchMatchCount() != 1 || term.SearchLine() != 3 {
		t.Fatalf("case-insensitive match = %d line %d", term.SearchMatchCount(), term.SearchLine())
	}
	// Regex search and invalid expression.
	if err := term.SetSearch(`alpha \d`, true); err != nil {
		t.Fatal(err)
	}
	if term.SearchMatchCount() != 2 {
		t.Fatalf("regex matches = %d, want 2", term.SearchMatchCount())
	}
	if err := term.SetSearch(`(`, true); err == nil {
		t.Fatal("invalid regex accepted")
	}
	if term.SearchError() == "" {
		t.Fatal("SearchError is empty after invalid regex")
	}
	// A valid search still works afterwards.
	if err := term.SetSearch("beta", false); err != nil {
		t.Fatal(err)
	}
	if term.SearchMatchCount() != 1 {
		t.Fatalf("matches after recovery = %d", term.SearchMatchCount())
	}

	// Highlight ranges are computed for literal and regex patterns.
	if err := term.SetHighlights([]Highlight{
		{Pattern: "alpha", Color: ui.RGB(255, 0, 0)},
		{Pattern: `\d+`, Color: ui.RGB(0, 255, 0), Regex: true},
	}); err != nil {
		t.Fatal(err)
	}
	term.RefreshMatches()
	if len(term.highlightRanges) == 0 {
		t.Fatal("no highlight ranges were computed")
	}
	if err := term.SetHighlights([]Highlight{{Pattern: "(", Regex: true}}); err == nil {
		t.Fatal("invalid highlight regex accepted")
	}
	if len(term.Highlights()) != 2 {
		t.Fatalf("invalid highlight replaced the previous set: %v", term.Highlights())
	}
}

func TestTerminalFilterAndJump(t *testing.T) {
	term := NewTerminal(300)
	var lines []byte
	for i := 0; i < 200; i++ {
		if i%50 == 0 {
			lines = append(lines, []byte("MATCH here\n")...)
		} else {
			lines = append(lines, []byte("noise line\n")...)
		}
	}
	term.Append(lines)

	if err := term.SetSearch("MATCH", false); err != nil {
		t.Fatal(err)
	}
	term.SetFilter(true)
	if !term.FilterOn() {
		t.Fatal("filter did not turn on")
	}
	got := term.FilteredText()
	if got != "MATCH here\nMATCH here\nMATCH here\nMATCH here" {
		t.Fatalf("filtered text = %q", got)
	}
	if term.Text() == got {
		t.Fatal("filter mutated the main terminal buffer")
	}
	term.SetFilter(false)
	if term.FilteredText() != term.Text() {
		t.Fatal("turning the filter off did not restore the full text")
	}

	// Jumping to a line updates the scroll state.
	tt := ui.NewTester(func(c *ui.Context) { term.View(c).Fill() }, 400, 200)
	tt.Frame()
	if err := term.SetSearch("MATCH", false); err != nil {
		t.Fatal(err)
	}
	term.SearchNext()
	tt.Frame()
	if term.scroll.Y <= 0 {
		t.Fatalf("search jump did not scroll: Y=%v MaxY=%v", term.scroll.Y, term.scroll.MaxY)
	}
	_ = time.Now
}

func TestTerminalSearchSurvivesAppend(t *testing.T) {
	term := NewTerminal(100)
	term.Append([]byte("first hit\n"))
	if err := term.SetSearch("hit", false); err != nil {
		t.Fatal(err)
	}
	term.Append([]byte("second hit\n"))
	term.RefreshMatches()
	if term.SearchMatchCount() != 2 {
		t.Fatalf("matches after append = %d, want 2", term.SearchMatchCount())
	}
}
