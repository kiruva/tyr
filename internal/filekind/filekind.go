// Package filekind says what a file holds, in one line, the way file(1)
// does: "PNG image, 1920×1080, 8-bit RGBA", "Mach-O 64-bit executable,
// arm64", "UTF-8 text, CRLF line endings". It reads the first bytes only and
// knows a few dozen formats by their signatures, with a detail or two where
// the header gives them away cheaply. Anything else is "data".
package filekind

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// HeadSize is how much of a file Describe wants: enough to get past a JPEG's
// metadata to its frame header, and for a text file to be judged as text.
const HeadSize = 64 << 10

// Describe says what a file of size bytes holds, from head, its first bytes
// (up to HeadSize of them).
func Describe(head []byte, size int64) string {
	if size == 0 {
		return "empty"
	}
	for _, f := range formats {
		if s, ok := f(head); ok {
			if weakSignature(head) {
				if t, isText := text(head, int64(len(head)) == size); isText {
					return t // a note that starts "MZ", "ID3" or "RIFF" is still a note
				}
			}
			return s
		}
	}
	if s, ok := text(head, int64(len(head)) == size); ok {
		return s
	}
	return "data"
}

// formats are tried in order; each says whether head is its kind and, if it
// is, what to call it. The ones that only check a signature come first.
var formats = []func([]byte) (string, bool){
	png, jpeg, gif, riff, aiff, bmp, tiff, ico, isoMedia,
	pdf, zipBased, tarball, compressed, sqlite,
	elf, machO, pe, wasm,
	flac, ogg, mp3, matroska, fonts, macFiles,
}

// weakSignature reports whether b starts with a signature plain text could
// start with too: two or four letters. The formats themselves never read as
// text — their headers hold zero bytes and binary sizes — so text that
// starts that way is text.
func weakSignature(b []byte) bool {
	return sig(b, "MZ") || sig(b, "ID3") || sig(b, "RIFF")
}

// sig reports whether b starts with s.
func sig(b []byte, s string) bool { return bytes.HasPrefix(b, []byte(s)) }

// Images ----------------------------------------------------------------------

func png(b []byte) (string, bool) {
	if !sig(b, "\x89PNG\r\n\x1a\n") {
		return "", false
	}
	if len(b) < 26 || string(b[12:16]) != "IHDR" {
		return "PNG image", true
	}
	w, h := binary.BigEndian.Uint32(b[16:]), binary.BigEndian.Uint32(b[20:])
	colour := map[byte]string{0: "grey", 2: "RGB", 3: "palette", 4: "grey + alpha", 6: "RGBA"}[b[25]]
	s := fmt.Sprintf("PNG image, %d×%d, %d-bit", w, h, b[24])
	if colour != "" {
		s += " " + colour
	}
	return s, true
}

