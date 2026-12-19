package hexmap

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// mp4Map names the boxes of an ISO media file: MP4, QuickTime .mov, .m4a,
// HEIC and AVIF photos, 3GP. A box is a size, a four-letter type and its
// contents; some hold other boxes, which are named in turn, each container
// as its own header so the parts inside it show where they begin.
func mp4Map(d []byte) (Map, bool) {
	if len(d) < 16 || !mp4First[string(d[4:8])] {
		return nil, false
	}
	if n := binary.BigEndian.Uint32(d); n != 1 && (n < 8 || string(d[4:8]) != "ftyp" && n > uint32(len(d))) {
		return nil, false
	}
	w := mp4Walker{d: d, b: builder{size: len(d)}}
	w.walk(0, len(d), 0)
	return w.b.m, true
}

// mp4First is the boxes a file may start with: ftyp in anything recent, the
// others in old QuickTime files.
var mp4First = map[string]bool{"ftyp": true, "moov": true, "mdat": true, "wide": true, "free": true, "skip": true}

type mp4Walker struct {
	d      []byte
	b      builder
	tracks int
	boxes  int
}

// walk names the boxes in d[lo:hi], at nesting depth.
func (w *mp4Walker) walk(lo, hi, depth int) {
	d := w.d
	for off := lo; off < hi; {
		w.boxes++
		if hi-off < 8 || w.boxes > maxParts {
			w.b.add(off, hi, unreadable)
			return
		}
		size := uint64(binary.BigEndian.Uint32(d[off:]))
		typ := string(d[off+4 : off+8])
		head := 8
		switch size {
		case 0: // to the end of the file
			size = uint64(hi - off)
		case 1:
			if hi-off < 16 {
				w.b.add(off, hi, unreadable)
				return
			}
			size, head = binary.BigEndian.Uint64(d[off+8:]), 16
		}
		if size < uint64(head) || !mp4Type(typ) {
			w.b.add(off, hi, unreadable)
			return
		}
		// A box running past the end is, as a rule, a file the viewer holds
		// only the start of: it is named and clipped, and that is the end.
		end := off + int(min(size, uint64(hi-off)))
		body := d[min(off+head, end):end]

		if inner, ok := mp4Containers[typ]; ok && depth < 8 {
			skip := inner
			if typ == "meta" && len(body) >= 4 && binary.BigEndian.Uint32(body) != 0 {
				skip = 0 // QuickTime's meta has no version and flags
			}
			if typ == "trak" {
				w.tracks++
			}
			start := min(off+head+skip, end)
			w.b.add(off, start, w.label(typ, body, size))
			w.walk(start, end, depth+1)
		} else {
			w.b.add(off, end, w.label(typ, body, size))
		}
		if uint64(end-off) < size {
			return
		}
		off = end
	}
}

// mp4Containers is the boxes that hold boxes, with how many bytes of their
// own come first (a version and flags, for the "full" ones).
var mp4Containers = map[string]int{
	"moov": 0, "trak": 0, "mdia": 0, "minf": 0, "stbl": 0, "dinf": 0, "edts": 0,
	"udta": 0, "meta": 4, "ilst": 0, "moof": 0, "traf": 0, "mvex": 0, "mfra": 0,
	"iprp": 0, "ipco": 0, "sinf": 0, "schi": 0, "tref": 0, "grpl": 0,
}

func mp4Type(t string) bool {
	for i := range len(t) {
		if c := t[i]; c < 0x20 || c > 0x7e {
			if c != 0xa9 { // © starts iTunes metadata names
				return false
			}
		}
	}
	return true
}

func (w *mp4Walker) label(typ string, b []byte, size uint64) string {
	be := binary.BigEndian
	name := text([]byte(typ))
	sized := name + ", " + byteCount(int(min(size, 1<<62)))
	switch typ {
	case "ftyp":
		if len(b) >= 4 {
			if kind, ok := mp4Brands[string(b[:4])]; ok {
				return "ftyp, " + kind + " (" + text(b[:4]) + ")"
			}
			return "ftyp, brand " + text(b[:4])
		}
	case "moov":
		return "moov, movie: tracks and tables, " + byteCount(int(min(size, 1<<62)))
	case "mdat":
		return "mdat, media data, " + byteCount(int(min(size, 1<<62)))
	case "free", "skip", "wide":
		return name + ", unused, " + byteCount(int(min(size, 1<<62)))
	case "trak":
		return fmt.Sprintf("trak, track %d", w.tracks)
	case "mvhd", "mdhd":
		if scale, dur, ok := mp4Duration(b); ok {
			what := "movie"
			if typ == "mdhd" {
				what = "media"
			}
			return name + ", " + what + " " + clock(dur/scale) + " long"
		}
	case "tkhd":
		at := 76 // past the times, id, duration, volume and matrix
		if len(b) > 0 && b[0] == 1 {
			at = 88 // the times and duration 64-bit
		}
		if len(b) >= at+8 {
			if wd, ht := be.Uint32(b[at:])>>16, be.Uint32(b[at+4:])>>16; wd > 0 && ht > 0 {
				return fmt.Sprintf("tkhd, track header, %d×%d", wd, ht)
			}
			return "tkhd, track header"
		}
	case "hdlr":
		if len(b) >= 12 {
			if kind, ok := mp4Handlers[string(b[8:12])]; ok {
				return "hdlr, " + kind
			}
			return "hdlr, handler " + text(b[8:12])
		}
	case "stsd":
		if len(b) >= 16 {
			if name, ok := mp4Codecs[string(b[12:16])]; ok {
				return "stsd, codec " + text(b[12:16]) + " (" + name + ")"
			}
			return "stsd, codec " + text(b[12:16])
		}
	case "ispe":
		if len(b) >= 12 {
			return fmt.Sprintf("ispe, image %d×%d", be.Uint32(b[4:]), be.Uint32(b[8:]))
		}
	case "iloc":
		return "iloc, where the items are"
	case "iinf":
		return "iinf, item list"
	case "idat":
		return "idat, item data, " + byteCount(len(b))
	case "uuid":
		return "uuid, vendor box, " + byteCount(int(min(size, 1<<62)))
	case "stts", "ctts", "stsc", "stsz", "stco", "co64", "stss":
		return name + ", " + mp4Tables[typ]
	case "Exif":
		return "Exif metadata, " + byteCount(len(b))
	}
	if desc, ok := mp4Names[typ]; ok {
		return name + ", " + desc
	}
	if desc, ok := mp4Tags[typ]; ok { // iTunes metadata, whose names start with ©
		return strings.Replace(typ, "\xa9", "©", 1) + ", " + desc
	}
	return sized
}

