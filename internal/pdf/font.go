package pdf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"golang.org/x/image/font/sfnt"
)

// Font is an embedded TrueType font. Glyphs are addressed by glyph ID
// (Identity-H encoding); only glyphs actually drawn are embedded.
type Font struct {
	id     int
	ref    Ref
	name   string
	tables map[string][]byte
	sfnt   *sfnt.Font
	buf    sfnt.Buffer

	unitsPerEm  int
	numGlyphs   int
	numHMetrics int
	ascent      int
	descent     int
	capHeight   int
	bbox        [4]int
	italicAngle float64
	fixedPitch  bool

	mu       sync.Mutex
	runeGID  map[rune]uint16
	used     map[uint16]rune
	advances []uint16
}

// AddFont registers a TrueType font (glyf outlines; OpenType CFF fonts are
// not supported).
func (w *Writer) AddFont(data []byte) (*Font, error) {
	f, err := parseFont(data)
	if err != nil {
		return nil, err
	}
	f.id = len(w.fonts) + 1
	f.ref = w.alloc()
	w.fonts = append(w.fonts, f)
	return f, nil
}

func parseFont(data []byte) (*Font, error) {
	if len(data) < 12 {
		return nil, errors.New("font: file too short")
	}
	switch binary.BigEndian.Uint32(data) {
	case 0x00010000, 0x74727565: // TrueType
	case 0x4F54544F:
		return nil, errors.New("font: CFF-based OpenType fonts are not supported, use a TrueType font")
	default:
		return nil, errors.New("font: not a TrueType font")
	}
	n := int(binary.BigEndian.Uint16(data[4:]))
	tables := map[string][]byte{}
	for i := 0; i < n; i++ {
		rec := 12 + 16*i
		if rec+16 > len(data) {
			return nil, errors.New("font: truncated table directory")
		}
		tag := string(data[rec : rec+4])
		off := int(binary.BigEndian.Uint32(data[rec+8:]))
		length := int(binary.BigEndian.Uint32(data[rec+12:]))
		if off < 0 || length < 0 || off+length > len(data) {
			return nil, fmt.Errorf("font: table %q out of bounds", tag)
		}
		tables[tag] = data[off : off+length]
	}
	for _, tag := range []string{"head", "hhea", "maxp", "hmtx", "loca", "glyf", "cmap"} {
		if tables[tag] == nil {
			return nil, fmt.Errorf("font: missing %q table", tag)
		}
	}
	parsed, err := sfnt.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("font: %w", err)
	}
	head, hhea, maxp := tables["head"], tables["hhea"], tables["maxp"]
	if len(head) < 54 || len(hhea) < 36 || len(maxp) < 6 {
		return nil, errors.New("font: malformed header tables")
	}
	f := &Font{
		tables:      tables,
		sfnt:        parsed,
		unitsPerEm:  int(binary.BigEndian.Uint16(head[18:])),
		numGlyphs:   int(binary.BigEndian.Uint16(maxp[4:])),
		numHMetrics: int(binary.BigEndian.Uint16(hhea[34:])),
		ascent:      int(int16(binary.BigEndian.Uint16(hhea[4:]))),
		descent:     int(int16(binary.BigEndian.Uint16(hhea[6:]))),
		runeGID:     map[rune]uint16{},
		used:        map[uint16]rune{0: 0},
	}
	if f.unitsPerEm == 0 {
		f.unitsPerEm = 1000
	}
	for i := range f.bbox {
		f.bbox[i] = int(int16(binary.BigEndian.Uint16(head[36+2*i:])))
	}
	f.capHeight = f.ascent * 7 / 10
	if os2 := tables["OS/2"]; len(os2) >= 90 && binary.BigEndian.Uint16(os2) >= 2 {
		f.capHeight = int(int16(binary.BigEndian.Uint16(os2[88:])))
	}
	if post := tables["post"]; len(post) >= 16 {
		f.italicAngle = float64(int32(binary.BigEndian.Uint32(post[4:]))) / 65536
		f.fixedPitch = binary.BigEndian.Uint32(post[12:]) != 0
	}
	hmtx := tables["hmtx"]
	f.advances = make([]uint16, f.numGlyphs)
	var last uint16
	for g := 0; g < f.numGlyphs; g++ {
		if g < f.numHMetrics && 4*g+2 <= len(hmtx) {
			last = binary.BigEndian.Uint16(hmtx[4*g:])
		}
		f.advances[g] = last
	}
	name, err := parsed.Name(&f.buf, sfnt.NameIDPostScript)
	if err != nil || name == "" {
		name = fmt.Sprintf("Font%d", len(data))
	}
	f.name = strings.Map(func(r rune) rune {
		if r <= 32 || r > 126 || strings.ContainsRune("[](){}<>/%#", r) {
			return -1
		}
		return r
	}, name)
	return f, nil
}

