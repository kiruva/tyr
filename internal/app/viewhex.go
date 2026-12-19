package app

import (
	"bytes"
	"strconv"
	"strings"
)

// The hex dump is never built whole. Row n of it is always the same sixteen
// bytes, so the viewport scrolls over empty lines standing in for the rows,
// and only the rows in the window are written out, each time it is drawn. A
// file of any size then opens at once, and holds no more memory than its
// bytes. Searching walks the rows the same way, keeping only which ones hit.

const hexDigits = "0123456789abcdef"

// hexRowWidth is how long a full row is: offset, the sixteen bytes in two
// groups, and the printable column.
const hexRowWidth = 8 + 2 + hexBytesPerLine*3 + 1 + 2 + hexBytesPerLine + 1

// hexLineCount is how many rows the dump of data has: an empty file still has
// the one that says so.
func hexLineCount(data []byte) int {
	return max((len(data)+hexBytesPerLine-1)/hexBytesPerLine, 1)
}

// appendHexLine writes row n of data's dump onto buf: the offset, the bytes
// in two groups of eight, and the printable characters they stand for, as in
//
//	00000010  68 65 6c 6c 6f 20 77 6f  72 6c 64 0a              |hello world.|
func appendHexLine(buf, data []byte, n int) []byte {
	if len(data) == 0 {
		return append(buf, "(empty)"...)
	}
	start := n * hexBytesPerLine
	chunk := data[start:min(start+hexBytesPerLine, len(data))]

	offset := strconv.FormatUint(uint64(start), 16)
	for range 8 - len(offset) {
		buf = append(buf, '0')
	}
	buf = append(buf, offset...)
	buf = append(buf, ' ', ' ')
	for i := range hexBytesPerLine {
		if i == hexBytesPerLine/2 {
			buf = append(buf, ' ')
		}
		if i < len(chunk) {
			buf = append(buf, hexDigits[chunk[i]>>4], hexDigits[chunk[i]&0x0f], ' ')
		} else {
			buf = append(buf, ' ', ' ', ' ')
		}
	}
	buf = append(buf, ' ', '|')
	for _, b := range chunk {
		buf = append(buf, printable(b))
	}
	return append(buf, '|')
}

// hexDump is the whole dump, one string a row. The viewer draws and searches
// the rows as it goes instead (viewerBody, hexMatches); this is for whatever
// still wants every line at once.
func hexDump(data []byte) []string {
	lines := make([]string, hexLineCount(data))
	buf := make([]byte, 0, hexRowWidth)
	for n := range lines {
		lines[n] = string(appendHexLine(buf[:0], data, n))
	}
	return lines
}

// hexMatches is the rows of data's dump that hold needle, already in lower
// case, by the same rule as the text: a row is a line, and case is ignored.
// Every row is written into the one buffer, so a search over a big file
// allocates next to nothing.
func hexMatches(data []byte, needle string) []int {
	if needle == "" {
		return nil
	}
	want := []byte(needle)
	var hits []int
	buf := make([]byte, 0, hexRowWidth)
	for n := range hexLineCount(data) {
		buf = appendHexLine(buf[:0], data, n)
		lowerASCII(buf)
		if bytes.Contains(buf, want) {
			hits = append(hits, n)
		}
	}
	return hits
}

// lowerASCII lowers buf in place. A row of the dump is ASCII through and
// through: the digits, and the printable column, which shows anything else
// as a dot.
func lowerASCII(buf []byte) {
	for i, b := range buf {
		if 'A' <= b && b <= 'Z' {
			buf[i] = b + 'a' - 'A'
		}
	}
}

// printable is the character a byte stands for in the hex dump's right column.
func printable(b byte) byte {
	if b >= 0x20 && b < 0x7f {
		return b
	}
	return '.'
}

// viewerBody is the window of the viewer: the viewport as it is, or, over a
// hex dump, the rows it is scrolled to, written now and drawn the way the
// viewport would draw them.
func (m Model) viewerBody() string {
	if !m.viewer.hex {
		return m.viewport.View()
	}
	top := m.viewport.YOffset
	bottom := min(top+m.viewport.Height, hexLineCount(m.viewer.raw))

	currentLine := -1
	if len(m.viewer.matches) > 0 && m.viewer.current < len(m.viewer.matches) {
		currentLine = m.viewer.matches[m.viewer.current]
	}
	rows := make([]string, 0, max(bottom-top, 0))
	buf := make([]byte, 0, hexRowWidth)
	for n := top; n < bottom; n++ {
		row := string(appendHexLine(buf[:0], m.viewer.raw, n))
		if m.viewer.query != "" {
			if marked, ok := markMatches(row, m.viewer.query, n == currentLine); ok {
				row = marked
			}
		}
		rows = append(rows, row)
	}

	window := m.viewport
	window.YOffset = 0
	window.SetContent(strings.Join(rows, "\n"))
	return window.View()
}

// textLines splits the file into lines the first time they are wanted: a
// binary file opens in hex without them (see newViewer).
func (v *viewerState) textLines() {
	if v.lines == nil && !v.hex {
		v.lines = splitLines(v.raw)
		v.widest = widestLine(v.lines)
	}
}
