package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/kiruva/tyr/internal/mdrender"
	"github.com/kiruva/tyr/internal/ui"
)

// openIn writes a file, opens it in the viewer, and hands back the model.
func openIn(t *testing.T, name, body string) tea.Model {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	m := focusEntry(t, newInDir(t, dir), name)
	m = press(t, m, "v")
	if got := m.(Model).mode; got != modeView {
		t.Fatalf("mode = %v, want modeView", got)
	}
	return m
}

// The viewer opens with numbered lines and the file's contents in it.
func TestViewerShowsNumberedLines(t *testing.T) {
	m := openIn(t, "notes.txt", "first line\nsecond line\nthird line\n")

	view := m.(Model).View()
	for _, want := range []string{"notes.txt", "first line", "third line", "1 │", "3 │"} {
		if !strings.Contains(view, want) {
			t.Errorf("the viewer does not show %q:\n%s", want, view)
		}
	}

	// # turns the numbers off, and says so.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'#'}})
	app := m.(Model)
	if app.viewer.numbers {
		t.Error("# did not turn the numbers off")
	}
	if strings.Contains(app.View(), "1 │") {
		t.Error("the numbers are still drawn")
	}
}

// x switches to the hex dump, which shows the bytes and what they stand for.
func TestViewerHexMode(t *testing.T) {
	m := openIn(t, "notes.txt", "hello world\n")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})

	app := m.(Model)
	if !app.viewer.hex {
		t.Fatal("x did not switch to hex")
	}
	view := app.View()
	for _, want := range []string{"00000000", "68 65 6c 6c 6f", "|hello world.|", "hex"} {
		if !strings.Contains(view, want) {
			t.Errorf("the dump does not show %q:\n%s", want, view)
		}
	}
}

// A file that is not text opens as hex rather than being refused.
func TestViewerOpensBinaryAsHex(t *testing.T) {
	dir := t.TempDir()
	data := []byte{0x7f, 'E', 'L', 'F', 0x00, 0x01, 0x02, 0x03}
	if err := os.WriteFile(filepath.Join(dir, "a.out"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	m := focusEntry(t, newInDir(t, dir), "a.out")
	m = press(t, m, "v")

	app := m.(Model)
	if app.mode != modeView {
		t.Fatalf("mode = %v — a binary file should still open", app.mode)
	}
	if !app.viewer.hex {
		t.Error("a binary file did not open in hex")
	}
	if app.errText != "" {
		t.Errorf("errText = %q, want none", app.errText)
	}
	if !strings.Contains(app.View(), "7f 45 4c 46") {
		t.Errorf("the dump does not show the file's bytes:\n%s", app.View())
	}
}

// w wraps long lines instead of cutting them off at the edge.
func TestViewerWrap(t *testing.T) {
	long := strings.Repeat("abcdefghij", 30) // 300 characters
	m := openIn(t, "long.txt", long+"\n")

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'w'}})
	app := m.(Model)
	if !app.viewer.wrap {
		t.Fatal("w did not turn wrapping on")
	}
	if got := len(app.viewerLines()); got < 3 {
		t.Fatalf("%d display lines, want the long line broken up", got)
	}
	for _, line := range app.viewerLines() {
		if len([]rune(line)) > app.textWidth() {
			t.Fatalf("a wrapped line is %d wide, over the %d available", len([]rune(line)), app.textWidth())
		}
	}
}

// Wrapping counts cells: a line of CJK breaks at half the runes an ASCII one
// does, or each piece runs past the window's edge.
func TestWrapLinesCountsCells(t *testing.T) {
	line := strings.Repeat("日本語", 10) + "  x  y"
	got := wrapLines([]string{line}, 9)
	for _, piece := range got {
		if w := lipgloss.Width(piece); w > 9 {
			t.Errorf("piece %q is %d cells, over 9", piece, w)
		}
	}
	if joined := strings.Join(got, ""); joined != line {
		t.Errorf("wrapping lost text: %q, want %q", joined, line)
	}
}

