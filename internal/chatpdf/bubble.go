package chatpdf

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"maxalt.pro/tg-export/internal/pdf"
)

// textSpans converts message entities into styled spans, split into blocks:
// ordinary flowing text, preformatted blocks and quotes.
type textBlock struct {
	kind  string // "", "pre", "quote"
	spans []Span
}

func (r *renderer) entityStyle(e Entity, base Style) Style {
	st := base
	switch e.Type {
	case "bold":
		st.Bold = true
	case "italic":
		st.Italic = true
	case "underline":
		st.Underline = true
	case "strikethrough":
		st.Strike = true
	case "code", "pre":
		st.Mono = true
		st.Size = base.Size * 0.95
		if e.Type == "code" {
			back := colCodeBack
			st.Back = &back
		}
	case "spoiler":
		back := colSpoiler
		st.Back = &back
	case "link":
		st.Color = colLink
		st.Link = normalizeURL(e.Text)
	case "text_link":
		st.Color = colLink
		st.Underline = true
		st.Link = e.Href
	case "email":
		st.Color = colLink
		st.Link = "mailto:" + e.Text
	case "phone":
		st.Color = colLink
		st.Link = "tel:" + strings.ReplaceAll(e.Text, " ", "")
	case "mention":
		st.Color = colLink
		st.Link = "https://t.me/" + strings.TrimPrefix(e.Text, "@")
	case "mention_name", "hashtag", "cashtag", "bot_command":
		st.Color = colLink
	case "bank_card", "ton_address":
		st.Mono = true
	case "blockquote":
		st.Italic = true
	}
	return st
}

func normalizeURL(s string) string {
	if strings.Contains(s, "://") || strings.HasPrefix(s, "mailto:") || strings.HasPrefix(s, "tg:") {
		return s
	}
	return "https://" + s
}

func (r *renderer) textBlocks(entities []Entity, base Style) []textBlock {
	var blocks []textBlock
	add := func(kind string, sp Span) {
		if n := len(blocks); n > 0 && blocks[n-1].kind == kind {
			blocks[n-1].spans = append(blocks[n-1].spans, sp)
			return
		}
		blocks = append(blocks, textBlock{kind: kind, spans: []Span{sp}})
	}
	for _, e := range entities {
		if e.Text == "" {
			continue
		}
		kind := ""
		switch e.Type {
		case "pre":
			kind = "pre"
		case "blockquote":
			kind = "quote"
		}
		text := e.Text
		if kind != "" {
			text = strings.Trim(text, "\n")
		} else if n := len(blocks); n > 0 && blocks[n-1].kind != "" {
			text = strings.TrimPrefix(text, "\n")
		}
		if text == "" {
			continue
		}
		add(kind, Span{Text: text, Style: r.entityStyle(e, base)})
	}
	// Trailing newlines of flowing text before a block are redundant.
	for i := range blocks {
		if blocks[i].kind == "" && i+1 < len(blocks) {
			last := &blocks[i].spans[len(blocks[i].spans)-1]
			last.Text = strings.TrimRight(last.Text, "\n")
		}
	}
	return blocks
}

func (r *renderer) blockRows(blocks []textBlock, width float64, accent pdf.Color) []row {
	var rows []row
	for i, b := range blocks {
		if i > 0 {
			rows = append(rows, spacer(3))
		}
		switch b.kind {
		case "pre":
			lines := r.textRows(b.spans, width-12)
			rows = append(rows, decorate(lines, width, func(p *pdf.Page, x, y, w, h float64) {
				p.SetFill(colCodeBack)
				p.RoundRect(x, y, w, h, 4, true)
			}, 6, 3)...)
		case "quote":
			lines := r.textRows(b.spans, width-10)
			rows = append(rows, decorate(lines, width, func(p *pdf.Page, x, y, _, h float64) {
				p.SetFill(accent)
				p.Rect(x, y, 2.2, h, true)
			}, 10, 2)...)
		default:
			rows = append(rows, r.textRows(b.spans, width)...)
		}
	}
	return rows
}

// decorate wraps line rows with a per-row background/marker, an indent and
// vertical padding.
func decorate(lines []row, width float64, deco func(p *pdf.Page, x, y, w, h float64), indent, padY float64) []row {
	out := make([]row, 0, len(lines))
	for i, l := range lines {
		l := l
		top, bottom := 0.0, 0.0
		if i == 0 {
			top = padY
		}
		if i == len(lines)-1 {
			bottom = padY
		}
		out = append(out, row{h: l.h + top + bottom, w: min(width, l.w+indent+6), draw: func(p *pdf.Page, x, y, w float64) {
			deco(p, x, y, w, l.h+top+bottom)
			l.draw(p, x+indent, y+top, w-indent)
		}})
	}
	return out
}

// plainText returns entities as plain text.
func plainText(entities []Entity) string {
	var b strings.Builder
	for _, e := range entities {
		b.WriteString(e.Text)
	}
	return b.String()
}

func rawText(raw json.RawMessage) string { return plainText(parseMixedText(raw)) }