// Glyph returns the glyph ID of r, and false when the font lacks it.
func (f *Font) Glyph(r rune) (uint16, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if g, ok := f.runeGID[r]; ok {
		return g, g != 0
	}
	idx, err := f.sfnt.GlyphIndex(&f.buf, r)
	g := uint16(0)
	if err == nil && int(idx) < f.numGlyphs {
		g = uint16(idx)
	}
	f.runeGID[r] = g
	return g, g != 0
}

// Use marks a glyph as drawn (for subsetting and text extraction).
func (f *Font) Use(g uint16, r rune) {
	f.mu.Lock()
	if _, ok := f.used[g]; !ok {
		f.used[g] = r
	}
	f.mu.Unlock()
}

// Advance returns the advance width of a glyph at the given font size.
func (f *Font) Advance(g uint16, size float64) float64 {
	if int(g) >= len(f.advances) {
		return 0
	}
	return float64(f.advances[g]) * size / float64(f.unitsPerEm)
}

// Ascent returns the ascender at the given size (positive).
func (f *Font) Ascent(size float64) float64 { return float64(f.ascent) * size / float64(f.unitsPerEm) }

// Descent returns the descender at the given size (negative).
func (f *Font) Descent(size float64) float64 {
	return float64(f.descent) * size / float64(f.unitsPerEm)
}

func (f *Font) scale(v int) int { return v * 1000 / f.unitsPerEm }

func (f *Font) write(w *Writer) error {
	subset, err := f.subset()
	if err != nil {
		return err
	}
	glyphs := make([]int, 0, len(f.used))
	for g := range f.used {
		glyphs = append(glyphs, int(g))
	}
	sort.Ints(glyphs)

	tag := subsetTag(glyphs, f.name)
	baseFont := tag + "+" + f.name

	fileRef := w.alloc()
	w.writeStream(fileRef, fmt.Sprintf("/Length1 %d", len(subset)), subset, true)

	flags := 32 // non-symbolic
	if f.fixedPitch {
		flags |= 1
	}
	if f.italicAngle != 0 {
		flags |= 64
	}
	descRef := w.alloc()
	w.writeObj(descRef, fmt.Sprintf("<</Type/FontDescriptor/FontName/%s/Flags %d/FontBBox[%d %d %d %d]/ItalicAngle %s/Ascent %d/Descent %d/CapHeight %d/StemV 80/FontFile2 %s>>",
		baseFont, flags, f.scale(f.bbox[0]), f.scale(f.bbox[1]), f.scale(f.bbox[2]), f.scale(f.bbox[3]),
		num(f.italicAngle), f.scale(f.ascent), f.scale(f.descent), f.scale(f.capHeight), fileRef))

	var widths strings.Builder
	widths.WriteString("[")
	for i := 0; i < len(glyphs); {
		j := i
		for j+1 < len(glyphs) && glyphs[j+1] == glyphs[j]+1 {
			j++
		}
		fmt.Fprintf(&widths, "%d[", glyphs[i])
		for k := i; k <= j; k++ {
			if k > i {
				widths.WriteByte(' ')
			}
			fmt.Fprintf(&widths, "%d", f.scale(int(f.advances[glyphs[k]])))
		}
		widths.WriteString("]")
		i = j + 1
	}
	widths.WriteString("]")

	cidRef := w.alloc()
	w.writeObj(cidRef, fmt.Sprintf("<</Type/Font/Subtype/CIDFontType2/BaseFont/%s/CIDSystemInfo<</Registry(Adobe)/Ordering(Identity)/Supplement 0>>/FontDescriptor %s/DW %d/W%s/CIDToGIDMap/Identity>>",
		baseFont, descRef, f.scale(int(f.advances[0])), widths.String()))

	toUnicodeRef := w.alloc()
	w.writeStream(toUnicodeRef, "", f.toUnicode(glyphs), true)

	w.writeObj(f.ref, fmt.Sprintf("<</Type/Font/Subtype/Type0/BaseFont/%s/Encoding/Identity-H/DescendantFonts[%s]/ToUnicode %s>>",
		baseFont, cidRef, toUnicodeRef))
	return w.err
}

func subsetTag(glyphs []int, name string) string {
	h := uint32(2166136261)
	for _, g := range glyphs {
		h = (h ^ uint32(g)) * 16777619
	}
	for i := 0; i < len(name); i++ {
		h = (h ^ uint32(name[i])) * 16777619
	}
	tag := make([]byte, 6)
	for i := range tag {
		tag[i] = byte('A' + h%26)
		h /= 26
	}
	return string(tag)
}