// / finds text, n walks the hits, and the footer counts them.
func TestViewerSearch(t *testing.T) {
	m := openIn(t, "notes.txt", "alpha\nbeta\nneedle one\ngamma\nneedle two\n")

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	if !m.(Model).viewer.prompting {
		t.Fatal("/ did not open the search field")
	}
	m = typeKeys(t, m, "needle")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	app := m.(Model)
	if len(app.viewer.matches) != 2 {
		t.Fatalf("matches = %v, want the two lines with the word on", app.viewer.matches)
	}
	if !strings.Contains(app.View(), "match 1 of 2") {
		t.Errorf("the footer does not count the matches:\n%s", app.View())
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if got := m.(Model).viewer.current; got != 1 {
		t.Errorf("n moved to match %d, want the second", got)
	}
	// n past the end comes back to the first.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if got := m.(Model).viewer.current; got != 0 {
		t.Errorf("n at the last match went to %d, want it to wrap to 0", got)
	}

	// Esc drops the search but stays in the viewer.
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	app = m.(Model)
	if app.mode != modeView {
		t.Fatalf("mode = %v, want the viewer still open", app.mode)
	}
	if app.viewer.query != "" {
		t.Errorf("query = %q, want it cleared", app.viewer.query)
	}
}

func TestViewerSearchWithNoMatch(t *testing.T) {
	m := openIn(t, "notes.txt", "alpha\nbeta\n")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	m = typeKeys(t, m, "zzz")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	app := m.(Model)
	if len(app.viewer.matches) != 0 {
		t.Fatalf("matches = %v, want none", app.viewer.matches)
	}
	if !strings.Contains(app.viewer.status, "no match") {
		t.Errorf("status = %q, want it to say so", app.viewer.status)
	}
}

// A Go file is highlighted; s turns that off.
func TestViewerSyntaxToggle(t *testing.T) {
	m := openIn(t, "main.go", "package main\n\nfunc main() {} // hi\n")

	app := m.(Model)
	if app.viewer.lang.String() != "go" {
		t.Fatalf("language = %q, want go", app.viewer.lang.String())
	}
	if !app.viewer.colour {
		t.Error("a known language opened with highlighting off")
	}
	// What the spans are is the highlighter's business (and its tests); what
	// matters here is that the text survives being coloured.
	if !strings.Contains(app.View(), "package main") {
		t.Errorf("the highlighted view lost the text:\n%s", app.View())
	}

	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	app = m.(Model)
	if app.viewer.colour {
		t.Fatal("s did not turn highlighting off")
	}
	if !strings.Contains(app.View(), "func main() {} // hi") {
		t.Error("the plain text is not shown once highlighting is off")
	}
}

// q closes the viewer, and e hands the same file to the editor.
func TestViewerCloseAndEdit(t *testing.T) {
	m := openIn(t, "notes.txt", "text\n")

	m = press(t, m, "e")
	if got := m.(Model).mode; got != modeEdit {
		t.Fatalf("mode = %v, want modeEdit", got)
	}

	m = openIn(t, "notes.txt", "text\n")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if got := m.(Model).mode; got != modeNormal {
		t.Fatalf("mode = %v, want modeNormal", got)
	}
}

func TestHexDump(t *testing.T) {
	lines := hexDump([]byte("hi"))
	if len(lines) != 1 {
		t.Fatalf("%d lines for two bytes", len(lines))
	}
	if !strings.HasPrefix(lines[0], "00000000  68 69 ") {
		t.Errorf("line = %q", lines[0])
	}
	if !strings.HasSuffix(lines[0], "|hi|") {
		t.Errorf("line = %q, want the printable column at the end", lines[0])
	}
	if got := hexDump(nil); len(got) != 1 || got[0] != "(empty)" {
		t.Errorf("an empty file dumps as %v", got)
	}
}

func TestSplitLines(t *testing.T) {
	if got := splitLines([]byte("a\nb\n")); len(got) != 2 {
		t.Errorf("splitLines = %v, want two lines and no trailing blank", got)
	}
	if got := splitLines([]byte("a\r\nb")); len(got) != 2 || got[0] != "a" {
		t.Errorf("splitLines with CRLF = %q", got)
	}
	if got := splitLines(nil); len(got) != 1 || got[0] != "" {
		t.Errorf("an empty file split into %q", got)
	}
}

