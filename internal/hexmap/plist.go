package hexmap

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"time"
)

// plistMap names a binary property list's objects — strings, numbers,
// dates, arrays, dictionaries — then the table of where each one is and the
// trailer that says how to read it all, which sits in the last 32 bytes.
func plistMap(d []byte) (Map, bool) {
	if !bytes.HasPrefix(d, []byte("bplist00")) {
		return nil, false
	}
	b := builder{size: len(d)}
	if len(d) < 8+32 {
		b.add(0, 8, "binary plist header")
		return b.broken(8), true
	}
	be := binary.BigEndian
	t := d[len(d)-32:]
	offSize, refSize := int(t[6]), int(t[7])
	count, top, table := be.Uint64(t[8:]), be.Uint64(t[16:]), be.Uint64(t[24:])
	tlo, thi, ok := span(table, count*uint64(offSize), len(d)-32)
	if offSize < 1 || offSize > 8 || refSize < 1 || refSize > 8 || count > uint64(len(d)) || !ok {
		b.add(0, 8, "binary plist header")
		return b.broken(8), true
	}

	parts := []Region{
		{0, 8, "binary plist header"},
		{tlo, thi, "offset table, " + counted(int(count), "object", "objects")},
		{len(d) - 32, len(d), fmt.Sprintf("trailer, top object #%d", top)},
	}
	for i := 0; i < int(min(count, maxParts)); i++ {
		off := uint64(0)
		for _, c := range d[tlo+i*offSize : tlo+(i+1)*offSize] {
			off = off<<8 | uint64(c)
		}
		if off < 8 || off >= uint64(tlo) {
			continue
		}
		if n, label, ok := plistObject(d[off:tlo], refSize); ok {
			parts = append(parts, Region{int(off), int(off) + n, fmt.Sprintf("#%d ", i) + label})
		}
	}
	return layout(len(d), parts, gapNamer(d, nil)), true
}

// plistObject is how long the object at the start of o is and what it is.
func plistObject(o []byte, refSize int) (int, string, bool) {
	be := binary.BigEndian
	marker := o[0]
	kind, low := marker>>4, int(marker&0x0f)
	head := 1
	// Strings, data and collections give their length in the low half of
	// the marker, or, when it is 15, as an integer object that follows.
	length := func() (int, bool) {
		if low != 15 {
			return low, true
		}
		if len(o) < 2 || o[1]>>4 != 1 {
			return 0, false
		}
		w := 1 << (o[1] & 0x0f)
		if w > 8 || len(o) < 2+w {
			return 0, false
		}
		var n uint64
		for _, c := range o[2 : 2+w] {
			n = n<<8 | uint64(c)
		}
		head = 2 + w
		return int(min(n, 1<<30)), n < 1<<30
	}
	fits := func(n int) bool { return head+n <= len(o) }

	switch kind {
	case 0x0:
		switch marker {
		case 0x00:
			return 1, "null", true
		case 0x08:
			return 1, "false", true
		case 0x09:
			return 1, "true", true
		case 0x0f:
			return 1, "fill", true
		}
	case 0x1:
		w := 1 << low
		if w <= 16 && fits(w) {
			v := o[1 : 1+w]
			if w <= 8 {
				var n int64
				for _, c := range v {
					n = n<<8 | int64(c)
				}
				return 1 + w, fmt.Sprintf("integer %d", n), true
			}
			return 1 + w, "integer, 128-bit", true
		}
	case 0x2:
		w := 1 << low
		if fits(w) {
			switch w {
			case 4:
				return 5, fmt.Sprintf("real %g", math.Float32frombits(be.Uint32(o[1:]))), true
			case 8:
				return 9, fmt.Sprintf("real %g", math.Float64frombits(be.Uint64(o[1:]))), true
			}
		}
	case 0x3:
		if marker == 0x33 && fits(8) {
			// Seconds from 2001, as a float. A time.Duration would end 292
			// years out, so the seconds go to time.Unix whole; years past
			// 9999 do not print as dates.
			s := math.Float64frombits(be.Uint64(o[1:]))
			const from1970 = 978307200 // 2001-01-01 in Unix time
			if s > -6e10 && s < 2.5e11 {
				whole := math.Floor(s)
				when := time.Unix(from1970+int64(whole), int64((s-whole)*1e9)).UTC()
				return 9, "date " + when.Format("2006-01-02 15:04:05") + " UTC", true
			}
			return 9, "date, out of range", true
		}
	case 0x4:
		if n, ok := length(); ok && fits(n) {
			return head + n, "data, " + byteCount(n), true
		}
	case 0x5:
		if n, ok := length(); ok && fits(n) {
			return head + n, "string “" + text(o[head:head+n]) + "”", true
		}
	case 0x6:
		if n, ok := length(); ok && fits(2*n) {
			return head + 2*n, "string “" + utf16Text(o[head:head+2*n]) + "”", true
		}
	case 0x8:
		if fits(low + 1) {
			return 2 + low, "UID", true
		}
	case 0xa, 0xc:
		if n, ok := length(); ok && fits(n*refSize) {
			what := map[byte]string{0xa: "array", 0xc: "set"}[kind]
			return head + n*refSize, what + ", " + counted(n, "item", "items"), true
		}
	case 0xd:
		if n, ok := length(); ok && fits(2*n*refSize) {
			return head + 2*n*refSize, "dictionary, " + counted(n, "key", "keys"), true
		}
	}
	return 0, "", false
}

// utf16Text is big-endian UTF-16 made fit for a label, as text does.
func utf16Text(b []byte) string {
	ascii := make([]byte, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		c := binary.BigEndian.Uint16(b[i:])
		if c >= 0x80 {
			c = '.'
		}
		ascii = append(ascii, byte(c))
	}
	return text(ascii)
}
