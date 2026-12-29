package hexmap

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

const sqliteMagic = "SQLite format 3\x00"

// sqliteMap names an SQLite database's header and each of its pages: which
// table or index it belongs to, by name, and what kind of b-tree page it is;
// free pages; and overflow pages. The names come from the schema table on
// page 1, and each table's pages are found by walking its tree from the root
// page the schema gives, over whatever of the file the viewer holds.
func sqliteMap(d []byte) (Map, bool) {
	if !bytes.HasPrefix(d, []byte(sqliteMagic)) {
		return nil, false
	}
	b := builder{size: len(d)}
	if len(d) < 100 {
		return b.broken(0), true
	}
	be := binary.BigEndian
	pageSize := int(be.Uint16(d[16:]))
	if pageSize == 1 {
		pageSize = 65536
	}
	if pageSize < 512 || pageSize&(pageSize-1) != 0 {
		b.add(0, 100, "SQLite header")
		return b.broken(100), true
	}
	usable := pageSize - int(d[20])
	pages := int(be.Uint32(d[28:]))
	if be.Uint32(d[24:]) != be.Uint32(d[92:]) || pages == 0 { // the count is stale
		pages = (len(d) + pageSize - 1) / pageSize
	}
	enc := map[uint32]string{1: "UTF-8", 2: "UTF-16le", 3: "UTF-16be"}[be.Uint32(d[56:])]
	b.add(0, 100, fmt.Sprintf("SQLite header, %s pages of %s, %s", grouped(pages), byteCount(pageSize), enc))

	s := sqliteDB{d: d, pageSize: pageSize, usable: usable, owner: map[int]string{}}
	s.freePages(int(be.Uint32(d[32:])))
	for _, obj := range s.schema() {
		s.claim(obj.root, obj.name, 0)
	}
	s.claim(1, "the schema", 0)

	held := min(pages, (len(d)+pageSize-1)/pageSize)
	for p := 1; p <= held && p <= maxParts; p++ {
		lo := (p - 1) * pageSize
		if p == 1 {
			lo = 100
		}
		b.add(lo, p*pageSize, s.pageLabel(p))
	}
	if end := min(held, maxParts) * pageSize; end < len(d) {
		if held > maxParts {
			b.add(end, len(d), fmt.Sprintf("pages %s to %s", grouped(maxParts+1), grouped(held)))
		} else {
			b.add(end, len(d), "after the last page, "+byteCount(len(d)-end))
		}
	}
	return b.m, true
}

type sqliteDB struct {
	d                []byte
	pageSize, usable int
	owner            map[int]string // page number to what it holds
}

type sqliteObject struct {
	name string
	root int
}

// page is page n's bytes, or nil if the viewer does not hold all of it.
func (s *sqliteDB) page(n int) []byte {
	if n < 1 || n > len(s.d)/s.pageSize {
		return nil
	}
	lo := (n - 1) * s.pageSize
	if lo+s.pageSize > len(s.d) {
		return nil
	}
	return s.d[lo : lo+s.pageSize]
}

// btree is page n's b-tree header and where it starts (100 bytes in, on
// page 1), or false if it is not a b-tree page.
func (s *sqliteDB) btree(n int) (pg []byte, hdr int, ok bool) {
	pg = s.page(n)
	if pg == nil {
		return nil, 0, false
	}
	if n == 1 {
		hdr = 100
	}
	switch pg[hdr] {
	case 2, 5, 10, 13:
		return pg, hdr, true
	}
	return nil, 0, false
}

// cells is the offsets of the cells on a b-tree page.
func (s *sqliteDB) cells(pg []byte, hdr int) []int {
	n := int(binary.BigEndian.Uint16(pg[hdr+3:]))
	ptrs := hdr + 8
	if pg[hdr] == 2 || pg[hdr] == 5 {
		ptrs = hdr + 12
	}
	var out []int
	for i := 0; i < n && ptrs+2*i+2 <= len(pg); i++ {
		if c := int(binary.BigEndian.Uint16(pg[ptrs+2*i:])); c < len(pg) {
			out = append(out, c)
		}
	}
	return out
}

// claim marks page n and every page below it in its tree as name's.
func (s *sqliteDB) claim(n int, name string, depth int) {
	if _, seen := s.owner[n]; seen || depth > 20 || len(s.owner) > 1<<20 {
		return
	}
	pg, hdr, ok := s.btree(n)
	if !ok {
		return
	}
	s.owner[n] = name
	be := binary.BigEndian
	kind := pg[hdr]
	for _, c := range s.cells(pg, hdr) {
		if kind == 2 || kind == 5 { // interior: a child page first
			if c+4 > len(pg) {
				continue
			}
			s.claim(int(be.Uint32(pg[c:])), name, depth+1)
		}
		if kind != 5 { // table interior cells hold no payload
			s.overflow(pg, c, kind, name)
		}
	}
	if kind == 2 || kind == 5 {
		s.claim(int(be.Uint32(pg[hdr+8:])), name, depth+1)
	}
}

// overflow marks the chain of overflow pages the cell at c continues on, if
// its payload is too big for the page.
func (s *sqliteDB) overflow(pg []byte, c int, kind byte, name string) {
	if kind == 2 {
		c += 4 // the child page number
	}
	payload, n := varint(pg[min(c, len(pg)):])
	if n == 0 {
		return
	}
	at := c + n
	if kind == 13 { // a table leaf: the rowid too
		_, m := varint(pg[at:])
		if m == 0 {
			return
		}
		at += m
	}
	p := int(min(payload, 1<<30))
	local := s.localPayload(p, kind == 13)
	if local >= p || at+local+4 > len(pg) {
		return
	}
	next := int(binary.BigEndian.Uint32(pg[at+local:]))
	for i := 0; next != 0 && i < 1<<16; i++ {
		if _, seen := s.owner[next]; seen {
			return
		}
		s.owner[next] = "overflow of " + name
		o := s.page(next)
		if o == nil {
			return
		}
		next = int(binary.BigEndian.Uint32(o))
	}
}

