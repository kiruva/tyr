package hexmap

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// gifMap walks a GIF: the header and screen descriptor, the global colour
// table, then extensions and frames, each frame's data a run of sub-blocks,
// up to the trailer.
func gifMap(d []byte) (Map, bool) {
	if !bytes.HasPrefix(d, []byte("GIF87a")) && !bytes.HasPrefix(d, []byte("GIF89a")) {
		return nil, false
	}
	b := builder{size: len(d)}
	b.add(0, 6, "header "+string(d[:6]))
	if len(d) < 13 {
		return b.broken(6), true
	}
	w, h := binary.LittleEndian.Uint16(d[6:]), binary.LittleEndian.Uint16(d[8:])
	b.add(6, 13, fmt.Sprintf("screen %d×%d", w, h))
	off := 13
	if flags := d[10]; flags&0x80 != 0 {
		n := 3 << (flags&0x07 + 1)
		if n > len(d)-off {
			return b.broken(off), true
		}
		b.add(off, off+n, fmt.Sprintf("colour table, %d colours", n/3))
		off += n
	}

	frame := 0
	for off < len(d) && !b.done {
		switch d[off] {
		case 0x3b:
			b.add(off, off+1, "trailer")
			if off+1 < len(d) {
				b.add(off+1, len(d), "after the image, "+byteCount(len(d)-off-1))
			}
			return b.m, true

		case 0x21: // extension: a label byte, then sub-blocks
			if off+2 > len(d) {
				return b.broken(off), true
			}
			end, ok := subBlocks(d, off+2)
			if !ok {
				return b.broken(off), true
			}
			b.add(off, end, gifExtension(d[off+1], d[off+2:end]))
			off = end

		case 0x2c: // a frame: its descriptor, maybe a colour table, the data
			if off+10 > len(d) {
				return b.broken(off), true
			}
			frame++
			fw, fh := binary.LittleEndian.Uint16(d[off+5:]), binary.LittleEndian.Uint16(d[off+7:])
			x, y := binary.LittleEndian.Uint16(d[off+1:]), binary.LittleEndian.Uint16(d[off+3:])
			b.add(off, off+10, fmt.Sprintf("frame %d, %d×%d at %d,%d", frame, fw, fh, x, y))
			flags := d[off+9]
			off += 10
			if flags&0x80 != 0 {
				n := 3 << (flags&0x07 + 1)
				if n > len(d)-off {
					return b.broken(off), true
				}
				b.add(off, off+n, fmt.Sprintf("frame %d colour table, %d colours", frame, n/3))
				off += n
			}
			// The data: one byte for the code size, then sub-blocks.
			end, ok := subBlocks(d, off+1)
			if off >= len(d) || !ok {
				return b.broken(off), true
			}
			b.add(off, end, fmt.Sprintf("frame %d image data, %s", frame, byteCount(end-off)))
			off = end

		default:
			return b.broken(off), true
		}
	}
	return b.broken(off), true // no trailer
}

// subBlocks steps over the sub-blocks starting at off, each a length byte and
// that many bytes, to just past the empty one that ends them.
func subBlocks(d []byte, off int) (int, bool) {
	for off < len(d) {
		n := int(d[off])
		off++
		if n == 0 {
			return off, true
		}
		if n > len(d)-off {
			return 0, false
		}
		off += n
	}
	return 0, false
}

// gifExtension names an extension by its label byte, from its first
// sub-block where that says more.
func gifExtension(label byte, blocks []byte) string {
	first := []byte(nil)
	if len(blocks) > 0 && int(blocks[0]) < len(blocks) {
		first = blocks[1 : 1+int(blocks[0])]
	}
	switch label {
	case 0xf9:
		if len(first) >= 3 {
			delay := binary.LittleEndian.Uint16(first[1:])
			return fmt.Sprintf("frame timing, %d ms", int(delay)*10)
		}
		return "frame timing"
	case 0xfe:
		return "comment " + text(first)
	case 0x01:
		return "plain text"
	case 0xff:
		id := text(first[:min(len(first), 11)])
		switch id {
		case "NETSCAPE2.0", "ANIMEXTS1.0":
			return "loop setting " + id
		case "XMP DataXMP":
			return "XMP metadata"
		case "ICCRGBG1012":
			return "ICC colour profile"
		}
		return "application data " + id
	}
	return fmt.Sprintf("extension %#02x", label)
}
