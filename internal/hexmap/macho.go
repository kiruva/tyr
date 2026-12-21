package hexmap

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

// machoMap names a Mach-O file's header and load commands, each section by
// segment and name, and the tables the linker keeps in __LINKEDIT: symbols,
// strings, fixups, exports, the code signature. A universal binary is its
// header, then each architecture's file mapped in its own place.
func machoMap(d []byte) (Map, bool) {
	if len(d) < 8 {
		return nil, false
	}
	switch binary.BigEndian.Uint32(d) {
	case 0xcafebabe, 0xcafebabf:
		return fatMap(d)
	}
	if _, _, ok := machoKind(d); !ok {
		return nil, false
	}
	return layout(len(d), machoParts(d, 0, len(d), machoBudget), gapNamer(d, machoSegments(d, 0, len(d)))), true
}

// machoKind says whether d starts a thin Mach-O file, and how to read it.
func machoKind(d []byte) (binary.ByteOrder, bool, bool) {
	switch {
	case bytes.HasPrefix(d, []byte{0xcf, 0xfa, 0xed, 0xfe}):
		return binary.LittleEndian, true, true
	case bytes.HasPrefix(d, []byte{0xce, 0xfa, 0xed, 0xfe}):
		return binary.LittleEndian, false, true
	case bytes.HasPrefix(d, []byte{0xfe, 0xed, 0xfa, 0xcf}):
		return binary.BigEndian, true, true
	case bytes.HasPrefix(d, []byte{0xfe, 0xed, 0xfa, 0xce}):
		return binary.BigEndian, false, true
	}
	return nil, false, false
}

// fatMap maps a universal binary: its header and table of architectures, then
// each architecture's slice as a file of its own.
func fatMap(d []byte) (Map, bool) {
	is64 := binary.BigEndian.Uint32(d) == 0xcafebabf
	n := binary.BigEndian.Uint32(d[4:])
	if n == 0 || n > 20 { // a Java class file shares the magic; see filekind
		return nil, false
	}
	entry := 20
	if is64 {
		entry = 32
	}
	b := builder{size: len(d)}
	end := 8 + int(n)*entry
	if end > len(d) {
		return b.broken(0), true
	}
	parts := []Region{{0, end, "universal header, " + counted(int(n), "architecture", "architectures")}}
	var segments []Region
	mapped := map[int]bool{} // a slice listed twice is mapped once
	for i := range int(n) {
		e := d[8+i*entry:]
		var off, size uint64
		if is64 {
			off, size = binary.BigEndian.Uint64(e[8:]), binary.BigEndian.Uint64(e[16:])
		} else {
			off, size = uint64(binary.BigEndian.Uint32(e[8:])), uint64(binary.BigEndian.Uint32(e[12:]))
		}
		// A slice is checked against what was read, which may stop short of
		// the end of the file: its parts are clipped to that.
		lo, hi := int(min(off, uint64(len(d)))), int(min(off+size, uint64(len(d))))
		if off+size < off || lo >= hi || mapped[lo] {
			continue
		}
		mapped[lo] = true
		parts = append(parts, machoParts(d, lo, hi, machoBudget-len(parts))...)
		if len(segments) < maxParts {
			segments = append(segments, machoSegments(d, lo, hi)...)
		}
	}
	return layout(len(d), parts, gapNamer(d, segments)), true
}

// machoBudget is the most parts a Mach-O file, all its architectures
// together, may list: each segment command can list sections of its own, so
// a cap per table alone would allow millions.
const machoBudget = 4 * maxParts

