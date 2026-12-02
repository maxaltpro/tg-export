// Package pdf is a small streaming PDF 1.7 writer.
//
// It is built for documents that can be much larger than memory: objects
// are written to the output as soon as they are complete, JPEG images and
// embedded files are copied straight from disk, and only what must be known
// at the end (font subsets, the page tree, outlines, the cross-reference
// table) is kept until Close.
//
// Coordinates in the public API are in points with the origin at the top
// left corner of the page and y growing downwards.
package pdf

import (
	"bufio"
	"compress/zlib"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Ref is an indirect object reference (object number).
type Ref int

func (r Ref) String() string { return strconv.Itoa(int(r)) + " 0 R" }

// Info is the document information dictionary.
type Info struct {
	Title    string
	Author   string
	Subject  string
	Creator  string
	Producer string
	Created  time.Time
}

// Writer writes a PDF document.
type Writer struct {
	out     *bufio.Writer
	pos     int64
	offsets []int64 // offsets[ref] = byte offset of the object
	err     error

	pagesRef Ref
	pages    []Ref
	fonts    []*Font
	info     Info

	dests      map[string]dest
	outlines   []outlineItem
	embedded   []namedRef
	attachIcon Ref
}

type dest struct {
	page Ref
	y    float64 // PDF coordinates
}

type namedRef struct {
	name string
	ref  Ref
}

type outlineItem struct {
	title string
	level int
	page  Ref
	y     float64
}

// New starts a document on w.
func New(w io.Writer, info Info) *Writer {
	pw := &Writer{
		out:     bufio.NewWriterSize(w, 256<<10),
		offsets: []int64{0},
		info:    info,
		dests:   map[string]dest{},
	}
	pw.pagesRef = pw.alloc()
	pw.writeString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	return pw
}

// Err returns the first write error.
func (w *Writer) Err() error { return w.err }

func (w *Writer) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.out.Write(p)
	w.pos += int64(n)
	if err != nil {
		w.err = err
	}
	return n, err
}

func (w *Writer) writeString(s string) { _, _ = io.WriteString(w, s) }

func (w *Writer) printf(format string, args ...any) { fmt.Fprintf(w, format, args...) }

func (w *Writer) alloc() Ref {
	w.offsets = append(w.offsets, -1)
	return Ref(len(w.offsets) - 1)
}

func (w *Writer) beginObj(ref Ref) {
	w.offsets[ref] = w.pos
	w.printf("%d 0 obj\n", ref)
}

func (w *Writer) endObj() { w.writeString("\nendobj\n") }

// writeObj writes a complete non-stream object.
func (w *Writer) writeObj(ref Ref, body string) {
	w.beginObj(ref)
	w.writeString(body)
	w.endObj()
}

// writeStream writes a stream object, compressing data when compress is set.
func (w *Writer) writeStream(ref Ref, dict string, data []byte, compress bool) {
	if compress {
		var b strings.Builder
		zw, _ := zlib.NewWriterLevel(&b, zlib.BestCompression)
		_, _ = zw.Write(data)
		_ = zw.Close()
		data = []byte(b.String())
		dict += "/Filter/FlateDecode"
	}
	w.beginObj(ref)
	w.printf("<<%s/Length %d>>\nstream\n", dict, len(data))
	_, _ = w.Write(data)
	w.writeString("\nendstream")
	w.endObj()
}

// copyStream writes a stream object with data copied from r (uncompressed,
// or already encoded as declared in dict). Its length is written as a
// separate object, so the size need not be known in advance.
func (w *Writer) copyStream(ref Ref, dict string, r io.Reader) (int64, error) {
	lengthRef := w.alloc()
	w.beginObj(ref)
	w.printf("<<%s/Length %s>>\nstream\n", dict, lengthRef)
	n, err := io.Copy(w, r)
	if err != nil && w.err == nil {
		w.err = err
	}
	w.writeString("\nendstream")
	w.endObj()
	w.writeObj(lengthRef, strconv.FormatInt(n, 10))
	return n, w.err
}

// AddOutline adds a bookmark pointing at y on page. Levels start at 0 and
// may increase by at most one from the previous item.
func (w *Writer) AddOutline(title string, level int, page *Page, y float64) {
	w.outlines = append(w.outlines, outlineItem{title: title, level: level, page: page.ref, y: page.pdfY(y)})
}

