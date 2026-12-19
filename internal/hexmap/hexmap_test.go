package hexmap

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"strings"
	"testing"
)

func testImage() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for y := range 30 {
		for x := range 40 {
			img.Set(x, y, color.RGBA{uint8(x * 6), uint8(y * 8), 128, 255})
		}
	}
	return img
}

func pngFile(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, testImage()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withChunk puts a chunk into a PNG just after IHDR.
func withChunk(p []byte, typ string, data []byte) []byte {
	var c bytes.Buffer
	_ = binary.Write(&c, binary.BigEndian, uint32(len(data)))
	c.WriteString(typ)
	c.Write(data)
	_ = binary.Write(&c, binary.BigEndian, crc32.ChecksumIEEE(append([]byte(typ), data...)))
	at := 8 + 12 + 13
	return append(append(append([]byte{}, p[:at]...), c.Bytes()...), p[at:]...)
}

func gifFile(t *testing.T, frames int) []byte {
	t.Helper()
	anim := &gif.GIF{LoopCount: 0}
	for range frames {
		img := image.NewPaletted(image.Rect(0, 0, 16, 8), palette.Plan9)
		for i := range img.Pix {
			img.Pix[i] = uint8(i)
		}
		anim.Image = append(anim.Image, img)
		anim.Delay = append(anim.Delay, 5)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, anim); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func jpegFile(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, testImage(), &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// tiles checks the map covers data exactly: in order, no gaps, no overlaps,
// nothing outside the file.
func tiles(t *testing.T, m Map, data []byte) {
	t.Helper()
	if len(data) == 0 {
		return
	}
	at := 0
	for _, r := range m {
		if r.Start != at || r.End <= r.Start || r.End > len(data) {
			t.Fatalf("region %+v after byte %d of %d", r, at, len(data))
		}
		at = r.End
	}
	if at != len(data) {
		t.Fatalf("the map stops at %d of %d bytes", at, len(data))
	}
}

func labels(m Map) string {
	var s []string
	for _, r := range m {
		s = append(s, r.Label)
	}
	return strings.Join(s, " | ")
}

// want checks every label in order appears in the map, as a prefix of one of
// its regions, in that order.
func want(t *testing.T, m Map, prefixes ...string) {
	t.Helper()
	i := 0
	for _, r := range m {
		if i < len(prefixes) && strings.HasPrefix(r.Label, prefixes[i]) {
			i++
		}
	}
	if i < len(prefixes) {
		t.Errorf("no %q in order in\n%s", prefixes[i], labels(m))
	}
}

func TestPNG(t *testing.T) {
	p := withChunk(pngFile(t), "tEXt", []byte("Software\x00tyr"))
	m := For(p)
	tiles(t, m, p)
	want(t, m, "PNG signature", "IHDR 40×30 8-bit RGB", "tEXt Software", "IDAT image data, ", "IEND")
}

func TestPNGTrailingBytes(t *testing.T) {
	p := append(pngFile(t), "extra!"...)
	m := For(p)
	tiles(t, m, p)
	want(t, m, "IEND", "after the image, 6 bytes")
}

func TestGIF(t *testing.T) {
	g := gifFile(t, 2)
	m := For(g)
	tiles(t, m, g)
	want(t, m, "header GIF89a", "screen 16×8", "loop setting NETSCAPE2.0",
		"frame timing, 50 ms", "frame 1, 16×8 at 0,0", "frame 1 colour table", "frame 1 image data",
		"frame timing", "frame 2, 16×8", "frame 2 image data", "trailer")
}

func TestJPEG(t *testing.T) {
	j := jpegFile(t)
	m := For(j)
	tiles(t, m, j)
	want(t, m, "SOI start of image", "DQT quantization tables", "SOF frame 40×30 baseline, 3 components",
		"DHT Huffman tables", "SOS start of scan", "scan 1 data, ", "EOI end of image")
}

// A marker padded with FF bytes keeps them in its own region, so the map has
// no gap where they were.
func TestJPEGFillBytes(t *testing.T) {
	j := jpegFile(t)
	padded := append(append(append([]byte{}, j[:2]...), 0xff, 0xff, 0xff), j[2:]...)
	m := For(padded)
	tiles(t, m, padded)
	want(t, m, "SOI", "DQT")
}

// Text from the file comes into a label only as printable ASCII, and short.
func TestLabelsAreSafeAndShort(t *testing.T) {
	key := "evil\x1b]0;owned\x07" + strings.Repeat("k", 70)
	p := withChunk(pngFile(t), "tEXt", []byte(key+"\x00value"))
	for _, r := range For(p) {
		if strings.ContainsAny(r.Label, "\x1b\x07") {
			t.Errorf("a control character reached a label: %q", r.Label)
		}
		if len([]rune(r.Label)) > labelMax+10 {
			t.Errorf("a label runs to %d characters: %q", len([]rune(r.Label)), r.Label)
		}
	}
}

// A file cut short, or with a length that lies, maps up to where it breaks and
// says so, rather than guessing at the rest.
func TestBrokenFilesSaySo(t *testing.T) {
	p := pngFile(t)
	lying := append([]byte{}, p...)
	binary.BigEndian.PutUint32(lying[8:], 1<<30) // IHDR claims a gigabyte
	for name, d := range map[string][]byte{
		"png cut short": p[:len(p)/2],
		"png length":    lying,
		"gif cut short": gifFile(t, 1)[:40],
		"jpeg cut":      jpegFile(t)[:300],
	} {
		m := For(d)
		tiles(t, m, d)
		if name != "jpeg cut" && m[len(m)-1].Label != unreadable {
			t.Errorf("%s: ends with %q, want %q", name, m[len(m)-1].Label, unreadable)
		}
	}
}

func TestUnknownFormatHasNoMap(t *testing.T) {
	if m := For([]byte("just some text\n")); m != nil {
		t.Errorf("text mapped as %s", labels(m))
	}
}

func TestLookups(t *testing.T) {
	m := Map{{0, 8, "a"}, {8, 33, "b"}, {33, 40, "c"}, {40, 100, "d"}}
	if got := labels(Map(m.Starting(32, 48))); got != "c | d" {
		t.Errorf("starting in row 32–48: %s", got)
	}
	if got := labels(Map(m.Starting(16, 32))); got != "" {
		t.Errorf("starting in row 16–32: %s", got)
	}
	if r, ok := m.Covering(20); !ok || r.Label != "b" {
		t.Errorf("covering 20: %+v %v", r, ok)
	}
	if _, ok := m.Covering(100); ok {
		t.Error("covering past the end found a region")
	}
}

func TestByteCount(t *testing.T) {
	for n, want := range map[int]string{1: "1 byte", 0: "0 bytes", 999: "999 bytes", 8192: "8,192 bytes", 1234567: "1,234,567 bytes"} {
		if got := byteCount(n); got != want {
			t.Errorf("byteCount(%d) = %q, want %q", n, got, want)
		}
	}
}

// Whatever the bytes, mapping does not panic, and a map it makes tiles the
// file.
func FuzzFor(f *testing.F) {
	t := &testing.T{}
	for _, seed := range [][]byte{pngFile(t), gifFile(t, 2), jpegFile(t), []byte(pngSignature), []byte("GIF89a"), {0xff, 0xd8, 0xff},
		elfFile(), machoFile(), fatFile(), peFile(), zipFile(t), mp4File(),
		riff("WAVE", chunk("fmt ", make([]byte, 16)), chunk("data", make([]byte, 9))),
		mustRead("testdata/small.db"), mustRead("testdata/small.plist")} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, d []byte) {
		if m := For(d); m != nil {
			tiles(t, m, d)
		}
	})
}

func mustRead(name string) []byte {
	d, _ := os.ReadFile(name)
	return d
}