// mp4Duration is a movie or media header's timescale and duration.
func mp4Duration(b []byte) (uint64, uint64, bool) {
	be := binary.BigEndian
	switch {
	case len(b) >= 20 && b[0] == 0:
		return uint64(be.Uint32(b[12:])), uint64(be.Uint32(b[16:])), be.Uint32(b[12:]) != 0
	case len(b) >= 32 && b[0] == 1:
		return uint64(be.Uint32(b[20:])), be.Uint64(b[24:]), be.Uint32(b[20:]) != 0
	}
	return 0, 0, false
}

// clock is seconds as h:mm:ss, or m:ss under an hour.
func clock(s uint64) string {
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

var mp4Brands = map[string]string{
	"isom": "MP4", "iso2": "MP4", "mp41": "MP4", "mp42": "MP4", "avc1": "MP4",
	"qt  ": "QuickTime movie", "M4A ": "MPEG-4 audio", "M4B ": "audiobook", "M4V ": "MPEG-4 video",
	"heic": "HEIC image", "heix": "HEIC image", "mif1": "HEIF image", "msf1": "HEIF image sequence",
	"avif": "AVIF image", "avis": "AVIF image sequence", "3gp4": "3GP video", "3gp5": "3GP video",
	"3g2a": "3GP2 video", "crx ": "Canon raw photo", "dash": "MPEG-DASH segment",
}

var mp4Handlers = map[string]string{
	"vide": "video track", "soun": "sound track", "meta": "metadata", "text": "text track",
	"subt": "subtitles", "sbtl": "subtitles", "pict": "picture items", "hint": "hint track",
	"tmcd": "timecode", "mdir": "iTunes metadata", "clcp": "closed captions",
}

var mp4Codecs = map[string]string{
	"avc1": "H.264", "avc3": "H.264", "hvc1": "HEVC", "hev1": "HEVC", "av01": "AV1",
	"vp09": "VP9", "mp4v": "MPEG-4", "jpeg": "JPEG", "apcn": "ProRes", "apch": "ProRes",
	"mp4a": "AAC", "alac": "Apple Lossless", "ac-3": "AC-3", "ec-3": "E-AC-3", "Opus": "Opus",
	"fLaC": "FLAC", "lpcm": "PCM", "sowt": "PCM", "twos": "PCM", "tx3g": "timed text",
}

var mp4Tags = map[string]string{
	"\xa9nam": "title", "\xa9ART": "artist", "\xa9alb": "album", "\xa9day": "year",
	"\xa9too": "encoder", "\xa9cmt": "comment", "\xa9gen": "genre", "\xa9wrt": "composer",
	"\xa9xyz": "location", "aART": "album artist", "covr": "cover art", "trkn": "track number",
	"disk": "disc number", "----": "custom metadata", "desc": "description", "cprt": "copyright",
}

var mp4Tables = map[string]string{
	"stts": "time to sample", "ctts": "composition offsets", "stsc": "sample to chunk",
	"stsz": "sample sizes", "stco": "chunk offsets", "co64": "chunk offsets", "stss": "key frames",
}

var mp4Names = map[string]string{
	"moov": "movie", "mdia": "media", "minf": "media info", "stbl": "sample tables",
	"dinf": "data info", "dref": "data references", "edts": "edits", "elst": "edit list",
	"udta": "user data", "meta": "metadata", "ilst": "metadata items", "keys": "metadata keys",
	"vmhd": "video header", "smhd": "sound header", "moof": "movie fragment", "traf": "track fragment",
	"mfhd": "fragment header", "tfhd": "track fragment header", "trun": "track run",
	"mvex": "movie extends", "sidx": "segment index", "iprp": "item properties",
	"ipco": "property container", "ipma": "property associations", "pitm": "primary item",
	"iref": "item references", "colr": "colour", "pixi": "pixel info", "hvcC": "HEVC config",
	"av1C": "AV1 config", "avcC": "H.264 config", "irot": "rotation", "mfra": "fragment index",
	"sgpd": "sample groups", "sbgp": "sample to group", "tref": "track references",
}
