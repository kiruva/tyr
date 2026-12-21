package hexmap

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// elfMap names an ELF file's header, its program and section header tables,
// and each section that has bytes in the file, by name. The bytes between
// sections are named by the segment they load into.
func elfMap(d []byte) (Map, bool) {
	if !bytes.HasPrefix(d, []byte("\x7fELF")) {
		return nil, false
	}
	b := builder{size: len(d)}
	if len(d) < 52 || (d[4] != 1 && d[4] != 2) || (d[5] != 1 && d[5] != 2) {
		return b.broken(0), true
	}
	is64 := d[4] == 2
	var bo binary.ByteOrder = binary.LittleEndian
	if d[5] == 2 {
		bo = binary.BigEndian
	}
	word := func(off int) uint64 { // a 32- or 64-bit field, as the class has it
		if is64 {
			return bo.Uint64(d[off:])
		}
		return uint64(bo.Uint32(d[off:]))
	}

	ehsize := 52
	phoff, shoff := word(28), word(32)
	at := 42 // phentsize, phnum, shentsize, shnum, shstrndx
	if is64 {
		if len(d) < 64 {
			return b.broken(0), true
		}
		ehsize, phoff, shoff, at = 64, word(32), word(40), 54
	}
	phentsize, phnum := uint64(bo.Uint16(d[at:])), uint64(bo.Uint16(d[at+2:]))
	shentsize, shnum := uint64(bo.Uint16(d[at+4:])), uint64(bo.Uint16(d[at+6:]))
	shstrndx := uint64(bo.Uint16(d[at+8:]))

	parts := []Region{{0, ehsize, ""}}
	pie := false

	// An entry must hold the fields read from it, whatever size the header
	// claims entries are.
	minPh, minSh := uint64(32), uint64(40)
	if is64 {
		minPh, minSh = 56, 64
	}

	var segments []Region
	if lo, hi, ok := span(phoff, phentsize*phnum, len(d)); ok && phnum > 0 && phentsize >= minPh {
		parts = append(parts, Region{lo, hi, "program headers, " + counted(int(phnum), "entry", "entries")})
		for i := uint64(0); i < min(phnum, maxParts); i++ {
			e := d[lo+int(i*phentsize):]
			typ := bo.Uint32(e)
			var off, size, flags uint64
			if is64 {
				flags, off, size = uint64(bo.Uint32(e[4:])), bo.Uint64(e[8:]), bo.Uint64(e[32:])
			} else {
				off, size, flags = uint64(bo.Uint32(e[4:])), uint64(bo.Uint32(e[16:])), uint64(bo.Uint32(e[24:]))
			}
			if s, t, ok := span(off, size, len(d)); ok && t > s {
				segments = append(segments, Region{s, t, "segment " + elfSegmentName(typ, flags)})
			}
			pie = pie || typ == 3 // PT_INTERP: it names a loader, so it is a program
		}
	}

	if lo, hi, ok := span(shoff, shentsize*shnum, len(d)); ok && shnum > 0 && shentsize >= minSh {
		parts = append(parts, Region{lo, hi, "section headers, " + counted(int(shnum), "entry", "entries")})
		entry := func(i uint64) (name, typ uint32, flags, off, size uint64) {
			e := d[lo+int(i*shentsize):]
			name, typ = bo.Uint32(e), bo.Uint32(e[4:])
			if is64 {
				return name, typ, bo.Uint64(e[8:]), bo.Uint64(e[24:]), bo.Uint64(e[32:])
			}
			return name, typ, uint64(bo.Uint32(e[8:])), uint64(bo.Uint32(e[16:])), uint64(bo.Uint32(e[20:]))
		}
		var names []byte
		if shstrndx < shnum {
			_, _, _, off, size := entry(shstrndx)
			if s, t, ok := span(off, size, len(d)); ok {
				names = d[s:t]
			}
		}
		for i := uint64(1); i < min(shnum, maxParts); i++ {
			nameOff, typ, flags, off, size := entry(i)
			if typ == 8 { // SHT_NOBITS: .bss and its kind take no room in the file
				continue
			}
			s, t, ok := span(off, size, len(d))
			if !ok || t == s {
				continue
			}
			name := cString(names, uint64(nameOff))
			if name == "" {
				name = fmt.Sprintf("#%d", i)
			}
			if flags&0x800 != 0 { // SHF_COMPRESSED: the size is what it packs to
				name += ", compressed"
			}
			parts = append(parts, Region{s, t, "section " + name + ", " + byteCount(t-s)})
		}
	}
	parts[0].Label = elfHeaderLabel(d, bo, is64, pie)
	return layout(len(d), parts, gapNamer(d, segments)), true
}

// elfHeaderLabel names the file from its header. A program built to load
// anywhere (PIE, as Linux distributions build them) has the type of a shared
// library; interp says it names a program loader, which a library does not.
func elfHeaderLabel(d []byte, bo binary.ByteOrder, is64, interp bool) string {
	bits := "32-bit"
	if is64 {
		bits = "64-bit"
	}
	kind := map[uint16]string{1: "object", 2: "executable", 3: "shared object", 4: "core dump"}[bo.Uint16(d[16:])]
	if kind == "shared object" && interp {
		kind = "executable (PIE)"
	}
	s := "ELF header, " + bits
	if kind != "" {
		s += " " + kind
	}
	if arch := elfMachines[bo.Uint16(d[18:])]; arch != "" {
		s += ", " + arch
	}
	return s
}

var elfMachines = map[uint16]string{
	3: "x86", 8: "MIPS", 20: "PowerPC", 21: "PowerPC 64", 22: "s390",
	40: "ARM", 62: "x86-64", 183: "arm64", 243: "RISC-V", 258: "LoongArch",
}

// elfSegmentName names a program header by its type, and a loadable one by
// its permissions too.
func elfSegmentName(typ uint32, flags uint64) string {
	switch typ {
	case 1:
		perm := []byte("---")
		if flags&4 != 0 {
			perm[0] = 'r'
		}
		if flags&2 != 0 {
			perm[1] = 'w'
		}
		if flags&1 != 0 {
			perm[2] = 'x'
		}
		return "LOAD " + string(perm)
	case 2:
		return "DYNAMIC"
	case 3:
		return "INTERP"
	case 4:
		return "NOTE"
	case 6:
		return "PHDR"
	case 7:
		return "TLS"
	}
	return fmt.Sprintf("type %#x", typ)
}
