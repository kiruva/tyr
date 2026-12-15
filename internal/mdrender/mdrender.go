// Package mdrender lays Markdown out for reading in the viewer: headings
// underlined, paragraphs reflowed to the window, bullets drawn, tables lined
// up, and the punctuation that only marks emphasis taken away.
//
// It is not a CommonMark parser, any more than the highlighter is a language
// parser. It reads a document a line at a time, the way its writer laid it
// out, and handles the shapes READMEs and manuals are made of: ATX and setext
// headings, paragraphs, bullet and numbered lists, block quotes, fenced and
// indented code, tables, rules and HTML comments. Anything it does not
// recognise is shown as a paragraph, which is to say as text.
//
// Its output is plain lines, each with the kind of block it came from, so the
// caller can colour a line as a whole and search the text as it reads.
package mdrender

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Kind is the sort of block a rendered line belongs to.
type Kind int

const (
	Text       Kind = iota // a paragraph, a list item, a table row
	Heading                // a first or second level heading, its underline, a table's header row
	Subheading             // a heading of the third level or deeper, which has no underline drawn
	Code                   // a line of a code block
	Quote                  // a line of a block quote
	Rule                   // a horizontal rule, a table's header separator
)

// Line is one line of the rendered document.
type Line struct {
	Text string
	Kind Kind
	// Src is the line of the source it was drawn from, counted from 0: for a
	// paragraph, a list item or a table, the line its block starts on.
	Src int
}

// minWidth is the narrowest window the renderer lays out for; below it,
// reflowing would leave a word or two to a line and help nobody.
const minWidth = 20

