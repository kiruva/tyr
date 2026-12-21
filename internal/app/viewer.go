package app

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/kiruva/tyr/internal/hexmap"
	"github.com/kiruva/tyr/internal/jsontree"
	"github.com/kiruva/tyr/internal/mdrender"
	"github.com/kiruva/tyr/internal/syntax"
	"github.com/kiruva/tyr/internal/termsafe"
	"github.com/kiruva/tyr/internal/ui"
)

// The viewer is a pager with the four things a pager is asked for: find a
// string, wrap or don't, number the lines or don't, and show me the bytes when
// the file is not text. Everything it draws is built from the bytes it was
// handed, so every toggle is a re-render rather than a re-read — including the
// hex view, which is why a binary file opens here instead of being refused.

// hexBytesPerLine is the classic sixteen; the dump is laid out around it.
const hexBytesPerLine = 16

// viewerState is one open file (or one command's output).
type viewerState struct {
	title string
	raw   []byte
	// regions is the file's structure for the hex dump's notes column, nil
	// for a format hexmap does not know.
	regions hexmap.Map
	lines   []string
	lang    syntax.Lang
	// widest is the longest of lines, in characters, so the footer can tell
	// whether w would change anything without measuring every line per frame.
	widest int

	hex     bool
	wrap    bool
	numbers bool
	colour  bool
	binary  bool
	// meta is set for an image: lines then hold its metadata report, and hex
	// switches between that and the bytes.
	meta bool
	// pretty is set while lines hold the JSON prettified; plain keeps the
	// file's own lines for when it is turned off.
	pretty bool
	plain  []string
	// tree is the JSON as a tree to fold, built the first time t asks for
	// it and kept, folds and all, while treeOn says it is the one showing.
	tree      jsontree.Model
	treeBuilt bool
	treeOn    bool
	// markdown is set while the file is shown rendered as Markdown rather
	// than as its source.
	markdown bool
	// help is set while ? has the viewer's keys up; any key puts them away.
	help bool

	// source is the file the viewer shows, for e to open in the editor; it
	// is empty for a command's output, which has none.
	source editTarget

	// laid is viewerLines' last answer. A search re-renders on every
	// keystroke, and a hex dump or a wrap of a big file is too slow to
	// rebuild twice a key. A pointer, so the value receivers can fill it.
	laid *laidLines

	// search
	input     textinput.Model
	prompting bool
	query     string
	matches   []int // indexes into the rendered lines
	current   int   // which match the cursor is on
	status    string
}

// showBytes puts content in the viewer.
func (m *Model) showBytes(title string, data []byte, lang syntax.Lang) {
	m.installViewer(newViewer(title, data, lang))
}

// newViewer lays content out for the viewer. A file that is not text opens as
// hex rather than being turned away: "not a text file" is a fact about the
// file, not a reason to refuse to look at it. It touches nothing but its
// arguments, so a file can be laid out off the UI thread.
func newViewer(title string, data []byte, lang syntax.Lang) viewerState {
	binary := isBinary(data)

	v := viewerState{
		laid:    &laidLines{},
		title:   title,
		raw:     data,
		regions: hexmap.For(data),
		lang:    lang,
		hex:     binary,
		binary:  binary,
		numbers: true,
		colour:  true,
	}
	if !binary {
		// A binary file's lines are only wanted if x leaves the hex dump,
		// and splitting a big one is most of a second (see textLines).
		v.lines = splitLines(data)
		v.widest = widestLine(v.lines)
	}
	// An image says what it carries before it shows its bytes.
	// Markdown is written to be read rendered, so that is how it opens; m
	// shows the source.
	v.markdown = lang == syntax.Markdown && !binary
	if lines, note, ok := imageReport(data); ok {
		v.lines, v.lang = lines, syntax.None
		v.meta, v.hex, v.markdown = true, false, false
		v.widest = widestLine(lines)
		v.numbers = false // a report has no line worth numbering
	} else if note != "" {
		v.status = note
	}
	return v
}

// installViewer opens the viewer on content newViewer laid out.
func (m *Model) installViewer(v viewerState) {
	m.viewer = v
	m.viewTitle = v.title
	m.refreshViewer()
	m.viewport.GotoTop()
	m.mode = modeView
}

// openViewer loads the highlighted file into the pager (see startLoad).
func (m *Model) openViewer() tea.Cmd { return m.startLoad(loadView) }

