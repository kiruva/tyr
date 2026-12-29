package filekind

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

// Details is what more there is to say about a file than its kind, for a
// second line under it: whether an image carries content credentials, how a
// program is linked or whether it is signed, a database's tables. It reads
// only head, as Describe does, and size for what lies past it; "" when there
// is nothing to add.
func Details(head []byte, size int64) string {
	if size == 0 || weakSignature(head) && isText(head, size) {
		return ""
	}
	var parts []string
	switch {
	case sig(head, "\x89PNG\r\n\x1a\n"):
		parts = pngDetails(head)
	case sig(head, "\xff\xd8\xff"):
		parts = jpegDetails(head)
	case sig(head, "RIFF") && len(head) >= 12:
		parts = riffDetails(head)
	case sig(head, "SQLite format 3\x00"):
		parts = sqliteDetails(head)
	case sig(head, "\x7fELF"):
		parts = elfDetails(head)
	case sig(head, "MZ"):
		parts = peDetails(head, size)
	default:
		parts = machODetails(head)
	}
	return strings.Join(parts, " · ")
}

func isText(head []byte, size int64) bool {
	_, ok := text(head, int64(len(head)) == size)
	return ok
}

// c2pa names a C2PA manifest: a signed record of where an image came from and
// what was done to it, which AI image makers and some cameras add.
const c2pa = "C2PA content credentials"

// pngDetails walks the chunks as far as head goes, for a caBX chunk.
func pngDetails(b []byte) []string {
	for off := 8; off+12 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[off:]))
		switch typ := string(b[off+4 : off+8]); {
		case typ == "caBX":
			return []string{c2pa}
		case typ == "IDAT" || n < 0 || n > len(b): // the image data: no metadata after
			return nil
		}
		off += 12 + n
	}
	return nil
}

// jpegDetails walks the segments before the image data, for Exif and for an
// APP11 segment holding a C2PA manifest.
func jpegDetails(b []byte) []string {
	var parts []string
	exif := false
	for off := 2; off+4 <= len(b) && b[off] == 0xff; {
		marker := b[off+1]
		if marker == 0xda || marker == 0xd9 { // start of scan, end of image
			break
		}
		n := int(binary.BigEndian.Uint16(b[off+2:]))
		if n < 2 {
			break
		}
		seg := b[off+4 : min(off+2+n, len(b))]
		switch {
		case marker == 0xe1 && bytes.HasPrefix(seg, []byte("Exif\x00")):
			exif = true
		case marker == 0xeb && bytes.HasPrefix(seg, []byte("JP")) && bytes.Contains(seg[:min(len(seg), 64)], []byte("c2pa")):
			if len(parts) == 0 {
				parts = append(parts, c2pa)
			}
		}
		off += 2 + n
	}
	if exif {
		parts = append(parts, "Exif metadata")
	}
	return parts
}

// riffDetails reads a WAV's length, an AVI's frames and length, and a WebP's
// content credentials, from the chunks in head.
func riffDetails(b []byte) []string {
	le := binary.LittleEndian
	form := string(b[8:12])
	var byteRate uint32
	var parts []string
	for off := 12; off+8 <= len(b); {
		id, n := string(b[off:off+4]), int(le.Uint32(b[off+4:]))
		body := b[off+8 : min(off+8+n, len(b))]
		switch {
		case form == "WAVE" && id == "fmt " && len(body) >= 12:
			byteRate = le.Uint32(body[8:])
		case form == "WAVE" && id == "data" && byteRate > 0:
			return []string{clock(uint64(uint32(n)) / uint64(byteRate))}
		case form == "WEBP" && id == "C2PA":
			return []string{c2pa}
		case form == "AVI " && id == "LIST" && len(body) >= 4 && string(body[:4]) == "hdrl":
			// The main header, avih, is the list's first chunk.
			if len(body) >= 4+8+40 && string(body[4:8]) == "avih" {
				h := body[12:]
				usPerFrame, frames := uint64(le.Uint32(h)), uint64(le.Uint32(h[16:]))
				parts = append(parts, grouped(int(frames))+" "+plural(int(frames), "frame", "frames"))
				if usPerFrame > 0 && frames > 0 {
					parts = append(parts, clock(frames*usPerFrame/1_000_000))
				}
			}
			return parts
		}
		if n < 0 || n > len(b) {
			break
		}
		off += 8 + n + n&1
	}
	return parts
}

// aviSize is an AVI's frame size, from its main header, for the type row.
func aviSize(b []byte) string {
	if at := bytes.Index(b[:min(len(b), 512)], []byte("avih")); at >= 0 && at+8+40 <= len(b) {
		h := b[at+8:]
		if w, ht := binary.LittleEndian.Uint32(h[32:]), binary.LittleEndian.Uint32(h[36:]); w > 0 && ht > 0 && w < 1<<16 && ht < 1<<16 {
			return fmt.Sprintf(", %d×%d", w, ht)
		}
	}
	return ""
}

