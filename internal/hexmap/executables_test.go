package hexmap

import (
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"os"
	"strings"
	"testing"
)

// The tests build each format by hand, small enough to lay out byte by byte,
// and check the test binary itself against Go's own readers: it is an ELF
// file on Linux, a Mach-O file on macOS and a PE file on Windows, so CI checks
// a real one of each.

var le = binary.LittleEndian

// put writes v at off in b, as many bytes as its type has.
func put(b []byte, off int, v any) {
	switch v := v.(type) {
	case uint16:
		le.PutUint16(b[off:], v)
	case uint32:
		le.PutUint32(b[off:], v)
	case uint64:
		le.PutUint64(b[off:], v)
	case string:
		copy(b[off:], v)
	}
}

// elfFile is a 64-bit x86-64 executable:
//
//	0    ELF header
//	64   one program header, a LOAD r-x over the whole file
//	120  .text, 16 bytes
//	136  .shstrtab, 17 bytes, then 7 bytes of padding
//	160  three section headers: the null one, .text, .shstrtab
func elfFile() []byte {
	b := make([]byte, 352)
	put(b, 0, "\x7fELF\x02\x01\x01")
	put(b, 16, uint16(2))  // executable
	put(b, 18, uint16(62)) // x86-64
	put(b, 32, uint64(64)) // phoff
	put(b, 40, uint64(160))
	put(b, 52, uint16(64)) // ehsize
	put(b, 54, uint16(56))
	put(b, 56, uint16(1))
	put(b, 58, uint16(64))
	put(b, 60, uint16(3))
	put(b, 62, uint16(2)) // shstrndx

	put(b, 64, uint32(1))   // PT_LOAD
	put(b, 68, uint32(5))   // r-x
	put(b, 96, uint64(352)) // filesz

	copy(b[120:136], strings.Repeat("\x90", 16))
	put(b, 136, "\x00.text\x00.shstrtab\x00")

	section := func(i int, name, typ uint32, off, size uint64) {
		s := 160 + 64*i
		put(b, s, name)
		put(b, s+4, typ)
		put(b, s+24, off)
		put(b, s+32, size)
	}
	section(1, 1, 1, 120, 16) // .text, PROGBITS
	section(2, 7, 3, 136, 17) // .shstrtab, STRTAB
	return b
}

// machoFile is a 64-bit x86_64 executable:
//
//	0    header
//	32   load commands: an LC_SEGMENT_64 __TEXT with one section, LC_SYMTAB
//	208  48 bytes of 0xcc that only the segment accounts for
//	256  __TEXT,__text, 32 bytes
//	288  symbol table, 2 symbols
//	320  string table, 16 bytes
func machoFile() []byte {
	b := make([]byte, 336)
	put(b, 0, uint32(0xfeedfacf))
	put(b, 4, uint32(0x01000007))
	put(b, 12, uint32(2)) // executable
	put(b, 16, uint32(2))
	put(b, 20, uint32(152+24))

	put(b, 32, uint32(0x19))
	put(b, 36, uint32(152))
	put(b, 40, "__TEXT")
	put(b, 72, uint64(0))   // fileoff
	put(b, 80, uint64(288)) // filesize
	put(b, 96, uint32(1))   // nsects
	put(b, 104, "__text")
	put(b, 120, "__TEXT")
	put(b, 144, uint64(32)) // size
	put(b, 152, uint32(256))

	put(b, 184, uint32(0x2))
	put(b, 188, uint32(24))
	put(b, 192, uint32(288))
	put(b, 196, uint32(2))
	put(b, 200, uint32(320))
	put(b, 204, uint32(16))

	copy(b[208:256], strings.Repeat("\xcc", 48))
	copy(b[256:288], strings.Repeat("\x90", 32))
	return b
}