// onViewKey drives the pager.
func (m Model) onViewKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.viewer.help {
		m.viewer.help = false
		return m, nil
	}
	if m.viewer.prompting {
		return m.onViewSearchKey(msg)
	}
	if msg.String() == "?" && (!m.viewer.treeOn || !m.viewer.tree.Prompting()) {
		m.viewer.help = true
		return m, nil
	}
	if m.viewer.treeOn {
		return m.onViewTreeKey(msg)
	}
	if k := msg.String(); (k == "w" || k == "#") && m.showingMarkdown() {
		// The rendering is reflowed and has no line numbers of its own:
		// flipping either would change nothing on screen.
		m.viewer.status = "not in the rendering — m shows the source"
		return m, nil
	}

	switch msg.String() {
	case "q", "esc":
		if m.viewer.query != "" {
			m.clearViewSearch()
			return m, nil
		}
		m.closeViewer()
		return m, nil
	case "e":
		return m.editViewed()
	case "g", "home":
		m.viewport.GotoTop()
		return m, nil
	case "G", "end":
		m.viewport.GotoBottom()
		return m, nil
	case "/":
		return m.openViewSearch()
	case "n":
		m.stepMatch(1)
		return m, nil
	case "N":
		m.stepMatch(-1)
		return m, nil
	case "w":
		m.viewer.wrap = !m.viewer.wrap
		m.viewer.status = "wrap " + onOffWord(m.viewer.wrap)
		if !m.viewer.hex && !m.showingMarkdown() {
			m.refindMatches() // over the dump or the rendering, wrap changes nothing
		}
		m.refreshViewer()
		return m, nil
	case "#":
		m.viewer.numbers = !m.viewer.numbers
		m.viewer.status = "line numbers " + onOffWord(m.viewer.numbers)
		m.refreshViewer()
		return m, nil
	case "x":
		m.viewer.hex = !m.viewer.hex
		m.viewer.textLines()
		m.viewer.status = "hex " + onOffWord(m.viewer.hex)
		if m.viewer.meta && !m.viewer.hex {
			m.viewer.status = "metadata"
		}
		m.refindMatches()
		m.refreshViewer()
		return m, nil
	case "p":
		m.togglePretty()
		return m, nil
	case "t":
		m.toggleTree()
		return m, nil
	case "m":
		m.toggleMarkdown()
		return m, nil
	case "s":
		m.viewer.colour = !m.viewer.colour
		m.viewer.status = "highlighting " + onOffWord(m.viewer.colour)
		m.refreshViewer()
		return m, nil
	}

	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	return m, cmd
}

// closeViewer goes back to the panes.
func (m *Model) closeViewer() {
	m.mode = modeNormal
	m.viewer = viewerState{}
}

// editViewed opens the file being viewed in the editor — not whatever the
// pane's cursor is on now.
func (m Model) editViewed() (tea.Model, tea.Cmd) {
	if m.viewer.source.realPath == "" && m.viewer.source.archive == "" {
		m.viewer.status = "nothing to edit — this is not a file"
		return m, nil
	}
	load, line := m.loadCmd(m.viewer.source, loadEdit), m.sourceLineOnTop()
	return m, func() tea.Msg {
		msg := load()
		if loaded, ok := msg.(loadedMsg); ok {
			loaded.line = line
			return loaded
		}
		return msg
	}
}

// sourceLineOnTop is the line of the file (from 1) at the top of the window,
// for the editor to open on: the reader's place, in the source. It is 0 when
// the window's rows are not the file's lines one for one — wrapped, in hex,
// prettified, the JSON tree — and the editor opens at the top.
func (m Model) sourceLineOnTop() int {
	if m.viewer.treeOn {
		return 0 // the tree's rows are not the file's lines
	}
	top := m.viewport.YOffset
	if m.showingMarkdown() {
		_, _, srcs := m.laidOut()
		if top < len(srcs) {
			return srcs[top] + 1
		}
		return 0
	}
	if m.viewer.hex || m.viewer.wrap || m.viewer.pretty || m.viewer.meta {
		return 0
	}
	return top + 1
}