// A Markdown file opens rendered, finds text in the rendering, and m goes to
// the source; m again renders it.
func TestViewerMarkdownToggle(t *testing.T) {
	m := openIn(t, "README.md", "# Title\n\nSome **bold** words.\n\n| k | v |\n|---|---|\n| a | b |\n")

	// A Markdown file opens rendered.
	app := m.(Model)
	if !app.viewer.markdown {
		t.Fatal("a Markdown file did not open rendered")
	}
	view := app.View()
	for _, want := range []string{"═════", "Some bold words.", "a │ b", "markdown"} {
		if !strings.Contains(view, want) {
			t.Errorf("the rendered view does not show %q:\n%s", want, view)
		}
	}
	for _, gone := range []string{"# Title", "**bold**", "1 │"} {
		if strings.Contains(view, gone) {
			t.Errorf("the rendered view still shows %q:\n%s", gone, view)
		}
	}

	// Search runs over the text as it reads, not over the source.
	m = press(t, m, "/")
	for _, r := range "bold words" {
		m = press(t, m, string(r))
	}
	if got := len(m.(Model).viewer.matches); got != 1 {
		t.Errorf("matches for %q in the rendering = %d, want 1", "bold words", got)
	}
	m = press(t, m, "esc")

	m = press(t, m, "m")
	app = m.(Model)
	if app.viewer.markdown || !strings.Contains(app.View(), "# Title") {
		t.Errorf("m did not go to the source:\n%s", app.View())
	}
	m = press(t, m, "m")
	if !m.(Model).viewer.markdown {
		t.Error("m again did not render it")
	}
}

// e from the rendering opens the editor on the source line at the top of the
// window.
func TestViewerMarkdownEditOpensAtPlace(t *testing.T) {
	var src strings.Builder
	for i := 1; i <= 80; i++ {
		fmt.Fprintf(&src, "## Section %d\n\nText of section %d.\n\n", i, i)
	}
	m := openIn(t, "long.md", src.String())
	app := m.(Model)
	lines := app.viewerLines()
	row := -1
	for i, l := range lines {
		if l == "Section 40" {
			row = i
		}
	}
	if row < 0 {
		t.Fatal("Section 40 is not in the rendering")
	}
	app.viewport.SetYOffset(row)
	m = press(t, app, "e")
	app = m.(Model)
	if app.mode != modeEdit {
		t.Fatalf("mode = %v, want modeEdit", app.mode)
	}
	if line, _ := app.editor.Cursor(); line != 157 { // "## Section 40" is line 4*39+1
		t.Errorf("the editor opened on line %d, want 157", line)
	}
}

// The rendering is for text: a binary file in hex says so instead.
func TestViewerMarkdownRefusesHex(t *testing.T) {
	m := openIn(t, "blob.md", "\x00\x01\x02binary")
	if m.(Model).showingMarkdown() {
		t.Error("a binary .md opened rendered rather than in hex")
	}
	m = press(t, m, "m")
	app := m.(Model)
	if app.showingMarkdown() || app.viewer.status != "markdown is for text" {
		t.Errorf("markdown over hex: showing=%v status=%q", app.showingMarkdown(), app.viewer.status)
	}
}

// On a wide window, rendered prose stops at markdownWidth columns.
func TestViewerMarkdownWidthCap(t *testing.T) {
	m := openIn(t, "README.md", strings.Repeat("word ", 100)+"\n")
	m, _ = m.Update(tea.WindowSizeMsg{Width: 200, Height: 40})
	for _, line := range m.(Model).viewerLines() {
		if w := lipgloss.Width(line); w > markdownWidth {
			t.Errorf("a rendered line is %d cells wide, past %d", w, markdownWidth)
		}
	}
}

// The theme's heading underline is kept only for headings that have no line
// drawn under them; on the others it would stack a second line on the first.
func TestMarkdownHeadingUnderline(t *testing.T) {
	if markdownStyle(mdrender.Heading).GetUnderline() {
		t.Error("a first or second level heading (and its drawn line) is underlined as well")
	}
	sub := markdownStyle(mdrender.Subheading)
	if !sub.GetUnderline() {
		t.Error("a third level heading lost its underline")
	}
	if _, plain := sub.GetForeground().(lipgloss.NoColor); !plain || sub.GetBold() {
		t.Error("a third level heading is coloured or bold like the levels above it")
	}
}

