package app

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/kiruva/tyr/internal/app/keymap"
	"github.com/kiruva/tyr/internal/fileops"
	"github.com/kiruva/tyr/internal/fsutil"
	"github.com/kiruva/tyr/internal/rename"
	"github.com/kiruva/tyr/internal/syntax"
	"github.com/kiruva/tyr/internal/termsafe"
	"github.com/kiruva/tyr/internal/trash"
	"github.com/kiruva/tyr/internal/ui"
)

// View implements tea.Model. Every frame goes through termsafe.Frame on its way
// out: names, paths, file contents and error text all come from outside, and a
// render path that forgot to escape one must still not be able to hand the
// terminal a command.
func (m Model) View() string {
	return termsafe.Frame(m.render())
}

// render draws the screen for the mode the app is in.
func (m Model) render() string {
	if m.width == 0 || m.height == 0 {
		return "loading…"
	}

	body := lipgloss.JoinHorizontal(
		lipgloss.Top,
		m.panes[0].View(m.active == 0),
		m.panes[1].View(m.active == 1),
	)
	base := lipgloss.JoinVertical(lipgloss.Left, body, m.statusBar())

	md := m.modal()
	switch {
	case md.view == nil:
		return base
	case md.fullScreen:
		return md.view(m)
	default:
		return overlay(m.width, m.height, md.view(m))
	}
}

// overlayRows is how many lines of a full-height overlay fit on the terminal,
// after the border, the padding, the header and the footer have had theirs.
func (m Model) overlayRows() int {
	return max(m.height-8, 3)
}

// renderViewer draws the read-only pager full-screen: what is open and how it
// is being shown along the top, what can be done to it along the bottom.
func (m Model) renderViewer() string {
	if m.viewer.help {
		return m.renderViewerHelp()
	}
	right := m.viewerFlags()
	left := " view · " + ui.TruncTail(m.viewTitle, max(m.width-lipgloss.Width(right)-10, 8))
	header := ui.StatusBar.Width(m.width).Render(left + spacer(m.width, left, right) + right)

	body := m.viewerBody()
	if m.viewer.treeOn {
		body = m.viewer.tree.View(m.width, m.viewport.Height)
	}
	return lipgloss.JoinVertical(lipgloss.Left, header, body, m.viewerFooter())
}

// viewerFlags says which of the pager's switches are on, and what the file is
// being highlighted as.
func (m Model) viewerFlags() string {
	if m.viewer.treeOn {
		return "tree "
	}
	if m.showingMarkdown() {
		return "markdown "
	}
	var on []string
	if m.viewer.hex {
		on = append(on, "hex")
	} else if m.viewer.meta {
		on = append(on, "metadata")
	}
	if m.viewer.pretty && !m.viewer.hex {
		on = append(on, "pretty")
	}
	if m.viewer.wrap {
		on = append(on, "wrap")
	}
	if m.viewer.numbers && !m.viewer.hex {
		on = append(on, "numbers")
	}
	if m.viewer.colour && !m.viewer.hex && m.viewer.lang != syntax.None {
		on = append(on, m.viewer.lang.String())
	}
	if len(on) == 0 {
		return " "
	}
	return strings.Join(on, " · ") + " "
}

// viewerFooter is the search field, whatever the pager has to say, or the
// keys. Over the tree, the right-hand side is the path of the cursor's row.
func (m Model) viewerFooter() string {
	tree := m.viewer.treeOn
	if m.viewer.prompting || tree && m.viewer.tree.Prompting() {
		left := " find: " + m.viewer.input.View()
		right := "enter keep · esc clear"
		if tree {
			left, right = " find: "+m.viewer.tree.InputView(), "enter find · esc cancel"
		}
		return ui.StatusBar.Width(m.width).Render(left + spacer(m.width, left, right) + right)
	}

	right := fmt.Sprintf("%3.0f%% ", m.viewport.ScrollPercent()*100)
	if tree {
		right = ui.TruncTail(m.viewer.tree.Path(), max(m.width/2, 8)) + " "
	}
	room := max(m.width-lipgloss.Width(right)-1, 8)
	if m.viewer.status != "" {
		left := " " + ui.TruncTail(m.viewer.status, room-1)
		return ui.NoticeBar.Width(m.width).Render(left + spacer(m.width, left, right) + right)
	}

	return hintBar(m.width, fitHints(m.viewerHints(), room), right)
}

