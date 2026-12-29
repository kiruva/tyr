package hexmap

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"io"
	"os"
	"strings"
	"testing"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func write(w io.Writer, b []byte) error {
	_, err := w.Write(b)
	return err
}

// zipFile is an archive as Go writes one: a folder, a stored file and a
// deflated one whose sizes come after its data, then the central directory
// and an end record with a comment.
func zipFile(t testing.TB) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	if _, err := z.Create("docs/"); err != nil {
		t.Fatal(err)
	}
	stored := []byte("stored as it is\n")
	w, err := z.CreateRaw(&zip.FileHeader{
		Name: "docs/readme.txt", Method: zip.Store, CRC32: crc32.ChecksumIEEE(stored),
		CompressedSize64: uint64(len(stored)), UncompressedSize64: uint64(len(stored)),
	})
	if err != nil {
		t.Fatal(err)
	}
	must(t, write(w, stored))
	w, err = z.Create("docs/long.txt")
	must(t, err)
	must(t, write(w, []byte(strings.Repeat("deflate me ", 500))))
	must(t, z.SetComment("made by a test"))
	must(t, z.Close())
	return b.Bytes()
}

func TestZIP(t *testing.T) {
	d := zipFile(t)
	m := For(d)
	tiles(t, m, d)
	want(t, m, "docs/ (folder)", "docs/readme.txt, stored, 16 bytes", "docs/long.txt, deflated ",
		"central directory, 3 entries", "end of central directory, comment “made by a test”")
	if !strings.Contains(labels(m), "of 5,500 bytes") {
		t.Errorf("the deflated entry's sizes, given after its data, are missing:\n%s", labels(m))
	}
}

// The viewer may hold only the start of an archive, without the directory
// at its end: the entries are found from the front.
func TestZIPWithoutItsEnd(t *testing.T) {
	d := zipFile(t)
	cut := d[:bytes.Index(d, []byte("PK\x01\x02"))]
	m := For(cut)
	tiles(t, m, cut)
	want(t, m, "docs/ (folder)", "docs/readme.txt, stored")
	if got := m[len(m)-1].Label; got != unreadable {
		t.Errorf("an entry whose sizes come after its data was guessed at: %q", got)
	}
}

func TestTar(t *testing.T) {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	long := strings.Repeat("deep/", 60) + "file.txt" // past ustar's 255: a pax header
	for _, h := range []*tar.Header{
		{Name: "dir/", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: "dir/a.txt", Typeflag: tar.TypeReg, Mode: 0o644, Size: 700},
		{Name: "dir/link", Typeflag: tar.TypeSymlink, Linkname: "a.txt"},
		{Name: long, Typeflag: tar.TypeReg, Mode: 0o644, Size: 3},
	} {
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		must(t, write(w, make([]byte, h.Size)))
	}
	must(t, w.Close())
	d := b.Bytes()
	m := For(d)
	tiles(t, m, d)
	want(t, m, "dir/ (folder)", "dir/a.txt, 700 bytes", "dir/link → a.txt",
		"pax header for the next entry", "…"+long[len(long)-labelMax+1:]+", 3 bytes", "end of archive")
	if r, _ := m.Covering(512); r.End != 512+512+1024 {
		t.Errorf("a.txt is not its header and two blocks for its 700 bytes: %+v", r)
	}
}

// box is an ISO media box: its size, its type and what it holds.
func box(typ string, content ...[]byte) []byte {
	body := bytes.Join(content, nil)
	b := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(b, typ...), body...)
}

func be32(vs ...uint32) []byte {
	var b []byte
	for _, v := range vs {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	return b
}

func mp4File() []byte {
	mvhd := be32(0, 0, 0, 1000, 65000) // version, times, timescale, duration
	tkhd := make([]byte, 84)
	copy(tkhd[76:], be32(640<<16, 480<<16))
	return bytes.Join([][]byte{
		box("ftyp", []byte("isom"), be32(0x200), []byte("isommp41")),
		box("moov",
			box("mvhd", mvhd, make([]byte, 80)),
			box("trak",
				box("tkhd", tkhd),
				box("mdia", box("hdlr", be32(0, 0), []byte("vide"), make([]byte, 13))))),
		box("mdat", make([]byte, 300)),
	}, nil)
}

func TestMP4(t *testing.T) {
	d := mp4File()
	m := For(d)
	tiles(t, m, d)
	if got, want := labels(m), "ftyp, MP4 (isom) | moov, movie: tracks and tables, 257 bytes | mvhd, movie 1:05 long | "+
		"trak, track 1 | tkhd, track header, 640×480 | mdia, media | hdlr, video track | mdat, media data, 308 bytes"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A box running past what the viewer holds is named, cut at the end.
func TestMP4Cut(t *testing.T) {
	d := mp4File()
	d = d[:len(d)-100]
	m := For(d)
	tiles(t, m, d)
	if got := m[len(m)-1].Label; got != "mdat, media data, 308 bytes" {
		t.Errorf("the cut mdat is %q", got)
	}
}

// chunk is a RIFF chunk, padded to an even length.
func chunk(id string, content ...[]byte) []byte {
	body := bytes.Join(content, nil)
	b := binary.LittleEndian.AppendUint32([]byte(id), uint32(len(body)))
	b = append(b, body...)
	if len(body)%2 == 1 {
		b = append(b, 0)
	}
	return b
}

func riff(form string, chunks ...[]byte) []byte {
	body := append([]byte(form), bytes.Join(chunks, nil)...)
	return append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body))), body...)
}