var (
	atxHeading = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*$`)
	ruleLine   = regexp.MustCompile(`^ {0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	setextH1   = regexp.MustCompile(`^ {0,3}=+[ \t]*$`)
	setextH2   = regexp.MustCompile(`^ {0,3}-+[ \t]*$`)
	listItem   = regexp.MustCompile(`^([ \t]*)([-*+]|\d{1,9}[.)])(?:[ \t]+(.*)|[ \t]*$)`)
	fenceOpen  = regexp.MustCompile("^([ \t]*)(`{3,}|~{3,})")
	quoteLine  = regexp.MustCompile(`^ {0,3}> ?(.*)$`)
	tableDelim = regexp.MustCompile(`^[ \t]*\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
)

// Render lays the document's lines out for a window width cells wide.
func Render(lines []string, width int) []Line {
	r := renderer{width: max(width, minWidth)}
	r.blocks(lines, 0)
	// A document's leading and trailing blank lines are not worth a screen row.
	out := r.out
	for len(out) > 0 && out[len(out)-1].Text == "" {
		out = out[:len(out)-1]
	}
	for len(out) > 0 && out[0].Text == "" {
		out = out[1:]
	}
	if len(out) == 0 {
		return []Line{{}}
	}
	return out
}

type renderer struct {
	width int
	out   []Line
	at    int // the source line the next emitted line comes from
}

// emit adds a line, folding runs of blank lines into one.
func (r *renderer) emit(text string, kind Kind) {
	if text == "" && (len(r.out) == 0 || r.out[len(r.out)-1].Text == "") {
		return
	}
	r.out = append(r.out, Line{Text: text, Kind: kind, Src: r.at})
}

// blank separates two blocks.
func (r *renderer) blank() { r.emit("", Text) }

// blocks renders a run of lines, each line indented by indent cells.
func (r *renderer) blocks(lines []string, indent int) {
	pad := strings.Repeat(" ", indent)
	width := max(r.width-indent, minWidth/2)
	inList := false // an indented line after a list item continues it

	for i := 0; i < len(lines); {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		r.at = i

		switch {
		case trimmed == "":
			r.blank()
			i++

		case strings.HasPrefix(trimmed, "<!--") && !textAfterComment(trimmed):
			// A comment is for whoever edits the file, not whoever reads it.
			for i < len(lines) && !strings.Contains(lines[i], "-->") {
				i++
			}
			if i < len(lines) {
				// Text after the end of a comment that spans lines is still
				// the document's.
				_, rest, _ := strings.Cut(lines[i], "-->")
				if strings.TrimSpace(rest) != "" {
					prefix := pad
					for _, l := range wrapWords(Inline(strings.TrimSpace(rest)), prefix, prefix, r.width) {
						r.emit(l, Text)
					}
				}
			}
			i++

		case fenceOpen.MatchString(line):
			m := fenceOpen.FindStringSubmatch(line)
			lead, fence := len(m[1]), m[2]
			i++
			r.blank()
			for ; i < len(lines); i++ {
				t := strings.TrimSpace(lines[i])
				if strings.HasPrefix(t, fence) && strings.Trim(t, fence[:1]) == "" {
					i++
					break
				}
				r.at = i
				r.emit(pad+"  "+dropIndent(lines[i], lead), Code)
			}
			r.blank()

		case !inList && indentOf(line) >= 4:
			// An indented code block, which a list's continuation is not.
			r.blank()
			for ; i < len(lines); i++ {
				if strings.TrimSpace(lines[i]) != "" && indentOf(lines[i]) < 4 {
					break
				}
				r.at = i
				r.emit(pad+"  "+dropIndent(lines[i], 4), Code)
			}
			r.blank()

		case atxHeading.MatchString(line):
			m := atxHeading.FindStringSubmatch(line)
			r.heading(Inline(m[2]), len(m[1]), pad, width)
			inList = false
			i++

		case ruleLine.MatchString(line):
			r.blank()
			r.emit(pad+strings.Repeat("─", width), Rule)
			r.blank()
			inList = false
			i++

		case quoteLine.MatchString(line):
			var inner []string
			start := i
			for ; i < len(lines); i++ {
				m := quoteLine.FindStringSubmatch(lines[i])
				if m == nil {
					break
				}
				inner = append(inner, m[1])
			}
			sub := renderer{width: width - 2}
			sub.blocks(inner, 0)
			r.blank()
			for _, l := range trimBlank(sub.out) {
				r.at = start + l.Src
				r.emit(pad+"│ "+l.Text, Quote)
			}
			r.blank()
			inList = false

		case tableStart(lines, i):
			rows := [][]string{splitRow(line)}
			aligns := alignments(splitRow(lines[i+1]))
			for i += 2; i < len(lines) && strings.Contains(lines[i], "|") && strings.TrimSpace(lines[i]) != ""; i++ {
				rows = append(rows, splitRow(lines[i]))
			}
			r.blank()
			r.table(rows, aligns, pad, width)
			r.blank()
			inList = false

		case listItem.MatchString(line):
			m := listItem.FindStringSubmatch(line)
			lead := indentOf(m[1])
			marker := m[2]
			text := []string{m[3]}
			for i++; i < len(lines); i++ {
				next := lines[i]
				if strings.TrimSpace(next) == "" || listItem.MatchString(next) || startsBlock(next) {
					break
				}
				text = append(text, strings.TrimSpace(next))
			}
			bullet := "• "
			if marker[0] >= '0' && marker[0] <= '9' {
				bullet = marker + " "
			}
			first := pad + strings.Repeat(" ", lead) + bullet
			rest := strings.Repeat(" ", lipgloss.Width(first))
			for _, l := range wrapWords(Inline(joinLines(text)), first, rest, r.width) {
				r.emit(l, Text)
			}
			inList = true

		default:
			// A paragraph: every line up to a blank one or the start of
			// another block, unless the next line underlines it as a heading.
			lead := indentOf(line)
			if lead >= 4 {
				lead = 4
			}
			if !inList {
				lead = 0
			}
			var text []string
			for ; i < len(lines); i++ {
				next := lines[i]
				if len(text) > 0 && (setextH1.MatchString(next) || setextH2.MatchString(next)) {
					level := 2
					if setextH1.MatchString(next) {
						level = 1
					}
					r.heading(Inline(joinLines(text)), level, pad, width)
					text = nil
					i++
					break
				}
				if strings.TrimSpace(next) == "" ||
					(len(text) > 0 && (startsBlock(next) || interruptsParagraph(next) || tableStart(lines, i))) {
					break
				}
				text = append(text, next)
			}
			if len(text) > 0 {
				prefix := pad + strings.Repeat(" ", lead)
				for _, l := range wrapWords(Inline(joinLines(text)), prefix, prefix, r.width) {
					r.emit(l, Text)
				}
			}
			if lead == 0 {
				inList = false
			}
		}
	}
}

// heading draws a heading: the first two levels underlined, the rest as their
// text alone (Subheading, for the caller to mark), set off from what is around
// them by blank lines.
func (r *renderer) heading(text string, level int, pad string, width int) {
	r.blank()
	kind := Heading
	if level >= 3 {
		kind = Subheading
	}
	for _, l := range wrapWords(text, pad, pad, r.width) {
		r.emit(l, kind)
	}
	underline := map[int]string{1: "═", 2: "─"}[level]
	if underline != "" {
		r.emit(pad+strings.Repeat(underline, min(lipgloss.Width(text), width)), Heading)
	}
	r.blank()
}

// table lines the rows up in columns. A table too wide for the window has its
// widest columns narrowed and their cells wrapped, rather than being cut off.
func (r *renderer) table(rows [][]string, aligns []byte, pad string, width int) {
	cols := 0
	for _, row := range rows {
		cols = max(cols, len(row))
	}
	natural := make([]int, cols)
	cells := make([][]string, len(rows))
	for ri, row := range rows {
		cells[ri] = make([]string, cols)
		for c := range cols {
			if c < len(row) {
				cells[ri][c] = Inline(row[c])
			}
			natural[c] = max(natural[c], lipgloss.Width(cells[ri][c]))
		}
	}
	widths := fitColumns(natural, width-3*(cols-1))

	const sep = " │ "
	for ri, row := range cells {
		wrapped := make([][]string, cols)
		height := 1
		for c, cell := range row {
			wrapped[c] = wrapWords(cell, "", "", widths[c])
			height = max(height, len(wrapped[c]))
		}
		kind := Text
		if ri == 0 {
			kind = Heading
		}
		for h := range height {
			parts := make([]string, cols)
			for c := range cols {
				part := ""
				if h < len(wrapped[c]) {
					part = wrapped[c][h]
				}
				align := byte('l')
				if c < len(aligns) {
					align = aligns[c]
				}
				parts[c] = alignCell(part, widths[c], align)
			}
			r.emit(strings.TrimRight(pad+strings.Join(parts, sep), " "), kind)
		}
		if ri == 0 {
			bars := make([]string, cols)
			for c := range cols {
				bars[c] = strings.Repeat("─", widths[c])
			}
			r.emit(pad+strings.Join(bars, "─┼─"), Rule)
		}
	}
}

// fitColumns shares room out among columns that would like natural cells
// each. Narrow columns keep their width; what is left is split evenly among
// the wide ones. If there is not room even for that, the columns keep their
// natural widths and the window crops the table.
func fitColumns(natural []int, room int) []int {
	widths := append([]int(nil), natural...)
	total := 0
	for _, w := range natural {
		total += w
	}
	if total <= room || room < 6*len(natural) {
		return widths
	}

	fixed := make([]bool, len(natural))
	for {
		free, open := room, 0
		for c, w := range natural {
			if fixed[c] {
				free -= w
			} else {
				open++
			}
		}
		if open == 0 {
			return widths
		}
		share := free / open
		changed := false
		for c, w := range natural {
			if !fixed[c] && w <= share {
				fixed[c], changed = true, true
			}
		}
		if !changed {
			for c := range natural {
				if !fixed[c] {
					widths[c] = max(share, 6)
				}
			}
			return widths
		}
	}
}

// alignCell pads a cell out to width, left, right or centred.
func alignCell(s string, width int, align byte) string {
	gap := width - lipgloss.Width(s)
	if gap <= 0 {
		return s
	}
	switch align {
	case 'r':
		return strings.Repeat(" ", gap) + s
	case 'c':
		return strings.Repeat(" ", gap/2) + s + strings.Repeat(" ", gap-gap/2)
	default:
		return s + strings.Repeat(" ", gap)
	}
}

// splitRow breaks a table row into its cells, at the pipes that are not
// escaped and not inside a code span.
func splitRow(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	if strings.HasSuffix(line, "|") && !strings.HasSuffix(line, `\|`) {
		line = line[:len(line)-1]
	}
	var cells []string
	var cell strings.Builder
	inCode := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '\\' && i+1 < len(line) && line[i+1] == '|':
			cell.WriteString(`\|`)
			i++
		case c == '`':
			inCode = !inCode
			cell.WriteByte(c)
		case c == '|' && !inCode:
			cells = append(cells, strings.TrimSpace(cell.String()))
			cell.Reset()
		default:
			cell.WriteByte(c)
		}
	}
	return append(cells, strings.TrimSpace(cell.String()))
}