// freePages marks the pages on the freelist, which starts at trunk.
func (s *sqliteDB) freePages(trunk int) {
	be := binary.BigEndian
	for i := 0; trunk != 0 && i < 1<<16; i++ {
		pg := s.page(trunk)
		if pg == nil || s.owner[trunk] != "" {
			return
		}
		s.owner[trunk] = "free list"
		n := int(be.Uint32(pg[4:]))
		for j := 0; j < n && 8+4*j+4 <= len(pg); j++ {
			if leaf := int(be.Uint32(pg[8+4*j:])); s.owner[leaf] == "" {
				s.owner[leaf] = "free"
			}
		}
		trunk = int(be.Uint32(pg))
	}
}

// schema is the tables and indexes page 1's schema table lists, with their
// root pages: each row is (type, name, tbl_name, rootpage, sql).
func (s *sqliteDB) schema() []sqliteObject {
	var out []sqliteObject
	var leaves []int
	seen := map[int]bool{} // a page may point back at itself, or at a page above it
	var walk func(n, depth int)
	walk = func(n, depth int) {
		if seen[n] {
			return
		}
		seen[n] = true
		pg, hdr, ok := s.btree(n)
		if !ok || depth > 10 || len(leaves) > 1000 {
			return
		}
		if pg[hdr] == 13 {
			leaves = append(leaves, n)
			return
		}
		if pg[hdr] != 5 {
			return
		}
		for _, c := range s.cells(pg, hdr) {
			if c+4 <= len(pg) {
				walk(int(binary.BigEndian.Uint32(pg[c:])), depth+1)
			}
		}
		walk(int(binary.BigEndian.Uint32(pg[hdr+8:])), depth+1)
	}
	walk(1, 0)
	for _, n := range leaves {
		pg, hdr, _ := s.btree(n)
		for _, c := range s.cells(pg, hdr) {
			if row := s.record(pg, c); len(row) >= 4 {
				if root, ok := row[3].(int64); ok && root > 0 {
					kind, _ := row[0].(string)
					name, _ := row[1].(string)
					out = append(out, sqliteObject{kind + " " + name, int(root)})
				}
			}
		}
	}
	return out
}

// record reads the first columns of the table-leaf cell at c: as much of its
// record as sits on the page.
func (s *sqliteDB) record(pg []byte, c int) []any {
	payload, n := varint(pg[c:])
	if n == 0 {
		return nil
	}
	_, m := varint(pg[c+n:]) // the rowid
	if m == 0 {
		return nil
	}
	at := c + n + m
	local := s.localPayload(int(min(payload, 1<<30)), true)
	rec := pg[at:min(at+local, len(pg))]

	hdrLen, k := varint(rec)
	if k == 0 || hdrLen > uint64(len(rec)) {
		return nil
	}
	var row []any
	body := int(hdrLen)
	for pos := k; pos < int(hdrLen) && len(row) < 5; {
		typ, k := varint(rec[pos:])
		if k == 0 {
			return row
		}
		pos += k
		size := serialSize(typ)
		if body+size > len(rec) {
			return row
		}
		v := rec[body : body+size]
		switch {
		case typ >= 1 && typ <= 6:
			var x int64
			for _, c := range v {
				x = x<<8 | int64(c)
			}
			if v[0]&0x80 != 0 {
				x -= 1 << (8 * len(v))
			}
			row = append(row, x)
		case typ == 8:
			row = append(row, int64(0))
		case typ == 9:
			row = append(row, int64(1))
		case typ >= 13 && typ%2 == 1:
			row = append(row, text(v))
		default:
			row = append(row, nil)
		}
		body += size
	}
	return row
}

// localPayload is how many bytes of a payload of p bytes are on the page;
// the rest goes to overflow pages. Index pages keep less of it than table
// leaves.
func (s *sqliteDB) localPayload(p int, tableLeaf bool) int {
	x := s.usable - 35
	if !tableLeaf {
		x = (s.usable-12)*64/255 - 23
	}
	if p <= x {
		return p
	}
	m := (s.usable-12)*32/255 - 23
	k := m + (p-m)%(s.usable-4)
	if k <= x {
		return k
	}
	return m
}

func serialSize(t uint64) int {
	switch {
	case t >= 1 && t <= 4:
		return int(t)
	case t == 5:
		return 6
	case t == 6 || t == 7:
		return 8
	case t >= 12:
		return int(min((t-12)/2, 1<<30))
	}
	return 0
}

// varint reads SQLite's big-endian varint: up to nine bytes, seven bits each
// but all eight in the ninth. n is 0 if b ends first.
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

func (s *sqliteDB) pageLabel(n int) string {
	label := "page " + grouped(n)
	owner := s.owner[n]
	switch {
	case owner == "free", owner == "free list", strings.HasPrefix(owner, "overflow of "):
		return label + ", " + owner
	}
	pg, hdr, ok := s.btree(n)
	if !ok {
		if s.page(n) == nil {
			return label + ", cut off"
		}
		return label + ", overflow or unused"
	}
	kind := map[byte]string{2: "index interior", 5: "table interior", 10: "index leaf", 13: "table leaf"}[pg[hdr]]
	cells := counted(int(binary.BigEndian.Uint16(pg[hdr+3:])), "cell", "cells")
	if owner == "" {
		return label + ", " + kind + ", " + cells
	}
	return label + ", " + owner + ", " + kind + ", " + cells
}
