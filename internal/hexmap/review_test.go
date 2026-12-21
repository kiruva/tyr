package hexmap

import (
	"archive/tar"
	"bytes"
	"encoding/binary"
	"math"
	"strings"
	"testing"
	"time"
)

// Files made to break the parsers, from review: each must map quickly, in
// bounded memory, and cover every byte.

// quickly fails the test if mapping d takes more than a second, and returns
// the map.
func quickly(t *testing.T, d []byte) Map {
	t.Helper()
	done := make(chan Map, 1)
	go func() { done <- For(d) }()
	select {
	case m := <-done:
		tiles(t, m, d)
		return m
	case <-time.After(time.Second):
		t.Fatal("still mapping after a second")
		return nil
	}
}

// A JPEG of nothing but 2-byte markers would be millions of regions.
func TestTooManyPartsEndInOne(t *testing.T) {
	d := append([]byte{0xff, 0xd8}, bytes.Repeat([]byte{0xff, 0xd0}, 2_000_000)...)
	m := quickly(t, d)
	if len(m) > maxRegions {
		t.Errorf("%d regions, over the cap of %d", len(m), maxRegions)
	}
	if last := m[len(m)-1]; last.Label != tooMany || last.End != len(d) {
		t.Errorf("the map ends with %+v", last)
	}
}

// A ZIP64 locator pointing 56 bytes short of 2^64: at+56 wraps round to 0,
// which a check written as at+56 <= loc lets through.
func TestZIP64OffsetNearTheTop(t *testing.T) {
	le := binary.LittleEndian
	d := []byte("PK\x03\x04")
	d = append(d, make([]byte, 26)...)
	loc := le.AppendUint32([]byte("PK\x06\x07"), 0)
	loc = le.AppendUint64(loc, math.MaxUint64-55)
	loc = le.AppendUint32(loc, 1)
	d = append(d, loc...)
	eocd := append([]byte("PK\x05\x06"), make([]byte, 18)...)
	le.PutUint32(eocd[16:], 0xffffffff)
	d = append(d, eocd...)
	quickly(t, d)
}

// An SQLite page that lists itself as its own child.
func TestSQLitePageThatPointsAtItself(t *testing.T) {
	d := make([]byte, 512)
	copy(d, sqliteMagic)
	binary.BigEndian.PutUint16(d[16:], 512)
	d[100] = 5                               // table interior
	binary.BigEndian.PutUint16(d[103:], 100) // cells
	binary.BigEndian.PutUint32(d[108:], 1)   // right child: page 1
	for i := range 100 {
		binary.BigEndian.PutUint16(d[112+2*i:], 400) // every cell is at 400
	}
	binary.BigEndian.PutUint32(d[400:], 1) // whose child is page 1
	quickly(t, d)
}

// A universal binary listing one big slice twenty times, its segments
// listing thousands of sections each.
func TestUniversalBinaryCannotMultiply(t *testing.T) {
	const cmds, sects = 300, 400
	cmdSize := 72 + 80*sects
	thin := make([]byte, 32+cmds*cmdSize)
	le.PutUint32(thin, 0xfeedfacf)
	le.PutUint32(thin[4:], 0x01000007)
	le.PutUint32(thin[16:], cmds)
	le.PutUint32(thin[20:], uint32(cmds*cmdSize))
	for c := range cmds {
		at := 32 + c*cmdSize
		le.PutUint32(thin[at:], 0x19)
		le.PutUint32(thin[at+4:], uint32(cmdSize))
		le.PutUint32(thin[at+64:], sects)
		for s := range sects {
			sec := thin[at+72+80*s:]
			le.PutUint64(sec[40:], 1)                    // size
			le.PutUint32(sec[48:], uint32(32+c*sects+s)) // offset
		}
	}
	const slices = 20
	d := make([]byte, 4096)
	binary.BigEndian.PutUint32(d, 0xcafebabe)
	binary.BigEndian.PutUint32(d[4:], slices)
	for i := range slices {
		e := d[8+20*i:]
		binary.BigEndian.PutUint32(e[8:], 4096)
		binary.BigEndian.PutUint32(e[12:], uint32(len(thin)))
	}
	d = append(d, thin...)
	m := quickly(t, d)
	if len(m) > 3*machoBudget {
		t.Errorf("%d regions from one slice listed %d times", len(m), slices)
	}
}

// Past what one map holds, a tar's tail is still accounted for.
func TestLongTar(t *testing.T) {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for range 20_000 {
		must(t, w.WriteHeader(&tar.Header{Name: "f", Typeflag: tar.TypeReg}))
	}
	must(t, w.Close())
	d := b.Bytes()
	m := quickly(t, d)
	if got := m[len(m)-1].Label; !strings.HasPrefix(got, "end of archive") {
		t.Errorf("the archive ends with %q", got)
	}
}

// A plist date 317 years after 2001, past what a time.Duration holds.
func TestPlistDateFarOut(t *testing.T) {
	const s = 1e10
	d := append([]byte("bplist00\x33"), binary.BigEndian.AppendUint64(nil, math.Float64bits(s))...)
	d = append(d, 8) // the offset table: object 0 at 8
	trailer := make([]byte, 32)
	trailer[6], trailer[7] = 1, 1
	binary.BigEndian.PutUint64(trailer[8:], 1)
	binary.BigEndian.PutUint64(trailer[24:], 17)
	d = append(d, trailer...)
	m := quickly(t, d)
	want := "#0 date " + time.Unix(978307200+s, 0).UTC().Format("2006-01-02 15:04:05") + " UTC"
	if m[1].Label != want {
		t.Errorf("got %q, want %q", m[1].Label, want)
	}
}