// alignments reads the delimiter row: l, r or c for each column.
func alignments(delims []string) []byte {
	out := make([]byte, len(delims))
	for i, d := range delims {
		switch {
		case strings.HasPrefix(d, ":") && strings.HasSuffix(d, ":"):
			out[i] = 'c'
		case strings.HasSuffix(d, ":"):
			out[i] = 'r'
		default:
			out[i] = 'l'
		}
	}
	return out
}

// tableStart says whether lines[i] is a table's header: a row followed by a
// delimiter row with as many columns. Without that count, a line with a | in it
// underlined by --- is a heading.
func tableStart(lines []string, i int) bool {
	if i+1 >= len(lines) || !strings.Contains(lines[i], "|") ||
		!tableDelim.MatchString(lines[i+1]) || !strings.Contains(lines[i+1], "-") {
		return false
	}
	return len(splitRow(lines[i])) == len(splitRow(lines[i+1]))
}

// interruptsParagraph says whether a list item may start straight after a
// paragraph line, without a blank line between. As in CommonMark, it must
// have text, and a numbered one must start at 1, so that a line of prose
// that happens to begin "1999." stays in its paragraph.
func interruptsParagraph(line string) bool {
	m := listItem.FindStringSubmatch(line)
	if m == nil || strings.TrimSpace(m[3]) == "" {
		return false
	}
	marker := m[2]
	return marker[0] < '0' || marker[0] > '9' || strings.TrimRight(marker, ".)") == "1"
}

