package hexmap

import (
	"bytes"
	"encoding/binary"
	"strings"
)

// zipMap names a ZIP archive's entries (and so a .jar, .docx, .xlsx, .epub,
// .apk or .ipa's) each by name, how it is packed and its size, then the
// central directory and the end record.
//
// The central directory at the end lists the entries, but the viewer may
// hold only the start of a big archive; so the entries are walked from the
// front, and the directory, when it is there, fills in sizes an entry left
// for after its data.
func zipMap(d []byte) (Map, bool) {
	if !bytes.HasPrefix(d, []byte("PK\x03\x04")) && !bytes.HasPrefix(d, []byte("PK\x05\x06")) {
		return nil, false
	}
	le := binary.LittleEndian
	dir := readZipDir(d)

	var parts []Region
	off, n := 0, 0
	for ; n < maxParts && off+30 <= len(d) && string(d[off:off+4]) == "PK\x03\x04"; n++ {
		flags, method := le.Uint16(d[off+6:]), le.Uint16(d[off+8:])
		csize, usize := uint64(le.Uint32(d[off+18:])), uint64(le.Uint32(d[off+22:]))
		nameLen, extraLen := int(le.Uint16(d[off+26:])), int(le.Uint16(d[off+28:]))
		dataAt := off + 30 + nameLen + extraLen
		if dataAt > len(d) {
			break
		}
		name := d[off+30 : off+30+nameLen]
		if z, ok := zip64Sizes(d[off+30+nameLen:dataAt], usize, csize); ok {
			usize, csize = z[0], z[1]
		}
		if e, ok := dir.entry(off); ok && (flags&8 != 0 || csize == 0xffffffff) {
			csize, usize = e.csize, e.usize // the sizes came after the data
		} else if flags&8 != 0 && csize == 0 {
			break // sizes only after the data, and no directory to say: lost
		}
		end := dataAt + int(min(csize, uint64(len(d)-dataAt)))
		if flags&8 != 0 { // the data descriptor: sizes again, after the data
			end += zipDescriptorLen(d, end)
		}
		parts = append(parts, Region{off, min(end, len(d)), zipEntryLabel(name, method, flags, csize, usize)})
		if end > len(d) || uint64(end-dataAt) < csize {
			break
		}
		off = end
	}

	if dir != nil {
		parts = append(parts, dir.parts...)
	}
	if len(parts) == 0 {
		return Map{{0, len(d), unreadable}}, true
	}
	last := 0
	for _, p := range parts {
		last = max(last, p.End)
	}
	walked := off // where the walk from the front stopped
	return layout(len(d), parts, func(lo, hi int) string {
		switch {
		case n == maxParts && lo == walked:
			return "more entries, " + byteCount(hi-lo)
		case dir == nil && lo >= last:
			return unreadable
		case allZero(d[lo:hi]):
			return "padding, " + byteCount(hi-lo)
		}
		return "unlisted, " + byteCount(hi-lo)
	}), true
}

type zipEntry struct{ csize, usize uint64 }

// zipDir is what the end of an archive says: each entry's sizes by where its
// local header is, and the regions of the directory and end records.
type zipDir struct {
	entries map[int]zipEntry
	parts   []Region
}

// entry is what the directory says of the entry whose header is at off.
func (z *zipDir) entry(off int) (zipEntry, bool) {
	if z == nil {
		return zipEntry{}, false
	}
	e, ok := z.entries[off]
	return e, ok
}

