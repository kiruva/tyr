package filekind

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"strings"
	"testing"
)

// cat joins byte pieces, strings and integers written little- or big-endian.
func cat(parts ...any) []byte {
	var b bytes.Buffer
	for _, p := range parts {
		switch v := p.(type) {
		case string:
			b.WriteString(v)
		case []byte:
			b.Write(v)
		case le16:
			_ = binary.Write(&b, binary.LittleEndian, uint16(v))
		case le32:
			_ = binary.Write(&b, binary.LittleEndian, uint32(v))
		case be16:
			_ = binary.Write(&b, binary.BigEndian, uint16(v))
		case be32:
			_ = binary.Write(&b, binary.BigEndian, uint32(v))
		case pad:
			b.Write(make([]byte, int(v)))
		}
	}
	return b.Bytes()
}

type (
	le16 uint16
	le32 uint32
	be16 uint16
	be32 uint32
	pad  int
)

func zipOf(t *testing.T, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for i := 0; i+1 < len(files); i += 2 {
		f, err := w.CreateHeader(&zip.FileHeader{Name: files[i], Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(files[i+1]))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func tarOf(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	_ = w.WriteHeader(&tar.Header{Name: "a.txt", Mode: 0o644, Size: 2})
	_, _ = w.Write([]byte("hi"))
	_ = w.Close()
	return b.Bytes()
}

func gzipOf(t *testing.T, name string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Name = name
	_, _ = w.Write([]byte("hello"))
	_ = w.Close()
	return b.Bytes()
}

func TestDescribe(t *testing.T) {
	flacInfo := make([]byte, 8)
	binary.BigEndian.PutUint64(flacInfo, 44100<<44|(2-1)<<41|(24-1)<<36)

	for _, c := range []struct {
		name string
		head []byte
		want string
	}{
		// images
		{"png", cat("\x89PNG\r\n\x1a\n", be32(13), "IHDR", be32(1920), be32(1080), "\x08\x06", pad(7)), "PNG image, 1920×1080, 8-bit RGBA"},
		{"jpeg", cat("\xff\xd8", "\xff\xe0", be16(16), "JFIF\x00", pad(9), "\xff\xc2", be16(17), "\x08", be16(600), be16(800), pad(12)), "JPEG image, 800×600, progressive"},
		{"jpeg, no frame in reach", cat("\xff\xd8\xff\xe1", be16(60000)), "JPEG image"},
		{"gif", cat("GIF89a", le16(320), le16(200), pad(4)), "GIF image, version 89a, 320×200"},
		{"webp lossless", cat("RIFF", le32(100), "WEBP", "VP8L", le32(50), "\x2f", le32(99|(49<<14)), pad(8)), "WebP image, 100×50, lossless"},
		{"bmp", cat("BM", pad(12), le32(40), le32(64), le32(uint32(0x100000000-32)), le16(1), le16(24), pad(24)), "BMP image, 64×32, 24-bit"},
		{"two letters are not a bmp", cat("BMW is a car\n"), "ASCII text"},
		{"tiff", cat("MM\x00*", pad(8)), "TIFF image, big-endian"},
		{"ico", cat("\x00\x00\x01\x00", le16(3), pad(16)), "Windows icon, 3 images"},
		{"heic", cat(be32(24), "ftypheic", pad(12)), "HEIC image"},
		{"mp4", cat(be32(24), "ftypisom", pad(12)), "MPEG-4 video (isom)"},
		{"quicktime", cat(be32(20), "ftypqt  ", pad(8)), "QuickTime movie"},
		// sound and video
		{"wav", cat("RIFF", le32(100), "WAVE", "fmt ", le32(16), le16(1), le16(2), le32(44100), le32(176400), le16(4), le16(16), pad(8)), "WAV audio, 16-bit, stereo, 44100 Hz"},
		{"aiff", cat("FORM", be32(100), "AIFF", pad(8)), "AIFF audio"},
		{"flac", cat("fLaC", "\x80\x00\x00\x22", pad(10), flacInfo, pad(20)), "FLAC audio, 24-bit, stereo, 44100 Hz"},
		{"ogg", cat("OggS", pad(24), "\x01vorbis", pad(8)), "Ogg Vorbis audio"},
		{"mp3 with a tag", cat("ID3\x04\x00", pad(20)), "MP3 audio, ID3v2.4 tag"},
		{"mp3 frame", cat("\xff\xfb\x90\x00", pad(20)), "MP3 audio"},
		{"webm", cat("\x1a\x45\xdf\xa3", pad(20), "webm", pad(8)), "WebM video"},
		// documents, archives, data
		{"pdf", cat("%PDF-1.7\n%âãÏÓ\n"), "PDF document, version 1.7"},
		{"zip", zipOf(t, "notes.txt", "hi"), "Zip archive"},
		{"docx", zipOf(t, "[Content_Types].xml", "<Types/>", "word/document.xml", "<w/>"), "Word document (docx)"},
		{"xlsx", zipOf(t, "[Content_Types].xml", "<Types/>", "xl/workbook.xml", "<w/>"), "Excel spreadsheet (xlsx)"},
		{"odt", zipOf(t, "mimetype", "application/vnd.oasis.opendocument.text", "content.xml", "<x/>"), "OpenDocument text"},
		{"epub", zipOf(t, "mimetype", "application/epub+zip"), "EPUB e-book"},
		{"jar", zipOf(t, "META-INF/MANIFEST.MF", "Manifest-Version: 1.0\n"), "Java archive (jar)"},
		{"tar", tarOf(t), "tar archive"},
		{"gzip", gzipOf(t, "notes.txt"), `gzip compressed data, was "notes.txt"`},
		{"bzip2", cat("BZh91AY&SY", pad(8)), "bzip2 compressed data"},
		{"xz", cat("\xfd7zXZ\x00", pad(8)), "xz compressed data"},
		{"zstd", cat("\x28\xb5\x2f\xfd", pad(8)), "Zstandard compressed data"},
		{"7z", cat("7z\xbc\xaf\x27\x1c", pad(8)), "7-Zip archive"},
		{"rar5", cat("Rar!\x1a\x07\x01\x00", pad(8)), "RAR archive, version 5"},
		{"sqlite", cat("SQLite format 3\x00", pad(84)), "SQLite 3 database"},
		// executables
		{"elf", cat("\x7fELF\x02\x01\x01", pad(9), le16(2), le16(62), pad(8)), "ELF 64-bit executable, x86-64"},
		{"elf library", cat("\x7fELF\x02\x01\x01", pad(9), le16(3), le16(183), pad(8)), "ELF 64-bit shared object, arm64"},
		{"mach-o", cat("\xcf\xfa\xed\xfe", le32(0x0100000c), le32(0), le32(2), pad(16)), "Mach-O 64-bit executable, arm64"},
		{"mach-o dylib", cat("\xcf\xfa\xed\xfe", le32(0x01000007), le32(3), le32(6), pad(16)), "Mach-O 64-bit dynamic library, x86_64"},
		{"universal", cat(be32(0xcafebabe), be32(2), be32(0x01000007), be32(3), pad(12), be32(0x0100000c), be32(2), pad(12)), "Mach-O universal binary: x86_64, arm64e"},
		{"java class", cat(be32(0xcafebabe), be16(0), be16(65), pad(8)), "Java class, version 65 (Java 21)"},
		{"pe", cat("MZ", pad(0x3a), le32(0x40), "PE\x00\x00", le16(0x8664), pad(16), le16(0x0022), le16(0x20b), pad(16)), "Windows PE32+ executable, x86-64"},
		{"dll", cat("MZ", pad(0x3a), le32(0x40), "PE\x00\x00", le16(0x14c), pad(16), le16(0x2102), le16(0x10b), pad(16)), "Windows PE32 DLL, x86"},
		{"dos", cat("MZ", pad(0x3a), le32(0), pad(16)), "DOS executable"},
		{"wasm", cat("\x00asm\x01\x00\x00\x00"), "WebAssembly module"},
		{"font", cat("OTTO", pad(12)), "OpenType font"},
		// text
		{"ascii", []byte("hello\nworld\n"), "ASCII text"},
		{"utf-8 crlf", []byte("blåbær\r\nsyltetøy\r\n"), "UTF-8 text, CRLF line endings"},
		{"utf-8 with bom", []byte("\xef\xbb\xbfhei\n"), "ASCII text (with BOM)"},
		{"cut mid-character", []byte("blåbær")[:6], "UTF-8 text"},
		{"utf-16", cat("\xff\xfe", "h\x00i\x00"), "UTF-16 text, little-endian"},
		{"env script", []byte("#!/usr/bin/env python3\nprint(1)\n"), "python3 script, ASCII text"},
		{"shell script", []byte("#!/bin/sh -e\necho hi\n"), "sh script, ASCII text"},
		{"html", []byte("<!DOCTYPE html>\n<html></html>\n"), "HTML document, ASCII text"},
		{"svg", []byte("<?xml version=\"1.0\"?>\n<svg xmlns=\"http://www.w3.org/2000/svg\"/>\n"), "SVG image, ASCII text"},
		{"xml", []byte("<?xml version=\"1.0\"?>\n<note/>\n"), "XML document, ASCII text"},
		{"coloured log", []byte("\x1b[32mok\x1b[0m\n"), "ASCII text, with escape sequences"},
		{"long lines", []byte(strings.Repeat("x", 301) + "\n"), "ASCII text, with very long lines"},
		{"long but not very", []byte(strings.Repeat("x", 300) + "\n"), "ASCII text"},
		// text formats that say what they are
		{"certificate", []byte("-----BEGIN CERTIFICATE-----\nMIIB\n"), "PEM certificate, ASCII text"},
		{"bundle with comments first", []byte("##\n## Bundle of CA Root Certificates\n##\n\n-----BEGIN CERTIFICATE-----\nMIIB\n"), "PEM certificate, ASCII text"},
		{"key quoted in prose", []byte("Paste your key:\n-----BEGIN CERTIFICATE-----\n"), "ASCII text"},
		{"openssh key", []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nb3Bl\n"), "OpenSSH private key, ASCII text"},
		{"rsa key", []byte("-----BEGIN RSA PRIVATE KEY-----\nMIIE\n"), "PEM RSA private key, ASCII text"},
		{"public key", []byte("-----BEGIN PUBLIC KEY-----\nMIIB\n"), "PEM public key, ASCII text"},
		{"pgp", []byte("-----BEGIN PGP SIGNATURE-----\n\niQ\n"), "PGP signature, ASCII text"},
		{"ssh public key", []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5 kim@host\n"), "OpenSSH public key (ed25519), ASCII text"},
		{"json, whole", []byte(`{"a": [1, 2]}`), "JSON data, ASCII text"},
		{"json, broken", []byte(`{"a": [1, 2}`), "ASCII text"},
		{"array, whole", []byte("[1, 2]\n"), "JSON data, ASCII text"},
		{"braces are not json", []byte("{ not json }\n"), "ASCII text"},
		{"plist", []byte("<?xml version=\"1.0\"?>\n<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\">\n<plist/>\n"), "property list (XML), ASCII text"},
		{"diff", []byte("diff --git a/x b/x\nindex 1..2\n"), "unified diff, ASCII text"},
		{"plain diff", []byte("--- a.txt\n+++ b.txt\n@@ -1 +1 @@\n"), "unified diff, ASCII text"},
		{"php", []byte("<?php echo 1;\n"), "PHP script, ASCII text"},
		{"rtf", []byte(`{\rtf1\ansi hello}`), "RTF document, ASCII text"},
		{"postscript", []byte("%!PS-Adobe-3.0\n"), "PostScript document, ASCII text"},
		{"vcard", []byte("BEGIN:VCARD\r\nVERSION:3.0\r\n"), "vCard contact, ASCII text, CRLF line endings"},
		{"icalendar", []byte("BEGIN:VCALENDAR\r\n"), "iCalendar data, ASCII text, CRLF line endings"},
		{"man page", []byte(".\\\" comment\n.TH LS 1\n"), "troff (man page), ASCII text"},
		// the Mac's own
		{"binary plist", cat("bplist00", pad(16)), "binary property list"},
		{"ds_store", cat("\x00\x00\x00\x01Bud1", pad(16)), "Finder data (.DS_Store)"},
		{"nul is not text", []byte("abc\x00def"), "data"},
		{"noise", []byte{0x01, 0x02, 0x03, 0x99, 0xfe}, "data"},
	} {
		if got := Describe(c.head, int64(len(c.head))); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if got := Describe(nil, 0); got != "empty" {
		t.Errorf("an empty file is %q", got)
	}
}

// A head cut short anywhere, in any format, gives an answer and does not
// read past its end.
func TestDescribeSurvivesTruncation(t *testing.T) {
	samples := [][]byte{
		cat("\x89PNG\r\n\x1a\n", be32(13), "IHDR", be32(1), be32(1), "\x08\x06"),
		cat("\xff\xd8", "\xff\xe0", be16(16), "JFIF\x00", pad(9), "\xff\xc0", be16(17), "\x08", be16(6), be16(8)),
		cat("RIFF", le32(100), "WEBP", "VP8X", le32(10), pad(14)),
		cat("RIFF", le32(100), "WAVE", "fmt ", le32(16), pad(16)),
		cat(be32(0xcafebabe), be32(3), pad(60)),
		cat("MZ", pad(0x3a), le32(0x40), "PE\x00\x00", le16(0x8664), pad(20)),
		cat("\x7fELF\x01\x02\x01", pad(13)),
		zipOf(t, "mimetype", "application/epub+zip"),
		gzipOf(t, strings.Repeat("n", 40)),
		cat("fLaC", pad(30)),
	}
	for _, s := range samples {
		for n := range len(s) {
			_ = Describe(s[:n], int64(len(s)))
		}
	}
}
