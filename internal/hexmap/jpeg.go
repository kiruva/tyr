package hexmap

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// jpegMap walks a JPEG's segments: a marker, a length and the data each, up to
// the start of a scan. A scan's compressed data has no length and runs to the
// next marker that is not a restart or an escaped FF, so it is found by
// looking for that; a progressive JPEG has several scans.
func jpegMap(d []byte) (Map, bool) {
	if !bytes.HasPrefix(d, []byte{0xff, 0xd8, 0xff}) {
		return nil, false
	}
	b := builder{size: len(d)}
	b.add(0, 2, "SOI start of image")

	scan := 0
	for off := 2; off < len(d) && !b.done; {
		// A marker may be padded with any number of FF bytes before it; they
		// go with the segment they lead to.
		start := off
		for off+1 < len(d) && d[off] == 0xff && d[off+1] == 0xff {
			off++
		}
		if d[off] != 0xff || off+1 >= len(d) {
			return b.broken(start), true
		}
		marker := d[off+1]
		switch {
		case marker == 0xd9:
			b.add(start, off+2, "EOI end of image")
			if off+2 < len(d) {
				b.add(off+2, len(d), "after the image, "+byteCount(len(d)-off-2))
			}
			return b.m, true
		case marker >= 0xd0 && marker <= 0xd7, marker == 0x01: // no length
			b.add(start, off+2, fmt.Sprintf("marker %#02x", marker))
			off += 2
			continue
		}

		if off+4 > len(d) {
			return b.broken(start), true
		}
		n := int(binary.BigEndian.Uint16(d[off+2:]))
		if n < 2 || n > len(d)-off-2 {
			return b.broken(start), true
		}
		seg := d[off+4 : off+2+n]
		end := off + 2 + n
		b.add(start, end, jpegLabel(marker, seg))
		off = end

		if marker == 0xda {
			scan++
			data := scanEnd(d, off)
			b.add(off, data, fmt.Sprintf("scan %d data, %s", scan, byteCount(data-off)))
			off = data
		}
	}
	return b.m, true // stopped at the end without an EOI: what is there is mapped
}

// scanEnd is where the compressed data that starts at off ends: at the first
// FF that is followed by neither 00 (an escaped FF) nor a restart marker.
func scanEnd(d []byte, off int) int {
	for i := off; i+1 < len(d); i++ {
		if d[i] != 0xff {
			continue
		}
		next := d[i+1]
		if next == 0x00 || next >= 0xd0 && next <= 0xd7 || next == 0xff {
			continue
		}
		return i
	}
	return len(d)
}

// jpegLabel names a segment by its marker, with what it says where that is
// short.
func jpegLabel(marker byte, seg []byte) string {
	switch {
	case marker >= 0xc0 && marker <= 0xcf && marker != 0xc4 && marker != 0xc8 && marker != 0xcc:
		kind := "baseline"
		switch marker {
		case 0xc1, 0xc9:
			kind = "extended"
		case 0xc2, 0xc6, 0xca, 0xce:
			kind = "progressive"
		case 0xc3, 0xc7, 0xcb, 0xcf:
			kind = "lossless"
		}
		if len(seg) >= 6 {
			h, w := binary.BigEndian.Uint16(seg[1:]), binary.BigEndian.Uint16(seg[3:])
			return fmt.Sprintf("SOF frame %d×%d %s, %d components", w, h, kind, seg[5])
		}
		return "SOF frame " + kind
	case marker == 0xc4:
		return "DHT Huffman tables"
	case marker == 0xdb:
		return "DQT quantization tables"
	case marker == 0xdd:
		return "DRI restart interval"
	case marker == 0xda:
		if len(seg) >= 1 {
			return fmt.Sprintf("SOS start of scan, %d components", seg[0])
		}
		return "SOS start of scan"
	case marker == 0xfe:
		return "COM comment " + text(seg)
	case marker >= 0xe0 && marker <= 0xef:
		return fmt.Sprintf("APP%d %s", marker-0xe0, appName(seg))
	}
	return fmt.Sprintf("marker %#02x, %s", marker, byteCount(len(seg)))
}

// appName says what an APPn segment carries, by the name it starts with.
func appName(seg []byte) string {
	for _, k := range []struct{ prefix, name string }{
		{"JFIF\x00", "JFIF"},
		{"JFXX\x00", "JFIF thumbnail"},
		{"Exif\x00", "Exif metadata"},
		{"http://ns.adobe.com/xap/1.0/\x00", "XMP metadata"},
		{"http://ns.adobe.com/xmp/extension/\x00", "XMP metadata, continued"},
		{"ICC_PROFILE\x00", "ICC colour profile"},
		{"Photoshop 3.0\x00", "Photoshop / IPTC"},
		{"Adobe", "Adobe"},
		{"MPF\x00", "multi-picture"},
		{"Ducky", "Ducky (quality)"},
	} {
		if bytes.HasPrefix(seg, []byte(k.prefix)) {
			return k.name + ", " + byteCount(len(seg))
		}
	}
	// APP11 JUMBF boxes: "JP", then a box whose description says c2pa.
	if bytes.HasPrefix(seg, []byte("JP")) && bytes.Contains(seg[:min(len(seg), 64)], []byte("c2pa")) {
		return c2pa + ", " + byteCount(len(seg))
	}
	return byteCount(len(seg))
}
