package hexmap

import (
	"encoding/binary"
	"fmt"
)

// riffMap names the chunks of a RIFF file: WAV audio, AVI video, WebP
// images. A chunk is a four-letter id, a size and its data, padded to an
// even length; a LIST chunk holds chunks of its own. An AVI's frames (its
// movi list) are one region, not one per frame.
func riffMap(d []byte) (Map, bool) {
	if len(d) < 12 {
		return nil, false
	}
	var bo binary.ByteOrder = binary.LittleEndian
	switch string(d[:4]) {
	case "RIFF", "RF64":
	case "RIFX":
		bo = binary.BigEndian
	default:
		return nil, false
	}
	form := string(d[8:12])
	if !fourCC(form) {
		return nil, false
	}
	w := riffWalker{d: d, bo: bo, b: builder{size: len(d)}}
	kind, ok := riffForms[form]
	if !ok {
		kind = text(d[8:12])
	}
	w.b.add(0, 12, "RIFF header, "+kind)
	w.walk(12, len(d), 0)
	return w.b.m, true
}

var riffForms = map[string]string{
	"WAVE": "WAV audio", "AVI ": "AVI video", "WEBP": "WebP image", "RMID": "MIDI",
	"ACON": "animated cursor", "CDXA": "CD video", "AVIX": "AVI video, continued",
}

type riffWalker struct {
	d        []byte
	bo       binary.ByteOrder
	b        builder
	byteRate uint32 // a WAV's, from its fmt chunk, for how long its data plays
	chunks   int
}

func (w *riffWalker) walk(lo, hi, depth int) {
	d := w.d
	for off := lo; off < hi; {
		w.chunks++
		if hi-off < 8 || w.chunks > maxParts {
			if allZero(d[off:hi]) {
				w.b.add(off, hi, "padding, "+byteCount(hi-off))
			} else {
				w.b.add(off, hi, unreadable)
			}
			return
		}
		id := string(d[off : off+4])
		if !fourCC(id) {
			w.b.add(off, hi, unreadable)
			return
		}
		size := uint64(w.bo.Uint32(d[off+4:]))
		end := off + 8 + int(min(size+size&1, uint64(hi-off-8)))
		body := d[off+8 : off+8+int(min(size, uint64(hi-off-8)))]

		if id == "LIST" && len(body) >= 4 && depth < 6 && string(body[:4]) != "movi" {
			w.b.add(off, off+12, w.listLabel(body[:4], size))
			w.walk(off+12, end, depth+1)
		} else {
			w.b.add(off, end, w.label(id, body, size))
		}
		if uint64(end-off-8) < size {
			return // the file stops inside this chunk
		}
		off = end
	}
}

func fourCC(s string) bool {
	for i := range len(s) {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func (w *riffWalker) listLabel(typ []byte, size uint64) string {
	desc := map[string]string{
		"hdrl": "headers", "strl": "stream", "INFO": "metadata", "odml": "OpenDML",
		"adtl": "cue labels", "rec ": "frames",
	}[string(typ)]
	if desc == "" {
		return "LIST " + text(typ) + ", " + byteCount(int(min(size, 1<<62)))
	}
	return "LIST " + text(typ) + ", " + desc
}

func (w *riffWalker) label(id string, b []byte, size uint64) string {
	bo := w.bo
	n := byteCount(int(min(size, 1<<62)))
	name := text([]byte(id))
	switch id {
	case "fmt ":
		if len(b) >= 16 {
			w.byteRate = bo.Uint32(b[8:])
			tag := bo.Uint16(b)
			format := map[uint16]string{1: "PCM", 3: "float", 6: "A-law", 7: "µ-law", 0x55: "MP3", 0xfffe: "PCM"}[tag]
			if format == "" {
				format = fmt.Sprintf("format %#x", tag)
			}
			ch := map[uint16]string{1: "mono", 2: "stereo"}[bo.Uint16(b[2:])]
			if ch == "" {
				ch = fmt.Sprintf("%d channels", bo.Uint16(b[2:]))
			}
			return fmt.Sprintf("fmt, %s %s Hz %s %d-bit", format, grouped(int(bo.Uint32(b[4:]))), ch, bo.Uint16(b[14:]))
		}
	case "data":
		if w.byteRate > 0 {
			return "data, audio " + clock(size/uint64(w.byteRate)) + ", " + n
		}
		return "data, " + n
	case "LIST":
		if len(b) >= 4 && string(b[:4]) == "movi" {
			return "LIST movi, the frames, " + n
		}
		if len(b) >= 4 {
			return w.listLabel(b[:4], size)
		}
	case "idx1":
		return "idx1, frame index, " + n
	case "avih":
		if len(b) >= 40 {
			return fmt.Sprintf("avih, %d×%d, %s", bo.Uint32(b[32:]), bo.Uint32(b[36:]), counted(int(bo.Uint32(b[16:])), "frame", "frames"))
		}
	case "strh":
		if len(b) >= 8 {
			kind := map[string]string{"vids": "video", "auds": "audio", "txts": "text", "mids": "MIDI"}[string(b[:4])]
			if kind == "" {
				kind = text(b[:4])
			}
			return "strh, " + kind + " stream, " + text(b[4:8])
		}
	case "strf":
		return "strf, stream format"
	case "VP8 ":
		if len(b) >= 10 && b[3] == 0x9d && b[4] == 0x01 && b[5] == 0x2a {
			return fmt.Sprintf("VP8, lossy %d×%d, %s", bo.Uint16(b[6:])&0x3fff, bo.Uint16(b[8:])&0x3fff, n)
		}
	case "VP8L":
		if len(b) >= 5 && b[0] == 0x2f {
			v := binary.LittleEndian.Uint32(b[1:])
			return fmt.Sprintf("VP8L, lossless %d×%d, %s", v&0x3fff+1, v>>14&0x3fff+1, n)
		}
	case "VP8X":
		if len(b) >= 10 {
			wd := uint32(b[4]) | uint32(b[5])<<8 | uint32(b[6])<<16
			ht := uint32(b[7]) | uint32(b[8])<<8 | uint32(b[9])<<16
			return fmt.Sprintf("VP8X, extended, canvas %d×%d", wd+1, ht+1)
		}
	case "ANMF":
		return "ANMF, animation frame, " + n
	case "ANIM":
		return "ANIM, animation settings"
	case "ALPH":
		return "ALPH, transparency, " + n
	case "ICCP":
		return "ICCP, ICC colour profile, " + n
	case "EXIF":
		return "EXIF, Exif metadata, " + n
	case "XMP ":
		return "XMP, XMP metadata, " + n
	case "C2PA":
		return "C2PA, " + c2pa + ", " + n
	case "JUNK", "PAD ", "FLLR":
		return name + ", filler, " + n
	case "fact":
		return "fact, sample count"
	case "cue ":
		return "cue, cue points"
	case "bext":
		return "bext, broadcast info"
	}
	if tag, ok := riffInfo[id]; ok { // in an INFO list: a short text
		return name + ", " + tag + ": " + text(trimNul(b))
	}
	return name + ", " + n
}

// riffInfo is the INFO list's text chunks.
var riffInfo = map[string]string{
	"INAM": "title", "IART": "artist", "ICMT": "comment", "ICRD": "date", "ISFT": "software",
	"IPRD": "album", "IGNR": "genre", "ICOP": "copyright", "IENG": "engineer", "ITRK": "track",
}

func trimNul(b []byte) []byte {
	for len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	return b
}