func jpeg(b []byte) (string, bool) {
	if !sig(b, "\xff\xd8\xff") {
		return "", false
	}
	// Walk the segments to the frame header, which has the size.
	for i := 2; i+9 < len(b); {
		if b[i] != 0xff {
			break
		}
		marker := b[i+1]
		if marker == 0xff { // fill byte
			i++
			continue
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		isFrame := marker >= 0xc0 && marker <= 0xcf && marker != 0xc4 && marker != 0xc8 && marker != 0xcc
		if isFrame {
			h, w := binary.BigEndian.Uint16(b[i+5:]), binary.BigEndian.Uint16(b[i+7:])
			kind := "baseline"
			if marker == 0xc2 || marker == 0xc6 || marker == 0xca || marker == 0xce {
				kind = "progressive"
			}
			return fmt.Sprintf("JPEG image, %d×%d, %s", w, h, kind), true
		}
		if marker == 0xda || n < 2 { // image data: no frame header before it
			break
		}
		i += 2 + n
	}
	return "JPEG image", true
}

func gif(b []byte) (string, bool) {
	if !sig(b, "GIF87a") && !sig(b, "GIF89a") {
		return "", false
	}
	if len(b) < 10 {
		return "GIF image", true
	}
	w, h := binary.LittleEndian.Uint16(b[6:]), binary.LittleEndian.Uint16(b[8:])
	return fmt.Sprintf("GIF image, version %s, %d×%d", b[3:6], w, h), true
}

// riff is the container WebP, WAV and AVI share.
func riff(b []byte) (string, bool) {
	if !sig(b, "RIFF") || len(b) < 12 {
		return "", false
	}
	switch string(b[8:12]) {
	case "WEBP":
		return webp(b), true
	case "WAVE":
		return wav(b), true
	case "AVI ":
		return "AVI video" + aviSize(b), true
	}
	return "RIFF data", true
}

func webp(b []byte) string {
	if len(b) < 30 {
		return "WebP image"
	}
	var w, h int
	switch string(b[12:16]) {
	case "VP8 ":
		w, h = int(binary.LittleEndian.Uint16(b[26:])&0x3fff), int(binary.LittleEndian.Uint16(b[28:])&0x3fff)
		return fmt.Sprintf("WebP image, %d×%d, lossy", w, h)
	case "VP8L":
		v := binary.LittleEndian.Uint32(b[21:])
		w, h = int(v&0x3fff)+1, int(v>>14&0x3fff)+1
		return fmt.Sprintf("WebP image, %d×%d, lossless", w, h)
	case "VP8X":
		w = int(b[24]) | int(b[25])<<8 | int(b[26])<<16 + 1
		h = int(b[27]) | int(b[28])<<8 | int(b[29])<<16 + 1
		s := fmt.Sprintf("WebP image, %d×%d", w, h)
		if b[20]&0x02 != 0 {
			s += ", animated"
		}
		return s
	}
	return "WebP image"
}

func wav(b []byte) string {
	// The fmt chunk comes first in nearly every file.
	if len(b) < 36 || string(b[12:16]) != "fmt " {
		return "WAV audio"
	}
	channels := binary.LittleEndian.Uint16(b[22:])
	rate := binary.LittleEndian.Uint32(b[24:])
	bits := binary.LittleEndian.Uint16(b[34:])
	return fmt.Sprintf("WAV audio, %d-bit, %s, %d Hz", bits, channelWord(int(channels)), rate)
}

// aiff is Apple's sound file, in the IFF container.
func aiff(b []byte) (string, bool) {
	if !sig(b, "FORM") || len(b) < 12 {
		return "", false
	}
	switch string(b[8:12]) {
	case "AIFF":
		return "AIFF audio", true
	case "AIFC":
		return "AIFF-C audio", true
	}
	return "", false
}

func channelWord(n int) string {
	switch n {
	case 1:
		return "mono"
	case 2:
		return "stereo"
	}
	return fmt.Sprintf("%d channels", n)
}

func bmp(b []byte) (string, bool) {
	if !sig(b, "BM") || len(b) < 30 {
		return "", false
	}
	// The header after the file header is at least 12 bytes; 40 and up is
	// the common one, with signed sizes (a negative height is top-down).
	hdr := binary.LittleEndian.Uint32(b[14:])
	if hdr < 40 || hdr > 124 {
		return "", false // "BM" alone is too weak to claim a file
	}
	w := int32(binary.LittleEndian.Uint32(b[18:]))
	h := int32(binary.LittleEndian.Uint32(b[22:]))
	bits := binary.LittleEndian.Uint16(b[28:])
	return fmt.Sprintf("BMP image, %d×%d, %d-bit", w, abs(h), bits), true
}

func abs(n int32) int32 {
	if n < 0 {
		return -n
	}
	return n
}

func tiff(b []byte) (string, bool) {
	switch {
	case sig(b, "II*\x00"):
		return "TIFF image, little-endian", true
	case sig(b, "MM\x00*"):
		return "TIFF image, big-endian", true
	}
	return "", false
}

func ico(b []byte) (string, bool) {
	if len(b) < 6 || !sig(b, "\x00\x00\x01\x00") {
		return "", false
	}
	n := binary.LittleEndian.Uint16(b[4:])
	if n == 0 || n > 256 {
		return "", false
	}
	return fmt.Sprintf("Windows icon, %d %s", n, plural(int(n), "image", "images")), true
}

// isoMedia is the box format behind MP4, QuickTime, HEIC and AVIF: an ftyp box
// first, whose brand says which.
func isoMedia(b []byte) (string, bool) {
	if len(b) < 12 || string(b[4:8]) != "ftyp" {
		return "", false
	}
	switch brand := string(b[8:12]); brand {
	case "qt  ":
		return "QuickTime movie", true
	case "heic", "heix", "hevc", "heim", "heis", "mif1", "msf1":
		return "HEIC image" + isoImageSize(b), true
	case "avif", "avis":
		return "AVIF image" + isoImageSize(b), true
	case "M4A ", "M4B ":
		return "MPEG-4 audio (M4A)", true
	case "3gp4", "3gp5", "3gp6", "3g2a":
		return "3GPP video", true
	case "crx ":
		return "Canon raw image (CR3)", true
	default:
		return "MPEG-4 video (" + strings.TrimSpace(brand) + ")", true
	}
}

// Documents, archives, data -----------------------------------------------------

func pdf(b []byte) (string, bool) {
	if !sig(b, "%PDF-") {
		return "", false
	}
	v := b[5:min(len(b), 8)]
	if len(v) == 3 && v[1] == '.' {
		return "PDF document, version " + string(v), true
	}
	return "PDF document", true
}

// zipBased names the formats that are a zip underneath by what they put first: a
// mimetype entry (OpenDocument, EPUB) or the Office content list.
func zipBased(b []byte) (string, bool) {
	switch {
	case sig(b, "PK\x05\x06"):
		return "Zip archive, empty", true
	case !sig(b, "PK\x03\x04"):
		return "", false
	case len(b) < 30:
		return "Zip archive", true
	}
	nameLen := int(binary.LittleEndian.Uint16(b[26:]))
	extraLen := int(binary.LittleEndian.Uint16(b[28:]))
	if 30+nameLen > len(b) {
		return "Zip archive", true
	}
	name := string(b[30 : 30+nameLen])
	switch {
	case name == "mimetype":
		// extraLen is the file's word, and a cut-off file's can point past
		// what was read.
		start := min(30+nameLen+extraLen, len(b))
		mime := string(b[start:min(start+80, len(b))])
		for _, k := range []struct{ prefix, kind string }{
			{"application/epub+zip", "EPUB e-book"},
			{"application/vnd.oasis.opendocument.text", "OpenDocument text"},
			{"application/vnd.oasis.opendocument.spreadsheet", "OpenDocument spreadsheet"},
			{"application/vnd.oasis.opendocument.presentation", "OpenDocument presentation"},
		} {
			if strings.HasPrefix(mime, k.prefix) {
				return k.kind, true
			}
		}
	case name == "[Content_Types].xml" || strings.HasPrefix(name, "_rels/") || strings.HasPrefix(name, "docProps/"):
		// The parts themselves come later; which one is the clue. A file
		// with more than one goes by the one named first, so the answer is
		// the same every time.
		kind, first := "Office Open XML document", -1
		for _, k := range []struct{ part, kind string }{
			{"word/", "Word document (docx)"}, {"xl/", "Excel spreadsheet (xlsx)"}, {"ppt/", "PowerPoint presentation (pptx)"},
		} {
			if at := bytes.Index(b, []byte(k.part)); at >= 0 && (first < 0 || at < first) {
				kind, first = k.kind, at
			}
		}
		return kind, true
	case name == "META-INF/MANIFEST.MF" || name == "META-INF/":
		return "Java archive (jar)", true
	case name == "AndroidManifest.xml":
		return "Android package (apk)", true
	}
	return "Zip archive", true
}

func tarball(b []byte) (string, bool) {
	if len(b) < 263 || string(b[257:262]) != "ustar" {
		return "", false
	}
	return "tar archive", true
}

func compressed(b []byte) (string, bool) {
	switch {
	case sig(b, "\x1f\x8b"):
		s := "gzip compressed data"
		// FNAME: the original file name follows the ten-byte header.
		if len(b) > 10 && b[3]&0x08 != 0 && b[3]&0x04 == 0 {
			if end := bytes.IndexByte(b[10:], 0); end > 0 && end < 256 {
				s += `, was "` + string(b[10:10+end]) + `"`
			}
		}
		return s, true
	case sig(b, "BZh") && len(b) > 3 && b[3] >= '1' && b[3] <= '9':
		return "bzip2 compressed data", true
	case sig(b, "\xfd7zXZ\x00"):
		return "xz compressed data", true
	case sig(b, "\x28\xb5\x2f\xfd"):
		return "Zstandard compressed data", true
	case sig(b, "7z\xbc\xaf\x27\x1c"):
		return "7-Zip archive", true
	case sig(b, "Rar!\x1a\x07\x01\x00"):
		return "RAR archive, version 5", true
	case sig(b, "Rar!\x1a\x07"):
		return "RAR archive", true
	}
	return "", false
}

func sqlite(b []byte) (string, bool) {
	if !sig(b, "SQLite format 3\x00") {
		return "", false
	}
	return "SQLite 3 database", true
}

// Executables -------------------------------------------------------------------

func elf(b []byte) (string, bool) {
	if !sig(b, "\x7fELF") || len(b) < 20 {
		return "", false
	}
	bits := map[byte]string{1: "32-bit", 2: "64-bit"}[b[4]]
	var bo binary.ByteOrder = binary.LittleEndian
	if b[5] == 2 {
		bo = binary.BigEndian
	}
	kind := map[uint16]string{1: "relocatable object", 2: "executable", 3: "shared object", 4: "core dump"}[bo.Uint16(b[16:])]
	if kind == "" {
		kind = "file"
	}
	if kind == "shared object" && elfInterp(b, bo, b[4] == 2) {
		kind = "executable (PIE)"
	}
	s := strings.TrimSpace("ELF " + bits + " " + kind)
	if arch := elfMachines[bo.Uint16(b[18:])]; arch != "" {
		s += ", " + arch
	}
	return s, true
}

// elfInterp reports whether the program headers, as far as b holds them,
// include PT_INTERP. A program built to load anywhere (PIE, as Linux
// distributions build them) has a shared library's type; that it names a
// program loader is what tells it apart.
func elfInterp(b []byte, bo binary.ByteOrder, is64 bool) bool {
	var phoff uint64
	at := 42 // phentsize, phnum
	switch {
	case is64 && len(b) >= 64:
		phoff, at = bo.Uint64(b[32:]), 54
	case !is64 && len(b) >= 52:
		phoff = uint64(bo.Uint32(b[28:]))
	default:
		return false
	}
	size, n := uint64(bo.Uint16(b[at:])), uint64(bo.Uint16(b[at+2:]))
	for i := uint64(0); i < n && size >= 8; i++ {
		e := phoff + i*size
		if e > uint64(len(b))-4 || e < phoff {
			return false
		}
		if bo.Uint32(b[e:]) == 3 {
			return true
		}
	}
	return false
}

var elfMachines = map[uint16]string{
	3: "x86", 8: "MIPS", 20: "PowerPC", 21: "PowerPC 64", 22: "s390",
	40: "ARM", 62: "x86-64", 183: "arm64", 243: "RISC-V", 258: "LoongArch",
}

var machCPUs = map[uint32]string{
	7: "i386", 0x01000007: "x86_64", 12: "arm", 0x0100000c: "arm64",
	0x0200000c: "arm64_32", 18: "ppc", 0x01000012: "ppc64",
}

func machO(b []byte) (string, bool) {
	if len(b) < 8 {
		return "", false
	}
	switch binary.BigEndian.Uint32(b) {
	case 0xcafebabe, 0xcafebabf:
		// Java class files share this magic; a universal binary has few
		// architectures where a class file has its version.
		n := binary.BigEndian.Uint32(b[4:])
		if n == 0 || n > 20 {
			return javaClass(b), true
		}
		var arches []string
		for i := range int(n) {
			off := 8 + i*20
			if off+8 > len(b) {
				break
			}
			arches = append(arches, cpuName(binary.BigEndian.Uint32(b[off:]), binary.BigEndian.Uint32(b[off+4:])))
		}
		return "Mach-O universal binary: " + strings.Join(arches, ", "), true
	}

	var bo binary.ByteOrder
	bits := ""
	switch {
	case bytes.HasPrefix(b, []byte{0xcf, 0xfa, 0xed, 0xfe}):
		bo, bits = binary.LittleEndian, "64-bit"
	case bytes.HasPrefix(b, []byte{0xce, 0xfa, 0xed, 0xfe}):
		bo, bits = binary.LittleEndian, "32-bit"
	case bytes.HasPrefix(b, []byte{0xfe, 0xed, 0xfa, 0xcf}):
		bo, bits = binary.BigEndian, "64-bit"
	case bytes.HasPrefix(b, []byte{0xfe, 0xed, 0xfa, 0xce}):
		bo, bits = binary.BigEndian, "32-bit"
	default:
		return "", false
	}
	if len(b) < 16 {
		return "Mach-O " + bits, true
	}
	kind := map[uint32]string{1: "object", 2: "executable", 6: "dynamic library", 8: "bundle", 4: "core dump"}[bo.Uint32(b[12:])]
	if kind == "" {
		kind = "file"
	}
	return fmt.Sprintf("Mach-O %s %s, %s", bits, kind, cpuName(bo.Uint32(b[4:]), bo.Uint32(b[8:]))), true
}

// cpuName names a Mach-O CPU type; arm64e, Apple's arm64 with pointer
// authentication, is told apart by its subtype.
func cpuName(t, sub uint32) string {
	if t == 0x0100000c && sub&0xff == 2 {
		return "arm64e"
	}
	if n, ok := machCPUs[t]; ok {
		return n
	}
	return fmt.Sprintf("cpu %#x", t)
}

func javaClass(b []byte) string {
	major := binary.BigEndian.Uint16(b[6:])
	if major >= 49 { // 49 is Java 5; before it the numbers do not line up
		return fmt.Sprintf("Java class, version %d (Java %d)", major, major-44)
	}
	return fmt.Sprintf("Java class, version %d", major)
}

func pe(b []byte) (string, bool) {
	if !sig(b, "MZ") {
		return "", false
	}
	if len(b) < 0x40 {
		return "DOS executable", true
	}
	off := int(binary.LittleEndian.Uint32(b[0x3c:]))
	if off <= 0 || off+24 > len(b) || string(b[off:off+4]) != "PE\x00\x00" {
		return "DOS executable", true
	}
	machine := binary.LittleEndian.Uint16(b[off+4:])
	chars := binary.LittleEndian.Uint16(b[off+22:])
	kind := "executable"
	if chars&0x2000 != 0 {
		kind = "DLL"
	}
	bits := ""
	if off+26 <= len(b) {
		switch binary.LittleEndian.Uint16(b[off+24:]) {
		case 0x10b:
			bits = "PE32"
		case 0x20b:
			bits = "PE32+"
		}
	}
	s := strings.TrimSpace("Windows " + bits + " " + kind)
	arch := map[uint16]string{0x14c: "x86", 0x8664: "x86-64", 0xaa64: "arm64", 0x1c0: "ARM", 0x1c4: "ARM"}[machine]
	if arch != "" {
		s += ", " + arch
	}
	return s, true
}

func wasm(b []byte) (string, bool) {
	if !sig(b, "\x00asm") {
		return "", false
	}
	return "WebAssembly module", true
}

// Audio, video, fonts -----------------------------------------------------------

func flac(b []byte) (string, bool) {
	if !sig(b, "fLaC") {
		return "", false
	}
	// STREAMINFO is always the first block.
	if len(b) < 26 {
		return "FLAC audio", true
	}
	v := binary.BigEndian.Uint64(b[18:])
	rate := v >> 44
	channels := (v>>41)&0x7 + 1
	bits := (v>>36)&0x1f + 1
	return fmt.Sprintf("FLAC audio, %d-bit, %s, %d Hz", bits, channelWord(int(channels)), rate), true
}

func ogg(b []byte) (string, bool) {
	if !sig(b, "OggS") {
		return "", false
	}
	switch {
	case bytes.Contains(b[:min(len(b), 64)], []byte("OpusHead")):
		return "Ogg Opus audio", true
	case bytes.Contains(b[:min(len(b), 64)], []byte("vorbis")):
		return "Ogg Vorbis audio", true
	case bytes.Contains(b[:min(len(b), 64)], []byte("theora")):
		return "Ogg Theora video", true
	}
	return "Ogg data", true
}

func mp3(b []byte) (string, bool) {
	switch {
	case sig(b, "ID3") && len(b) > 4:
		return fmt.Sprintf("MP3 audio, ID3v2.%d tag", b[3]), true
	case len(b) > 2 && b[0] == 0xff && b[1]&0xe6 == 0xe2 && b[2]>>4 != 0x0f && b[2]&0x0c != 0x0c:
		// A bare frame header: the sync bits, layer III, and a bitrate and
		// sample rate that are not the reserved values. Weak alone, which is
		// why it comes late.
		return "MP3 audio", true
	}
	return "", false
}

func matroska(b []byte) (string, bool) {
	if !sig(b, "\x1a\x45\xdf\xa3") {
		return "", false
	}
	if bytes.Contains(b[:min(len(b), 64)], []byte("webm")) {
		return "WebM video", true
	}
	return "Matroska video (mkv)", true
}

func fonts(b []byte) (string, bool) {
	switch {
	case sig(b, "\x00\x01\x00\x00") && len(b) > 12 && bytes.Contains(b[:min(len(b), 512)], []byte("glyf")):
		return "TrueType font", true
	case sig(b, "OTTO"):
		return "OpenType font", true
	case sig(b, "wOFF"):
		return "WOFF font", true
	case sig(b, "wOF2"):
		return "WOFF2 font", true
	case sig(b, "ttcf"):
		return "TrueType font collection", true
	}
	return "", false
}

// macFiles are two of the files a Mac leaves everywhere.
func macFiles(b []byte) (string, bool) {
	switch {
	case sig(b, "bplist00"):
		return "binary property list", true
	case sig(b, "\x00\x00\x00\x01Bud1"):
		return "Finder data (.DS_Store)", true
	}
	return "", false
}

// Text ------------------------------------------------------------------------

// text recognises text: UTF-8 (or plain ASCII) with no NUL bytes, or UTF-16
// with its byte-order mark. It says what format the text is in when it starts
// in a way only that format does, what runs it when it starts with #!, and
// whether it has escape sequences, very long lines, or other line endings
// than \n. whole says head is all of the file.
func text(b []byte, whole bool) (string, bool) {
	switch {
	case sig(b, "\xff\xfe"):
		return "UTF-16 text, little-endian", true
	case sig(b, "\xfe\xff"):
		return "UTF-16 text, big-endian", true
	}
	bom := sig(b, "\xef\xbb\xbf")
	body := b
	if bom {
		body = b[3:]
	}
	if bytes.IndexByte(body, 0) >= 0 {
		return "", false
	}
	// The head can stop in the middle of a character.
	check := body
	for i := 0; i < utf8.UTFMax && len(check) > 0 && !utf8.Valid(check); i++ {
		check = check[:len(check)-1]
	}
	if !utf8.Valid(check) || hasControl(check) {
		return "", false
	}

	enc := "ASCII text"
	for _, c := range check {
		if c >= 0x80 {
			enc = "UTF-8 text"
			break
		}
	}
	if bom {
		enc += " (with BOM)"
	}
	if kind := textFormat(check, whole); kind != "" {
		enc = kind + ", " + enc
	} else if run := interpreter(check); run != "" {
		enc = run + " script, " + enc
	}
	if longestLine(check) > longLine {
		enc += ", with very long lines"
	}
	if bytes.IndexByte(check, 0x1b) >= 0 {
		enc += ", with escape sequences"
	}
	switch crlf, lf := bytes.Count(check, []byte("\r\n")), bytes.Count(check, []byte("\n")); {
	case crlf > 0 && crlf == lf:
		enc += ", CRLF line endings"
	case crlf > 0:
		enc += ", mixed line endings"
	case lf == 0 && bytes.IndexByte(check, '\r') >= 0:
		enc += ", CR line endings"
	}
	return enc, true
}

// hasControl reports control characters text does not have: anything below a
// space apart from tab, newline, carriage return, form feed and escape (which
// coloured logs are full of).
func hasControl(b []byte) bool {
	for _, c := range b {
		if c < 0x20 && c != '\t' && c != '\n' && c != '\r' && c != '\f' && c != 0x1b {
			return true
		}
	}
	return false
}

// longLine is where a line becomes very long, as file(1) has it.
const longLine = 300

// longestLine is the most bytes between two line ends in b.
func longestLine(b []byte) int {
	longest := 0
	for len(b) > 0 {
		end := bytes.IndexAny(b, "\r\n")
		if end < 0 {
			end = len(b)
		}
		longest = max(longest, end)
		b = b[min(end+1, len(b)):]
	}
	return longest
}

// pemKinds name what a PEM block holds, by its BEGIN line.
var pemKinds = []struct{ label, kind string }{
	{"CERTIFICATE REQUEST", "PEM certificate request"},
	{"CERTIFICATE", "PEM certificate"},
	{"OPENSSH PRIVATE KEY", "OpenSSH private key"},
	{"RSA PRIVATE KEY", "PEM RSA private key"},
	{"EC PRIVATE KEY", "PEM EC private key"},
	{"ENCRYPTED PRIVATE KEY", "PEM private key, encrypted"},
	{"PRIVATE KEY", "PEM private key"},
	{"PUBLIC KEY", "PEM public key"},
	{"PGP PUBLIC KEY BLOCK", "PGP public key"},
	{"PGP PRIVATE KEY BLOCK", "PGP private key"},
	{"PGP SIGNATURE", "PGP signature"},
	{"PGP SIGNED MESSAGE", "PGP signed message"},
	{"PGP MESSAGE", "PGP message"},
}

// textFormat names the text formats that announce themselves in their first
// line or two, or "" when the text does not. Formats that can only be
// guessed at — CSV, YAML, Markdown, which language some code is in — are left
// alone: a wrong name is worse than none.
func textFormat(b []byte, whole bool) string {
	raw := string(b[:min(len(b), 512)])
	start := strings.TrimLeft(raw, " \t\r\n")
	lower := strings.ToLower(start)

	if rest, ok := strings.CutPrefix(pastComments(start), "-----BEGIN "); ok {
		for _, p := range pemKinds {
			if strings.HasPrefix(rest, p.label+"-----") {
				return p.kind
			}
		}
		return "PEM data"
	}
	for _, k := range []string{"ssh-ed25519", "ssh-rsa", "ssh-dss", "ecdsa-sha2-nistp256", "ecdsa-sha2-nistp384", "ecdsa-sha2-nistp521", "sk-ssh-ed25519@openssh.com"} {
		if strings.HasPrefix(start, k+" AAAA") {
			name := strings.TrimPrefix(strings.TrimSuffix(k, "@openssh.com"), "ssh-")
			return "OpenSSH public key (" + name + ")"
		}
	}

	switch {
	case looksLikeJSON(b, whole):
		return "JSON data"
	case strings.HasPrefix(start, "{\\rtf1"):
		return "RTF document"
	case strings.HasPrefix(start, "%!PS"):
		return "PostScript document"
	case strings.HasPrefix(start, "<?php"):
		return "PHP script"
	case strings.HasPrefix(start, "BEGIN:VCARD"):
		return "vCard contact"
	case strings.HasPrefix(start, "BEGIN:VCALENDAR"):
		return "iCalendar data"
	case isTroff(raw):
		return "troff (man page)"
	case isDiff(start):
		return "unified diff"
	case strings.HasPrefix(lower, "<!doctype html"), strings.HasPrefix(lower, "<html"):
		return "HTML document"
	case strings.Contains(lower, "<!doctype plist"), strings.Contains(lower, "<plist"):
		return "property list (XML)"
	case strings.Contains(lower, "<svg"):
		return "SVG image"
	case strings.HasPrefix(lower, "<?xml"):
		return "XML document"
	}
	return ""
}

// pastComments is s after the # comment lines a certificate bundle often
// opens with. Only comments and blank lines are skipped: a document that
// quotes a key after some prose is a document, not a key.
func pastComments(s string) string {
	for strings.HasPrefix(s, "#") {
		_, rest, ok := strings.Cut(s, "\n")
		if !ok {
			return ""
		}
		s = strings.TrimLeft(rest, " \t\r\n")
	}
	return s
}

// looksLikeJSON says whether b is JSON: checked outright when it is the whole
// file, and when it is not, by an object or array that opens the way JSON
// does — "{" then a key or "}", "[" then a value or "]".
func looksLikeJSON(b []byte, whole bool) bool {
	t := bytes.TrimSpace(b)
	if len(t) < 2 || (t[0] != '{' && t[0] != '[') {
		return false
	}
	if whole {
		return json.Valid(t)
	}
	next := bytes.TrimLeft(t[1:], " \t\r\n")
	if len(next) == 0 {
		return false
	}
	if t[0] == '{' {
		return next[0] == '"' || next[0] == '}'
	}
	return bytes.IndexByte([]byte(`"{[]-0123456789tfn`), next[0]) >= 0
}

// isTroff spots a man page's source: it opens with a comment or a title
// request, as man pages do.
func isTroff(s string) bool {
	return strings.HasPrefix(s, ".\\\"") || strings.HasPrefix(s, "'\\\"") ||
		strings.HasPrefix(s, ".TH ") || strings.HasPrefix(s, ".Dd ")
}

// isDiff spots a patch: a git diff header, or the ---/+++ pair a unified
// diff starts with.
func isDiff(s string) bool {
	if strings.HasPrefix(s, "diff --git ") || strings.HasPrefix(s, "Index: ") && strings.Contains(s, "\n+++ ") {
		return true
	}
	first, rest, _ := strings.Cut(s, "\n")
	return strings.HasPrefix(first, "--- ") && strings.HasPrefix(rest, "+++ ")
}

// interpreter is what a #! line runs: the program's name, or what env is
// asked to find.
func interpreter(b []byte) string {
	if !sig(b, "#!") {
		return ""
	}
	line, _, _ := strings.Cut(string(b[2:min(len(b), 256)]), "\n")
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ""
	}
	prog := fields[0][strings.LastIndexByte(fields[0], '/')+1:]
	if prog == "env" {
		for _, f := range fields[1:] {
			if !strings.HasPrefix(f, "-") {
				return f
			}
		}
	}
	return prog
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