// mediaLabel describes the media of a message in a few words.
func mediaLabel(m *Message) string {
	switch {
	case m.Photo != "":
		return "Photo"
	case m.MediaType == "sticker":
		return strings.TrimSpace(m.StickerEmoji + " Sticker")
	case m.MediaType == "video_message":
		return "Video message"
	case m.MediaType == "voice_message":
		return "Voice message"
	case m.MediaType == "animation":
		return "GIF"
	case m.MediaType == "video_file":
		return "Video"
	case m.MediaType == "audio_file":
		return "Audio"
	case m.File != "":
		if m.FileName != "" {
			return m.FileName
		}
		return "File"
	case m.ContactInfo != nil:
		return "Contact"
	case m.LocationInfo != nil:
		return "Location"
	case m.Poll != nil:
		return "Poll: " + rawText(m.Poll.Question)
	}
	return ""
}

func (r *renderer) bubble(m *Message, t time.Time) {
	out := r.isOutgoing(m)
	sender := strOr(m.From, "")
	if sender == "" {
		sender = "Deleted Account"
	}
	color := peerColor(m.FromID)
	width := r.bubbleMax - 2*bubblePadX
	group := r.chat.Info.Type != "personal_chat" && r.chat.Info.Type != "saved_messages" && r.chat.Info.Type != "bot_chat"
	continued := r.lastKind == "message" && r.lastSender == m.FromID && !t.IsZero() && t.Sub(r.lastTime) < 10*time.Minute

	var rows []row
	if (group && !out && !continued) || (m.Author != "" && !continued) {
		name := sender
		if m.Author != "" && m.Author != sender {
			name = sender + " · " + m.Author
		}
		st := r.style(9.5)
		st.Bold = true
		st.Color = color
		rows = append(rows, r.textRows([]Span{{Text: name, Style: st}}, width)...)
		rows = append(rows, spacer(1))
	}
	if m.ForwardedFrom != nil || m.SavedFrom != nil {
		st := r.style(8.5)
		st.Italic = true
		st.Color = colLink
		from := strOr(m.ForwardedFrom, "")
		if from == "" {
			from = strOr(m.SavedFrom, "unknown")
		}
		rows = append(rows, r.textRows([]Span{{Text: "Forwarded from " + from, Style: st}}, width)...)
		rows = append(rows, spacer(2))
	}
	if m.ReplyToMessageID != 0 {
		rows = append(rows, r.replyRow(m, width), spacer(3))
	}

	media, isSticker := r.mediaRows(m, width)
	rows = append(rows, media...)

	entities := m.Entities()
	if len(entities) > 0 {
		if len(media) > 0 {
			rows = append(rows, spacer(4))
		}
		rows = append(rows, r.blockRows(r.textBlocks(entities, r.style(bodySize)), width, color)...)
	}
	if len(m.Reactions) > 0 {
		rows = append(rows, spacer(3), r.reactionsRow(m.Reactions, width))
	}
	if len(m.Buttons) > 0 {
		rows = append(rows, spacer(3))
		rows = append(rows, r.buttonRows(m.Buttons, width)...)
	}
	rows = append(rows, r.metaRow(m, t))

	if snippetFor := r.chat.replyTargets[m.ID]; snippetFor {
		text := plainText(entities)
		if text == "" {
			text = mediaLabel(m)
		}
		r.snippets[m.ID] = snippet{sender: sender, color: color, text: text}
	}

	gap := 6.0
	if continued {
		gap = 2.5
	}
	var back *pdf.Color
	if !isSticker {
		c := colInBubble
		if out {
			c = colOutBubble
		}
		back = &c
	}
	anchor := ""
	if r.chat.replyTargets[m.ID] {
		anchor = destName(m.ID)
	}
	r.place(rows, out, back, bubblePadX, bubblePadY, gap, anchor, 0)
}

func (r *renderer) metaRow(m *Message, t time.Time) row {
	st := r.style(7.5)
	st.Color = colMuted
	text := ""
	if !t.IsZero() {
		text = t.Format("15:04")
	}
	if m.Edited != "" {
		text = "edited " + text
	}
	if m.ViaBot != "" {
		text = "via " + m.ViaBot + "  " + text
	}
	w := r.fs.measure(text, st)
	return row{h: 10, w: w, draw: func(p *pdf.Page, x, y, width float64) {
		r.drawTextOn(p, text, st, x+width-w, y+8)
	}}
}

func (r *renderer) drawTextOn(p *pdf.Page, text string, st Style, x, baseline float64) {
	lines := r.fs.Layout([]Span{{Text: text, Style: st}}, 1e9)
	if len(lines) > 0 {
		drawLine(p, &lines[0], x, baseline)
	}
}