// isoImageSize is a HEIC or AVIF's size, from its ispe boxes, for the type
// row: there is one for each tile and thumbnail too, and the biggest is the
// image.
func isoImageSize(b []byte) string {
	var w, h uint32
	for rest := b; ; {
		at := bytes.Index(rest, []byte("ispe"))
		if at < 0 || at+16 > len(rest) {
			break
		}
		bw, bh := binary.BigEndian.Uint32(rest[at+8:]), binary.BigEndian.Uint32(rest[at+12:])
		if uint64(bw)*uint64(bh) > uint64(w)*uint64(h) && bw < 1<<20 && bh < 1<<20 {
			w, h = bw, bh
		}
		rest = rest[at+4:]
	}
	if w == 0 || h == 0 {
		return ""
	}
	return fmt.Sprintf(", %d×%d", w, h)
}

// sqliteDetails reads the header, and the schema table on page 1 when it all
// fits on that page, as it does unless a database has many tables.
func sqliteDetails(b []byte) []string {
	if len(b) < 100 {
		return nil
	}
	be := binary.BigEndian
	pageSize := int(be.Uint16(b[16:]))
	if pageSize == 1 {
		pageSize = 65536
	}
	pages := int(be.Uint32(b[28:]))
	if pageSize < 512 || pageSize&(pageSize-1) != 0 || pages == 0 || be.Uint32(b[24:]) != be.Uint32(b[92:]) {
		return nil
	}
	parts := []string{grouped(pages) + " " + plural(pages, "page", "pages") + " of " + sizeWord(pageSize)}
	if enc := be.Uint32(b[56:]); enc == 2 || enc == 3 {
		parts = append(parts, "UTF-16 text")
	}
	if counts := sqliteSchema(b, pageSize); counts != "" {
		parts = append(parts, counts)
	}
	return parts
}

// sqliteSchema counts the tables, indexes and views page 1's schema table
// lists, if page 1 is a leaf (the whole schema on one page) within b.
func sqliteSchema(b []byte, pageSize int) string {
	if len(b) < pageSize || b[100] != 0x0d {
		return ""
	}
	pg := b[:pageSize]
	cells := int(binary.BigEndian.Uint16(pg[103:]))
	n := map[string]int{}
	for i := 0; i < cells && 108+2*i+2 <= len(pg); i++ {
		c := int(binary.BigEndian.Uint16(pg[108+2*i:]))
		if kind := schemaType(pg, c); kind != "" {
			n[kind]++
		}
	}
	var out []string
	for _, k := range []struct{ kind, one, many string }{
		{"table", "table", "tables"}, {"index", "index", "indexes"}, {"view", "view", "views"},
	} {
		if n[k.kind] > 0 {
			out = append(out, fmt.Sprintf("%d %s", n[k.kind], plural(n[k.kind], k.one, k.many)))
		}
	}
	return strings.Join(out, ", ")
}

// schemaType is the first column of the schema row in the cell at c: its
// type, "table", "index", "view" or "trigger".
func schemaType(pg []byte, c int) string {
	if c >= len(pg) {
		return ""
	}
	_, n := varint(pg[c:]) // the payload's size
	if n == 0 {
		return ""
	}
	_, m := varint(pg[c+n:]) // the rowid
	at := c + n + m
	if m == 0 || at >= len(pg) {
		return ""
	}
	rec := pg[at:]
	hdr, k := varint(rec)
	if k == 0 || hdr > uint64(len(rec)) {
		return ""
	}
	typ, j := varint(rec[k:])
	if j == 0 || typ < 13 || typ%2 == 0 {
		return ""
	}
	size := int(min((typ-13)/2, 16))
	if int(hdr)+size > len(rec) {
		return ""
	}
	return string(rec[hdr : int(hdr)+size])
}

// varint reads SQLite's big-endian varint; n is 0 if b ends first.
func varint(b []byte) (v uint64, n int) {
	for i := 0; i < 9 && i < len(b); i++ {
		if i == 8 {
			return v<<8 | uint64(b[i]), 9
		}
		v = v<<7 | uint64(b[i]&0x7f)
		if b[i]&0x80 == 0 {
			return v, i + 1
		}
	}
	return 0, 0
}

// elfDetails says how a program is linked: a dynamically linked one names
// the loader that links it as it starts (PT_INTERP).
func elfDetails(b []byte) []string {
	if len(b) < 20 || (b[5] != 1 && b[5] != 2) {
		return nil
	}
	var bo binary.ByteOrder = binary.LittleEndian
	if b[5] == 2 {
		bo = binary.BigEndian
	}
	switch bo.Uint16(b[16:]) {
	case 2: // an executable, not position-independent
	case 3: // a shared object, or a PIE program
		if !elfInterp(b, bo, b[4] == 2) {
			return nil // a library: how it is linked says nothing
		}
	default:
		return nil
	}
	if elfInterp(b, bo, b[4] == 2) {
		return []string{"dynamically linked"}
	}
	return []string{"statically linked"}
}