// footHint is one key in a footer, what it does, and how long it holds on when
// the window is too narrow for them all: the lowest rank goes first. ? help and
// q close never go — ? lists everything the footer has had to leave out.
type footHint struct {
	key, does string
	rank      int
}

const alwaysShown = 99

// viewerHints is the viewer's footer for what is showing, in the order shown:
// searching, the other ways to look at the file, how this one is drawn, and
// what to do with it. A key is offered only where pressing it would change
// something, and the views say what they switch to. Kept longest when room
// runs out: e edit, then / find, n next, the views, w, s and #.
func (m Model) viewerHints() []footHint {
	v := m.viewer
	hints := []footHint{{"?", "help", alwaysShown}}
	if v.treeOn {
		return append(hints, footHint{"/", "find", 8}, footHint{"t", "text", 9},
			footHint{"←/→", "fold", 7}, footHint{"*", "open all", 5}, footHint{"-", "close all", 4},
			footHint{"y", "copy path", 6}, footHint{"q", "close", alwaysShown})
	}

	hints = append(hints, footHint{"/", "find", 8})
	if len(v.matches) > 1 {
		hints = append(hints, footHint{"n", "next", 7})
	}

	md := m.showingMarkdown()
	switch {
	case md:
		hints = append(hints, footHint{"m", "source", 6})
	case v.hex || v.meta:
		// m, p and t work on the text, so they wait until x brings it back.
	case v.lang == syntax.Markdown:
		hints = append(hints, footHint{"m", "render", 6})
	case v.lang == syntax.JSON:
		pretty := "pretty"
		if v.pretty {
			pretty = "as written"
		}
		hints = append(hints, footHint{"p", pretty, 6}, footHint{"t", "tree", 6})
	}
	hints = append(hints, footHint{"x", m.xShows(), 5})

	text := !v.hex && !md
	if text && (v.wrap || v.widest > m.textWidth()) {
		hints = append(hints, footHint{"w", "wrap", 4})
	}
	if text && !v.meta {
		hints = append(hints, footHint{"#", "numbers", 2})
	}
	if md || text && v.lang != syntax.None {
		hints = append(hints, footHint{"s", "colour", 3})
	}

	if v.source.realPath != "" || v.source.archive != "" {
		hints = append(hints, footHint{"e", "edit", 9})
	}
	return append(hints, footHint{"q", "close", alwaysShown})
}

// xShows is what x would show: the bytes, or what they were shown as
// before — an image's metadata, the rendered Markdown, or the text.
func (m Model) xShows() string {
	switch {
	case !m.viewer.hex:
		return "hex"
	case m.viewer.meta:
		return "metadata"
	case m.viewer.markdown:
		return "rendered"
	}
	return "text"
}

// hintsWidth is how many cells the hints take, with " · " between them.
func hintsWidth(hints []footHint) int {
	w := 0
	for i, h := range hints {
		if i > 0 {
			w += 3
		}
		w += lipgloss.Width(h.key) + 1 + lipgloss.Width(h.does)
	}
	return w
}

// fitHints leaves out the lowest-ranked hints, the last of them first, until
// the rest fit in room cells after a leading space.
func fitHints(hints []footHint, room int) []footHint {
	hints = append([]footHint(nil), hints...)
	for 1+hintsWidth(hints) > room {
		drop := -1
		for i, h := range hints {
			if h.rank < alwaysShown && (drop < 0 || h.rank <= hints[drop].rank) {
				drop = i
			}
		}
		if drop < 0 {
			break
		}
		hints = append(hints[:drop], hints[drop+1:]...)
	}
	return hints
}