func (f *Font) toUnicode(glyphs []int) []byte {
	var b strings.Builder
	b.WriteString("/CIDInit/ProcSet findresource begin 12 dict begin begincmap\n")
	b.WriteString("/CIDSystemInfo<</Registry(Adobe)/Ordering(UCS)/Supplement 0>>def\n")
	b.WriteString("/CMapName/Adobe-Identity-UCS def/CMapType 2 def\n")
	b.WriteString("1 begincodespacerange <0000><FFFF> endcodespacerange\n")
	var entries []string
	for _, g := range glyphs {
		r := f.used[uint16(g)]
		if r == 0 {
			continue
		}
		var u string
		if r > 0xFFFF {
			v := r - 0x10000
			u = fmt.Sprintf("%04X%04X", 0xD800+(v>>10), 0xDC00+(v&0x3FF))
		} else {
			u = fmt.Sprintf("%04X", r)
		}
		entries = append(entries, fmt.Sprintf("<%04X><%s>", g, u))
	}
	for i := 0; i < len(entries); i += 100 {
		chunk := entries[i:min(i+100, len(entries))]
		fmt.Fprintf(&b, "%d beginbfchar\n%s\nendbfchar\n", len(chunk), strings.Join(chunk, "\n"))
	}
	b.WriteString("endcmap CMapName currentdict/CMap defineresource pop end end\n")
	return []byte(b.String())
}

// subset builds a TrueType file keeping glyph IDs but only the outlines of
// used glyphs (and their composite components).
func (f *Font) subset() ([]byte, error) {
	head, loca, glyf := f.tables["head"], f.tables["loca"], f.tables["glyf"]
	long := binary.BigEndian.Uint16(head[50:]) != 0
	glyphRange := func(g int) (int, int, bool) {
		if long {
			if 4*g+8 > len(loca) {
				return 0, 0, false
			}
			return int(binary.BigEndian.Uint32(loca[4*g:])), int(binary.BigEndian.Uint32(loca[4*g+4:])), true
		}
		if 2*g+4 > len(loca) {
			return 0, 0, false
		}
		return 2 * int(binary.BigEndian.Uint16(loca[2*g:])), 2 * int(binary.BigEndian.Uint16(loca[2*g+2:])), true
	}

	keep := map[int]bool{}
	var visit func(g int)
	visit = func(g int) {
		if keep[g] || g < 0 || g >= f.numGlyphs {
			return
		}
		keep[g] = true
		start, end, ok := glyphRange(g)
		if !ok || end <= start || end > len(glyf) || end-start < 10 {
			return
		}
		data := glyf[start:end]
		if int16(binary.BigEndian.Uint16(data)) >= 0 {
			return
		}
		// Composite glyph: visit components.
		pos := 10
		for pos+4 <= len(data) {
			flags := binary.BigEndian.Uint16(data[pos:])
			visit(int(binary.BigEndian.Uint16(data[pos+2:])))
			pos += 4
			if flags&0x0001 != 0 {
				pos += 4
			} else {
				pos += 2
			}
			switch {
			case flags&0x0008 != 0:
				pos += 2
			case flags&0x0040 != 0:
				pos += 4
			case flags&0x0080 != 0:
				pos += 8
			}
			if flags&0x0020 == 0 {
				break
			}
		}
	}
	f.mu.Lock()
	for g := range f.used {
		visit(int(g))
	}
	f.mu.Unlock()

	newLoca := make([]byte, 4*(f.numGlyphs+1))
	var newGlyf []byte
	for g := 0; g < f.numGlyphs; g++ {
		binary.BigEndian.PutUint32(newLoca[4*g:], uint32(len(newGlyf)))
		if !keep[g] {
			continue
		}
		start, end, ok := glyphRange(g)
		if !ok || end <= start || end > len(glyf) {
			continue
		}
		newGlyf = append(newGlyf, glyf[start:end]...)
		for len(newGlyf)%4 != 0 {
			newGlyf = append(newGlyf, 0)
		}
	}
	binary.BigEndian.PutUint32(newLoca[4*f.numGlyphs:], uint32(len(newGlyf)))

	newHead := append([]byte(nil), head...)
	binary.BigEndian.PutUint32(newHead[8:], 0) // checkSumAdjustment
	binary.BigEndian.PutUint16(newHead[50:], 1)

	f.mu.Lock()
	cmap := buildCmap(f.used)
	f.mu.Unlock()
	out := map[string][]byte{
		"cmap": cmap,
		"head": newHead,
		"hhea": f.tables["hhea"],
		"maxp": f.tables["maxp"],
		"hmtx": f.tables["hmtx"],
		"loca": newLoca,
		"glyf": newGlyf,
	}
	for _, tag := range []string{"cvt ", "fpgm", "prep", "OS/2"} {
		if t := f.tables[tag]; t != nil {
			out[tag] = t
		}
	}
	if post := f.tables["post"]; len(post) >= 32 {
		p := append([]byte(nil), post[:32]...)
		binary.BigEndian.PutUint32(p, 0x00030000)
		out["post"] = p
	}
	return assembleFont(out), nil
}

