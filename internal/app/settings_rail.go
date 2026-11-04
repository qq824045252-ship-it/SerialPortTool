package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
)

// settingsRailWidth is the one width every instrument settings rail uses. Three
// different panels (236 sidebar, 280 chart drawer, 330 spectrum drawer) made the
// same kind of control look like three different features.
const settingsRailWidth = 320

// settingsControlWidth is the usable width inside a rail section.
const settingsControlWidth = settingsRailWidth - 60

// settingsRail is the single settings surface the instrument tabs share: a
// fixed-width scrollable column beside the plot, with a title, one line saying
// what the panel is for, and named sections. The tab's toolbar owns the
// open/close toggle; the rail never draws a second close button. Every tab keeps
// the same section order: acquisition, trigger/selection, display, measurement,
// export.
func settingsRail(c *ui.Context, title, hint string, scroll *ui.ScrollState, body func()) {
	t := c.Theme()
	ui.Column(c).Width(settingsRailWidth).Shrink(0).AlignSelf(ui.Stretch).
		Background(t.Surface).Border(1, t.Border).Radius(8).Padding(10).Gap(6).Children(func() {
		components.Text(c, title).FontSize(13).Bold().TextColor(t.Text).SingleLine()
		if hint != "" {
			components.Text(c, hint).FontSize(10).TextColor(t.TextMuted)
		}
		ui.Scroll(c).Grow(1).Fill().TrackScroll(scroll).Children(func() {
			ui.Column(c).Fill().Gap(8).Padding(0, 4, 0, 0).Children(func() {
				body()
			})
		})
	})
}

// settingsSection renders one named group inside a rail. The hint states when
// the group takes effect, so "how do I apply this" is answered where the control
// is, instead of one apply button far below unrelated fields.
func settingsSection(c *ui.Context, title, hint string, body func()) {
	t := c.Theme()
	ui.Column(c).FillWidth().Gap(6).Padding(8).
		Background(t.SurfaceHover).Border(1, t.Border).Radius(6).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			components.Text(c, title).FontSize(11).Bold().TextColor(t.Text).SingleLine()
			if hint != "" {
				ui.Spacer(c)
				components.Text(c, hint).FontSize(9).TextColor(t.TextMuted).SingleLine()
			}
		})
		body()
	})
}

// settingsLabel renders the caption above its control.
func settingsLabel(c *ui.Context, text string) {
	components.Text(c, text).FontSize(10).TextColor(c.Theme().TextMuted).SingleLine()
}

// settingsField renders a captioned text box inside a rail section.
func settingsField(c *ui.Context, caption, label string, value *string, width float32) {
	ui.Column(c).Gap(2).Children(func() {
		settingsLabel(c, caption)
		components.TextBox(c, value, components.TextBoxOptions{}).Width(width).Label(label)
	})
}

// settingsSelect renders a captioned drop-down. Two selects side by side must
// each keep their own caption, or a caption and a trigger share one row and both
// are truncated to a dash.
func settingsSelect(c *ui.Context, caption, label string, value *string, options []string, width float32) {
	ui.Column(c).Gap(2).Children(func() {
		settingsLabel(c, caption)
		selectField(c, value, options, label).Width(width)
	})
}

// settingsNote renders the contract line of a group: units, ranges, caveats.
func settingsNote(c *ui.Context, text string) {
	components.Text(c, text).FontSize(10).TextColor(c.Theme().TextMuted)
}

// settingsAction renders a full-width action at the end of a group.
func settingsAction(c *ui.Context, label string, primary bool, fn func()) {
	kind := components.ButtonSecondary
	if primary {
		kind = components.ButtonPrimary
	}
	if components.Button(c, label, kind).Width(settingsControlWidth).Clicked() {
		fn()
	}
}

// settingsToggleLabel renders the toolbar toggle of a rail with one spelling on
// every tab.
func settingsToggleLabel(open bool) string {
	if open {
		return "设置 ▴"
	}
	return "设置 ▾"
}
