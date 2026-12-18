package mdrender

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
)

func render(src string, width int) []Line { return Render(strings.Split(src, "\n"), width) }

func texts(lines []Line) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.Text
	}
	return out
}

func TestHeadings(t *testing.T) {
	got := render("# Title\n\nSub\n---\n\n### Third ###", 40)
	want := []Line{
		{Text: "Title", Kind: Heading}, {Text: "═════", Kind: Heading}, {Text: "", Kind: Text},
		{Text: "Sub", Kind: Heading}, {Text: "───", Kind: Heading}, {Text: "", Kind: Text},
		{Text: "Third", Kind: Subheading},
	}
	if strings.Join(texts(got), "\n") != strings.Join(texts(want), "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(texts(got), "\n"), strings.Join(texts(want), "\n"))
	}
	for i := range want {
		if got[i].Kind != want[i].Kind {
			t.Errorf("line %d %q kind = %v, want %v", i, got[i].Text, got[i].Kind, want[i].Kind)
		}
	}
}

func TestParagraphReflows(t *testing.T) {
	got := texts(render("one two three\nfour five six seven eight nine ten eleven", 20))
	want := []string{"one two three four", "five six seven eight", "nine ten eleven"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestHardBreakIsKept(t *testing.T) {
	got := texts(render("first  \nsecond", 40))
	if strings.Join(got, "|") != "first|second" {
		t.Errorf("got %q", got)
	}
}

func TestLists(t *testing.T) {
	got := texts(render("- alpha\n- beta gamma delta epsilon\n  zeta\n  - nested\n1. one", 22))
	want := []string{
		"• alpha",
		"• beta gamma delta",
		"  epsilon zeta",
		"  • nested",
		"1. one",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestCodeIsLeftAlone(t *testing.T) {
	src := "```go\nfunc  main() { **x** }\n```\n\n    indented   code"
	got := render(src, 20)
	var code []string
	for _, l := range got {
		if l.Kind == Code {
			code = append(code, l.Text)
		}
	}
	want := []string{"  func  main() { **x** }", "  indented   code"}
	if strings.Join(code, "|") != strings.Join(want, "|") {
		t.Errorf("code lines = %q, want %q (code is neither reflowed nor unmarked)", code, want)
	}
}

func TestQuoteAndRule(t *testing.T) {
	got := render("> quoted *text*\n\n***", 20)
	if got[0].Text != "│ quoted text" || got[0].Kind != Quote {
		t.Errorf("quote = %+v", got[0])
	}
	last := got[len(got)-1]
	if last.Kind != Rule || last.Text != strings.Repeat("─", 20) {
		t.Errorf("rule = %+v", last)
	}
}

func TestTable(t *testing.T) {
	got := texts(render("| Key | What |\n| --- | ---: |\n| `q` | quit |\n| x \\| y | 12 |", 40))
	want := []string{
		"Key   │ What",
		"──────┼─────",
		"q     │ quit",
		"x | y │   12",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A table too wide for the window wraps its wide column instead of running off.
func TestWideTableWraps(t *testing.T) {
	long := strings.Repeat("word ", 30)
	got := render("| k | v |\n|---|---|\n| a | "+long+"|", 40)
	for _, l := range got {
		if w := lipgloss.Width(l.Text); w > 40 {
			t.Errorf("%q is %d cells wide, past the window's 40", l.Text, w)
		}
	}
	if len(got) < 4 {
		t.Errorf("the long cell was not wrapped: %q", texts(got))
	}
}

func TestInline(t *testing.T) {
	for in, want := range map[string]string{
		"**bold** and *em* and __b__ and _i_": "bold and em and b and i",
		"use `a*b*c` here":                    "use a*b*c here",
		"snake_case_name stays":               "snake_case_name stays",
		"5 * 3 = 15":                          "5 * 3 = 15",
		"see [the manual](MAN.md#keys)":       "see the manual",
		"go to [site](https://example.com)":   "go to site <https://example.com>",
		"![logo](logo.png)":                   "[image: logo]",
		"<https://example.com>":               "https://example.com",
		`a literal \*star\* and \_under\_`:    "a literal *star* and _under_",
		"``code with ` tick``":                "code with ` tick",
		"**`go install`** first":              "go install first",
	} {
		if got := Inline(in); got != want {
			t.Errorf("Inline(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCommentsAreHidden(t *testing.T) {
	got := texts(render("before\n\n<!-- a note\nfor editors -->\n\nafter", 40))
	if strings.Join(got, "|") != "before||after" {
		t.Errorf("got %q", got)
	}
}

// No line is wider than the window, except a code line, which is cropped.
func TestNothingPastTheWindow(t *testing.T) {
	src := "# " + strings.Repeat("heading ", 20) + "\n\n" + strings.Repeat("x", 90) +
		"\n\n- " + strings.Repeat("item ", 30) + "\n\n> " + strings.Repeat("quote ", 30)
	for _, l := range render(src, 30) {
		if w := lipgloss.Width(l.Text); w > 30 && l.Kind != Code {
			t.Errorf("%q is %d cells wide", l.Text, w)
		}
	}
}

// Each rendered line knows the source line it came from, for the editor to
// open on.
func TestSourceLines(t *testing.T) {
	src := "# Title\n\npara one\ncontinues\n\n```\ncode a\ncode b\n```\n\n> quote\n> more"
	at := map[string]int{}
	for _, l := range render(src, 40) {
		at[l.Text] = l.Src
	}
	for text, want := range map[string]int{
		"Title": 0, "para one continues": 2, "  code a": 6, "  code b": 7, "│ quote more": 10,
	} {
		if got, ok := at[text]; !ok || got != want {
			t.Errorf("%q: source line %d (found %v), want %d", text, got, ok, want)
		}
	}
}

// A list or a table may follow a paragraph line with no blank line between,
// as READMEs often have it.
func TestBlocksInterruptAParagraph(t *testing.T) {
	for src, want := range map[string]string{
		"Features:\n- one\n- two":                "Features:|• one|• two",
		"Steps:\n1. first\n2. second":            "Steps:|1. first|2. second",
		"Keys:\n| k | v |\n|---|---|\n| a | b |": "Keys:||k │ v|──┼──|a │ b",
		// Prose that merely begins with a number stays prose.
		"The year was\n1999. A good one.": "The year was 1999. A good one.",
	} {
		if got := strings.Join(texts(render(src, 40)), "|"); got != want {
			t.Errorf("%q rendered as %q, want %q", src, got, want)
		}
	}
}

// A line with a | in it underlined by --- is a heading unless the underline
// has as many columns, as on GitHub.
func TestSetextHeadingIsNotATable(t *testing.T) {
	got := render("a | b\n---", 40)
	if len(got) == 0 || got[0].Text != "a | b" || got[0].Kind != Heading {
		t.Errorf("got %q, want the heading a | b", texts(got))
	}
}

func TestLoneStarsAreKept(t *testing.T) {
	for in, want := range map[string]string{
		"rated 4* hotels":           "rated 4* hotels",
		"*.go and *.md":             "*.go and *.md",
		"a *b* and 3* c":            "a b and 3* c",
		"**bold *it* bold**":        "bold it bold",
		"*a **b** c*":               "a b c",
		"see the *footnote* below*": "see the footnote below*",
	} {
		if got := Inline(in); got != want {
			t.Errorf("Inline(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTextAfterACommentIsKept(t *testing.T) {
	for src, want := range map[string]string{
		"<!-- note --> visible text":          "visible text",
		"<!-- a\nlonger note --> still shown": "still shown",
		"shown <!-- hidden --> too":           "shown too",
	} {
		if got := strings.Join(texts(render(src, 40)), "|"); got != want {
			t.Errorf("%q rendered as %q, want %q", src, got, want)
		}
	}
}

// A closing * belongs to one opener only: the nearest one before it.
func TestOpenersDoNotShareACloser(t *testing.T) {
	in, want := "Use *.go and *.md, rated 4* hotels", "Use *.go and .md, rated 4 hotels"
	if got := Inline(in); got != want {
		t.Errorf("Inline(%q) = %q, want %q", in, got, want)
	}
}

// tyr opens whatever it is pointed at, on the UI thread: a huge paragraph full
// of stars must not freeze it. The quadratic search this guards against took
// minutes on a megabyte, and the render takes well under a second, so the
// limit is set far from both: CI runs the tests under the race detector, on
// machines several times slower than a desk.
func TestHugeParagraphRendersQuickly(t *testing.T) {
	para := strings.Repeat("a *b c ", 1<<20/7) // 1 MB
	done := make(chan struct{})
	go func() {
		Render([]string{para}, 120)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a 1 MB paragraph took over five seconds to render")
	}
}