// ? lists the viewer's keys for what is open, and the next key only puts the
// list away — q there does not close the viewer.
func TestViewerHelp(t *testing.T) {
	m := openIn(t, "data.json", `{"a": [1, 2]}`+"\n")
	m = press(t, m, "?")
	view := m.(Model).View()
	for _, want := range []string{"viewer — keys", "pretty", "a tree to fold", "next / previous hit"} {
		if !strings.Contains(view, want) {
			t.Errorf("the help for JSON does not show %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "show it rendered") {
		t.Error("the help for JSON offers the Markdown key")
	}

	m = press(t, m, "q")
	app := m.(Model)
	if app.mode != modeView || app.viewer.help {
		t.Fatalf("q over the help: mode=%v help=%v, want the viewer back", app.mode, app.viewer.help)
	}

	// In the tree, ? lists the tree's keys.
	m = press(t, m, "t")
	m = press(t, m, "?")
	if view := m.(Model).View(); !strings.Contains(view, "tree keys") || !strings.Contains(view, "jq path") {
		t.Errorf("the help over the tree does not list its keys:\n%s", view)
	}
}

// The help for Markdown has m in it, worded for the way the file is showing.
func TestViewerHelpMarkdown(t *testing.T) {
	m := openIn(t, "notes.md", "# Notes\n")
	m = press(t, m, "?")
	if view := m.(Model).View(); !strings.Contains(view, "show the source") || strings.Contains(view, "a tree to fold") {
		t.Errorf("the help for rendered Markdown:\n%s", view)
	}
}

// m is for Markdown files: on anything else it says so and changes nothing.
func TestViewerMarkdownOnlyForMarkdown(t *testing.T) {
	m := openIn(t, "main.go", "// a\n// b c\nfunc main() { x := 1 }\n")
	m = press(t, m, "m")
	app := m.(Model)
	if app.viewer.markdown {
		t.Fatal("m rendered a Go file as Markdown")
	}
	if view := app.View(); !strings.Contains(view, "func main()") || strings.Contains(view, "// a b c") {
		t.Errorf("the Go file is not shown as it is:\n%s", view)
	}
	if app.viewer.status != "markdown is for .md files" {
		t.Errorf("status = %q", app.viewer.status)
	}
}

// w and # do nothing visible in the rendering, so they say so and leave the
// settings alone for when the source is shown.
func TestViewerWrapAndNumbersInRendering(t *testing.T) {
	m := openIn(t, "README.md", "# Title\n\ntext\n")
	before := m.(Model).viewer
	for _, key := range []string{"w", "#"} {
		m = press(t, m, key)
		app := m.(Model)
		if app.viewer.wrap != before.wrap || app.viewer.numbers != before.numbers {
			t.Errorf("%s flipped a setting in the rendering", key)
		}
		if !strings.Contains(app.viewer.status, "not in the rendering") {
			t.Errorf("%s: status = %q", key, app.viewer.status)
		}
	}
	m = press(t, m, "m")
	m = press(t, m, "w")
	if m.(Model).viewer.wrap == before.wrap {
		t.Error("w in the source did not wrap")
	}
}

// e from the JSON tree opens the editor at the top, not where the text view
// hidden under the tree was scrolled to.
func TestViewerEditFromTreeOpensAtTop(t *testing.T) {
	var src strings.Builder
	src.WriteString("{\n")
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&src, "  \"k%d\": %d,\n", i, i)
	}
	src.WriteString("  \"end\": 0\n}\n")
	m := openIn(t, "data.json", src.String())
	app := m.(Model)
	app.viewport.SetYOffset(50)
	m = press(t, app, "t")
	m = press(t, m, "e")
	app = m.(Model)
	if app.mode != modeEdit {
		t.Fatalf("mode = %v, want modeEdit", app.mode)
	}
	if line, _ := app.editor.Cursor(); line != 1 {
		t.Errorf("the editor opened on line %d, want 1", line)
	}
}