// hintBar draws a bottom bar width cells wide: the hints on the left, each key
// picked out from what it does, and right pushed against the edge. Every piece
// carries the bar's colours itself, since a styled key inside a styled line
// would end the line's background where the key ends.
func hintBar(width int, hints []footHint, right string) string {
	bar := ui.StatusBar
	var b strings.Builder
	b.WriteString(bar.Render(" "))
	for i, h := range hints {
		if i > 0 {
			b.WriteString(bar.Render(" · "))
		}
		b.WriteString(ui.BarKey.Render(h.key))
		b.WriteString(bar.Render(" " + h.does))
	}
	left := b.String()
	if lipgloss.Width(left)+lipgloss.Width(right) > width {
		// Narrower than even the hints that always stay: plain, and cut.
		plain := ui.TruncHead(" "+hintsText(hints), max(width-lipgloss.Width(right)-1, 1))
		return bar.Width(width).Render(plain + spacer(width, plain, right) + right)
	}
	return left + bar.Render(spacer(width, left, right)+right)
}

// hintsText is the hints as plain text.
func hintsText(hints []footHint) string {
	parts := make([]string, len(hints))
	for i, h := range hints {
		parts[i] = h.key + " " + h.does
	}
	return strings.Join(parts, " · ")
}

// renderEditor draws the editor full-screen.
func (m Model) renderEditor() string {
	name := m.edit.title
	if m.editor.Dirty() {
		name += " *"
	}
	header := ui.StatusBar.Width(m.width).Render(" edit · " + ui.TruncTail(name, m.width-8))

	hint := " ^S save · ^O save as · ^Q quit · ^F find · ^R replace · ^L line · ^/ comment · ^T tools"
	switch {
	case m.editAs.on:
		hint = m.saveAsHint()
	case m.editJSON:
		hint = editJSONHint()
	case m.editStatus != "":
		hint = " " + termsafe.Line(m.editStatus)
	}
	line, col := m.editor.Cursor()
	where := fmt.Sprintf("%s · Ln %d, Col %d ", syntax.Label(m.edit.title, m.editor.FirstLine()), line, col)
	hint = ui.TruncHead(hint, m.width-lipgloss.Width(where)-1)
	footer := ui.StatusBar.Width(m.width).Render(hint + spacer(m.width, hint, where) + where)
	return lipgloss.JoinVertical(lipgloss.Left, header, m.editor.View(), footer)
}

// overlay centers a modal box on a blank screen of the given size.
func overlay(w, h int, dialog string) string {
	return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, dialog)
}

func (m Model) statusBar() string {
	if m.mode == modeFilter {
		return m.renderFilterBar()
	}
	if m.errText != "" {
		return ui.ErrorBar.Width(m.width).Render(" " + barText(m.errText, m.width-1))
	}
	if m.noticeText != "" {
		return ui.NoticeBar.Width(m.width).Render(" " + ui.TruncTail(m.noticeText, m.width-1))
	}

	p := &m.panes[m.active]
	left := p.Title()

	if m.mode == modeAddress {
		return pathBar(m.width, left, "enter go · tab complete · esc cancel")
	}

	if p.Loading() {
		return pathBar(m.width, left, "connecting…")
	}

	right := fmt.Sprintf("%d items", len(p.Entries))
	if n := p.SelectedCount(); n > 0 {
		right += fmt.Sprintf(" · %d selected", n)
	}
	if f := p.Filter(); f != "" {
		right += " · filter:" + ui.TruncTail(f, 16)
	}
	right += fmt.Sprintf(" · sort:%s", p.SortModeLabel())
	if p.HiddenShown() {
		right += " · hidden"
	}
	hints := []footHint{{"?", "help", alwaysShown}}
	if k := keymap.FirstKey(m.keys.Address); k != "" {
		hints = []footHint{{k, "go to", 0}, hints[0]}
	}
	// The hints go first when the bar is short of room: the path and the
	// counts are what it is for.
	for len(hints) > 1 && lipgloss.Width(left)+lipgloss.Width(right)+3+hintsWidth(hints) > m.width {
		hints = hints[1:]
	}
	// A path too long for what is left is cut at its front, keeping the
	// folder it ends in: wrapped, the bar would push the panes up a line.
	if room := m.width - lipgloss.Width(right) - 3 - hintsWidth(hints) - 1; lipgloss.Width(left) > room {
		left = ui.TruncTail(left, max(room, 1))
	}
	info := ui.StatusBar.Render(left + spacer(m.width-3-hintsWidth(hints), left, right) + right + " · ")
	var b strings.Builder
	for i, h := range hints {
		if i > 0 {
			b.WriteString(ui.StatusBar.Render(" · "))
		}
		b.WriteString(ui.BarKey.Render(h.key) + ui.StatusBar.Render(" "+h.does))
	}
	return info + b.String()
}

