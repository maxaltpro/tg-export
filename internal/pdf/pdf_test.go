package pdf

import (
	"bytes"
	"image"
	"image/color"
	"regexp"
	"strconv"
	"testing"

	"golang.org/x/image/font/sfnt"

	"maxalt.pro/tg-export/internal/assets"
)

func TestFontSubsetIsValid(t *testing.T) {
	f, err := parseFont(assets.SansRegular())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range "Hello, Привет! é" {
		g, ok := f.Glyph(r)
		if !ok {
			t.Fatalf("no glyph for %q", r)
		}
		f.Use(g, r)
	}
	sub, err := f.subset()
	if err != nil {
		t.Fatal(err)
	}
	if len(sub) >= len(assets.SansRegular())/2 {
		t.Errorf("subset is not smaller: %d bytes", len(sub))
	}
	parsed, err := sfnt.Parse(sub)
	if err != nil {
		t.Fatalf("subset does not parse: %v", err)
	}
	if parsed.NumGlyphs() != f.numGlyphs {
		t.Errorf("glyph count changed: %d → %d", f.numGlyphs, parsed.NumGlyphs())
	}
	g, _ := f.Glyph('П')
	var buf sfnt.Buffer
	segs, err := parsed.LoadGlyph(&buf, sfnt.GlyphIndex(g), 1000, nil)
	if err != nil || len(segs) == 0 {
		t.Errorf("used glyph lost its outline: %v", err)
	}
}

func TestDocumentStructure(t *testing.T) {
	var out bytes.Buffer
	w := New(&out, Info{Title: "Тест", Creator: "test"})
	f, err := w.AddFont(assets.SansRegular())
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.NRGBA{255, 0, 0, 128})
	pic, err := w.AddImage(img)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		p := w.NewPage(200, 200)
		g, _ := f.Glyph('A')
		f.Use(g, 'A')
		p.Text(f, 12, 10, 20, []uint16{g}, RGB(0, 0, 0))
		p.Image(pic, 10, 30, 40, 40)
		p.Dest("m"+strconv.Itoa(i), 10)
		p.LinkDest(10, 10, 20, 20, "m0")
		w.AddOutline("Page "+strconv.Itoa(i), 0, p, 0)
		p.Close()
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data := out.Bytes()

	// Every xref offset must point at its object header.
	m := regexp.MustCompile(`(?s)startxref\n(\d+)\n%%EOF\n$`).FindSubmatch(data)
	if m == nil {
		t.Fatal("no startxref")
	}
	xref, _ := strconv.Atoi(string(m[1]))
	table := data[xref:]
	entries := regexp.MustCompile(`(\d{10}) 00000 n `).FindAllSubmatch(table, -1)
	if len(entries) == 0 {
		t.Fatal("empty xref")
	}
	for i, e := range entries {
		off, _ := strconv.Atoi(string(e[1]))
		want := strconv.Itoa(i+1) + " 0 obj"
		if !bytes.HasPrefix(data[off:], []byte(want)) {
			t.Errorf("xref entry %d points at %q", i+1, data[off:off+12])
		}
	}
	if !bytes.Contains(data, []byte("/Count 2/Kids")) {
		t.Error("page tree is wrong")
	}
	if !bytes.Contains(data, []byte("/SMask")) {
		t.Error("translucent image lacks a soft mask")
	}
}

func TestTextString(t *testing.T) {
	if got := textString("a(b)"); got != `(a\(b\))` {
		t.Errorf("got %s", got)
	}
	if got := textString("é😀"); got != "<FEFF00E9D83DDE00>" {
		t.Errorf("got %s", got)
	}
}