// textAfterComment says whether a line that opens with a comment closes it and
// goes on with text of its own.
func textAfterComment(line string) bool {
	_, rest, closed := strings.Cut(line, "-->")
	return closed && strings.TrimSpace(rest) != ""
}

// startsBlock says whether a line begins a block of its own, which ends the
// paragraph or list item before it.
func startsBlock(line string) bool {
	return atxHeading.MatchString(line) || ruleLine.MatchString(line) ||
		fenceOpen.MatchString(line) || quoteLine.MatchString(line) ||
		strings.HasPrefix(strings.TrimSpace(line), "<!--")
}

// joinLines joins a paragraph's source lines into one, keeping a hard line
// break — two trailing spaces or a backslash — as a newline.
func joinLines(lines []string) string {
	var b strings.Builder
	for i, l := range lines {
		hard := strings.HasSuffix(l, "  ") || strings.HasSuffix(l, `\`)
		l = strings.TrimSpace(l)
		if hard {
			l = strings.TrimSuffix(l, `\`)
		}
		b.WriteString(l)
		if i < len(lines)-1 {
			if hard {
				b.WriteByte('\n')
			} else {
				b.WriteByte(' ')
			}
		}
	}
	return b.String()
}

// wrapWords reflows text to width cells, the first line after first and the
// rest after rest. A newline in text is kept. A word longer than a line is
// broken where the line ends.
func wrapWords(text, first, rest string, width int) []string {
	var out []string
	prefix := first
	for _, para := range strings.Split(text, "\n") {
		room := max(width-lipgloss.Width(prefix), 4)
		line, lineW := "", 0
		flush := func() {
			out = append(out, prefix+line)
			prefix, line, lineW = rest, "", 0
			room = max(width-lipgloss.Width(prefix), 4)
		}
		for _, word := range strings.Fields(para) {
			w := lipgloss.Width(word)
			if lineW > 0 && lineW+1+w > room {
				flush()
			}
			for w > room {
				// A word wider than the line: break it at the edge.
				piece := strings.SplitN(ansi.Hardwrap(word, room-lineW, true), "\n", 2)
				if lineW > 0 {
					line += " "
				}
				line += piece[0]
				flush()
				if len(piece) < 2 {
					word, w = "", 0
					break
				}
				word = piece[1]
				w = lipgloss.Width(word)
			}
			if w == 0 {
				continue
			}
			if lineW > 0 {
				line += " "
				lineW++
			}
			line += word
			lineW += w
		}
		flush()
	}
	return out
}

// Inline takes away the punctuation inside a line that only marks it up:
// emphasis, code-span backticks, link and image syntax, backslash escapes. A
// link keeps its text, and its address when that goes somewhere outside the
// document.
func Inline(s string) string {
	var b strings.Builder
	var em emphases
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && isPunct(s[i+1]):
			b.WriteByte(s[i+1])
			i += 2

		case c == '`':
			run := countRun(s[i:], '`')
			end := strings.Index(s[i+run:], strings.Repeat("`", run))
			if end < 0 {
				b.WriteString(s[i : i+run])
				i += run
				continue
			}
			code := s[i+run : i+run+end]
			if len(code) > 1 && code[0] == ' ' && code[len(code)-1] == ' ' {
				code = code[1 : len(code)-1]
			}
			b.WriteString(code)
			i += run + end + run

		case c == '!' && strings.HasPrefix(s[i+1:], "["):
			if text, _, n, ok := link(s[i+1:]); ok {
				b.WriteString("[image: " + Inline(text) + "]")
				i += 1 + n
				continue
			}
			b.WriteByte(c)
			i++

		case c == '[':
			if text, url, n, ok := link(s[i:]); ok {
				shown := Inline(text)
				b.WriteString(shown)
				if external(url) && url != shown {
					b.WriteString(" <" + url + ">")
				}
				i += n
				continue
			}
			b.WriteByte(c)
			i++

		case strings.HasPrefix(s[i:], "<!--") && strings.Contains(s[i+4:], "-->"):
			i += 4 + strings.Index(s[i+4:], "-->") + 3

		case c == '<' && autolink(s[i:]) > 0:
			n := autolink(s[i:])
			b.WriteString(s[i+1 : i+n-1])
			i += n

		case c == '*' || c == '_':
			run := countRun(s[i:], c)
			opens, closes := flanks(s, i, run, c)
			em.delimiter(&b, s[i:i+run], opens && run <= 3, closes && run <= 3)
			i += run

		default:
			b.WriteByte(c)
			i++
		}
	}
	return em.join(&b)
}