// peDetails says whether a Windows program is signed, and how much is
// appended after its sections: an installer's payload, as a rule.
func peDetails(b []byte, size int64) []string {
	le := binary.LittleEndian
	if len(b) < 0x40 {
		return nil
	}
	off := int(le.Uint32(b[0x3c:]))
	if off <= 0 || off+24 > len(b) || string(b[off:off+4]) != "PE\x00\x00" {
		return nil
	}
	nsections, optSize := int(le.Uint16(b[off+6:])), int(le.Uint16(b[off+20:]))
	opt := off + 24
	if opt+optSize > len(b) || optSize < 2 {
		return nil
	}
	o := b[opt : opt+optSize]
	dirs, countAt := 96, 92
	if le.Uint16(o) == 0x20b {
		dirs, countAt = 112, 108
	}
	var certOff, certSize uint64
	if len(o) >= dirs+5*8 && le.Uint32(o[countAt:]) > 4 {
		certOff, certSize = uint64(le.Uint32(o[dirs+32:])), uint64(le.Uint32(o[dirs+36:]))
	}

	var parts []string
	if certOff != 0 && certSize != 0 {
		parts = append(parts, "signed")
	}
	end := uint64(0) // of the last section, or of the signature after it
	table := opt + optSize
	for i := 0; i < nsections && table+40*(i+1) <= len(b); i++ {
		s := b[table+40*i:]
		if raw, ptr := uint64(le.Uint32(s[16:])), uint64(le.Uint32(s[20:])); raw > 0 {
			end = max(end, ptr+raw)
		}
	}
	if certSize != 0 {
		end = max(end, certOff+certSize)
	}
	if end > 0 && uint64(size) > end+512 && table+40*nsections <= len(b) {
		parts = append(parts, sizeWord(int(uint64(size)-end))+" appended")
	}
	return parts
}

// machODetails says whether a Mach-O program is signed: whether its load
// commands include a code signature. For a universal binary, every
// architecture head holds must be.
func machODetails(b []byte) []string {
	if len(b) < 8 {
		return nil
	}
	if m := binary.BigEndian.Uint32(b); m == 0xcafebabe || m == 0xcafebabf {
		n := int(binary.BigEndian.Uint32(b[4:]))
		if n == 0 || n > 20 || m == 0xcafebabf {
			return nil
		}
		seen, signed := 0, 0
		for i := range n {
			e := b[min(8+20*i, len(b)):]
			if len(e) < 16 {
				break
			}
			at := uint64(binary.BigEndian.Uint32(e[8:]))
			if at >= uint64(len(b)) {
				continue
			}
			seen++
			if machOSigned(b[at:]) {
				signed++
			}
		}
		if seen > 0 && signed == seen {
			return []string{"signed"}
		}
		return nil
	}
	if machOSigned(b) {
		return []string{"signed"}
	}
	return nil
}

// machOSigned reports whether the thin Mach-O file at the start of b lists
// LC_CODE_SIGNATURE, as far as b holds its load commands.
func machOSigned(b []byte) bool {
	var bo binary.ByteOrder
	hdr := 28
	switch {
	case bytes.HasPrefix(b, []byte{0xcf, 0xfa, 0xed, 0xfe}):
		bo, hdr = binary.LittleEndian, 32
	case bytes.HasPrefix(b, []byte{0xce, 0xfa, 0xed, 0xfe}):
		bo = binary.LittleEndian
	case bytes.HasPrefix(b, []byte{0xfe, 0xed, 0xfa, 0xcf}):
		bo, hdr = binary.BigEndian, 32
	case bytes.HasPrefix(b, []byte{0xfe, 0xed, 0xfa, 0xce}):
		bo = binary.BigEndian
	default:
		return false
	}
	if len(b) < hdr {
		return false
	}
	ncmds := int(bo.Uint32(b[16:]))
	for off, i := hdr, 0; i < ncmds && i < 4096 && off+8 <= len(b); i++ {
		cmd, n := bo.Uint32(b[off:]), int(bo.Uint32(b[off+4:]))
		if cmd == 0x1d {
			return true
		}
		if n < 8 {
			return false
		}
		off += n
	}
	return false
}

// clock is seconds as h:mm:ss, or m:ss under an hour.
func clock(s uint64) string {
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// grouped is n with its thousands marked: 44,100.
func grouped(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// sizeWord is a byte count as people say it: 4 KB, 1.2 MB.
func sizeWord(n int) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10 && n%(1<<10) == 0:
		return fmt.Sprintf("%d KB", n>>10)
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
