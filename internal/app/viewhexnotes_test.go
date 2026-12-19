package app

import (
	"bytes"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// pngInViewer opens a PNG of noise, big enough for its image data to run
// over many rows, in the hex dump at width columns.
func pngInViewer(t *testing.T, width int) tea.Model {
	t.Helper()
	// Noise does not compress, so the image data runs over many rows.
	img := image.NewGray(image.Rect(0, 0, 64, 64))
	r := rand.New(rand.NewPCG(5, 6))
	for i := range img.Pix {
		img.Pix[i] = byte(r.IntN(256))
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "noise.png"), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	m := focusEntry(t, newInDir(t, dir), "noise.png")
	m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: 20})
	m = press(t, m, "v")
	if !m.(Model).viewer.hex {
		m = press(t, m, "x") // an image opens on its metadata
	}
	return m
}

// From 100 columns the dump has a column saying which part of the file each
// row holds; the rows stay inside the window, cut at its edge.
func TestHexNotesColumn(t *testing.T) {
	m := pngInViewer(t, 120)
	body := m.(Model).viewerBody()
	for _, want := range []string{"▸ PNG signature · ▸ IHDR 64×64", "▸ IDAT image data", "│"} {
		if !strings.Contains(body, want) {
			t.Errorf("the notes lack %q:\n%s", want, body)
		}
	}
	for i, line := range strings.Split(body, "\n") {
		if w := lipgloss.Width(line); w > 120 {
			t.Errorf("row %d is %d wide in a 120-column window", i, w)
		}
	}
}

// Below 100 columns the dump is as it always was.
func TestHexNotesNeedRoom(t *testing.T) {
	m := pngInViewer(t, 99)
	if body := m.(Model).viewerBody(); strings.ContainsAny(body, "▸│") {
		t.Errorf("notes in a 99-column window:\n%s", body)
	}
}

// Scrolled into the middle of a part, the top row says which part it is.
func TestHexNotesNameThePartOnTop(t *testing.T) {
	m := pngInViewer(t, 140)
	m = press(t, m, "j")
	m = press(t, m, "j")
	m = press(t, m, "j")
	first := strings.SplitN(m.(Model).viewerBody(), "\n", 2)[0]
	if !strings.Contains(first, ", continued") {
		t.Errorf("the top row does not say what it is inside: %q", first)
	}
}

// The last row of a file is short; its note still starts in the column.
func TestHexNotesLineUp(t *testing.T) {
	m := pngInViewer(t, 140)
	m = press(t, m, "G")
	rows := strings.Split(strings.TrimRight(m.(Model).viewerBody(), " \n"), "\n")
	last := rows[len(rows)-1]
	if at := strings.Index(last, "│"); at != hexRowWidth+2 {
		t.Errorf("the last row's note starts at %d, want %d: %q", at, hexRowWidth+2, last)
	}
}

// A file hexmap does not know has no column, whatever the width.
func TestHexNotesOnlyForKnownFormats(t *testing.T) {
	m, _ := openBinary(t, 4096)
	m, _ = m.Update(tea.WindowSizeMsg{Width: 160, Height: 20})
	if body := m.(Model).viewerBody(); strings.ContainsAny(body, "▸│") {
		t.Errorf("notes for noise:\n%s", body)
	}
}
