package filekind

import (
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

// detailsWidth is the room the info dialog's details row has.
const detailsWidth = 40

func TestDetails(t *testing.T) {
	db, err := os.ReadFile("testdata/small.db")
	if err != nil {
		t.Fatal(err)
	}
	// The header and one program header of a 64-bit x86-64 ELF file, of the
	// type given; the program header is PT_INTERP when interp.
	elfOf := func(typ uint16, interp bool) []byte {
		ph := uint32(1)
		if interp {
			ph = 3
		}
		return cat("\x7fELF\x02\x01\x01", pad(9), le16(typ), le16(62), pad(12),
			le32(64), le32(0), pad(12), le16(64), le16(56), le16(1), pad(6),
			le32(ph), pad(52))
	}
	// A PE32+ program with one section of 0x200 bytes at 0x200, a
	// certificate table of certSize at 0x400 when certSize is not 0.
	peOf := func(certSize uint32) []byte {
		opt := cat(le16(0x20b), pad(106), le32(16), pad(32), le32(0x400), le32(certSize), pad(88))
		return cat("MZ", pad(0x3a), le32(0x40), "PE\x00\x00", le16(0x8664), le16(1), pad(12), le16(240), le16(0x22),
			opt, ".text\x00\x00\x00", pad(8), le32(0x200), le32(0x200), pad(16))
	}
	// A thin 64-bit Mach-O file whose one load command is cmd.
	machOf := func(cmd uint32) []byte {
		return cat(le32(0xfeedfacf), le32(0x01000007), pad(4), le32(2), le32(1), le32(16), pad(8), le32(cmd), le32(16), pad(8))
	}
	pngOf := func(chunk string) []byte {
		return cat("\x89PNG\r\n\x1a\n", be32(13), "IHDR", be32(1), be32(1), "\x08\x02\x00\x00\x00", be32(0),
			be32(4), chunk, "data", be32(0), be32(0), "IDAT", be32(0))
	}
	wavOf := func(dataSize uint32) []byte {
		return cat("RIFF", le32(36+dataSize), "WAVE", "fmt ", le32(16), le16(1), le16(2), le32(8000), le32(32000), le16(4), le16(16),
			"data", le32(dataSize))
	}
	avi := cat("RIFF", le32(1000), "AVI ", "LIST", le32(4+8+56), "hdrl", "avih", le32(56),
		le32(40000), pad(12), le32(1500), pad(12), le32(640), le32(480), pad(16))

	for _, c := range []struct {
		name string
		b    []byte
		size int64 // 0: as long as b
		want string
	}{
		{"PNG with C2PA", pngOf("caBX"), 0, c2pa},
		{"PNG without", pngOf("tEXt"), 0, ""},
		{"JPEG with Exif and C2PA", cat("\xff\xd8", "\xff\xe1", be16(10), "Exif\x00\x00MM", "\xff\xeb", be16(20), "JP", pad(4), "jumbc2pa", pad(4), "\xff\xda"), 0, c2pa + " · Exif metadata"},
		{"WebP with C2PA", cat("RIFF", le32(100), "WEBP", "VP8X", le32(10), pad(10), "C2PA", le32(4), pad(4)), 0, c2pa},
		{"WAV", wavOf(32000 * 125), 0, "2:05"},
		{"AVI", avi, 0, "1,500 frames · 1:00"},
		{"SQLite", db, 0, "15 pages of 512 B · 2 tables, 1 index"},
		{"static ELF program", elfOf(2, false), 0, "statically linked"},
		{"dynamic ELF program", elfOf(2, true), 0, "dynamically linked"},
		{"PIE program", elfOf(3, true), 0, "dynamically linked"},
		{"ELF library", elfOf(3, false), 0, ""},
		{"signed PE", peOf(0x100), 0x500, "signed"},
		{"PE with a payload", peOf(0), 3 << 20, "3.0 MB appended"},
		{"plain PE", peOf(0), 0x400, ""},
		{"signed Mach-O", machOf(0x1d), 0, "signed"},
		{"unsigned Mach-O", machOf(0x2), 0, ""},
		{"text starting MZ", []byte("MZ is how this note starts.\n"), 0, ""},
	} {
		size := c.size
		if size == 0 {
			size = int64(len(c.b))
		}
		got := Details(c.b, size)
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if n := utf8.RuneCountInString(got); n > detailsWidth {
			t.Errorf("%s: %d characters, over the row's %d", c.name, n, detailsWidth)
		}
	}
}

func TestTypeRowSizes(t *testing.T) {
	heic := cat(be32(24), "ftyp", "heic", pad(12),
		be32(20), "ispe", pad(4), be32(512), be32(512), // a tile
		be32(20), "ispe", pad(4), be32(4032), be32(3024)) // the image
	if got := Describe(heic, int64(len(heic))); got != "HEIC image, 4032×3024" {
		t.Errorf("HEIC: %q", got)
	}
	avi := cat("RIFF", le32(1000), "AVI ", "LIST", le32(4+8+56), "hdrl", "avih", le32(56),
		pad(32), le32(640), le32(480), pad(16))
	if got := Describe(avi, 1000); got != "AVI video, 640×480" {
		t.Errorf("AVI: %q", got)
	}
}

// Cut anywhere, the details of each sample come out without a panic.
func TestDetailsSurviveTruncation(t *testing.T) {
	db, _ := os.ReadFile("testdata/small.db")
	for _, s := range [][]byte{
		db[:1024],
		cat("RIFF", le32(1000), "AVI ", "LIST", le32(68), "hdrl", "avih", le32(56), pad(56)),
		cat("MZ", pad(0x3a), le32(0x40), "PE\x00\x00", le16(0x8664), le16(9), pad(12), le16(240), pad(300)),
		cat(be32(0xcafebabe), be32(2), pad(16), be32(64), pad(8), be32(0xffffffff), pad(30)),
		cat("\x7fELF\x02\x01\x01", pad(9), le16(3), pad(40)),
	} {
		for n := range len(s) {
			_ = Details(s[:n], int64(len(s)))
		}
	}
	if got := Details([]byte(strings.Repeat("x", 10)), 10); got != "" {
		t.Errorf("text has details: %q", got)
	}
}

// Whatever the bytes, Details does not panic, and stays one row.
func FuzzDetails(f *testing.F) {
	db, _ := os.ReadFile("testdata/small.db")
	for _, s := range [][]byte{
		db, []byte("\x89PNG\r\n\x1a\n"), []byte("\xff\xd8\xff\xe1"), []byte("RIFF\x00\x00\x00\x00AVI LIST"),
		[]byte("RIFF\x00\x00\x00\x00WAVEfmt "), []byte("\x7fELF\x02\x01\x01"), []byte("MZ"),
		{0xcf, 0xfa, 0xed, 0xfe}, {0xca, 0xfe, 0xba, 0xbe, 0, 0, 0, 2},
	} {
		f.Add(s, int64(len(s)))
	}
	f.Fuzz(func(t *testing.T, b []byte, size int64) {
		if size < int64(len(b)) {
			size = int64(len(b))
		}
		if strings.Contains(Details(b, size), "\n") {
			t.Error("a details row with a line break")
		}
	})
}
