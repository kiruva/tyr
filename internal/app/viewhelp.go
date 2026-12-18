package app

import (
	"runtime"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/kiruva/tyr/internal/syntax"
	"github.com/kiruva/tyr/internal/ui"
)

// The viewer's ? overlay. The footer names what fits on one line; this lists
// every key the viewer answers to for what is open — the JSON keys for JSON,
// m for Markdown, the tree's own keys while the tree is showing — since the
// app's ? overlay is the panes' keys and knows nothing of the viewer's.

// helpRow is one key and what it does.
type helpRow struct{ key, desc string }

// viewerHelpRows is the keys that work in the viewer right now.
func (m Model) viewerHelpRows() []helpRow {
	v := m.viewer
	if v.treeOn {
		return append(append([]helpRow{
			{"↑ ↓  k j", "a row up / down"},
			{"PgUp PgDn", "a page up / down (also ctrl+u ctrl+d)"},
			{"Home End  g G", "the top / the bottom"},
		}, macKeysRow()...),
			helpRow{"→ / ←  l / h", "open, step in / close, go to parent"},
			helpRow{"Enter Space", "open or close"},
			helpRow{"* / -", "open all below / close all"},
			helpRow{"/", "find in keys and values"},
			helpRow{"n / N", "next / previous hit"},
			helpRow{"y", "copy the row's jq path"},
			helpRow{"t", "back to the text"},
			helpRow{"e", "edit the file"},
			helpRow{"q Esc", "close the viewer"},
		)
	}

	rows := append(append([]helpRow{
		{"↑ ↓  k j", "a line up / down"},
		{"PgUp PgDn  b Space", "a page up / down"},
		{"u d", "half a page up / down"},
		{"Home End  g G", "the top / the end"},
	}, macKeysRow()...),
		helpRow{"/", "find text"},
		helpRow{"n / N", "next / previous hit"},
	)
	switch {
	case m.showingMarkdown():
		rows = append(rows, helpRow{"m", "show the source"})
	case v.lang == syntax.Markdown && !v.hex:
		rows = append(rows, helpRow{"m", "show it rendered"})
	}
	if v.lang == syntax.JSON && !v.hex {
		rows = append(rows,
			helpRow{"p", "pretty: one value to a line"},
			helpRow{"t", "a tree to fold"},
		)
	}
	if !m.showingMarkdown() {
		rows = append(rows,
			helpRow{"w", "wrap long lines"},
			helpRow{"#", "line numbers"},
		)
	}
	hex := "hex dump"
	if v.meta {
		hex = "hex dump / metadata"
	}
	return append(rows,
		helpRow{"x", hex},
		helpRow{"s", "colours"},
		helpRow{"e", "edit the file, at the line on top"},
		helpRow{"q Esc", "close (Esc clears a search first)"},
		helpRow{"?", "this list"},
	)
}

// renderViewerHelp draws the overlay over the whole screen.
func (m Model) renderViewerHelp() string {
	rows := m.viewerHelpRows()
	width := 0
	for _, r := range rows {
		width = max(width, lipgloss.Width(r.key))
	}
	lines := make([]string, 0, len(rows))
	for _, r := range rows {
		// The slash between paired keys is in the text's own colour, so it
		// does not read as the / key, which is drawn as a key.
		key := ui.HelpKey.Render(r.key)
		if r.key != "/" {
			parts := strings.Split(r.key, " / ")
			for i, p := range parts {
				parts[i] = ui.HelpKey.Render(p)
			}
			key = strings.Join(parts, " / ")
		}
		pad := strings.Repeat(" ", width+2-lipgloss.Width(r.key))
		lines = append(lines, key+pad+ui.Faint.Render(r.desc))
	}

	title := "viewer — keys"
	if m.viewer.treeOn {
		title = "viewer — tree keys"
	}
	content := lipgloss.JoinVertical(lipgloss.Left,
		ui.DialogTitle.Render(title), "", strings.Join(lines, "\n"), "", ui.Faint.Render("any key to close"))
	return overlay(m.width, m.height, ui.Dialog.Render(content))
}

// macKeysRow says where PgUp, PgDn, Home and End are on a Mac keyboard, which
// has none of them: fn and the arrows.
func macKeysRow() []helpRow {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return []helpRow{
		{"fn ↑ ↓", "PgUp PgDn on a Mac keyboard"},
		{"fn ← →", "Home End on a Mac keyboard"},
	}
}
