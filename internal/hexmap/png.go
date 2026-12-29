package hexmap

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

const pngSignature = "\x89PNG\r\n\x1a\n"

// pngMap walks a PNG's chunks: a length, a four-letter type, the data and a
// CRC each. Runs of IDAT chunks are named one by one, with their sizes, which
// is how the image data is split.
func pngMap(d []byte) (Map, bool) {
	if !bytes.HasPrefix(d, []byte(pngSignature)) {
		return nil, false
	}
	b := builder{size: len(d)}
	b.add(0, 8, "PNG signature")

	for off := 8; off < len(d) && !b.done; {
		if len(d)-off < 12 {
			return b.broken(off), true
		}
		n := int(binary.BigEndian.Uint32(d[off:]))
		typ := d[off+4 : off+8]
		if !pngType(typ) || n < 0 || n > len(d)-off-12 { // n < 0: past 2 GB on 32-bit
			return b.broken(off), true
		}
		data := d[off+8 : off+8+n]
		b.add(off, off+12+n, pngLabel(string(typ), data))
		off += 12 + n
		if string(typ) == "IEND" {
			if off < len(d) {
				b.add(off, len(d), fmt.Sprintf("after the image, %s", byteCount(len(d)-off)))
			}
			break
		}
	}
	return b.m, true
}

// pngType reports whether t is a chunk type: four ASCII letters.
func pngType(t []byte) bool {
	for _, c := range t {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return true
}

// pngLabel names a chunk, with what its data says where that is short.
func pngLabel(typ string, d []byte) string {
	switch typ {
	case "IHDR":
		if len(d) >= 13 {
			colour := map[byte]string{0: "grey", 2: "RGB", 3: "palette", 4: "grey+alpha", 6: "RGBA"}[d[9]]
			s := fmt.Sprintf("IHDR %d×%d %d-bit %s", binary.BigEndian.Uint32(d), binary.BigEndian.Uint32(d[4:]), d[8], colour)
			if d[12] == 1 {
				s += " interlaced"
			}
			return s
		}
	case "PLTE":
		return fmt.Sprintf("PLTE %d colours", len(d)/3)
	case "tEXt", "iTXt", "zTXt":
		if key, _, ok := bytes.Cut(d, []byte{0}); ok {
			return typ + " " + text(key)
		}
	case "eXIf":
		return "eXIf metadata, " + byteCount(len(d))
	case "caBX":
		return "caBX, " + c2pa + ", " + byteCount(len(d))
	case "iCCP":
		if name, _, ok := bytes.Cut(d, []byte{0}); ok {
			return "iCCP colour profile " + text(name)
		}
	case "pHYs":
		if len(d) >= 9 && d[8] == 1 {
			return fmt.Sprintf("pHYs %.0f dpi", float64(binary.BigEndian.Uint32(d))*0.0254)
		}
	case "acTL":
		if len(d) >= 8 {
			return fmt.Sprintf("acTL animation, %d frames", binary.BigEndian.Uint32(d))
		}
	case "IDAT", "fdAT":
		return typ + " image data, " + byteCount(len(d))
	case "IEND":
		return "IEND"
	}
	return typ + ", " + byteCount(len(d))
}

// byteCount is n with its unit: "1 byte", "8,192 bytes".
func byteCount(n int) string {
	return counted(n, "byte", "bytes")
}

// counted is n things, with thousands marked: "1 entry", "11,205 symbols".
func counted(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return grouped(n) + " " + many
}

// grouped is n with its thousands marked: 44,100.
func grouped(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
