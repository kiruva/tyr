package app

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/kiruva/tyr/internal/fsutil"
	"github.com/kiruva/tyr/internal/pane"
	"github.com/kiruva/tyr/internal/termsafe"
	"github.com/kiruva/tyr/internal/ui"
)

// propsLabelW is the label column in the properties dialog.
const propsLabelW = 12

// renderProps draws what the entry is, above the one field that can change it.
func (m Model) renderProps() string {
	s := m.props
	info := s.info

	// A regular file says what it holds, from its own bytes. A name the file
	// carries (a gzip's, say) goes to the screen with it, so it is made safe.
	kind := entryKind(info)
	if s.kind != "" {
		kind = ui.TruncHead(termsafe.Line(s.kind), contentWidth-propsLabelW)
	}
	lines := []string{
		ui.DialogTitle.Render(ui.TruncTail(s.name, contentWidth)),
		ui.Faint.Render(ui.TruncTail(fsutil.Tilde(s.path), contentWidth)),
		"",
		propsRow("type", kind),
	}
	// What more the file's bytes say, on a row of its own so the type row
	// stays short; a row only when there is something to say.
	if s.details != "" {
		lines = append(lines, propsRow("details", ui.TruncHead(termsafe.Line(s.details), contentWidth-propsLabelW)))
	}

	if s.link != "" {
		lines = append(lines, propsRow("links to", ui.TruncTail(s.link, contentWidth-propsLabelW)))
	}
	if info.IsDir() {
		lines = append(lines, propsRow("size", dirSizeLabel(m)))
	} else {
		lines = append(lines, propsRow("size", fmt.Sprintf("%s  (%d bytes)", pane.HumanSize(info.Size()), info.Size())))
	}

	lines = append(lines, propsRow("modified", info.ModTime().Format("2006-01-02 15:04:05")))
	if s.owner != "" {
		lines = append(lines, propsRow("owner", s.owner+":"+s.group))
	}
	if s.links > 1 {
		lines = append(lines, propsRow("hard links", fmt.Sprintf("%d", s.links)))
	}
	lines = append(lines, propsRow("mode", info.Mode().String()))

	lines = append(lines, "", propsModeRow(m))
	if info.IsDir() {
		lines = append(lines, propsRecursiveRow(m))
	}

	if s.status != "" {
		lines = append(lines, "", ui.Danger.Render(ui.TruncTail(s.status, contentWidth)))
	}
	lines = append(lines, "",
		ui.DialogHint.Render("enter")+" apply    "+ui.DialogHint.Render("esc")+" close")

	return ui.Dialog.Width(dialogWidth).Render(lipgloss.JoinVertical(lipgloss.Left, lines...))
}

// propsRow is one read-only fact.
func propsRow(label, value string) string {
	return ui.Faint.Render(ui.PadRight(label, propsLabelW)) + value
}

// propsModeRow is the editable field, octal or symbolic, with what the typed
// value comes to once it differs from what the entry has.
func propsModeRow(m Model) string {
	label := ui.PadRight("permissions", propsLabelW)
	if m.props.focus == propsFieldMode {
		label = ui.HelpKey.Render(label)
		return label + ui.AddrEdit.Width(10).Render(m.props.mode.View()) + propsModePreview(m)
	}
	return ui.Faint.Render(label) + m.props.mode.View() + propsModePreview(m)
}

// propsModePreview is "→ 0755 rwxr-xr-x" for a value that parses and changes
// something, so +x shows what it does before Enter.
func propsModePreview(m Model) string {
	typed := strings.TrimSpace(m.props.mode.Value())
	if typed == m.props.orig {
		return ""
	}
	perm, err := parseMode(typed, m.props.info.Mode(), m.props.info.IsDir())
	if err != nil {
		return ""
	}
	return ui.Faint.Render(fmt.Sprintf("  → %04o %s", uint32(perm), (perm & 0o777).String()[1:]))
}

// propsRecursiveRow is the switch a directory gets.
func propsRecursiveRow(m Model) string {
	box := "[ ]"
	if m.props.recursive {
		box = "[×]"
	}
	row := box + " apply to everything inside"
	if m.props.focus == propsFieldRecursive {
		return ui.Cursor.Render("▸ " + row)
	}
	return "  " + row
}

// dirSizeLabel is the measured total when the pane has one, and how to get it
// when it does not.
func dirSizeLabel(m Model) string {
	p := &m.panes[m.props.paneIdx]
	if cur, ok := p.Current(); ok && p.DirSizeKnown(cur.Name) {
		for _, e := range p.Entries {
			if e.Name == cur.Name && e.HasSize {
				return pane.HumanSize(e.Size)
			}
		}
	}
	return ui.Faint.Render("not measured — space or = measures it")
}