// pathBar is a one-line bar width cells wide: a path on the left, cut at its
// front when it is too long, keeping the folder it ends in, and right pushed
// against the edge. Wrapped, the bar would push the panes up a line or more.
func pathBar(width int, path, right string) string {
	// In a narrow window the path keeps at least half the bar: the hint is cut
	// first, since the path is what the bar is for.
	right = ui.TruncHead(right, max(width-1-min(lipgloss.Width(path), width/2), 1))
	if room := width - lipgloss.Width(right) - 1; lipgloss.Width(path) > room {
		path = ui.TruncTail(path, max(room, 1))
	}
	return ui.StatusBar.Width(width).Render(path + spacer(width, path, right) + right)
}

// barText fits an error to the one line the status bar has. Errors carry text
// from outside — a remote's stderr, a tool's complaint, the name that failed —
// so it is escaped (TruncHead does that), and its lines are joined into one: a
// multi-line message would push the panes up off the screen. The front is kept
// when it is cut, since that is where an error says what went wrong.
func barText(s string, width int) string {
	lines := strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' })
	return ui.TruncHead(strings.Join(lines, " · "), width)
}

// spacer is the filler that pushes right up against the edge of a bar of the
// given total width, never closing the gap entirely.
func spacer(total int, left, right string) string {
	pad := total - lipgloss.Width(left) - lipgloss.Width(right)
	if pad < 1 {
		pad = 1
	}
	return strings.Repeat(" ", pad)
}