func (r *renderer) replyRow(m *Message, width float64) row {
	sn, ok := r.snippets[m.ReplyToMessageID]
	if !ok {
		sn = snippet{sender: "Reply", color: colLink, text: "Message not included in this export"}
		if m.ReplyToPeerID != "" {
			sn.text = "Message in another chat"
		}
	}
	name := r.style(8)
	name.Bold = true
	name.Color = sn.color
	body := r.style(8)
	body.Color = colMuted
	inner := min(width, 260.0) - 10
	senderText := r.fs.truncateText(sn.sender, name, inner)
	text := r.fs.truncateText(sn.text, body, inner)
	if text == "" {
		text = "Message"
	}
	w := max(r.fs.measure(senderText, name), r.fs.measure(text, body)) + 10
	dest := ""
	if ok {
		dest = destName(m.ReplyToMessageID)
	}
	return row{h: 25, w: w, draw: func(p *pdf.Page, x, y, _ float64) {
		p.SetFill(sn.color)
		p.Rect(x, y, 2, 24, true)
		r.drawTextOn(p, senderText, name, x+7, y+9)
		r.drawTextOn(p, text, body, x+7, y+20)
		if dest != "" {
			p.LinkDest(x, y, w, 24, dest)
		}
	}}
}

func (r *renderer) reactionsRow(reactions []Reaction, width float64) row {
	st := r.style(8.5)
	type pill struct {
		text string
		w    float64
	}
	var pills []pill
	total := 0.0
	for _, re := range reactions {
		label := re.Emoji
		switch re.Type {
		case "custom_emoji":
			label = "★"
		case "paid":
			label = "⭐"
		}
		text := fmt.Sprintf("%s %d", label, re.Count)
		w := r.fs.measure(text, st) + 12
		if total+w > width {
			break
		}
		pills = append(pills, pill{text, w})
		total += w + 4
	}
	return row{h: 16, w: total, draw: func(p *pdf.Page, x, y, _ float64) {
		for _, pl := range pills {
			p.SetFill(colWhite)
			p.RoundRect(x, y+1, pl.w, 14, 7, true)
			r.drawTextOn(p, pl.text, st, x+6, y+11.5)
			x += pl.w + 4
		}
	}}
}

func (r *renderer) buttonRows(rowsData [][]Button, width float64) []row {
	st := r.style(8.5)
	st.Color = colLink
	var rows []row
	for _, buttons := range rowsData {
		buttons := buttons
		if len(buttons) == 0 {
			continue
		}
		rows = append(rows, row{h: 20, w: min(width, 80*float64(len(buttons))), draw: func(p *pdf.Page, x, y, w float64) {
			bw := (w - 3*float64(len(buttons)-1)) / float64(len(buttons))
			for i, b := range buttons {
				bx := x + float64(i)*(bw+3)
				p.SetFill(colWhite)
				p.RoundRect(bx, y+1, bw, 17, 4, true)
				label := r.fs.truncateText(b.Text, st, bw-8)
				lw := r.fs.measure(label, st)
				r.drawTextOn(p, label, st, bx+(bw-lw)/2, y+12.5)
				if b.Type == "url" && b.Data != "" {
					p.LinkURI(bx, y+1, bw, 17, b.Data)
				}
			}
		}})
	}
	return rows
}

// service renders a service message.
func (r *renderer) service(m *Message, t time.Time) {
	text := serviceText(m)
	var photo *pdf.Image
	if m.Photo != "" && !strings.HasPrefix(m.Photo, "(") {
		photo = r.image(m.Photo)
	}
	r.serviceText(text, m.ID, photo)
	if r.chat.replyTargets[m.ID] {
		r.snippets[m.ID] = snippet{sender: "Service message", color: colMuted, text: text}
	}
}

func (r *renderer) serviceText(text string, id int64, photo *pdf.Image) {
	st := r.style(8.5)
	st.Color = colMuted
	maxW := r.contentW * 0.7
	lines := r.fs.Layout([]Span{{Text: text, Style: st}}, maxW-20)
	h := 6.0
	w := 0.0
	for _, l := range lines {
		h += l.Height(leading)
		w = max(w, l.Width)
	}
	h += 6
	ph, pw := 0.0, 0.0
	if photo != nil {
		pw, ph = fit(float64(photo.Width), float64(photo.Height), 120, 120)
		h += ph + 6
	}
	r.reserve(6, h)
	bw := w + 20
	x := (r.pageW - bw) / 2
	r.page.SetFill(colService)
	r.page.RoundRect(x, r.y, bw, h, 8, true)
	if r.chat.replyTargets[id] {
		r.page.Dest(destName(id), r.y-4)
	}
	y := r.y + 6
	for _, l := range lines {
		l := l
		drawLine(r.page, &l, (r.pageW-l.Width)/2, y+l.Ascent*leading)
		y += l.Height(leading)
	}
	if photo != nil {
		r.page.Save()
		r.page.ClipRoundRect((r.pageW-pw)/2, y+3, pw, ph, pw/2)
		r.page.Image(photo, (r.pageW-pw)/2, y+3, pw, ph)
		r.page.Restore()
	}
	r.y += h
	r.pageHasBlocks = true
}

// fit scales w×h to fit into maxW×maxH, keeping the aspect ratio.
func fit(w, h, maxW, maxH float64) (float64, float64) {
	if w <= 0 || h <= 0 {
		return maxW, maxH
	}
	s := min(maxW/w, maxH/h)
	return w * s, h * s
}