// openViewSearch puts the cursor in the search field.
func (m Model) openViewSearch() (tea.Model, tea.Cmd) {
	ti := newInput("text to find", false, 30)
	ti.SetValue(m.viewer.query)
	ti.CursorEnd()

	m.viewer.input = ti
	m.viewer.prompting = true
	m.viewer.status = ""
	return m, m.viewer.input.Focus()
}

// onViewSearchKey drives the search field, searching as it is typed.
func (m Model) onViewSearchKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "enter":
		m.viewer.prompting = false
		m.viewer.input.Blur()
		m.jumpToMatch(m.viewer.current)
		return m, nil
	case "esc":
		m.viewer.prompting = false
		m.viewer.input.Blur()
		m.clearViewSearch()
		return m, nil
	}

	var cmd tea.Cmd
	m.viewer.input, cmd = m.viewer.input.Update(msg)
	m.viewer.query = m.viewer.input.Value()
	m.findMatches()
	m.refreshViewer()
	m.jumpToMatch(m.viewer.current)
	return m, cmd
}

// clearViewSearch drops the query and its highlighting.
func (m *Model) clearViewSearch() {
	m.viewer.query = ""
	m.viewer.matches = nil
	m.viewer.current = 0
	m.viewer.status = ""
	m.refreshViewer()
}

// findMatches records which rendered lines contain the query.
func (m *Model) findMatches() {
	m.viewer.matches = nil
	m.viewer.current = 0
	if m.viewer.query == "" {
		return
	}

	if m.viewer.hex {
		// A row of the dump is ASCII through and through: lowering it never
		// changes its length.
		m.viewer.matches = hexMatches(m.viewer.raw, strings.ToLower(m.viewer.query))
	} else {
		needle := foldRunes(m.viewer.query)
		for i, line := range m.viewerLines() {
			if containsFold(line, needle) {
				m.viewer.matches = append(m.viewer.matches, i)
			}
		}
	}
	if len(m.viewer.matches) == 0 {
		m.viewer.status = "no match for " + m.viewer.query
	}
}

// refindMatches finds the hits again in a layout that has just changed: they
// are line numbers, and the old ones point into the layout that was. The
// current hit becomes the first one from the top of the window down, so n
// carries on from where the reader is.
func (m *Model) refindMatches() {
	if m.viewer.query == "" {
		return
	}
	status := m.viewer.status
	m.findMatches()
	if len(m.viewer.matches) == 0 {
		return // findMatches has said so
	}
	m.viewer.status = status
	for i, line := range m.viewer.matches {
		if line >= m.viewport.YOffset {
			m.viewer.current = i
			break
		}
	}
}

// widthShapesLines says whether the lines on screen depend on the window's
// width: wrapped text and the Markdown rendering do, the dump and plain text
// do not.
func (m Model) widthShapesLines() bool {
	return !m.viewer.hex && (m.viewer.wrap || m.showingMarkdown())
}

// stepMatch moves to the next or previous hit, wrapping around the file.
func (m *Model) stepMatch(step int) {
	if len(m.viewer.matches) == 0 {
		if m.viewer.query != "" {
			m.viewer.status = "no match for " + m.viewer.query
		}
		return
	}
	n := len(m.viewer.matches)
	m.viewer.current = (m.viewer.current + step + n) % n
	m.refreshViewer()
	m.jumpToMatch(m.viewer.current)
}

// jumpToMatch scrolls a hit into the middle of the window.
func (m *Model) jumpToMatch(index int) {
	if index < 0 || index >= len(m.viewer.matches) {
		return
	}
	line := m.viewer.matches[index]
	m.viewport.SetYOffset(max(line-m.viewport.Height/2, 0))
	m.viewer.status = fmt.Sprintf("match %d of %d", index+1, len(m.viewer.matches))
}

// refreshViewer rebuilds what the pager shows from the bytes it holds, keeping
// the scroll position so a toggle does not lose the reader's place.
func (m *Model) refreshViewer() {
	offset := m.viewport.YOffset
	if m.viewer.hex {
		// Only the rows in the window are ever drawn (see viewerBody); the
		// viewport is given as many empty lines, which is all its scrolling
		// needs to know.
		m.viewport.SetContent(strings.Repeat("\n", hexLineCount(m.viewer.raw)-1))
	} else {
		m.viewport.SetContent(strings.Join(m.renderViewerLines(), "\n"))
	}
	m.viewport.SetYOffset(offset)
}

