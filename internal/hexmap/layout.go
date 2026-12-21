package hexmap

import (
	"bytes"
	"sort"
)

// An executable is not a chain of parts the way an image is: its headers hold
// tables that point anywhere in the file, in any order, with gaps between the
// parts and, in odd files, overlaps. layout turns such a list into a map that
// covers the file exactly.

// maxParts caps how many parts a table may add: a file claiming a million
// sections is not going to get a million labels.
const maxParts = 4096

// layout makes a map of the file from parts in any order. Each part is clipped
// to the file, a part that overlaps one before it gives way where they meet,
// and every gap gets what gap says about it.
func layout(size int, parts []Region, gap func(lo, hi int) string) Map {
	sort.SliceStable(parts, func(i, j int) bool { return parts[i].Start < parts[j].Start })
	var m Map
	at := 0
	for _, p := range parts {
		p.Start, p.End = max(p.Start, at), min(p.End, size)
		if p.Start >= p.End {
			continue
		}
		if len(m) >= maxRegions-2 { // room for a gap and the part, or the end
			return append(m, Region{at, size, tooMany})
		}
		if p.Start > at {
			m = append(m, Region{at, p.Start, gap(at, p.Start)})
		}
		m = append(m, p)
		at = p.End
	}
	if at < size {
		m = append(m, Region{at, size, gap(at, size)})
	}
	return m
}

// gapNamer labels the bytes between listed parts: padding if they are all
// zero, else the segment they fall in if one is known, and otherwise bytes
// the headers do not account for.
func gapNamer(d []byte, segments []Region) func(lo, hi int) string {
	return func(lo, hi int) string {
		if allZero(d[lo:hi]) {
			return "padding, " + byteCount(hi-lo)
		}
		for _, s := range segments {
			if s.Start <= lo && lo < s.End {
				return s.Label + ", " + byteCount(hi-lo)
			}
		}
		return "unlisted, " + byteCount(hi-lo)
	}
}

func allZero(b []byte) bool {
	return len(bytes.TrimLeft(b, "\x00")) == 0
}

// span is the part [off, off+n) when it lies in a file of size bytes, guarding
// against lengths that overflow or point past the end.
func span(off, n uint64, size int) (int, int, bool) {
	if off > uint64(size) || n > uint64(size)-off {
		return 0, 0, false
	}
	return int(off), int(off + n), true
}

// cString is the NUL-terminated name at off in table, or "" if there is none.
func cString(table []byte, off uint64) string {
	if off >= uint64(len(table)) {
		return ""
	}
	name := table[off:]
	if end := bytes.IndexByte(name, 0); end >= 0 {
		name = name[:end]
	}
	return text(name)
}
