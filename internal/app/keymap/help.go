package keymap

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/kiruva/tyr/internal/ui"
)

// Help draws the keybinding overlay, generated from the keymap — which is why
// it lives here rather than with the rest of the app's views: adding an action
// to specs is all it takes to get it listed.
//
// The scroll offset is a parameter because it is shared with the capabilities
// overlay; the two swap into each other and the root model owns the position.
func Help(k Map, width, rows, scroll int) string {
	body, more := ui.ScrollBlock(helpColumns(k, width), rows, scroll)

	header := ui.DialogTitle.Render("tyr — keys")
	footer := ui.Faint.Render("tab capabilities · any key to close")
	if more {
		footer = ui.Faint.Render("↑/↓ more · tab capabilities · any key to close")
	}
	content := lipgloss.JoinVertical(lipgloss.Left, header, "", body, "", footer)
	return ui.Dialog.Render(content)
}

// HelpHeight is how many lines the overlay's body runs to unscrolled in a
// window width cells wide, which is what bounds how far it can scroll.
func HelpHeight(k Map, width int) int { return lipgloss.Height(helpColumns(k, width)) }

// helpColumns is every bound action, grouped, in two balanced columns, or in
// one when two would not fit in a window width cells wide.
func helpColumns(k Map, width int) string {
	groups := k.groups()
	// The key column is as wide as the widest label, and a space more, so a
	// long one such as pgup/ctrl+u never runs into its description.
	keyWidth := 0
	for _, g := range groups {
		for _, b := range g.binds {
			keyWidth = max(keyWidth, lipgloss.Width(b.Help().Key))
		}
	}
	blocks := make([]string, 0, len(groups))
	for _, g := range groups {
		lines := []string{ui.HelpKey.Render(g.title)}
		for _, b := range g.binds {
			h := b.Help()
			if h.Key == "" {
				continue // unbound: nothing to press
			}
			pad := strings.Repeat(" ", keyWidth+1-lipgloss.Width(h.Key))
			lines = append(lines, "  "+styledKeys(b.Keys())+pad+ui.Faint.Render(h.Desc))
		}
		blocks = append(blocks, lipgloss.JoinVertical(lipgloss.Left, lines...))
	}
	two := ui.TwoColumns(blocks)
	if lipgloss.Width(two)+ui.Dialog.GetHorizontalFrameSize() > width {
		return ui.JoinBlocks(blocks)
	}
	return two
}

// styledKeys is keyLabel with the keys in the key colour and the slashes
// between them in the text's own, so a slash between two keys does not read as
// the / key.
func styledKeys(keys []string) string {
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = ui.HelpKey.Render(prettyKey(k))
	}
	return strings.Join(parts, "/")
}
