package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
)

// The application draws its own editorial chrome — cards, hairlines, stat
// cells and the traffic meter — because Onevra deliberately has no card,
// divider or meter component, and its layout primitives are MyGo's. Every
// color below is read from the frame theme that Model.View installs with
// theme.Apply, so this chrome follows the Onevra palette (and its dark variant)
// exactly like the Onevra components beside it. No second palette lives here.
//
// The pixel metrics (10, 12, 250, …) stay literal: they are this screen's
// layout rhythm, not its palette, and Onevra's own controls bring their
// theme-scaled spacing with them.

// renderSectionHeader renders the section title with the iconic accent left bar.
func renderSectionHeader(c *ui.Context, title string) {
	t := c.Theme()
	ui.Row(c).AlignItems(ui.Center).Gap(8).Padding(0, 0, 4, 0).Children(func() {
		ui.Box(c).Size(3, 14).Radius(2).Background(t.Accent)
		components.Text(c, title).FontSize(11).Bold().TextColor(t.TextMuted).SingleLine()
	})
}

// renderSectionCard wraps a sidebar group in an editorial card with one
// surface, one hairline border and the theme radius.
func renderSectionCard(c *ui.Context, title string, children func()) {
	t := c.Theme()
	ui.Column(c).
		Grow(0).
		Shrink(0).
		Background(t.Surface).
		Border(1, t.Border).
		Radius(t.Radius).
		Padding(10, 8).
		Gap(7).
		Children(func() {
			renderSectionHeader(c, title)
			children()
		})
}

// renderStatItem renders a 2x2 stat cell with editorial contrast: the value
// carries the caller's semantic color from the theme. The cell is deliberately
// tight — four of them plus the traffic meter must fit beside a 760-point
// window without the statistics card being clipped.
func renderStatItem(c *ui.Context, label string, val string, valCol ui.Color) {
	t := c.Theme()
	ui.Column(c).
		Grow(1).
		Background(t.Background).
		Border(1, t.Border).
		Radius(6).
		Padding(6, 8).
		AlignItems(ui.Center).
		Gap(2).
		Children(func() {
			components.Text(c, label).FontSize(10).Bold().TextColor(t.TextMuted)
			components.Text(c, val).FontSize(14).Bold().TextColor(valCol)
		})
}

// FormatBytes formats byte sizes into B, KB, MB, GB.
func FormatBytes(bytes uint64) string {
	if bytes == 0 {
		return "0 B"
	}
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := uint64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	units := []string{"KB", "MB", "GB", "TB"}
	return fmt.Sprintf("%.1f %s", float64(bytes)/float64(div), units[exp])
}
