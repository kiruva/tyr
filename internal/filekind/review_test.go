package filekind

import (
	"strings"
	"testing"
)

// From review: files that crashed Describe or got the wrong name.

// A 38-byte zip whose first entry is "mimetype" with an extra field longer
// than the file: a truncated .epub or .odt looks like this.
func TestZipExtraFieldPastTheEnd(t *testing.T) {
	b := cat("PK\x03\x04", pad(22), le16(8), le16(0xffff), "mimetype")
	if got := Describe(b, 1000); got != "Zip archive" {
		t.Errorf("got %q", got)
	}
}

// Linux distributions build programs as PIE: a shared object's type, and a
// PT_INTERP header naming the loader.
func TestELFPIE(t *testing.T) {
	elf := func(phType uint32) []byte {
		return cat("\x7fELF\x02\x01\x01", pad(9), le16(3), le16(62), pad(12),
			le32(64), le32(0), pad(12), // phoff 64; shoff, flags
			le16(64), le16(56), le16(1), pad(6), // ehsize, phentsize, phnum
			le32(phType), pad(52))
	}
	if got := Describe(elf(1), 1000); got != "ELF 64-bit shared object, x86-64" {
		t.Errorf("a library: %q", got)
	}
	if got := Describe(elf(3), 1000); got != "ELF 64-bit executable (PIE), x86-64" {
		t.Errorf("a PIE program: %q", got)
	}
}

// Text that starts with a format's letters is text.
func TestTextWithAFormatsLetters(t *testing.T) {
	for _, s := range []string{
		"MZ is my initials; this is a note.\n",
		"ID3 tags: a list of what to fix.\n",
		"RIFF of the day: four chords.\n",
	} {
		if got := Describe([]byte(s), int64(len(s))); !strings.HasSuffix(got, "text") {
			t.Errorf("%q is %q", s, got)
		}
	}
}

// A package naming more than one Office part answers the same every time:
// the part named first.
func TestOfficeAnswerIsStable(t *testing.T) {
	b := zipOf(t, "[Content_Types].xml", `<Override PartName="/xl/workbook.xml"/><Override PartName="/word/document.xml"/>`)
	for range 50 {
		if got := Describe(b, int64(len(b))); got != "Excel spreadsheet (xlsx)" {
			t.Fatalf("got %q", got)
		}
	}
}
