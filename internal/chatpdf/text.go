package chatpdf

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"maxalt.pro/tg-export/internal/pdf"
)

// FontSet holds the fonts used for rendering, with fallbacks for characters
// missing from the main fonts.
type FontSet struct {
	Regular, Bold, Italic, BoldItalic, Mono *pdf.Font
	// Fallbacks are tried in order for characters missing from the styled
	// font; Emoji is preferred for emoji code points.
	Fallbacks []*pdf.Font
	Emoji     *pdf.Font
}

// Style is a text style.
type Style struct {
	Size      float64
	Bold      bool
	Italic    bool
	Mono      bool
	Color     pdf.Color
	Underline bool
	Strike    bool
	Back      *pdf.Color // background highlight
	Link      string     // URI
	Dest      string     // named destination
}

func (fs *FontSet) styled(s Style) *pdf.Font {
	switch {
	case s.Mono:
		return fs.Mono
	case s.Bold && s.Italic:
		return fs.BoldItalic
	case s.Bold:
		return fs.Bold
	case s.Italic:
		return fs.Italic
	}
	return fs.Regular
}

// ignorable reports characters that are not drawn: variation selectors,
// joiners, emoji modifiers and other default-ignorable code points.
func ignorable(r rune) bool {
	switch {
	case r == 0x200B || r == 0x200C || r == 0x200D || r == 0x2060 || r == 0xFEFF:
		return true
	case r >= 0xFE00 && r <= 0xFE0F, r >= 0xE0100 && r <= 0xE01EF: // variation selectors
		return true
	case r >= 0x1F3FB && r <= 0x1F3FF: // skin tone modifiers
		return true
	case r >= 0xE0020 && r <= 0xE007F: // tag characters
		return true
	case r == 0x200E || r == 0x200F || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069):
		return true // bidi controls
	}
	return false
}

func isEmojiRune(r rune) bool {
	return (r >= 0x1F000 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) || r == 0x2B50 || r == 0x2B55 || r == 0x2B1B || r == 0x2B1C
}

// glyphFor picks the font and glyph for a rune.
func (fs *FontSet) glyphFor(r rune, style Style) (*pdf.Font, uint16) {
	primary := fs.styled(style)
	if isEmojiRune(r) && fs.Emoji != nil {
		if g, ok := fs.Emoji.Glyph(r); ok {
			return fs.Emoji, g
		}
	}
	if g, ok := primary.Glyph(r); ok {
		return primary, g
	}
	if style.Mono || style.Bold || style.Italic {
		if g, ok := fs.Regular.Glyph(r); ok {
			return fs.Regular, g
		}
	}
	for _, f := range fs.Fallbacks {
		if g, ok := f.Glyph(r); ok {
			return f, g
		}
	}
	if fs.Emoji != nil {
		if g, ok := fs.Emoji.Glyph(r); ok {
			return fs.Emoji, g
		}
	}
	return primary, 0
}

// run is a sequence of glyphs in one font.
type run struct {
	font   *pdf.Font
	glyphs []uint16
	runes  []rune
	width  float64
}

// shape converts text into runs of glyphs.
func (fs *FontSet) shape(text string, style Style) ([]run, float64) {
	var (
		runs  []run
		total float64
	)
	for _, r := range text {
		if r == '\t' {
			r = ' '
		}
		if r < 32 || ignorable(r) {
			continue
		}
		f, g := fs.glyphFor(r, style)
		adv := f.Advance(g, style.Size)
		if n := len(runs); n > 0 && runs[n-1].font == f {
			runs[n-1].glyphs = append(runs[n-1].glyphs, g)
			runs[n-1].runes = append(runs[n-1].runes, r)
			runs[n-1].width += adv
		} else {
			runs = append(runs, run{font: f, glyphs: []uint16{g}, runes: []rune{r}, width: adv})
		}
		total += adv
	}
	return runs, total
}

// measure returns the width of text.
func (fs *FontSet) measure(text string, style Style) float64 {
	_, w := fs.shape(text, style)
	return w
}

// Span is styled text.
type Span struct {
	Text  string
	Style Style
}

// piece is a positioned, shaped fragment of a line.
type piece struct {
	x     float64
	runs  []run
	width float64
	style Style
}

// Line is a laid out line of text.
type Line struct {
	pieces  []piece
	Width   float64
	Ascent  float64
	Descent float64 // positive
}

// Height returns the line height.
func (l *Line) Height(leading float64) float64 { return (l.Ascent + l.Descent) * leading }

type atom struct {
	text    string
	style   Style
	space   bool
	newline bool
	width   float64
	runs    []run
}

// breakable reports characters after which a line may break even without a
// space (CJK ideographs, kana, hangul).
func breakable(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r)
}

// tokenize splits spans into words, spaces and newlines.
func tokenize(spans []Span) []atom {
	var atoms []atom
	for _, sp := range spans {
		text := sp.Text
		if sp.Style.Mono {
			text = strings.ReplaceAll(text, "\t", "    ")
		}
		start := 0
		flush := func(end int) {
			if end > start {
				atoms = append(atoms, atom{text: text[start:end], style: sp.Style})
			}
			start = end
		}
		for i, r := range text {
			size := utf8.RuneLen(r)
			switch {
			case r == '\n':
				flush(i)
				atoms = append(atoms, atom{newline: true, style: sp.Style})
				start = i + size
			case r == ' ' || r == '\t' || r == '　':
				flush(i)
				atoms = append(atoms, atom{text: text[i : i+size], style: sp.Style, space: true})
				start = i + size
			case r == '-' || r == '/' || r == '—' || breakable(r):
				flush(i + size) // break opportunity after the character
			}
		}
		flush(len(text))
	}
	return atoms
}