// readZipDir reads the central directory, if the end of the file holds the
// end record that points at it, and returns nil if not.
func readZipDir(d []byte) *zipDir {
	le := binary.LittleEndian
	eocd := -1
	for i := len(d) - 22; i >= max(0, len(d)-22-0xffff); i-- {
		if string(d[i:i+4]) == "PK\x05\x06" && i+22+int(le.Uint16(d[i+20:])) == len(d) {
			eocd = i
			break
		}
	}
	if eocd < 0 {
		return nil
	}
	z := &zipDir{entries: map[int]zipEntry{}}
	count, cdSize, cdOff := uint64(le.Uint16(d[eocd+10:])), uint64(le.Uint32(d[eocd+12:])), uint64(le.Uint32(d[eocd+16:]))
	comment := int(le.Uint16(d[eocd+20:]))
	label := "end of central directory"
	if comment > 0 {
		label += ", comment “" + text(d[eocd+22:eocd+22+comment]) + "”"
	}
	z.parts = append(z.parts, Region{eocd, len(d), label})

	// ZIP64: the real numbers are in a record the locator before the end
	// record points at.
	if loc := eocd - 20; loc >= 0 && string(d[loc:loc+4]) == "PK\x06\x07" {
		z.parts = append(z.parts, Region{loc, eocd, "ZIP64 end locator"})
		// at comes from the file: it is checked by subtracting from loc, as
		// at+56 could wrap round past 2^64 and pass.
		if at := le.Uint64(d[loc+8:]); at <= uint64(loc) && uint64(loc)-at >= 56 && string(d[at:at+4]) == "PK\x06\x06" {
			r := d[at:loc]
			count, cdSize, cdOff = le.Uint64(r[32:]), le.Uint64(r[40:]), le.Uint64(r[48:])
			if n := le.Uint64(r[4:]); n >= 44 && n <= uint64(len(r))-12 {
				z.parts = append(z.parts, Region{int(at), int(at) + 12 + int(n), "ZIP64 end of central directory"})
			}
		}
	}

	lo, hi, ok := span(cdOff, cdSize, len(d))
	if !ok {
		return z
	}
	z.parts = append(z.parts, Region{lo, hi, "central directory, " + counted(int(count), "entry", "entries")})
	for at, n := lo, 0; at+46 <= hi && n < 1<<20 && string(d[at:at+4]) == "PK\x01\x02"; n++ {
		csize, usize := uint64(le.Uint32(d[at+20:])), uint64(le.Uint32(d[at+24:]))
		nameLen, extraLen, commentLen := int(le.Uint16(d[at+28:])), int(le.Uint16(d[at+30:])), int(le.Uint16(d[at+32:]))
		local := uint64(le.Uint32(d[at+42:]))
		next := at + 46 + nameLen + extraLen + commentLen
		if next > hi {
			break
		}
		extra := d[at+46+nameLen : at+46+nameLen+extraLen]
		if v, ok := zip64Fields(extra); ok { // only the fields that overflowed, in this order
			if usize == 0xffffffff && len(v) > 0 {
				usize, v = v[0], v[1:]
			}
			if csize == 0xffffffff && len(v) > 0 {
				csize, v = v[0], v[1:]
			}
			if local == 0xffffffff && len(v) > 0 {
				local = v[0]
			}
		}
		if local < uint64(len(d)) {
			z.entries[int(local)] = zipEntry{csize, usize}
		}
		at = next
	}
	return z
}

// zip64Sizes is the sizes a local header's ZIP64 extra field holds, when the
// header's own are the 0xffffffff that sends you there.
func zip64Sizes(extra []byte, usize, csize uint64) ([2]uint64, bool) {
	if usize != 0xffffffff && csize != 0xffffffff {
		return [2]uint64{}, false
	}
	v, ok := zip64Fields(extra)
	if !ok || len(v) < 2 {
		return [2]uint64{}, false
	}
	return [2]uint64{v[0], v[1]}, true
}

// zip64Fields is the 64-bit numbers in an extra field's ZIP64 record.
func zip64Fields(extra []byte) ([]uint64, bool) {
	le := binary.LittleEndian
	for len(extra) >= 4 {
		id, n := le.Uint16(extra), int(le.Uint16(extra[2:]))
		if 4+n > len(extra) {
			return nil, false
		}
		if id == 1 {
			var v []uint64
			for i := 4; i+8 <= 4+n; i += 8 {
				v = append(v, le.Uint64(extra[i:]))
			}
			return v, true
		}
		extra = extra[4+n:]
	}
	return nil, false
}

// zipDescriptorLen is how long the data descriptor at off is: a CRC and two
// sizes, after a signature that may or may not be there, and the sizes 8
// bytes each in a ZIP64 archive. It is told by what follows it.
func zipDescriptorLen(d []byte, off int) int {
	sizes := []int{12, 20}
	if off+4 <= len(d) && string(d[off:off+4]) == "PK\x07\x08" {
		sizes = []int{16, 24}
	}
	for _, n := range sizes {
		if off+n == len(d) || (off+n+2 <= len(d) && string(d[off+n:off+n+2]) == "PK") {
			return n
		}
	}
	return sizes[0]
}

func zipEntryLabel(name []byte, method, flags uint16, csize, usize uint64) string {
	n := tail(name)
	if strings.HasSuffix(n, "/") && usize == 0 {
		return n + " (folder)"
	}
	s := n + ", "
	if flags&1 != 0 {
		s += "encrypted, "
	}
	how, known := zipMethods[method]
	if !known {
		how = "packed"
	}
	if method == 0 {
		return s + "stored, " + byteCount(int(min(csize, 1<<62)))
	}
	return s + how + " " + byteCount(int(min(csize, 1<<62))) + " of " + byteCount(int(min(usize, 1<<62)))
}

var zipMethods = map[uint16]string{
	8: "deflated", 9: "deflate64", 12: "bzip2", 14: "LZMA", 93: "zstd", 95: "xz", 99: "AES",
}

// tail is a path from the file made fit for a label, like text, but keeping
// its end when it is long: the file's name says more than the folders.
func tail(s []byte) string {
	if len(s) <= labelMax {
		return text(s)
	}
	return "…" + text(s[len(s)-labelMax+1:])
}
