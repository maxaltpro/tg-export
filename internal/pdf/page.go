package pdf

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
)

// Color is an RGB color.
type Color struct{ R, G, B uint8 }

// RGB returns a color from components.
func RGB(r, g, b uint8) Color { return Color{r, g, b} }

func (c Color) ops() string {
	return fmt.Sprintf("%s %s %s", num(float64(c.R)/255), num(float64(c.G)/255), num(float64(c.B)/255))
}

// Page is a page being drawn. Close it to write it out.
type Page struct {
	w      *Writer
	ref    Ref
	width  float64
	height float64
	buf    bytes.Buffer
	fonts  map[*Font]string
	images map[*Image]string
	gs     map[string]string // ExtGState resources by alpha key
	annots []string          // annotation dictionaries
	closed bool
}

// NewPage starts a new page of the given size in points.
func (w *Writer) NewPage(width, height float64) *Page {
	p := &Page{
		w:      w,
		ref:    w.alloc(),
		width:  width,
		height: height,
		fonts:  map[*Font]string{},
		images: map[*Image]string{},
		gs:     map[string]string{},
	}
	return p
}

// Number returns the 1-based page number.
func (p *Page) Number() int { return len(p.w.pages) + 1 }

func (p *Page) pdfY(y float64) float64 { return p.height - y }

func (p *Page) op(format string, args ...any) {
	fmt.Fprintf(&p.buf, format, args...)
	p.buf.WriteByte('\n')
}

// Save saves the graphics state.
func (p *Page) Save() { p.op("q") }

// Restore restores the graphics state.
func (p *Page) Restore() { p.op("Q") }

// SetFill sets the fill color.
func (p *Page) SetFill(c Color) { p.op("%s rg", c.ops()) }

// SetStroke sets the stroke color.
func (p *Page) SetStroke(c Color) { p.op("%s RG", c.ops()) }

// SetLineWidth sets the stroke width.
func (p *Page) SetLineWidth(w float64) { p.op("%s w", num(w)) }

// SetAlpha sets fill and stroke opacity.
func (p *Page) SetAlpha(a float64) {
	key := num(a)
	name, ok := p.gs[key]
	if !ok {
		name = fmt.Sprintf("GS%d", len(p.gs)+1)
		p.gs[key] = name
	}
	p.op("/%s gs", name)
}

// Rect fills (fill=true) or strokes a rectangle.
func (p *Page) Rect(x, y, w, h float64, fill bool) {
	p.op("%s %s %s %s re %s", num(x), num(p.pdfY(y+h)), num(w), num(h), paintOp(fill))
}

func paintOp(fill bool) string {
	if fill {
		return "f"
	}
	return "S"
}

// roundRectPath appends a rounded rectangle path.
func (p *Page) roundRectPath(x, y, w, h, r float64) {
	r = min(r, w/2, h/2)
	if r <= 0 {
		p.op("%s %s %s %s re", num(x), num(p.pdfY(y+h)), num(w), num(h))
		return
	}
	const k = 0.5523 // Bézier circle approximation
	x0, y0 := x, p.pdfY(y+h)
	x1, y1 := x+w, p.pdfY(y)
	c := r * k
	p.op("%s %s m", num(x0+r), num(y0))
	p.op("%s %s l", num(x1-r), num(y0))
	p.op("%s %s %s %s %s %s c", num(x1-r+c), num(y0), num(x1), num(y0+r-c), num(x1), num(y0+r))
	p.op("%s %s l", num(x1), num(y1-r))
	p.op("%s %s %s %s %s %s c", num(x1), num(y1-r+c), num(x1-r+c), num(y1), num(x1-r), num(y1))
	p.op("%s %s l", num(x0+r), num(y1))
	p.op("%s %s %s %s %s %s c", num(x0+r-c), num(y1), num(x0), num(y1-r+c), num(x0), num(y1-r))
	p.op("%s %s l", num(x0), num(y0+r))
	p.op("%s %s %s %s %s %s c", num(x0), num(y0+r-c), num(x0+r-c), num(y0), num(x0+r), num(y0))
	p.op("h")
}