// In a narrow window the footer leaves out its least needed keys, and keeps
// ? help, e edit and q close to the last.
func TestViewerFooterKeepsTheImportantKeys(t *testing.T) {
	m := openIn(t, "data.json", `{"a": 1}`+"\n")
	for _, width := range []int{120, 80, 60, 40} {
		m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		footer := m.(Model).viewerFooter()
		if w := lipgloss.Width(footer); w > width {
			t.Errorf("at %d columns the footer is %d wide", width, w)
		}
		for _, want := range []string{"? help", "q close"} {
			if !strings.Contains(footer, want) {
				t.Errorf("at %d columns the footer lost %q: %s", width, want, footer)
			}
		}
		if width >= 60 && !strings.Contains(footer, "e edit") {
			t.Errorf("at %d columns the footer lost e edit: %s", width, footer)
		}
		if width >= 80 && !strings.Contains(footer, "t tree") {
			t.Errorf("at %d columns the footer lost t tree: %s", width, footer)
		}
	}
	m, _ = m.Update(tea.WindowSizeMsg{Width: 200, Height: 24})
	if footer := m.(Model).viewerFooter(); !strings.Contains(footer, "# numbers") {
		t.Errorf("a wide window does not show every key: %s", footer)
	}
}

// The panes' bar is one line the width of the window, whatever the path: the
// go-to hint goes first when room runs short, then the path's front.
func TestStatusBarFitsOneLine(t *testing.T) {
	m := openIn(t, "data.json", `{"a":1}`+"\n")
	m = press(t, m, "q")
	for _, width := range []int{200, 80, 50, 30} {
		m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		bar := m.(Model).statusBar()
		if w, h := lipgloss.Width(bar), lipgloss.Height(bar); w != width || h != 1 {
			t.Errorf("at %d columns the bar is %d wide and %d high", width, w, h)
		}
		if !strings.Contains(bar, "help") {
			t.Errorf("at %d columns the bar lost ? help", width)
		}
		if width == 200 && !strings.Contains(bar, "go to") {
			t.Errorf("a wide bar does not offer : go to")
		}
	}
}

// The footer offers a key only where pressing it would change something: no
// n next before a second hit, no w wrap when every line fits, no s colour for
// text with nothing to colour, no line numbers over a hex dump. x says which
// view it switches to.
func TestViewerFooterOffersOnlyWhatWorks(t *testing.T) {
	footer := func(m tea.Model) string {
		m, _ = m.Update(tea.WindowSizeMsg{Width: 200, Height: 24})
		return m.(Model).viewerFooter()
	}
	check := func(name, footer string, want, unwanted []string) {
		t.Helper()
		for _, s := range want {
			if !strings.Contains(footer, s) {
				t.Errorf("%s: footer lacks %q: %s", name, s, footer)
			}
		}
		for _, s := range unwanted {
			if strings.Contains(footer, s) {
				t.Errorf("%s: footer offers %q: %s", name, s, footer)
			}
		}
	}

	goFile := openIn(t, "main.go", "package main\n\nfunc main() {}\n")
	check("short Go file", footer(goFile),
		[]string{"/ find", "x hex", "# numbers", "s colour", "e edit"},
		[]string{"n next", "w wrap", "x text"})

	long := openIn(t, "notes.txt", strings.Repeat("word ", 60)+"\n")
	check("long plain line", footer(long), []string{"w wrap"}, []string{"s colour"})

	binary := openIn(t, "blob.bin", "\x00\x01\x02binary\x00")
	check("binary", footer(binary), []string{"x text", "e edit"},
		[]string{"x hex", "# numbers", "s colour", "w wrap"})

	search := func(m tea.Model, query string) tea.Model {
		m = press(t, m, "/")
		for _, r := range query {
			m = press(t, m, string(r))
		}
		mm := press(t, m, "enter").(Model)
		mm.viewer.status = "" // the match count gives way to the keys
		return mm
	}
	twice := openIn(t, "two.txt", "apple\npear\napple\n")
	m := search(twice, "pear")
	check("one hit", footer(m), nil, []string{"n next"})
	m = search(twice, "apple")
	check("two hits", footer(m), []string{"n next"}, nil)
}