func TestWAV(t *testing.T) {
	format := []byte{1, 0, 2, 0}                             // PCM, stereo
	format = binary.LittleEndian.AppendUint32(format, 8000)  // Hz
	format = binary.LittleEndian.AppendUint32(format, 32000) // bytes a second
	format = append(format, 4, 0, 16, 0)                     // block, bits
	d := riff("WAVE",
		chunk("fmt ", format),
		chunk("LIST", []byte("INFO"), chunk("INAM", []byte("Odd title\x00"))),
		chunk("data", make([]byte, 64001)))
	m := For(d)
	tiles(t, m, d)
	if got, want := labels(m), "RIFF header, WAV audio | fmt, PCM 8,000 Hz stereo 16-bit | LIST INFO, metadata | "+
		"INAM, title: Odd title | data, audio 0:02, 64,001 bytes"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestWebP(t *testing.T) {
	vp8x := []byte{0x10, 0, 0, 0, 99, 0, 0, 49, 0, 0} // canvas 100×50
	d := riff("WEBP", chunk("VP8X", vp8x), chunk("ALPH", make([]byte, 5)), chunk("C2PA", make([]byte, 40)))
	m := For(d)
	tiles(t, m, d)
	want(t, m, "RIFF header, WebP image", "VP8X, extended, canvas 100×50", "ALPH, transparency", "C2PA, "+c2pa)
}

func testdata(t *testing.T, name string) []byte {
	t.Helper()
	d, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// small.db: 512-byte pages; a table and an index big enough for interior
// pages, a blob on overflow pages, and one deleted, its pages now free.
func TestSQLite(t *testing.T) {
	d := testdata(t, "small.db")
	m := For(d)
	tiles(t, m, d)
	want(t, m, "SQLite header, 15 pages of 512 bytes, UTF-8",
		"page 1, the schema, table leaf, 3 cells",
		"page 2, table people, table interior",
		"page 3, index by_name, index interior",
		"page 4, table files, table leaf, 1 cell",
		"page 5, index by_name, index leaf",
		"page 7, table people, table leaf",
		"page 9, overflow of table files",
		"page 12, free list", "page 13, free")
	if strings.Contains(labels(m), "unused") {
		t.Errorf("a page is not accounted for:\n%s", labels(m))
	}
}

func TestBinaryPlist(t *testing.T) {
	d := testdata(t, "small.plist")
	m := For(d)
	tiles(t, m, d)
	want(t, m, "binary plist header", "#0 dictionary, 8 keys", "#1 string “Blob”",
		"#9 data, 3 bytes", "#10 integer 42", "#11 string “...”", "#13 true", "#14 real 0.5",
		"#15 array, 2 items", "#18 date 2026-12-19 12:00:00 UTC", "offset table, 19 objects", "trailer, top object #0")
}

// Cut short, each maps as far as it can and still covers every byte.
func TestBrokenContainers(t *testing.T) {
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	must(t, tw.WriteHeader(&tar.Header{Name: "a", Typeflag: tar.TypeReg, Size: 2000}))
	must(t, write(tw, make([]byte, 2000)))
	must(t, tw.Close())
	badSum := append([]byte{}, b.Bytes()...)
	badSum[0] = 'b' // the checksum no longer matches
	for name, d := range map[string][]byte{
		"zip":        zipFile(t)[:200],
		"tar":        b.Bytes()[:1000],
		"mp4":        mp4File()[:60],
		"wav":        riff("WAVE", chunk("fmt ", make([]byte, 16)), chunk("data", make([]byte, 100)))[:50],
		"sqlite":     testdata(t, "small.db")[:3000],
		"plist":      testdata(t, "small.plist")[:120],
		"tar summed": badSum,
	} {
		m := For(d)
		if m == nil {
			if name != "tar summed" && name != "plist" {
				t.Errorf("%s: no map", name)
			}
			continue
		}
		tiles(t, m, d)
	}
}