// machoParts is the parts of the thin Mach-O file at d[base:end], placed where
// they are in d: at most budget of them.
func machoParts(d []byte, base, end, budget int) []Region {
	if budget <= 0 {
		return nil
	}
	f := d[base:end]
	bo, is64, ok := machoKind(f)
	if !ok || len(f) < 28 {
		return []Region{{base, end, unreadable}}
	}
	hdr := 28
	if is64 {
		hdr = 32
	}
	if len(f) < hdr {
		return []Region{{base, end, unreadable}}
	}
	ncmds, sizeofcmds := bo.Uint32(f[16:]), bo.Uint32(f[20:])
	parts := []Region{{base, base + hdr, machoHeaderLabel(f, bo, is64)}}
	cmdsEnd := hdr + int(min(sizeofcmds, uint32(len(f)-hdr)))
	parts = append(parts, Region{base + hdr, base + cmdsEnd, "load commands, " + counted(int(ncmds), "command", "commands")})

	add := func(off, size uint64, label string) {
		if len(parts) >= budget {
			return
		}
		if lo, hi, ok := span(off, size, len(f)); ok && hi > lo {
			parts = append(parts, Region{base + lo, base + hi, label})
		}
	}
	for off, i := hdr, uint32(0); i < min(ncmds, maxParts) && off+8 <= cmdsEnd && len(parts) < budget; i++ {
		cmd, size := bo.Uint32(f[off:]), int(bo.Uint32(f[off+4:]))
		if size < 8 || off+size > cmdsEnd {
			break
		}
		c := f[off : off+size]
		switch cmd {
		case 0x19, 0x1: // LC_SEGMENT_64, LC_SEGMENT: their sections
			for _, s := range machoSections(c, bo, cmd == 0x19) {
				if _, _, ok := span(s.off, s.size, len(f)); ok && len(parts) < budget {
					add(s.off, s.size, "section "+s.name()+", "+byteCount(int(s.size)))
				}
			}
		case 0x2: // LC_SYMTAB
			if len(c) >= 24 {
				entry := uint64(12)
				if is64 {
					entry = 16
				}
				add(uint64(bo.Uint32(c[8:])), uint64(bo.Uint32(c[12:]))*entry, "symbol table, "+counted(int(bo.Uint32(c[12:])), "symbol", "symbols"))
				add(uint64(bo.Uint32(c[16:])), uint64(bo.Uint32(c[20:])), "string table, "+byteCount(int(bo.Uint32(c[20:]))))
			}
		case 0xb: // LC_DYSYMTAB: the indirect symbol table
			if len(c) >= 64 {
				add(uint64(bo.Uint32(c[56:])), uint64(bo.Uint32(c[60:]))*4, "indirect symbols, "+counted(int(bo.Uint32(c[60:])), "entry", "entries"))
			}
		case 0x22, 0x80000022: // LC_DYLD_INFO(_ONLY)
			if len(c) >= 48 {
				for i, name := range []string{"rebase info", "bind info", "weak bind info", "lazy bind info", "export info"} {
					n := bo.Uint32(c[12+8*i:])
					add(uint64(bo.Uint32(c[8+8*i:])), uint64(n), name+", "+byteCount(int(n)))
				}
			}
		default:
			if name, ok := linkeditData[cmd]; ok && len(c) >= 16 {
				n := uint64(bo.Uint32(c[12:]))
				add(uint64(bo.Uint32(c[8:])), n, name+", "+byteCount(int(n)))
			}
		}
		off += size
	}
	return parts
}

// linkeditData is the load commands that point at one blob in __LINKEDIT.
var linkeditData = map[uint32]string{
	0x1d:       "code signature",
	0x1e:       "split info",
	0x26:       "function starts",
	0x29:       "data in code",
	0x2b:       "code signing requirements",
	0x2e:       "linker hints",
	0x80000033: "exports trie",
	0x80000034: "chained fixups",
}

type machoSection struct {
	seg, sect []byte // fixed-width fields, NUL-padded
	off, size uint64
}

// name is the section's name as segment,section; only made for the sections
// that are mapped, as a file can list hundreds of thousands that are not.
func (s machoSection) name() string {
	return fixedName(s.seg) + "," + fixedName(s.sect)
}