// A hit is marked where it is in the line as written, whatever lowering the
// rest of the line would do to its length: bytes that are not UTF-8, and
// letters whose lower case is longer or shorter than they are.
func TestMarkMatchesKeepsTheLineWhole(t *testing.T) {
	withColour(t)
	for _, c := range []struct{ line, query, hit string }{
		{"ab\xffab", "b", "b"},                       // not UTF-8: lowering would widen it to �
		{"\xff\xfe NEEDLE \xff", "needle", "NEEDLE"}, // a binary line, seen as text
		{"İstanbul x", "x", "x"},                     // İ lowers to two runes
		{"Ⱥ then Ⱥ", "ⱥ", "Ⱥ"},                       // Ⱥ is two bytes, ⱥ three
		{"degrees \u212a", "k", "\u212a"},            // the Kelvin sign lowers to k
	} {
		got, ok := markMatches(c.line, c.query, false)
		if !ok {
			t.Errorf("markMatches(%q, %q) found nothing", c.line, c.query)
			continue
		}
		marked := ui.Match.Render(c.hit)
		if !strings.Contains(got, marked) {
			t.Errorf("markMatches(%q, %q) = %q, want %q marked", c.line, c.query, got, c.hit)
		}
		// ansi.Strip would drop the stray bytes too: take the marks off by hand.
		if plain := strings.ReplaceAll(got, marked, c.hit); plain != c.line {
			t.Errorf("markMatches(%q, %q) changed the text to %q", c.line, c.query, plain)
		}
	}
	if _, ok := markMatches("abc", "", false); ok {
		t.Error("an empty query marked something")
	}
}

// A search in a binary's hex dump, then x to see it as text, draws the hits
// in the text: lines that are not UTF-8 used to crash it.
func TestViewerSearchSurvivesLeavingHex(t *testing.T) {
	withColour(t)
	m := openIn(t, "blob.bin", "\x00\xff\xfeab\xff\nab\xc3\n\xffab")
	if !m.(Model).viewer.hex {
		t.Fatal("the binary did not open in hex")
	}
	m = press(t, m, "/")
	m = typeKeys(t, m, "ab")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = press(t, m, "x")

	app := m.(Model)
	if app.viewer.hex {
		t.Fatal("x did not leave the hex dump")
	}
	if n := strings.Count(app.View(), ui.Match.Render("ab")); n < 2 {
		t.Errorf("the text shows %d marked hits, want them marked:\n%s", n, app.View())
	}
}

// The hits are lines of the layout on screen, so whatever lays the file out
// anew — x, w, a narrower window — finds them again: the old line numbers
// would point n at lines without the word on.
func TestViewerSearchFollowsTheLayout(t *testing.T) {
	long := strings.Repeat("filler ", 40) + "needle"
	m := openIn(t, "notes.txt", "alpha\n"+long+"\nbeta\nneedle\n")
	m, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	m = press(t, m, "/")
	m = typeKeys(t, m, "needle")
	m, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	check := func(after string, wantSome bool) {
		t.Helper()
		app := m.(Model)
		lines := app.viewerLines()
		if wantSome && len(app.viewer.matches) == 0 {
			t.Errorf("after %s no hits are left", after)
		}
		for _, n := range app.viewer.matches {
			if n >= len(lines) || !strings.Contains(strings.ToLower(lines[n]), "needle") {
				t.Errorf("after %s hit %d is not a line with the word: matches %v", after, n, app.viewer.matches)
			}
		}
		if app.viewer.current >= max(len(app.viewer.matches), 1) {
			t.Errorf("after %s the current hit %d is past the %d there are", after, app.viewer.current, len(app.viewer.matches))
		}
	}
	check("the search", true)
	m = press(t, m, "x")
	check("x", true)
	m = press(t, m, "x")
	check("x again", true)
	m = press(t, m, "w")
	check("w", true)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 40, Height: 30})
	check("a narrower window", true)
	m = press(t, m, "w")
	check("w again", true)
}