// fatFile is a universal binary holding machoFile twice, at 64 and 448.
func fatFile() []byte {
	thin := machoFile()
	b := make([]byte, 448+len(thin))
	binary.BigEndian.PutUint32(b, 0xcafebabe)
	binary.BigEndian.PutUint32(b[4:], 2)
	for i, off := range []uint32{64, 448} {
		e := b[8+20*i:]
		binary.BigEndian.PutUint32(e, 0x01000007)
		binary.BigEndian.PutUint32(e[8:], off)
		binary.BigEndian.PutUint32(e[12:], uint32(len(thin)))
		copy(b[off:], thin)
	}
	return b
}

// peFile is a PE32+ x86-64 executable:
//
//	0    DOS header, then its stub
//	128  PE header, then a 240-byte optional header
//	392  section table, one section, then padding
//	512  the section, 64 bytes, named "/4": the string table's .text.long
//	576  certificate table, 32 bytes
//	608  32 bytes appended after it all, which hold the string table
func peFile() []byte {
	b := make([]byte, 640)
	put(b, 0, "MZ")
	put(b, 0x3c, uint32(128))
	put(b, 64, "This program cannot be run in DOS mode.")
	put(b, 128, "PE\x00\x00")
	put(b, 132, uint16(0x8664))
	put(b, 134, uint16(1))
	put(b, 140, uint32(608)) // symbol table, empty, so the strings start here
	put(b, 148, uint16(240))
	put(b, 150, uint16(0x22))

	put(b, 152, uint16(0x20b))
	put(b, 152+108, uint32(16))  // data directories
	put(b, 152+144, uint32(576)) // the certificate table's, a file offset
	put(b, 152+148, uint32(32))

	put(b, 392, "/4")
	put(b, 392+16, uint32(64))
	put(b, 392+20, uint32(512))

	copy(b[512:576], strings.Repeat("\x90", 64))
	copy(b[576:608], strings.Repeat("\x30", 32))
	put(b, 608, uint32(16))
	put(b, 612, ".text.long\x00")
	return b
}