func (m Model) renderConfirm() string {
	j := m.pending
	n := len(j.Srcs)

	var title, body string
	switch j.Op {
	case fileops.OpDelete:
		if m.undoing {
			title = ui.Danger.Render(fmt.Sprintf("Remove %d copied %s?", n, items(n)))
			body = "The trash cannot take them, so they are deleted for good."
			break
		}
		title = ui.Danger.Render(fmt.Sprintf("Delete %d %s?", n, items(n)))
		body = "This cannot be undone."
	case fileops.OpTrash:
		if m.undoing {
			title = ui.DialogTitle.Render(fmt.Sprintf("Remove %d copied %s?", n, items(n)))
			body = "They go to the trash → " + ui.TruncTail(fsutil.Tilde(trash.Describe()), 30)
			break
		}
		title = ui.DialogTitle.Render(fmt.Sprintf("Move %d %s to the trash?", n, items(n)))
		body = "→ " + ui.TruncTail(fsutil.Tilde(trash.Describe()), 44) + "\n" + ui.Faint.Render("ctrl+z puts it back · D deletes for good")
	case fileops.OpRestore:
		title = ui.DialogTitle.Render("Restore from the trash")
		body = "put " + termsafe.Line(trash.Label(j.Trash)) + " back"
	case fileops.OpSync:
		toRight, toLeft := syncDirections(j.Pairs, j.Dest)
		title = ui.DialogTitle.Render("Synchronize " + syncLabel(j))
		body = fmt.Sprintf("%d → right\n%d ← left", toRight, toLeft) + "\n" +
			ui.Faint.Render("files in the way are replaced")
	case fileops.OpMovePairs:
		title = ui.DialogTitle.Render(fmt.Sprintf("Move %d %s back", len(j.Pairs), items(len(j.Pairs))))
		body = "→ " + ui.TruncTail(fsutil.Tilde(j.Dest), 44)
	case fileops.OpPack:
		title = ui.DialogTitle.Render(fmt.Sprintf("Pack %d %s", n, items(n)))
		body = "→ " + ui.TruncTail(fsutil.Tilde(j.Out), 44) + "\n" + ui.Faint.Render(packSummary(j.Pack))
		if j.Pack.Weak() {
			body += "\n" + ui.Danger.Render("ZipCrypto is weak — install p7zip for AES-256")
		}
	case fileops.OpConvert:
		title = ui.DialogTitle.Render(fmt.Sprintf("Convert %d %s", n, items(n)))
		body = "→ " + ui.TruncTail(fsutil.Tilde(j.Dest), 44)
		if j.Convert.Encoder != "" {
			body += "\n" + ui.Faint.Render(j.Convert.Summary())
		}
		if j.Convert.Images {
			body += "\n" + ui.Faint.Render(j.Convert.ImageSummary())
		}
		if m.convertInPlace {
			body += "\n" + ui.Danger.Render("Images are stripped in place: the originals are") +
				"\n" + ui.Danger.Render("overwritten, and ctrl+z cannot bring the metadata back.")
		}
	case fileops.OpRotate:
		// Only an undo asks first; a turn from the dialog just happens.
		title = ui.DialogTitle.Render(fmt.Sprintf("Turn %d %s back", n, images(n)))
		body = termsafe.Line(j.Turn.String())
	case fileops.OpChmod:
		title = ui.Danger.Render("Change permissions of everything in " + termsafe.Line(ui.TruncHead(filepath.Base(j.Srcs[0]), 30)) + "?")
		body = fmt.Sprintf("folders → %04o\nfiles → %04o, or %04o if they run",
			fileops.TreeDirMode(j.Mode), fileops.TreeFileMode(j.Mode, 0), fileops.TreeFileMode(j.Mode, 0o100)) +
			"\n" + ui.Faint.Render("This cannot be undone.")
	case fileops.OpUnpack:
		title = ui.DialogTitle.Render(fmt.Sprintf("Unpack %d %s", n, archives(n)))
		body = "→ " + ui.TruncTail(fsutil.Tilde(j.Dest), 44)
	case fileops.OpUnwrap:
		title = ui.DialogTitle.Render(fmt.Sprintf("Unpack %d %s here", n, archives(n)))
		body = "→ " + ui.TruncTail(fsutil.Tilde(j.Dest), 44)
	case fileops.OpDownload:
		title = ui.DialogTitle.Render(fmt.Sprintf("Download %d %s", n, items(n)))
		body = "from " + ui.TruncTail(j.Host.String(), 44) + "\n→ " + ui.TruncTail(fsutil.Tilde(j.Dest), 44)
		if j.Move {
			body += "\n" + ui.Danger.Render("The originals are removed from the host.")
		}
	case fileops.OpUpload:
		title = ui.DialogTitle.Render(fmt.Sprintf("Upload %d %s", n, items(n)))
		body = "→ " + ui.TruncTail(j.Host.Display(j.Dest), 44) +
			"\n" + ui.Faint.Render("existing files there are replaced")
		if j.Move {
			body += "\n" + ui.Danger.Render("The local originals are removed.")
		}
	case fileops.OpRemoteCopy:
		verb := "Copy"
		if j.Move {
			verb = "Move"
		}
		title = ui.DialogTitle.Render(fmt.Sprintf("%s %d %s on %s", verb, n, items(n), j.Host.String()))
		body = "→ " + ui.TruncTail(j.Dest, 44) // on the host, where ~ is not this home
	case fileops.OpRemoteDelete:
		title = ui.Danger.Render(fmt.Sprintf("Delete %d %s on %s?", n, items(n), j.Host.String()))
		body = "This cannot be undone."
	case fileops.OpRename:
		sum := rename.Summarize(j.Renames)
		title = ui.DialogTitle.Render(fmt.Sprintf("Rename %d %s", sum.Renamed, items(sum.Renamed)))
		body = "in " + ui.TruncTail(fsutil.Tilde(j.Dest), 44)
		if sum.Conflicts > 0 {
			body += "\n" + ui.Faint.Render(fmt.Sprintf("%d blocked %s skipped", sum.Conflicts, items(sum.Conflicts)))
		}
		body += "\n" + ui.Faint.Render("ctrl+z puts it back")
	case fileops.OpRenameUndo:
		plan := rename.Applicable(j.Renames)
		title = ui.DialogTitle.Render("Undo rename")
		body = "put " + termsafe.Line(rename.UndoLabel(plan)) + " back\n" + ui.Faint.Render("in "+ui.TruncTail(j.Dest, 40))
		if skipped := rename.Summarize(j.Renames).Conflicts; skipped > 0 {
			body += "\n" + ui.Faint.Render(fmt.Sprintf("%d %s cannot be put back", skipped, items(skipped)))
		}
	case fileops.OpAddToArchive:
		verb := "Add"
		if j.Move {
			verb = "Move"
		}
		title = ui.DialogTitle.Render(fmt.Sprintf("%s %d %s into archive", verb, n, items(n)))
		dest := filepath.Base(j.Dest)
		if j.VDir != "" {
			dest += "/" + j.VDir
		}
		body = "→ " + ui.TruncTail(dest+"/", 44)
	default: // copy / move
		title = ui.DialogTitle.Render(fmt.Sprintf("%s %d %s", j.Op, n, items(n)))
		body = "→ " + ui.TruncTail(fsutil.Tilde(j.Dest), 44)
	}
	if m.undoing {
		if label := m.undoLabel(); label != "" {
			body += "\n" + ui.Faint.Render("undoing the "+termsafe.Line(label))
		}
		if m.undoLeft > 0 {
			body += "\n" + ui.Faint.Render(countLabel(m.undoLeft)+" changed since — left alone")
		}
	}
	if m.willOverwrite {
		body += "\n" + ui.Danger.Render("Existing files will be overwritten.")
	}

	prompt := ui.DialogHint.Render("y") + " confirm    " + ui.DialogHint.Render("n") + " cancel"
	content := lipgloss.JoinVertical(lipgloss.Left, title, "", body, "", prompt)
	return ui.Dialog.Render(content)
}

