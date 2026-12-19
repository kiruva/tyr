package hexmap

import (
	"bytes"
	"strconv"
	"strings"
)

// tarMap names a tar archive's entries: each is a 512-byte header, then the
// contents rounded up to whole blocks. Long names come in a record of their
// own just before the entry (GNU's ././@LongLink, or a POSIX pax header), and
// are used for it. Two empty blocks end the archive.
func tarMap(d []byte) (Map, bool) {
	if len(d) < 512 || !bytes.HasPrefix(d[257:], []byte("ustar")) || !tarChecksumOK(d[:512]) {
		return nil, false
	}
	b := builder{size: len(d)}
	longName := ""
	for off, n := 0, 0; off < len(d) && n < maxParts*4; n++ {
		if len(d)-off < 512 {
			return b.broken(off), true
		}
		h := d[off : off+512]
		if allZero(h) {
			b.add(off, len(d), "end of archive, "+byteCount(len(d)-off))
			return b.m, true
		}
		size, ok := tarNumber(h[124:136])
		if !ok || !tarChecksumOK(h) {
			return b.broken(off), true
		}
		dataEnd := off + 512 + int(min(size, uint64(len(d))))
		end := off + 512 + int(min((size+511)/512*512, uint64(len(d))))
		data := d[off+512 : min(dataEnd, len(d))]

		name := tarName(h)
		if longName != "" {
			name, longName = longName, ""
		}
		var label string
		switch typ := h[156]; typ {
		case 'L': // GNU: the next entry's name
			longName = string(bytes.TrimRight(data, "\x00"))
			label = "long name for the next entry"
		case 'x':
			longName = paxPath(data)
			label = "pax header for the next entry"
		case 'g':
			label = "pax header for the whole archive"
		case 'K':
			label = "long link target for the next entry"
		case '5':
			label = tail([]byte(name)) + " (folder)"
		case '2':
			label = tail([]byte(name)) + " → " + text(bytes.TrimRight(h[157:257], "\x00"))
		case '1':
			label = tail([]byte(name)) + ", hard link to " + text(bytes.TrimRight(h[157:257], "\x00"))
		case '0', 0, '7':
			label = tail([]byte(name)) + ", " + byteCount(int(min(size, 1<<62)))
		default:
			label = tail([]byte(name)) + ", type " + text([]byte{typ})
		}
		b.add(off, end, label)
		if end > len(d) || dataEnd > len(d) {
			return b.m, true // the file stops in this entry
		}
		off = end
	}
	return b.m, true
}

// tarName is the entry's path: ustar keeps a prefix apart from the name, so
// a path can be longer than the name field.
func tarName(h []byte) string {
	name := string(bytes.TrimRight(h[:100], "\x00"))
	if prefix := string(bytes.TrimRight(h[345:500], "\x00")); prefix != "" && string(h[257:263]) == "ustar\x00" {
		name = prefix + "/" + name
	}
	return name
}

// tarNumber reads a header's number: octal text, or a big-endian binary
// number when the top bit of the first byte is set (GNU, for big files).
func tarNumber(f []byte) (uint64, bool) {
	if f[0]&0x80 != 0 {
		var n uint64
		for i, c := range f {
			if i == 0 {
				c &= 0x7f
			}
			if n > 1<<55 {
				return 0, false
			}
			n = n<<8 | uint64(c)
		}
		return n, true
	}
	s := strings.Trim(string(f), " \x00")
	if s == "" {
		return 0, true
	}
	n, err := strconv.ParseUint(s, 8, 63)
	return n, err == nil
}

// tarChecksumOK checks a header against its checksum: the sum of its bytes,
// with the checksum field itself counted as spaces.
func tarChecksumOK(h []byte) bool {
	want, ok := tarNumber(h[148:156])
	if !ok {
		return false
	}
	var sum uint64
	for i, c := range h {
		if i >= 148 && i < 156 {
			c = ' '
		}
		sum += uint64(c)
	}
	return sum == want
}

// paxPath is the path a pax header gives, as "NN path=...\n" records, or "".
func paxPath(data []byte) string {
	for _, rec := range strings.Split(string(data), "\n") {
		if _, kv, ok := strings.Cut(rec, " "); ok {
			if v, ok := strings.CutPrefix(kv, "path="); ok {
				return v
			}
		}
	}
	return ""
}