// RoundRect fills or strokes a rounded rectangle.
func (p *Page) RoundRect(x, y, w, h, r float64, fill bool) {
	p.roundRectPath(x, y, w, h, r)
	p.op("%s", paintOp(fill))
}

// ClipRoundRect intersects the clipping area with a rounded rectangle.
// Use Save/Restore around it.
func (p *Page) ClipRoundRect(x, y, w, h, r float64) {
	p.roundRectPath(x, y, w, h, r)
	p.op("W n")
}

// Line strokes a line.
func (p *Page) Line(x1, y1, x2, y2 float64) {
	p.op("%s %s m %s %s l S", num(x1), num(p.pdfY(y1)), num(x2), num(p.pdfY(y2)))
}

// Polygon fills a closed polygon given as x,y pairs.
func (p *Page) Polygon(points ...float64) {
	for i := 0; i+1 < len(points); i += 2 {
		op := "l"
		if i == 0 {
			op = "m"
		}
		p.op("%s %s %s", num(points[i]), num(p.pdfY(points[i+1])), op)
	}
	p.op("h f")
}

// Circle fills or strokes a circle.
func (p *Page) Circle(cx, cy, r float64, fill bool) {
	p.roundRectPath(cx-r, cy-r, 2*r, 2*r, r)
	p.op("%s", paintOp(fill))
}

// Text draws glyphs of font at baseline (x, y).
func (p *Page) Text(f *Font, size, x, y float64, glyphs []uint16, color Color) {
	if len(glyphs) == 0 {
		return
	}
	name, ok := p.fonts[f]
	if !ok {
		name = fmt.Sprintf("F%d", f.id)
		p.fonts[f] = name
	}
	var hex strings.Builder
	for _, g := range glyphs {
		fmt.Fprintf(&hex, "%04X", g)
	}
	p.op("BT %s rg /%s %s Tf %s %s Td <%s> Tj ET", color.ops(), name, num(size), num(x), num(p.pdfY(y)), hex.String())
}

// Image draws an image scaled into the rectangle.
func (p *Page) Image(img *Image, x, y, w, h float64) {
	name, ok := p.images[img]
	if !ok {
		name = fmt.Sprintf("Im%d", img.ref)
		p.images[img] = name
	}
	p.op("q %s 0 0 %s %s %s cm /%s Do Q", num(w), num(h), num(x), num(p.pdfY(y+h)), name)
}

func (p *Page) rect(x, y, w, h float64) string {
	return fmt.Sprintf("[%s %s %s %s]", num(x), num(p.pdfY(y+h)), num(x+w), num(p.pdfY(y)))
}

// LinkURI adds a clickable area opening a URI.
func (p *Page) LinkURI(x, y, w, h float64, uri string) {
	p.annots = append(p.annots, fmt.Sprintf("<</Type/Annot/Subtype/Link/Rect%s/Border[0 0 0]/A<</S/URI/URI %s>>>>",
		p.rect(x, y, w, h), textString(uri)))
}

// LinkDest adds a clickable area jumping to a named destination.
func (p *Page) LinkDest(x, y, w, h float64, name string) {
	p.annots = append(p.annots, fmt.Sprintf("<</Type/Annot/Subtype/Link/Rect%s/Border[0 0 0]/Dest/%s>>",
		p.rect(x, y, w, h), pdfName(name)))
}

// Dest defines a named destination at y on this page.
func (p *Page) Dest(name string, y float64) {
	p.w.dests[pdfName(name)] = dest{page: p.ref, y: p.pdfY(y)}
}

// AttachmentIconSize is the size of the file attachment icon.
const AttachmentIconSize = 12.0