// emphases pairs the runs of * and _ in a line, in one pass, the way
// CommonMark does: a run that can close takes the nearest open run of the same
// character and length before it, and the runs left open between them stand
// for themselves. A run with no partner — the * in "5 * 3", "4* hotels" or
// "*.go" — is kept as written. Each run is pushed and popped once at most, so
// a huge paragraph costs no more than its length.
type emphases struct {
	segs []string    // the text so far, a delimiter run in a piece of its own
	open [2][3][]int // the open runs' pieces, by character and length
	gone []bool      // which pieces were paired off, and are not shown
}

// delimiter takes a run of * or _ after the text in b.
func (e *emphases) delimiter(b *strings.Builder, run string, opens, closes bool) {
	e.segs = append(e.segs, b.String(), run)
	e.gone = append(e.gone, false, false)
	b.Reset()
	seg := len(e.segs) - 1
	stack := &e.open[0][len(run)%3]
	if run[0] == '_' {
		stack = &e.open[1][len(run)%3]
	}
	if closes && len(*stack) > 0 {
		opener := (*stack)[len(*stack)-1]
		e.gone[opener], e.gone[seg] = true, true
		// The runs opened after this one are inside it and can no longer
		// close, so they are literal.
		for c := range e.open {
			for l := range e.open[c] {
				st := e.open[c][l]
				for len(st) > 0 && st[len(st)-1] >= opener {
					st = st[:len(st)-1]
				}
				e.open[c][l] = st
			}
		}
		return
	}
	if opens {
		*stack = append(*stack, seg)
	}
}