// buildCmap builds a cmap table mapping the used characters: a format 4
// subtable (BMP) and a format 12 subtable (all planes). PDF viewers address
// glyphs by ID, but strict font parsers require a cmap.
func buildCmap(used map[uint16]rune) []byte {
	type pair struct {
		r rune
		g uint16
	}
	var pairs []pair
	for g, r := range used {
		if r > 0 {
			pairs = append(pairs, pair{r, g})
		}
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].r < pairs[j].r })
	// Merge runs of consecutive characters with consecutive glyphs.
	type group struct {
		start, end rune
		glyph      uint16
	}
	var groups []group
	for _, p := range pairs {
		if n := len(groups); n > 0 {
			last := &groups[n-1]
			if p.r == last.start {
				continue // duplicate character
			}
			if p.r == last.end+1 && rune(p.g) == rune(last.glyph)+(p.r-last.start) {
				last.end = p.r
				continue
			}
		}
		groups = append(groups, group{p.r, p.r, p.g})
	}

	be16 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint16(b, uint16(v)) }
	be32 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint32(b, uint32(v)) }

	// Format 4.
	var bmp []group
	for _, g := range groups {
		if g.end <= 0xFFFE {
			bmp = append(bmp, g)
		}
	}
	if len(bmp) > 8000 {
		bmp = bmp[:8000]
	}
	bmp = append(bmp, group{0xFFFF, 0xFFFF, 0})
	segs := len(bmp)
	entrySelector := 0
	for 1<<(entrySelector+1) <= segs {
		entrySelector++
	}
	searchRange := 2 << entrySelector
	f4 := be16(nil, 4)
	f4 = be16(f4, 16+8*segs)
	f4 = be16(f4, 0)
	f4 = be16(f4, 2*segs)
	f4 = be16(f4, searchRange)
	f4 = be16(f4, entrySelector)
	f4 = be16(f4, 2*segs-searchRange)
	for _, g := range bmp {
		f4 = be16(f4, int(g.end))
	}
	f4 = be16(f4, 0)
	for _, g := range bmp {
		f4 = be16(f4, int(g.start))
	}
	for _, g := range bmp {
		delta := 1
		if g.start != 0xFFFF {
			delta = int(g.glyph) - int(g.start)
		}
		f4 = be16(f4, delta&0xFFFF)
	}
	for range bmp {
		f4 = be16(f4, 0)
	}

	// Format 12.
	f12 := be16(nil, 12)
	f12 = be16(f12, 0)
	f12 = be32(f12, 16+12*len(groups))
	f12 = be32(f12, 0)
	f12 = be32(f12, len(groups))
	for _, g := range groups {
		f12 = be32(f12, int(g.start))
		f12 = be32(f12, int(g.end))
		f12 = be32(f12, int(g.glyph))
	}

	table := be16(nil, 0)
	table = be16(table, 2)
	table = be16(be16(table, 3), 1)
	table = be32(table, 4+16)
	table = be16(be16(table, 3), 10)
	table = be32(table, 4+16+len(f4))
	table = append(table, f4...)
	return append(table, f12...)
}

func assembleFont(tables map[string][]byte) []byte {
	tags := make([]string, 0, len(tables))
	for tag := range tables {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	n := len(tags)
	entrySelector := 0
	for 1<<(entrySelector+1) <= n {
		entrySelector++
	}
	searchRange := (1 << entrySelector) * 16

	header := make([]byte, 12+16*n)
	binary.BigEndian.PutUint32(header, 0x00010000)
	binary.BigEndian.PutUint16(header[4:], uint16(n))
	binary.BigEndian.PutUint16(header[6:], uint16(searchRange))
	binary.BigEndian.PutUint16(header[8:], uint16(entrySelector))
	binary.BigEndian.PutUint16(header[10:], uint16(n*16-searchRange))

	body := []byte{}
	offset := len(header)
	for i, tag := range tags {
		data := tables[tag]
		rec := header[12+16*i:]
		copy(rec, tag)
		binary.BigEndian.PutUint32(rec[4:], checksum(data))
		binary.BigEndian.PutUint32(rec[8:], uint32(offset+len(body)))
		binary.BigEndian.PutUint32(rec[12:], uint32(len(data)))
		body = append(body, data...)
		for len(body)%4 != 0 {
			body = append(body, 0)
		}
	}
	return append(header, body...)
}

func checksum(data []byte) uint32 {
	var sum uint32
	for i := 0; i < len(data); i += 4 {
		var v uint32
		for j := 0; j < 4; j++ {
			v <<= 8
			if i+j < len(data) {
				v |= uint32(data[i+j])
			}
		}
		sum += v
	}
	return sum
}