// FileAttachment adds a file attachment annotation (a download icon at x, y)
// for an embedded file. The icon has an explicit appearance, so all viewers
// draw it the same way.
func (p *Page) FileAttachment(x, y float64, file *EmbeddedFile, description string) {
	s := AttachmentIconSize
	p.annots = append(p.annots, fmt.Sprintf("<</Type/Annot/Subtype/FileAttachment/Rect%s/FS %s/Name/Paperclip/Contents %s/C[0.09 0.48 0.78]/F 4/AP<</N %s>>>>",
		p.rect(x, y, s, s), file.spec, textString(description), p.w.attachmentIcon()))
}

// attachmentIcon returns the shared appearance of attachment annotations:
// a blue rounded square with a white download arrow.
func (w *Writer) attachmentIcon() Ref {
	if w.attachIcon != 0 {
		return w.attachIcon
	}
	w.attachIcon = w.alloc()
	s := AttachmentIconSize
	// Square background, then a download arrow over a base line (y up).
	content := fmt.Sprintf("0.09 0.48 0.78 rg 0 0 %[1]s %[1]s re f\n"+
		"1 1 1 RG 1.3 w 1 J 1 j\n"+
		"%[2]s %[3]s m %[2]s %[4]s l S\n"+ // shaft
		"%[5]s %[6]s m %[2]s %[4]s l %[7]s %[6]s l S\n"+ // head
		"%[5]s %[8]s m %[7]s %[8]s l S\n", // base
		num(s), num(s/2), num(s*0.82), num(s*0.36), num(s*0.28), num(s*0.58), num(s*0.72), num(s*0.2))
	w.writeStream(w.attachIcon, fmt.Sprintf("/Type/XObject/Subtype/Form/BBox[0 0 %s %s]/Resources<<>>", num(s), num(s)), []byte(content), true)
	return w.attachIcon
}

// Close writes the page.
func (p *Page) Close() {
	if p.closed {
		return
	}
	p.closed = true
	w := p.w

	contentRef := w.alloc()
	w.writeStream(contentRef, "", p.buf.Bytes(), true)
	p.buf = bytes.Buffer{}

	var res strings.Builder
	res.WriteString("<<")
	if len(p.fonts) > 0 {
		res.WriteString("/Font<<")
		for _, f := range sortedFonts(p.fonts) {
			fmt.Fprintf(&res, "/%s %s", p.fonts[f], f.ref)
		}
		res.WriteString(">>")
	}
	if len(p.images) > 0 {
		res.WriteString("/XObject<<")
		for img, name := range p.images {
			fmt.Fprintf(&res, "/%s %s", name, img.ref)
		}
		res.WriteString(">>")
	}
	if len(p.gs) > 0 {
		res.WriteString("/ExtGState<<")
		for alpha, name := range p.gs {
			fmt.Fprintf(&res, "/%s<</ca %s/CA %s>>", name, alpha, alpha)
		}
		res.WriteString(">>")
	}
	res.WriteString(">>")

	var annots string
	if len(p.annots) > 0 {
		refs := make([]string, len(p.annots))
		for i, a := range p.annots {
			ref := w.alloc()
			w.writeObj(ref, a)
			refs[i] = ref.String()
		}
		annots = "/Annots[" + strings.Join(refs, " ") + "]"
	}
	w.writeObj(p.ref, fmt.Sprintf("<</Type/Page/Parent %s/MediaBox[0 0 %s %s]/Resources%s/Contents %s%s>>",
		w.pagesRef, num(p.width), num(p.height), res.String(), contentRef, annots))
	w.pages = append(w.pages, p.ref)
}

func sortedFonts(m map[*Font]string) []*Font {
	fonts := make([]*Font, 0, len(m))
	for f := range m {
		fonts = append(fonts, f)
	}
	sort.Slice(fonts, func(i, j int) bool { return fonts[i].id < fonts[j].id })
	return fonts
}