// join is the line with its paired runs taken out, ending with the text in b.
func (e *emphases) join(b *strings.Builder) string {
	if e.segs == nil {
		return b.String()
	}
	var out strings.Builder
	for i, seg := range e.segs {
		if !e.gone[i] {
			out.WriteString(seg)
		}
	}
	out.WriteString(b.String())
	return out.String()
}

// link reads [text](url) at the start of s: the text, the address, and how
// many bytes it spans.
func link(s string) (text, url string, n int, ok bool) {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				if i+1 >= len(s) || s[i+1] != '(' {
					return "", "", 0, false
				}
				end := strings.IndexByte(s[i+2:], ')')
				if end < 0 {
					return "", "", 0, false
				}
				url = strings.TrimSpace(s[i+2 : i+2+end])
				if sp := strings.IndexAny(url, " \t"); sp >= 0 {
					url = url[:sp] // drop a "title"
				}
				return s[1:i], strings.Trim(url, "<>"), i + 3 + end, true
			}
		}
	}
	return "", "", 0, false
}

// external says whether an address leads out of the document's own files.
func external(url string) bool {
	return strings.Contains(url, "://") || strings.HasPrefix(url, "mailto:")
}

// autolink is the length of a <scheme://…> at the start of s, or 0.
func autolink(s string) int {
	end := strings.IndexByte(s, '>')
	if end < 0 {
		return 0
	}
	inner := s[1:end]
	if strings.ContainsAny(inner, " <") || !strings.Contains(inner, "://") && !strings.HasPrefix(inner, "mailto:") {
		return 0
	}
	return end + 1
}

// flanks says whether a run of * or _ at s[i:] can open emphasis and whether it
// can close it. An underscore inside a word (snake_case) does neither.
func flanks(s string, i, run int, c byte) (opens, closes bool) {
	before, after := ' ', ' '
	if i > 0 {
		before, _ = utf8.DecodeLastRuneInString(s[:i])
	}
	if i+run < len(s) {
		after, _ = utf8.DecodeRuneInString(s[i+run:])
	}
	if c == '_' && isWord(before) && isWord(after) {
		return false, false
	}
	opens = !unicode.IsSpace(after) && (unicode.IsSpace(before) || unicode.IsPunct(before) || i == 0)
	closes = !unicode.IsSpace(before) && (unicode.IsSpace(after) || unicode.IsPunct(after) || i+run == len(s))
	return opens, closes
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func isPunct(c byte) bool { return c < 0x80 && unicode.IsPunct(rune(c)) || c == '`' || c == '|' }

func countRun(s string, c byte) int {
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	return n
}

// indentOf counts a line's leading whitespace in columns, a tab as four.
func indentOf(line string) int {
	n := 0
	for _, r := range line {
		switch r {
		case ' ':
			n++
		case '\t':
			n += 4 - n%4
		default:
			return n
		}
	}
	return n
}

// dropIndent takes up to n columns of leading whitespace off a line.
func dropIndent(line string, n int) string {
	for n > 0 && line != "" {
		switch line[0] {
		case ' ':
			n--
		case '\t':
			n -= 4
		default:
			return line
		}
		line = line[1:]
	}
	return line
}

// trimBlank drops a block's leading and trailing blank lines.
func trimBlank(lines []Line) []Line {
	for len(lines) > 0 && lines[0].Text == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1].Text == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
