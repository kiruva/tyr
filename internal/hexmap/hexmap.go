// Package hexmap maps out a binary file's structure for the hex view: which
// byte ranges are a header, a chunk, a segment or a frame, and a short label
// for each. A parser walks the headers once, reading only the lengths it needs
// to step from one part to the next, so a big file maps in a moment.
//
// Files are somebody else's, and often broken or hostile. Every length is
// checked against what is left before it is used. A file that stops making
// sense gets a last region saying so, and nothing past it is guessed at.
package hexmap

import (
	"sort"
	"strings"
)

// Region is one part of the file: bytes [Start, End) and what they are.
// The regions of a map are in order and do not overlap.
type Region struct {
	Start, End int
	Label      string
}

// Map is a file's regions, in order.
type Map []Region

// unreadable is the label of the region after the point where a parser could
// no longer follow the file.
const unreadable = "(unreadable from here)"

// c2pa names a C2PA manifest: a signed record of where an image came from
// and what was done to it, which AI image makers and some cameras add.
const c2pa = "C2PA content credentials"

// maxRegions caps a map. Every region costs memory for as long as the file
// is open, and a crafted file of nothing but tiny parts — a JPEG of 2-byte
// markers, say — would otherwise have millions. Past the cap, the rest of
// the file is one region.
const maxRegions = 100_000

// tooMany labels that last region.
const tooMany = "the rest: too many parts to name"

// labelMax is the most characters of text taken from the file itself into a
// label: a comment or a text chunk is named, not reproduced.
const labelMax = 40

// For maps data if it is a format the package knows, and returns nil if not.
func For(data []byte) Map {
	for _, parse := range parsers {
		if m, ok := parse(data); ok {
			return m
		}
	}
	return nil
}

var parsers = []func([]byte) (Map, bool){
	pngMap, gifMap, jpegMap, elfMap, machoMap, peMap,
	zipMap, tarMap, mp4Map, riffMap, sqliteMap, plistMap,
}

// Starting is the regions that begin in [lo, hi): the ones a row of the dump
// covering those bytes introduces.
func (m Map) Starting(lo, hi int) []Region {
	i := sort.Search(len(m), func(i int) bool { return m[i].Start >= lo })
	j := i
	for j < len(m) && m[j].Start < hi {
		j++
	}
	return m[i:j]
}

// Covering is the region byte off falls in, if one does.
func (m Map) Covering(off int) (Region, bool) {
	i := sort.Search(len(m), func(i int) bool { return m[i].End > off })
	if i < len(m) && m[i].Start <= off {
		return m[i], true
	}
	return Region{}, false
}

// builder collects regions as a parser walks, and ends the map cleanly when
// the file stops making sense or has more parts than a map holds.
type builder struct {
	m    Map
	size int
	done bool // the map is full: its last region runs to the end of the file
}

// add records [start, end) as label, clipped to the file. Once the map is
// full it ignores the rest, so a parser's loop should stop on b.done.
func (b *builder) add(start, end int, label string) {
	end = min(end, b.size)
	if b.done || start >= end {
		return
	}
	if len(b.m) == maxRegions-1 {
		b.m = append(b.m, Region{start, b.size, tooMany})
		b.done = true
		return
	}
	b.m = append(b.m, Region{start, end, label})
}

// broken ends the map at off: the rest of the file is one region saying it
// could not be followed.
func (b *builder) broken(off int) Map {
	b.add(off, b.size, unreadable)
	return b.m
}

// text is s from the file, made fit for a label: printable ASCII only, the
// rest as dots, and no longer than labelMax.
func text(s []byte) string {
	var b strings.Builder
	for i, c := range s {
		if i == labelMax {
			b.WriteString("…")
			break
		}
		if c < 0x20 || c >= 0x7f {
			c = '.'
		}
		b.WriteByte(c)
	}
	return b.String()
}
