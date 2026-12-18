package app

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// oldHexDump is the dump as it was built before rows were written on demand,
// kept to hold the new rows to it byte for byte.
func oldHexDump(data []byte) []string {
	if len(data) == 0 {
		return []string{"(empty)"}
	}
	var lines []string
	for start := 0; start < len(data); start += hexBytesPerLine {
		chunk := data[start:min(start+hexBytesPerLine, len(data))]
		var hex, text strings.Builder
		for i := range hexBytesPerLine {
			if i == hexBytesPerLine/2 {
				hex.WriteByte(' ')
			}
			if i < len(chunk) {
				fmt.Fprintf(&hex, "%02x ", chunk[i])
				text.WriteByte(printable(chunk[i]))
				continue
			}
			hex.WriteString("   ")
		}
		lines = append(lines, fmt.Sprintf("%08x  %s |%s|", start, hex.String(), text.String()))
	}
	return lines
}

// Rows written one at a time are the rows the whole dump had, at every length
// of a last, short row.
func TestHexRowsMatchTheOldDump(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for size := range 70 {
		data := make([]byte, size)
		for i := range data {
			data[i] = byte(r.IntN(256))
		}
		want, got := oldHexDump(data), hexDump(data)
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("%d bytes:\n%s\nwant\n%s", size, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		if n := hexLineCount(data); n != len(want) {
			t.Errorf("%d bytes: %d rows counted, the dump has %d", size, n, len(want))
		}
	}
}

// openBinary opens size bytes of noise in the viewer, 120 by 40.
func openBinary(t *testing.T, size int) (tea.Model, []byte) {
	t.Helper()
	m, data := binaryOnScreen(t, size)
	return press(t, m, "v"), data
}

// binaryOnScreen writes size bytes of noise to a file and puts the cursor on
// it in a 120 by 40 window, ready for v.
func binaryOnScreen(t *testing.T, size int) (tea.Model, []byte) {
	t.Helper()
	data := make([]byte, size)
	r := rand.New(rand.NewPCG(3, 4))
	for i := range data {
		data[i] = byte(r.IntN(256))
	}
	data[0] = 0 // binary, whatever the noise
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "blob.bin"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	m := focusEntry(t, newInDir(t, dir), "blob.bin")
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	return m, data
}

// The most the viewer reads opens, and goes to its last row, in well under
// the seconds a whole dump took. Only the viewer is timed, not making the
// file: CI runs the tests under the race detector, which is several times
// slower at writing 16 MB of noise a byte at a time.
func TestBigBinaryOpensQuickly(t *testing.T) {
	m, data := binaryOnScreen(t, maxViewBytes)
	start := time.Now()
	m = press(t, m, "v")
	m = press(t, m, "G")
	screen := m.View()
	if took := time.Since(start); took > time.Second {
		t.Errorf("opening 16 MB in hex and going to the end took %v", took)
	}
	last := oldHexDump(data[len(data)-hexBytesPerLine:])[0]
	last = fmt.Sprintf("%08x", len(data)-hexBytesPerLine) + last[8:]
	if !strings.Contains(screen, last) {
		t.Errorf("the last row is not on screen:\n%s", screen)
	}
	if !strings.Contains(m.(Model).viewerFooter(), "100%") {
		t.Errorf("at the end the footer says %s", m.(Model).viewerFooter())
	}
}

// Scrolling shows the rows the dump has there, and the window is always as
// tall as the viewport.
func TestHexWindowFollowsTheScroll(t *testing.T) {
	m, data := openBinary(t, 64<<10)
	dump := oldHexDump(data)
	for _, key := range []string{"pgdown", "pgdown", "down", "up", "end", "home"} {
		m = press(t, m, key)
		app := m.(Model)
		top := app.viewport.YOffset
		body := app.viewerBody()
		if !strings.Contains(body, dump[top]) {
			t.Errorf("after %s at row %d the window lacks %q", key, top, dump[top])
		}
		if h := strings.Count(body, "\n") + 1; h != app.viewport.Height {
			t.Errorf("after %s the window is %d rows, the viewport %d", key, h, app.viewport.Height)
		}
	}
}

// A search over the dump finds the rows the whole dump would have, and n takes
// the window to them.
func TestHexSearchFindsTheRows(t *testing.T) {
	m, data := openBinary(t, 64<<10)
	needle := "ff 0"
	var want []int
	for i, row := range oldHexDump(data) {
		if strings.Contains(row, needle) {
			want = append(want, i)
		}
	}
	if len(want) < 2 {
		t.Fatalf("the noise has %d rows with %q; pick another", len(want), needle)
	}

	m = press(t, m, "/")
	for _, r := range needle {
		m = press(t, m, string(r))
	}
	m = press(t, m, "enter")
	app := m.(Model)
	if fmt.Sprint(app.viewer.matches) != fmt.Sprint(want) {
		t.Fatalf("hits on rows %v, want %v", app.viewer.matches, want)
	}
	m = press(t, m, "n")
	app = m.(Model)
	second := want[1]
	if top := app.viewport.YOffset; second < top || second >= top+app.viewport.Height {
		t.Errorf("n left row %d out of the window at %d", second, top)
	}
}

// A binary file opens without its text lines, and x still brings them up.
func TestBinaryTextComesWhenAskedFor(t *testing.T) {
	m, _ := openBinary(t, 4096)
	if lines := m.(Model).viewer.lines; lines != nil {
		t.Errorf("a binary file was split into %d lines it is not showing", len(lines))
	}
	m = press(t, m, "x")
	app := m.(Model)
	if app.viewer.hex || len(app.viewer.lines) == 0 {
		t.Fatalf("x left hex %v with %d lines", app.viewer.hex, len(app.viewer.lines))
	}
	if strings.Contains(app.viewerBody(), "00000000  ") {
		t.Errorf("x still shows the dump:\n%s", app.viewerBody())
	}
	m = press(t, m, "x")
	if !strings.Contains(m.(Model).viewerBody(), "00000000  ") {
		t.Errorf("x again does not bring the dump back")
	}
}

// Every way of moving the viewer's ? overlay lists moves the view, the way it
// says: a line, half a page, a page, the ends.
func TestViewerMovesTheWayItsHelpSays(t *testing.T) {
	m, _ := openBinary(t, 64<<10)
	page := m.(Model).viewport.Height
	help := m.(Model).viewerHelpRows()
	listed := func(k string) bool {
		for _, r := range help {
			if strings.Contains(" "+r.key+" ", " "+k+" ") {
				return true
			}
		}
		return false
	}
	for _, step := range []struct {
		key, label string
		want       func(before int) int
	}{
		{"j", "j", func(b int) int { return b + 1 }},
		{"k", "k", func(b int) int { return b - 1 }},
		{" ", "Space", func(b int) int { return b + page }},
		{"b", "b", func(b int) int { return b - page }},
		{"d", "d", func(b int) int { return b + page/2 }},
		{"u", "u", func(b int) int { return b - page/2 }},
		{"G", "G", func(int) int { return hexLineCount(make([]byte, 64<<10)) - page }},
		{"g", "g", func(int) int { return 0 }},
	} {
		if !listed(step.label) {
			t.Errorf("the help does not list %s", step.label)
		}
		m = press(t, m, "pgdown")
		m = press(t, m, "pgdown")
		before := m.(Model).viewport.YOffset
		m = press(t, m, step.key)
		if got, want := m.(Model).viewport.YOffset, step.want(before); got != want {
			t.Errorf("%s moved from row %d to %d, want %d", step.label, before, got, want)
		}
	}
}
