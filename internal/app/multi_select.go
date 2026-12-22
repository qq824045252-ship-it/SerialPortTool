package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/oneo-me/onevra/source/components"
)

// multiSelectOption is one row of a multi-select drop-down.
type multiSelectOption struct {
	Label string
	On    bool
}

// multiSelectState remembers whether a multi-select drop-down is open. It is
// owned by the model, like every other piece of view state.
type multiSelectState struct {
	Open bool
}

// multiSelectDropdown renders a compact drop-down whose popup lists every
// option with a checkbox. Clicking a row toggles it immediately and keeps the
// popup open, so a user can select all the channels they want without the list
// closing after every pick. It replaces long checkbox columns that pushed the
// axis settings off the rail.
func multiSelectDropdown(c *ui.Context, label, summary string, options []multiSelectOption, state *multiSelectState, width float32, onToggle func(index int, on bool)) {
	t := c.Theme()
	trigger := ui.ButtonBase(c).Label(label).Width(width).
		Padding(t.Space(1.5), t.Space(2.5)).Radius(t.Radius).
		Border(1, t.Border).Background(t.Surface).TextColor(t.Text).Justify(ui.Start)
	if state.Open {
		trigger.Background(t.SurfacePressed)
	} else if trigger.Hovered() {
		trigger.Background(t.SurfaceHover)
	}
	trigger.Children(func() {
		components.Text(c, summary).FontSize(11).SingleLine()
		ui.Spacer(c)
		components.Text(c, "▾").FontSize(11).TextColor(t.TextMuted).SingleLine()
	})
	if trigger.Clicked() {
		state.Open = !state.Open
	}
	components.Popover(c, trigger, &state.Open, func(panel ui.Element) {
		panel.Label(label).Width(width).Padding(6).Gap(4).Children(func() {
			if len(options) == 0 {
				components.Text(c, "暂无可选项").FontSize(10).TextColor(t.TextMuted)
				return
			}
			components.ScrollView(c, components.ScrollViewOptions{}).FillWidth().MaxHeight(280).Children(func() {
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					for i := range options {
						idx := i
						on := options[i].On
						old := on
						components.Checkbox(c, &on, options[i].Label)
						if on != old {
							onToggle(idx, on)
						}
					}
				})
			})
		})
	})
}
