package hexmap

import (
	"bytes"
	"encoding/binary"
	"strconv"
)

// peMap names a Windows executable's DOS header and stub, its PE and optional
// headers, the section table and each section, the Authenticode signature,
// and whatever is appended after the last section — an installer's payload,
// as a rule.
func peMap(d []byte) (Map, bool) {
	if !bytes.HasPrefix(d, []byte("MZ")) {
		return nil, false
	}
	b := builder{size: len(d)}
	if len(d) < 64 {
		return b.broken(0), true
	}
	le := binary.LittleEndian
	pe := int(le.Uint32(d[0x3c:]))
	if pe < 64 || pe > len(d)-24 || string(d[pe:pe+4]) != "PE\x00\x00" {
		// A DOS program, or not one: the header is all that can be said.
		b.add(0, 64, "DOS header")
		return b.broken(64), true
	}

	nsections := int(le.Uint16(d[pe+6:]))
	optSize := int(le.Uint16(d[pe+20:]))
	opt := pe + 24
	parts := []Region{
		{0, 64, "DOS header"},
		{64, pe, "DOS stub"},
		{pe, opt, peHeaderLabel(d[pe:])},
	}
	if optSize > 0 && opt+optSize <= len(d) {
		parts = append(parts, Region{opt, opt + optSize, peOptionalLabel(d[opt : opt+optSize])})
	}

	// Names longer than eight characters are "/N": N is where the name is in
	// the COFF string table, which follows the symbol table.
	var strtab []byte
	if symoff, nsyms := uint64(le.Uint32(d[pe+12:])), uint64(le.Uint32(d[pe+16:])); symoff != 0 {
		if lo, _, ok := span(symoff, nsyms*18, len(d)); ok {
			strtab = d[lo+int(nsyms*18):]
		}
	}

	table := opt + optSize
	lastEnd := table
	if lo, hi, ok := span(uint64(table), uint64(nsections)*40, len(d)); ok && nsections > 0 {
		parts = append(parts, Region{lo, hi, "section table, " + counted(nsections, "section", "sections")})
		lastEnd = hi
		for i := range min(nsections, maxParts) {
			s := d[lo+i*40:]
			size, off := uint64(le.Uint32(s[16:])), uint64(le.Uint32(s[20:]))
			if s0, s1, ok := span(off, size, len(d)); ok && s1 > s0 {
				parts = append(parts, Region{s0, s1, "section " + peSectionName(s[:8], strtab) + ", " + byteCount(s1-s0)})
				lastEnd = max(lastEnd, s1)
			}
		}
	}

	// The certificate table is the one data directory given as a place in
	// the file rather than an address in memory.
	if lo, hi, ok := peCertificate(d[opt:min(opt+optSize, len(d))]); ok {
		if s0, s1, ok := span(lo, hi, len(d)); ok && s1 > s0 {
			parts = append(parts, Region{s0, s1, "certificate table (signature), " + byteCount(s1-s0)})
			lastEnd = max(lastEnd, s1)
		}
	}

	gap := gapNamer(d, nil)
	return layout(len(d), parts, func(lo, hi int) string {
		if lo >= lastEnd {
			return "after the sections (overlay), " + byteCount(hi-lo)
		}
		return gap(lo, hi)
	}), true
}

func peHeaderLabel(h []byte) string {
	machine := map[uint16]string{0x14c: "x86", 0x8664: "x86-64", 0xaa64: "arm64", 0x1c0: "ARM", 0x1c4: "ARM"}[binary.LittleEndian.Uint16(h[4:])]
	kind := "executable"
	if binary.LittleEndian.Uint16(h[22:])&0x2000 != 0 {
		kind = "DLL"
	}
	s := "PE header, " + kind
	if machine != "" {
		s += ", " + machine
	}
	return s
}

func peOptionalLabel(o []byte) string {
	if len(o) < 2 {
		return "optional header"
	}
	switch binary.LittleEndian.Uint16(o) {
	case 0x10b:
		return "optional header, PE32"
	case 0x20b:
		return "optional header, PE32+"
	}
	return "optional header"
}

// peCertificate is the certificate table's place and size, from the optional
// header's data directories, if it has one.
func peCertificate(o []byte) (uint64, uint64, bool) {
	if len(o) < 2 {
		return 0, 0, false
	}
	countAt, dirs := 92, 96 // PE32
	if binary.LittleEndian.Uint16(o) == 0x20b {
		countAt, dirs = 108, 112 // PE32+
	}
	if len(o) < dirs || binary.LittleEndian.Uint32(o[countAt:]) <= 4 || len(o) < dirs+5*8 {
		return 0, 0, false
	}
	e := o[dirs+4*8:]
	off, size := uint64(binary.LittleEndian.Uint32(e)), uint64(binary.LittleEndian.Uint32(e[4:]))
	return off, size, off != 0 && size != 0
}

// peSectionName is a section's name, looked up in the string table when it is
// a "/N" reference to a long one.
func peSectionName(field, strtab []byte) string {
	name := fixedName(field)
	if len(name) < 2 || name[0] != '/' {
		return name
	}
	n, err := strconv.ParseUint(name[1:], 10, 32)
	if err != nil {
		return name
	}
	if long := cString(strtab, n); long != "" {
		return long
	}
	return name
}