func (m Model) renderProgress() string {
	p := m.progress
	title := ui.DialogTitle.Render(m.pending.Op.Present() + "…")
	// A job stops between files, and an archive tool stops when it is killed, so
	// there is a moment where the answer is "asked, not done yet". Saying so
	// beats a dialog that looks like it ignored the key.
	foot := ui.DialogHint.Render("esc") + ui.Faint.Render(" stop")
	if m.cancelling {
		title = ui.DialogTitle.Render("Stopping…")
		foot = ui.Faint.Render("finishing what is in hand")
	}

	var line string
	if p.Total > 0 {
		// The part of the item in hand counts too, so the overall bar creeps
		// forward with it rather than jumping once per file.
		line = progressBar(p.Done*1000+int(p.Part*1000), p.Total*1000, 30) + fmt.Sprintf("  %d / %d", p.Done, p.Total)
	} else {
		// Total unknown (e.g. 7z/rar): show a static bar and a running count.
		line = ui.BarEmpty.Render(strings.Repeat("░", 30)) + fmt.Sprintf("  %d %s", p.Done, items(p.Done))
	}
	cur := ui.Faint.Render(ui.TruncTail(p.Current, 44))
	rows := []string{title, "", line, cur}

	// A job that knows how far into the current item it is gets a second bar
	// for it, under the name: one long file otherwise looks like a hang.
	if p.PartLabel != "" {
		part := ui.Faint.Render("  " + p.PartLabel)
		if p.Part > 0 {
			part = progressBar(int(p.Part*1000), 1000, 30) + part
		} else {
			part = ui.BarEmpty.Render(strings.Repeat("░", 30)) + part
		}
		rows = append(rows, part)
	}
	rows = append(rows, "", foot)
	content := lipgloss.JoinVertical(lipgloss.Left, rows...)
	return ui.Dialog.Render(content)
}

func progressBar(done, total, width int) string {
	if total <= 0 {
		total = 1
	}
	filled := done * width / total
	if filled > width {
		filled = width
	}
	if filled < 0 {
		filled = 0
	}
	return ui.BarFilled.Render(strings.Repeat("█", filled)) +
		ui.BarEmpty.Render(strings.Repeat("░", width-filled))
}

func items(n int) string {
	if n == 1 {
		return "item"
	}
	return "items"
}

func images(n int) string {
	if n == 1 {
		return "image"
	}
	return "images"
}

func archives(n int) string {
	if n == 1 {
		return "archive"
	}
	return "archives"
}