// machoSections is a segment command's sections that have bytes in the file.
func machoSections(c []byte, bo binary.ByteOrder, is64 bool) []machoSection {
	first, entry, nsectsAt := 56, 68, 48
	if is64 {
		first, entry, nsectsAt = 72, 80, 64
	}
	if len(c) < first {
		return nil
	}
	var out []machoSection
	n := int(bo.Uint32(c[nsectsAt:]))
	for i := 0; i < min(n, maxParts) && first+(i+1)*entry <= len(c); i++ {
		s := c[first+i*entry:]
		var size, off uint64
		var flags uint32
		if is64 {
			size, off, flags = bo.Uint64(s[40:]), uint64(bo.Uint32(s[48:])), bo.Uint32(s[64:])
		} else {
			size, off, flags = uint64(bo.Uint32(s[36:])), uint64(bo.Uint32(s[40:])), bo.Uint32(s[56:])
		}
		switch flags & 0xff {
		case 0x1, 0xc, 0x12: // zero-filled: in memory, not in the file
			continue
		}
		out = append(out, machoSection{s[16:32], s[:16], off, size})
	}
	return out
}

// machoSegments is the segments of the thin file at d[base:end], for naming
// the bytes between sections.
func machoSegments(d []byte, base, end int) []Region {
	f := d[base:end]
	bo, is64, ok := machoKind(f)
	hdr := 28
	if is64 {
		hdr = 32
	}
	if !ok || len(f) < hdr {
		return nil
	}
	ncmds, sizeofcmds := bo.Uint32(f[16:]), bo.Uint32(f[20:])
	cmdsEnd := hdr + int(min(sizeofcmds, uint32(len(f)-hdr)))
	var out []Region
	for off, i := hdr, uint32(0); i < min(ncmds, maxParts) && off+8 <= cmdsEnd; i++ {
		cmd, size := bo.Uint32(f[off:]), int(bo.Uint32(f[off+4:]))
		if size < 8 || off+size > cmdsEnd {
			break
		}
		c := f[off : off+size]
		var fileoff, filesize uint64
		switch {
		case cmd == 0x19 && len(c) >= 56:
			fileoff, filesize = bo.Uint64(c[40:]), bo.Uint64(c[48:])
		case cmd == 0x1 && len(c) >= 40:
			fileoff, filesize = uint64(bo.Uint32(c[32:])), uint64(bo.Uint32(c[36:]))
		default:
			off += size
			continue
		}
		if lo, hi, ok := span(fileoff, filesize, len(f)); ok && hi > lo {
			out = append(out, Region{base + lo, base + hi, "segment " + fixedName(c[8:24])})
		}
		off += size
	}
	return out
}

// fixedName is a name in a fixed-width, NUL-padded field.
func fixedName(b []byte) string {
	return text([]byte(strings.TrimRight(string(b), "\x00")))
}

func machoHeaderLabel(f []byte, bo binary.ByteOrder, is64 bool) string {
	bits := "32-bit"
	if is64 {
		bits = "64-bit"
	}
	kind := map[uint32]string{1: "object", 2: "executable", 4: "core dump", 6: "dynamic library", 8: "bundle"}[bo.Uint32(f[12:])]
	s := "Mach-O header, " + bits
	if kind != "" {
		s += " " + kind
	}
	return s + ", " + machoCPU(bo.Uint32(f[4:]), bo.Uint32(f[8:]))
}

// machoCPU names a CPU type; arm64e is told apart by its subtype.
func machoCPU(t, sub uint32) string {
	if t == 0x0100000c && sub&0xff == 2 {
		return "arm64e"
	}
	if n, ok := map[uint32]string{
		7: "i386", 0x01000007: "x86_64", 12: "arm", 0x0100000c: "arm64",
		0x0200000c: "arm64_32", 18: "ppc", 0x01000012: "ppc64",
	}[t]; ok {
		return n
	}
	return fmt.Sprintf("cpu %#x", t)
}
