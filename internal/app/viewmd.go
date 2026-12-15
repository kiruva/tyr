package app

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/kiruva/tyr/internal/mdrender"
	"github.com/kiruva/tyr/internal/syntax"
	"github.com/kiruva/tyr/internal/ui"
)

// The viewer's Markdown switch. m shows the file rendered — headings
// underlined, paragraphs reflowed to the window, tables lined up — and m again
// shows the source. Like p and t it is a way of looking: the file is not
// touched, and e edits it as it is.

// markdownWidth is as wide as rendered Markdown gets: prose much wider than
// this is hard to read, however wide the window.
const markdownWidth = 120

// toggleMarkdown switches between the source and the rendered document.
func (m *Model) toggleMarkdown() {
	v := &m.viewer
	if v.lang != syntax.Markdown {
		v.status = "markdown is for .md files"
		return
	}
	if v.hex || v.meta {
		v.status = "markdown is for text"
		return
	}
	v.markdown = !v.markdown
	v.status = "markdown"
	if !v.markdown {
		v.status = "source"
	}

	// The hits were lines of the layout that has just been swapped out, and a
	// scroll position in one means nothing in the other.
	status := v.status
	m.findMatches()
	if len(v.matches) > 0 || v.query == "" {
		v.status = status
	}
	m.refreshViewer()
	m.viewport.GotoTop()
}

// showingMarkdown says whether the viewer is drawing rendered Markdown. The
// hex dump wins over it, so x still shows the bytes.
func (m Model) showingMarkdown() bool { return m.viewer.markdown && !m.viewer.hex }

// renderMarkdown lays the file's lines out as a document width cells wide.
func renderMarkdown(lines []string, width int) ([]string, []mdrender.Kind, []int) {
	laid := mdrender.Render(lines, width)
	texts := make([]string, len(laid))
	kinds := make([]mdrender.Kind, len(laid))
	srcs := make([]int, len(laid))
	for i, l := range laid {
		texts[i], kinds[i], srcs[i] = l.Text, l.Kind, l.Src
	}
	return texts, kinds, srcs
}

// styleMarkdown colours each rendered line by the block it came from, or
// hands the lines back plain when highlighting is off.
func (m Model) styleMarkdown(lines []string, kinds []mdrender.Kind) []string {
	if !m.viewer.colour {
		return lines
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = markdownStyle(kinds[i]).Render(line)
	}
	return out
}

// markdownStyle maps a kind of block onto the theme. The theme's heading style
// underlines, which suits the source; in the rendering the first two levels
// have a line drawn under them already, so they take its colour without it.
// The deeper levels are set apart from those by having no colour or weight:
// underlined in the text's own.
func markdownStyle(kind mdrender.Kind) lipgloss.Style {
	switch kind {
	case mdrender.Heading:
		return ui.SyntaxHeading.UnsetUnderline()
	case mdrender.Subheading:
		return lipgloss.NewStyle().Underline(true)
	case mdrender.Code:
		return ui.SyntaxString
	case mdrender.Quote:
		return ui.SyntaxComment
	case mdrender.Rule:
		return ui.Gutter
	default:
		return lipgloss.NewStyle()
	}
}