func TestELF(t *testing.T) {
	d := elfFile()
	m := For(d)
	tiles(t, m, d)
	if got, want := labels(m), "ELF header, 64-bit executable, x86-64 | program headers, 1 entry | "+
		"section .text, 16 bytes | section .shstrtab, 17 bytes | padding, 7 bytes | section headers, 3 entries"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestMachO(t *testing.T) {
	d := machoFile()
	m := For(d)
	tiles(t, m, d)
	if got, want := labels(m), "Mach-O header, 64-bit executable, x86_64 | load commands, 2 commands | "+
		"segment __TEXT, 48 bytes | section __TEXT,__text, 32 bytes | symbol table, 2 symbols | string table, 16 bytes"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestUniversal(t *testing.T) {
	d := fatFile()
	m := For(d)
	tiles(t, m, d)
	want(t, m, "universal header, 2 architectures", "padding",
		"Mach-O header", "section __TEXT,__text", "string table",
		"Mach-O header", "section __TEXT,__text", "string table")
	if r, _ := m.Covering(448 + 256); r.Start != 448+256 {
		t.Errorf("the second architecture's __text is not where it is: %+v", r)
	}
}

func TestPE(t *testing.T) {
	d := peFile()
	m := For(d)
	tiles(t, m, d)
	if got, want := labels(m), "DOS header | DOS stub | PE header, executable, x86-64 | optional header, PE32+ | "+
		"section table, 1 section | padding, 80 bytes | section .text.long, 64 bytes | "+
		"certificate table (signature), 32 bytes | after the sections (overlay), 32 bytes"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Every section Go's own reader finds in the test binary with bytes in the
// file is in the map, by name, where it is.
func TestOwnExecutable(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	d, err := os.ReadFile(exe)
	if err != nil {
		t.Skip(err)
	}
	type section struct {
		name      string
		off, size uint64 // where it is in the file, and the room it takes there
	}
	var sections []section
	switch {
	case strings.HasPrefix(string(d), "\x7fELF"):
		f, err := elf.NewFile(strings.NewReader(string(d)))
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range f.Sections {
			if s.Type != elf.SHT_NOBITS && s.Type != elf.SHT_NULL && s.Size > 0 {
				name := s.Name
				if s.Flags&elf.SHF_COMPRESSED != 0 {
					name += ", compressed"
				}
				sections = append(sections, section{name, s.Offset, s.FileSize})
			}
		}
	case strings.HasPrefix(string(d), "MZ"):
		f, err := pe.NewFile(strings.NewReader(string(d)))
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range f.Sections {
			if s.Size > 0 {
				sections = append(sections, section{s.Name, uint64(s.Offset), uint64(s.Size)})
			}
		}
	default:
		f, err := macho.NewFile(strings.NewReader(string(d)))
		if err != nil {
			t.Skipf("the test binary is no format this test knows: %v", err)
		}
		for _, s := range f.Sections {
			switch s.Flags & 0xff {
			case 0x1, 0xc, 0x12: // zero-filled
				continue
			}
			if s.Size > 0 {
				sections = append(sections, section{s.Seg + "," + s.Name, uint64(s.Offset), s.Size})
			}
		}
	}

	m := For(d)
	tiles(t, m, d)
	if len(sections) == 0 {
		t.Fatal("Go's reader found no sections")
	}
	for _, s := range sections {
		r, ok := m.Covering(int(s.off))
		if !ok || r.Start != int(s.off) || r.Label != "section "+text([]byte(s.name))+", "+byteCount(int(s.size)) {
			t.Errorf("section %s at %#x, %d bytes: the map has %+v", s.name, s.off, s.size, r)
		}
	}
}

// A file cut short, or with tables that point past its end, maps as far as it
// can and still covers every byte.
func TestBrokenExecutables(t *testing.T) {
	lying := elfFile()
	put(lying, 40, uint64(1<<40)) // section headers a terabyte in
	badPE := peFile()
	put(badPE, 0x3c, uint32(5000))
	for name, d := range map[string][]byte{
		"elf cut":       elfFile()[:30],
		"elf lies":      lying,
		"elf cut later": elfFile()[:200],
		"macho cut":     machoFile()[:100],
		"fat cut":       fatFile()[:500],
		"pe cut":        peFile()[:400],
	} {
		m := For(d)
		if m == nil {
			t.Errorf("%s: no map", name)
			continue
		}
		tiles(t, m, d)
	}
	if m := For(lying); strings.Contains(labels(m), "section headers") {
		t.Errorf("section headers a terabyte in were mapped: %s", labels(m))
	}
	if m := For(badPE); m != nil {
		t.Errorf("MZ without a PE header was taken for a program: %s", labels(m))
	}
}

// Text that happens to start with MZ is not a program.
func TestMZTextIsNotAProgram(t *testing.T) {
	text := []byte("MZ is how this note starts, and nothing in it is a program." + strings.Repeat(" more text", 20))
	if m := For(text); m != nil {
		t.Errorf("text mapped as %s", labels(m))
	}
}

// A position-independent program (how Linux distributions build them) has
// a shared library's type, and a PT_INTERP header naming its loader.
func TestELFPIE(t *testing.T) {
	d := elfFile()
	put(d, 16, uint16(3)) // ET_DYN
	if got := For(d)[0].Label; got != "ELF header, 64-bit shared object, x86-64" {
		t.Errorf("a library: %q", got)
	}
	put(d, 64, uint32(3)) // the one program header is PT_INTERP
	if got := For(d)[0].Label; got != "ELF header, 64-bit executable (PIE), x86-64" {
		t.Errorf("a PIE program: %q", got)
	}
}

// A Java class file starts with the universal binary's magic number.
func TestJavaClassIsNotUniversal(t *testing.T) {
	class := []byte{0xca, 0xfe, 0xba, 0xbe, 0, 0, 0, 52, 0, 10, 1, 2, 3}
	if m := For(class); m != nil {
		t.Errorf("a class file mapped as %s", labels(m))
	}
}