// Layout breaks spans into lines no wider than width.
func (fs *FontSet) Layout(spans []Span, width float64) []Line {
	atoms := tokenize(spans)
	for i := range atoms {
		if !atoms[i].newline {
			atoms[i].runs, atoms[i].width = fs.shape(atoms[i].text, atoms[i].style)
		}
	}
	var lines []Line
	cur := Line{}
	x := 0.0
	pendingSpace := []atom{}
	defaultStyle := Style{Size: 10}
	if len(spans) > 0 {
		defaultStyle = spans[0].Style
	}
	finish := func(style Style) {
		fs.setMetrics(&cur, style)
		lines = append(lines, cur)
		cur = Line{}
		x = 0
		pendingSpace = pendingSpace[:0]
	}
	add := func(a atom) {
		cur.pieces = append(cur.pieces, piece{x: x, runs: a.runs, width: a.width, style: a.style})
		x += a.width
		cur.Width = x
		fs.setMetrics(&cur, a.style)
	}
	for _, a := range atoms {
		switch {
		case a.newline:
			finish(a.style)
		case a.space:
			// Leading spaces are dropped, except in code (indentation).
			if len(cur.pieces) > 0 || a.style.Mono {
				pendingSpace = append(pendingSpace, a)
			}
		default:
			spaceWidth := 0.0
			for _, s := range pendingSpace {
				spaceWidth += s.width
			}
			if x+spaceWidth+a.width <= width || len(cur.pieces) == 0 && a.width <= width {
				for _, s := range pendingSpace {
					add(s)
				}
				pendingSpace = pendingSpace[:0]
				add(a)
				continue
			}
			if len(cur.pieces) > 0 {
				finish(a.style)
			}
			// Break words longer than the line.
			for _, part := range fs.splitWord(a, width) {
				if x+part.width > width && len(cur.pieces) > 0 {
					finish(part.style)
				}
				add(part)
			}
		}
	}
	if len(cur.pieces) > 0 || len(lines) == 0 {
		finish(defaultStyle)
	}
	return lines
}

// splitWord splits an atom into pieces fitting width.
func (fs *FontSet) splitWord(a atom, width float64) []atom {
	if a.width <= width {
		return []atom{a}
	}
	var parts []atom
	var b strings.Builder
	w := 0.0
	for _, r := range a.text {
		rw := fs.measure(string(r), a.style)
		if w+rw > width && b.Len() > 0 {
			parts = append(parts, atom{text: b.String(), style: a.style, width: w})
			b.Reset()
			w = 0
		}
		b.WriteRune(r)
		w += rw
	}
	if b.Len() > 0 {
		parts = append(parts, atom{text: b.String(), style: a.style, width: w})
	}
	for i := range parts {
		parts[i].runs, parts[i].width = fs.shape(parts[i].text, parts[i].style)
	}
	return parts
}

func (fs *FontSet) setMetrics(l *Line, s Style) {
	f := fs.styled(s)
	if a := f.Ascent(s.Size); a > l.Ascent {
		l.Ascent = a
	}
	if d := -f.Descent(s.Size); d > l.Descent {
		l.Descent = d
	}
}

// drawLine draws a line with its baseline at y.
func drawLine(p *pdf.Page, l *Line, x, y float64) {
	// Consecutive pieces with the same target share one link annotation.
	var (
		linkStart, linkEnd float64
		linkURI, linkDest  string
	)
	flushLink := func() {
		if linkURI != "" {
			p.LinkURI(linkStart, y-l.Ascent, linkEnd-linkStart, l.Ascent+l.Descent, linkURI)
		} else if linkDest != "" {
			p.LinkDest(linkStart, y-l.Ascent, linkEnd-linkStart, l.Ascent+l.Descent, linkDest)
		}
		linkURI, linkDest = "", ""
	}
	defer flushLink()
	for _, pc := range l.pieces {
		px := x + pc.x
		if pc.style.Back != nil {
			p.SetFill(*pc.style.Back)
			p.Rect(px-0.5, y-l.Ascent, pc.width+1, l.Ascent+l.Descent, true)
		}
		rx := px
		for _, r := range pc.runs {
			for i, g := range r.glyphs {
				r.font.Use(g, r.runes[i])
			}
			p.Text(r.font, pc.style.Size, rx, y, r.glyphs, pc.style.Color)
			rx += r.width
		}
		if pc.style.Underline || pc.style.Strike {
			p.SetStroke(pc.style.Color)
			p.SetLineWidth(max(0.5, pc.style.Size/18))
			if pc.style.Underline {
				p.Line(px, y+pc.style.Size*0.12, px+pc.width, y+pc.style.Size*0.12)
			}
			if pc.style.Strike {
				p.Line(px, y-pc.style.Size*0.28, px+pc.width, y-pc.style.Size*0.28)
			}
		}
		if pc.style.Link != linkURI || pc.style.Dest != linkDest {
			flushLink()
			linkURI, linkDest, linkStart = pc.style.Link, pc.style.Dest, px
		}
		linkEnd = px + pc.width
	}
}

// truncateText shortens text to fit width, adding an ellipsis.
func (fs *FontSet) truncateText(text string, style Style, width float64) string {
	text = strings.Join(strings.Fields(text), " ")
	if fs.measure(text, style) <= width {
		return text
	}
	runes := []rune(text)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if fs.measure(string(runes[:mid])+"…", style) <= width {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return strings.TrimSpace(string(runes[:lo])) + "…"
}