// viewerLines is the text the viewer is searching and displaying, before any
// styling: the hex dump when it is in hex, the file's lines otherwise.
func (m Model) viewerLines() []string {
	lines, _, _ := m.laidOut()
	return lines
}

// laidOut is viewerLines with, for rendered Markdown, the kind of block each
// line came from, which is what colours it, and the source line it was drawn
// from, which is where e puts the editor's cursor.
func (m Model) laidOut() ([]string, []mdrender.Kind, []int) {
	md := m.showingMarkdown()
	if !m.viewer.hex && !m.viewer.wrap && !md {
		return m.viewer.lines, nil, nil
	}
	key := laidKey{hex: m.viewer.hex, wrap: m.viewer.wrap, pretty: m.viewer.pretty, markdown: md, width: m.textWidth()}
	if c := m.viewer.laid; c != nil && c.lines != nil && c.key == key {
		return c.lines, c.kinds, c.srcs
	}
	var lines []string
	var kinds []mdrender.Kind
	var srcs []int
	switch {
	case m.viewer.hex:
		lines = hexDump(m.viewer.raw)
	case md:
		lines, kinds, srcs = renderMarkdown(m.viewer.lines, min(key.width, markdownWidth))
	default:
		lines = wrapLines(m.viewer.lines, key.width)
	}
	if m.viewer.laid != nil {
		*m.viewer.laid = laidLines{key: key, lines: lines, kinds: kinds, srcs: srcs}
	}
	return lines, kinds, srcs
}

// laidKey is what the hex dump, the wrapping or the rendering depends on,
// beyond the bytes.
type laidKey struct {
	hex, wrap, pretty, markdown bool
	width                       int
}

type laidLines struct {
	key   laidKey
	lines []string
	kinds []mdrender.Kind
	srcs  []int
}

// renderViewerLines is viewerLines with the numbers, the highlighting and the
// search marks put on.
func (m Model) renderViewerLines() []string {
	lines, kinds, _ := m.laidOut()
	out := make([]string, 0, len(lines))

	var highlighted []string
	if kinds != nil {
		highlighted = m.styleMarkdown(lines, kinds)
	} else {
		highlighted = m.highlight(lines)
	}
	currentLine := -1
	if len(m.viewer.matches) > 0 && m.viewer.current < len(m.viewer.matches) {
		currentLine = m.viewer.matches[m.viewer.current]
	}

	width := numberWidth(len(lines))
	for i, plain := range lines {
		body := highlighted[i]
		if m.viewer.query != "" {
			// A hit is marked on the plain text: colouring inside already
			// coloured text produces neither colour reliably.
			if marked, ok := markMatches(plain, m.viewer.query, i == currentLine); ok {
				body = marked
			}
		}
		// The hex dump numbers itself, in bytes, which is the number that
		// means something there.
		if m.viewer.numbers && !m.viewer.hex && kinds == nil {
			body = ui.Gutter.Render(fmt.Sprintf("%*d │ ", width, i+1)) + body
		}
		out = append(out, body)
	}
	return out
}

// highlight colours the lines, or hands them back untouched when highlighting
// is off, the file is hex, or the language is not one it knows.
func (m Model) highlight(lines []string) []string {
	if !m.viewer.colour || m.viewer.hex || m.viewer.lang == syntax.None {
		return lines
	}

	h := syntax.New(m.viewer.lang)
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		var b strings.Builder
		for _, span := range h.Line(line) {
			b.WriteString(styleFor(span.Kind).Render(span.Text))
		}
		out = append(out, b.String())
	}
	return out
}

// styleFor maps a highlighted span onto the theme.
func styleFor(kind syntax.Kind) lipgloss.Style {
	switch kind {
	case syntax.Keyword:
		return ui.SyntaxKeyword
	case syntax.Str:
		return ui.SyntaxString
	case syntax.Comment:
		return ui.SyntaxComment
	case syntax.Number:
		return ui.SyntaxNumber
	case syntax.Heading:
		return ui.SyntaxHeading
	case syntax.Key, syntax.Name:
		return ui.SyntaxKey
	case syntax.Added:
		return ui.SyntaxAdded
	case syntax.Removed:
		return ui.SyntaxRemoved
	default:
		return lipgloss.NewStyle()
	}
}