// Close finishes the document. It does not close the underlying writer.
func (w *Writer) Close() error {
	for _, f := range w.fonts {
		if err := f.write(w); err != nil {
			return err
		}
	}
	outlinesRef := w.writeOutlines()

	kids := make([]string, len(w.pages))
	for i, p := range w.pages {
		kids[i] = p.String()
	}
	w.writeObj(w.pagesRef, fmt.Sprintf("<</Type/Pages/Count %d/Kids[%s]>>", len(w.pages), strings.Join(kids, " ")))

	catalog := w.alloc()
	var cat strings.Builder
	fmt.Fprintf(&cat, "<</Type/Catalog/Pages %s", w.pagesRef)
	if outlinesRef != 0 {
		fmt.Fprintf(&cat, "/Outlines %s/PageMode/UseOutlines", outlinesRef)
	}
	if len(w.dests) > 0 {
		names := make([]string, 0, len(w.dests))
		for name := range w.dests {
			names = append(names, name)
		}
		sort.Strings(names)
		destsRef := w.alloc()
		var b strings.Builder
		b.WriteString("<<")
		for _, name := range names {
			d := w.dests[name]
			fmt.Fprintf(&b, "/%s[%s/XYZ 0 %s null]\n", name, d.page, num(d.y))
		}
		b.WriteString(">>")
		w.writeObj(destsRef, b.String())
		fmt.Fprintf(&cat, "/Dests %s", destsRef)
	}
	if len(w.embedded) > 0 {
		sort.Slice(w.embedded, func(i, j int) bool { return w.embedded[i].name < w.embedded[j].name })
		treeRef := w.alloc()
		var b strings.Builder
		b.WriteString("<</Names[")
		for _, e := range w.embedded {
			fmt.Fprintf(&b, "%s %s\n", textString(e.name), e.ref)
		}
		b.WriteString("]>>")
		w.writeObj(treeRef, b.String())
		fmt.Fprintf(&cat, "/Names<</EmbeddedFiles %s>>", treeRef)
	}
	cat.WriteString("/ViewerPreferences<</DisplayDocTitle true>>>>")
	w.writeObj(catalog, cat.String())

	infoRef := w.alloc()
	created := w.info.Created
	if created.IsZero() {
		created = time.Now()
	}
	var info strings.Builder
	info.WriteString("<<")
	for _, kv := range [][2]string{
		{"Title", w.info.Title}, {"Author", w.info.Author}, {"Subject", w.info.Subject},
		{"Creator", w.info.Creator}, {"Producer", w.info.Producer},
	} {
		if kv[1] != "" {
			fmt.Fprintf(&info, "/%s %s", kv[0], textString(kv[1]))
		}
	}
	fmt.Fprintf(&info, "/CreationDate %s>>", pdfDate(created))
	w.writeObj(infoRef, info.String())

	xref := w.pos
	w.printf("xref\n0 %d\n0000000000 65535 f \n", len(w.offsets))
	for _, off := range w.offsets[1:] {
		if off < 0 {
			off = 0
		}
		w.printf("%010d 00000 n \n", off)
	}
	sum := md5.Sum([]byte(fmt.Sprintf("%s|%d|%d", w.info.Title, created.UnixNano(), w.pos)))
	id := hex.EncodeToString(sum[:])
	w.printf("trailer\n<</Size %d/Root %s/Info %s/ID[<%s><%s>]>>\nstartxref\n%d\n%%%%EOF\n",
		len(w.offsets), catalog, infoRef, id, id, xref)
	if w.err != nil {
		return w.err
	}
	return w.out.Flush()
}

func (w *Writer) writeOutlines() Ref {
	if len(w.outlines) == 0 {
		return 0
	}
	type node struct {
		ref      Ref
		item     outlineItem
		parent   *node
		children []*node
	}
	root := &node{ref: w.alloc()}
	stack := []*node{root}
	var all []*node
	for _, it := range w.outlines {
		level := min(it.level, len(stack)-1)
		stack = stack[:level+1]
		parent := stack[level]
		n := &node{ref: w.alloc(), item: it, parent: parent}
		parent.children = append(parent.children, n)
		stack = append(stack, n)
		all = append(all, n)
	}
	var count func(n *node) int
	count = func(n *node) int {
		c := len(n.children)
		for _, ch := range n.children {
			c += count(ch)
		}
		return c
	}
	for _, n := range all {
		var b strings.Builder
		fmt.Fprintf(&b, "<</Title %s/Parent %s/Dest[%s/XYZ 0 %s null]", textString(n.item.title), n.parent.ref, n.item.page, num(n.item.y))
		siblings := n.parent.children
		for i, s := range siblings {
			if s == n {
				if i > 0 {
					fmt.Fprintf(&b, "/Prev %s", siblings[i-1].ref)
				}
				if i < len(siblings)-1 {
					fmt.Fprintf(&b, "/Next %s", siblings[i+1].ref)
				}
			}
		}
		if len(n.children) > 0 {
			// Negative count: closed by default, except top level years.
			c := count(n)
			if n.item.level > 0 {
				c = -c
			}
			fmt.Fprintf(&b, "/First %s/Last %s/Count %d", n.children[0].ref, n.children[len(n.children)-1].ref, c)
		}
		b.WriteString(">>")
		w.writeObj(n.ref, b.String())
	}
	w.writeObj(root.ref, fmt.Sprintf("<</Type/Outlines/First %s/Last %s/Count %d>>",
		root.children[0].ref, root.children[len(root.children)-1].ref, len(root.children)))
	return root.ref
}

// num formats a number compactly.
func num(v float64) string {
	s := strconv.FormatFloat(v, 'f', 3, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimSuffix(s, ".")
	if s == "-0" || s == "" {
		return "0"
	}
	return s
}

// textString encodes a text string: literal for printable ASCII, UTF-16BE
// hex otherwise.
func textString(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] < 32 || s[i] > 126 {
			ascii = false
			break
		}
	}
	if ascii {
		r := strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`)
		return "(" + r.Replace(s) + ")"
	}
	var b strings.Builder
	b.WriteString("<FEFF")
	for _, r := range s {
		if r > 0xFFFF {
			r -= 0x10000
			fmt.Fprintf(&b, "%04X%04X", 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		} else {
			fmt.Fprintf(&b, "%04X", r)
		}
	}
	b.WriteString(">")
	return b.String()
}

// pdfName escapes a string for use as a PDF name.
func pdfName(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 33 || c > 126 || strings.IndexByte("#()<>[]{}/%", c) >= 0 {
			fmt.Fprintf(&b, "#%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func pdfDate(t time.Time) string {
	_, offset := t.Zone()
	sign := '+'
	if offset < 0 {
		sign = '-'
		offset = -offset
	}
	return fmt.Sprintf("(D:%s%c%02d'%02d')", t.Format("20060102150405"), sign, offset/3600, offset/60%60)
}