// markMatches highlights every occurrence of the query in one line, case
// ignored. The hits are found in the line as written, never in a lowered copy:
// lowering can change a line's length (a byte that is not UTF-8 becomes a
// three-byte �, İ becomes two runes), and then a hit's place in the copy is
// not its place in the line.
func markMatches(line, query string, current bool) (string, bool) {
	style := ui.Match
	if current {
		style = ui.MatchCurrent
	}

	needle := foldRunes(query)
	var b strings.Builder
	found := false
	for {
		start, end := indexFold(line, needle)
		if start < 0 {
			if !found {
				return line, false
			}
			b.WriteString(line)
			return b.String(), true
		}
		found = true
		b.WriteString(line[:start])
		b.WriteString(style.Render(line[start:end]))
		line = line[end:]
	}
}

// containsFold says whether line holds the needle foldRunes made, case
// ignored, by the same rule markMatches marks it by.
func containsFold(line string, needle []rune) bool {
	start, _ := indexFold(line, needle)
	return start >= 0
}

// foldRunes is the query as indexFold wants it: one lowered rune for each of
// its own.
func foldRunes(query string) []rune {
	runes := []rune(query)
	for i, r := range runes {
		runes[i] = unicode.ToLower(r)
	}
	return runes
}

// indexFold is where the first hit for needle starts and ends in s, in bytes
// of s, or -1 for none. Each rune of s is lowered on its own, so a hit always
// covers whole runes of s, and a byte that is not UTF-8 is one rune that
// lowers to nothing a typed query holds.
func indexFold(s string, needle []rune) (start, end int) {
	if len(needle) == 0 {
		return -1, -1
	}
	for i := 0; i < len(s); {
		j, k := i, 0
		for k < len(needle) && j < len(s) {
			r, w := utf8.DecodeRuneInString(s[j:])
			if r == utf8.RuneError && w == 1 || unicode.ToLower(r) != needle[k] {
				break
			}
			j += w
			k++
		}
		if k == len(needle) {
			return i, j
		}
		_, w := utf8.DecodeRuneInString(s[i:])
		i += w
	}
	return -1, -1
}

// textWidth is how much room a line of the file has, after the gutter.
func (m Model) textWidth() int {
	width := m.width
	if m.viewer.numbers && !m.showingMarkdown() {
		width -= numberWidth(len(m.viewer.lines)) + 3
	}
	return max(width, 20)
}

// widestLine is the most characters in any of lines. It counts runes rather
// than cells: close enough to say whether a line runs past the window, and
// cheap enough for a big file.
func widestLine(lines []string) int {
	widest := 0
	for _, line := range lines {
		widest = max(widest, utf8.RuneCountInString(line))
	}
	return widest
}

// numberWidth is how many digits the line numbers need.
func numberWidth(lines int) int {
	width := 1
	for n := lines; n >= 10; n /= 10 {
		width++
	}
	return width
}

// splitLines breaks a file into display lines, without a trailing empty one for
// the newline every text file ends with. Control characters other than the tab
// are escaped on the way: the file is somebody else's, and an ESC in it would
// otherwise reach the terminal as the start of a command.
func splitLines(data []byte) []string {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return []string{""}
	}
	return strings.Split(termsafe.Text(text), "\n")
}

// wrapLines breaks long lines at the window's width. It wraps on the character
// rather than the word: a viewer is used on code and logs, where a column is a
// meaningful thing and a reflowed one is not.
func wrapLines(lines []string, width int) []string {
	if width < 8 {
		return lines
	}

	// Hardwrap counts display cells, so a line of wide glyphs breaks at the
	// window's edge rather than at twice it.
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if lipgloss.Width(line) <= width {
			out = append(out, line)
			continue
		}
		out = append(out, strings.Split(ansi.Hardwrap(line, width, true), "\n")...)
	}
	return out
}

// onOffWord says which way a toggle went, for the status line.
func onOffWord(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// tickViewer passes a non-key message to the search field while it is open,
// and to the pager otherwise.
func (m *Model) tickViewer(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	if m.viewer.treeOn {
		m.viewer.tree, cmd = m.viewer.tree.Tick(msg)
		return cmd
	}
	if m.viewer.prompting {
		m.viewer.input, cmd = m.viewer.input.Update(msg)
		return cmd
	}
	m.viewport, cmd = m.viewport.Update(msg)
	return cmd
}
