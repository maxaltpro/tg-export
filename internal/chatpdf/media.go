package chatpdf

import (
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif" // decoders for inline pictures
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"maxalt.pro/tg-export/internal/pdf"
)

const (
	maxPhotoHeight   = 330.0
	maxStickerSide   = 130.0
	maxRoundSide     = 150.0
	maxDecodedPixels = 1600 // longest side of re-encoded (non-JPEG) images
	cardHeight       = 36.0
)

// skipped reports a placeholder path written for files not exported, such
// as "(File not included. Change data exporting settings to download.)".
func skipped(path string) bool { return path == "" || strings.HasPrefix(path, "(") }

func (r *renderer) absPath(rel string) (string, bool) {
	if skipped(rel) {
		return "", false
	}
	abs := filepath.Join(r.dir, filepath.FromSlash(rel))
	st, err := os.Stat(abs)
	if err != nil || st.IsDir() {
		return "", false
	}
	return abs, true
}

// image loads (once) an image file of the export.
func (r *renderer) image(rel string) *pdf.Image {
	if img, ok := r.images[rel]; ok {
		return img
	}
	abs, ok := r.absPath(rel)
	if !ok {
		r.images[rel] = nil
		return nil
	}
	img, err := r.loadImage(abs)
	if err != nil {
		r.opts.Warn("cannot draw %s: %v", rel, err)
	}
	r.images[rel] = img
	return img
}

func (r *renderer) loadImage(abs string) (*pdf.Image, error) {
	f, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	cfg, format, err := image.DecodeConfig(f)
	f.Close()
	if err != nil {
		return nil, err
	}
	if format == "jpeg" {
		return r.w.AddJPEGFile(abs)
	}
	if cfg.Width*cfg.Height > 40_000_000 {
		return nil, fmt.Errorf("image too large (%dx%d)", cfg.Width, cfg.Height)
	}
	f, err = os.Open(abs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	if long := max(b.Dx(), b.Dy()); long > maxDecodedPixels {
		scale := float64(maxDecodedPixels) / float64(long)
		dst := image.NewNRGBA(image.Rect(0, 0, max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale))))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
		src = dst
	}
	return r.w.AddImage(src)
}

// attachment embeds a file once and returns it, or nil.
func (r *renderer) attachment(rel, name, mime string) *pdf.EmbeddedFile {
	if !r.opts.Attach {
		return nil
	}
	if a, ok := r.attached[rel]; ok {
		return a
	}
	abs, ok := r.absPath(rel)
	if !ok {
		return nil
	}
	if r.opts.MaxAttachSize > 0 {
		if st, err := os.Stat(abs); err == nil && st.Size() > r.opts.MaxAttachSize {
			r.attached[rel] = nil
			return nil
		}
	}
	if name == "" {
		name = filepath.Base(abs)
	}
	a, err := r.w.EmbedFile(abs, rel, mime, name)
	if err != nil {
		r.opts.Warn("cannot attach %s: %v", rel, err)
		a = nil
	}
	r.attached[rel] = a
	return a
}

// imageRow draws a picture scaled to fit the bubble.
func (r *renderer) imageRow(img *pdf.Image, maxW, maxH float64, round bool, overlay func(p *pdf.Page, x, y, w, h float64)) row {
	maxH = min(maxH, r.bottom()-marginTop-40)
	nw, nh := float64(img.Width)*0.75, float64(img.Height)*0.75
	w, h := fit(nw, nh, min(maxW, max(nw, 120)), maxH)
	return row{h: h, w: w, draw: func(p *pdf.Page, x, y, _ float64) {
		p.Save()
		radius := 5.0
		if round {
			radius = w / 2
		}
		p.ClipRoundRect(x, y, w, h, radius)
		p.Image(img, x, y, w, h)
		p.Restore()
		if overlay != nil {
			overlay(p, x, y, w, h)
		}
	}}
}

// playOverlay draws a play button and an optional label on a video preview.
func (r *renderer) playOverlay(label string) func(p *pdf.Page, x, y, w, h float64) {
	return func(p *pdf.Page, x, y, w, h float64) {
		cx, cy := x+w/2, y+h/2
		p.SetAlpha(0.55)
		p.SetFill(pdf.RGB(0, 0, 0))
		p.Circle(cx, cy, 15, true)
		if label != "" {
			st := r.style(7.5)
			lw := r.fs.measure(label, st) + 8
			p.RoundRect(x+5, y+5, lw, 13, 6, true)
		}
		p.SetAlpha(1)
		p.SetFill(colWhite)
		p.Polygon(cx-5, cy-8, cx-5, cy+8, cx+8, cy)
		if label != "" {
			st := r.style(7.5)
			st.Color = colWhite
			r.drawTextOn(p, label, st, x+9, y+14.5)
		}
	}
}

// cardRow draws a file card: an icon, a title, a subtitle and, when the file
// is embedded, a paperclip attachment annotation.
func (r *renderer) cardRow(icon, title, subtitle string, att *pdf.EmbeddedFile, accent pdf.Color, maxW float64) row {
	ts := r.style(9.5)
	ts.Bold = true
	ss := r.style(8)
	ss.Color = colMuted
	textW := maxW - cardHeight - 22
	title = r.fs.truncateText(title, ts, textW)
	subtitle = r.fs.truncateText(subtitle, ss, textW)
	w := cardHeight + 8 + max(r.fs.measure(title, ts), r.fs.measure(subtitle, ss))
	if att != nil {
		w += 16
	}
	return row{h: cardHeight + 2, w: min(maxW, w), draw: func(p *pdf.Page, x, y, width float64) {
		p.SetFill(accent)
		p.Circle(x+cardHeight/2, y+1+cardHeight/2, cardHeight/2, true)
		is := r.style(14)
		is.Color = colWhite
		iw := r.fs.measure(icon, is)
		r.drawTextOn(p, icon, is, x+cardHeight/2-iw/2, y+1+cardHeight/2+5)
		r.drawTextOn(p, title, ts, x+cardHeight+8, y+15)
		r.drawTextOn(p, subtitle, ss, x+cardHeight+8, y+28)
		if att != nil {
			p.FileAttachment(x+min(width, w)-pdf.AttachmentIconSize, y+5, att, title)
		}
	}}
}

func joinNonEmpty(sep string, parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

func notIncluded(path string) string {
	switch {
	case strings.HasPrefix(path, "(File not included"):
		return "not included in export"
	case strings.HasPrefix(path, "(File exceeds"):
		return "too large, not included in export"
	case strings.HasPrefix(path, "(File unavailable"):
		return "unavailable"
	}
	return ""
}

// mediaRows renders the attachment of a message. isSticker reports content
// drawn without a bubble.
func (r *renderer) mediaRows(m *Message, width float64) (rows []row, isSticker bool) {
	accent := peerColor(m.FromID)
	switch {
	case m.Photo != "":
		if img := r.image(m.Photo); img != nil {
			return []row{r.imageRow(img, width, maxPhotoHeight, false, nil)}, false
		}
		return []row{r.cardRow("🖼", "Photo", notIncluded(m.Photo), nil, colMuted, width)}, false

	case m.MediaType == "sticker":
		path := m.File
		if !isImageFile(path) {
			path = m.Thumbnail
		}
		if img := r.image(path); img != nil {
			return []row{r.imageRow(img, maxStickerSide, maxStickerSide, false, nil)}, true
		}
		label := strings.TrimSpace(m.StickerEmoji + " Sticker")
		return []row{r.cardRow("☺", label, notIncluded(m.File), r.attachment(m.File, m.FileName, m.MimeType), colMuted, width)}, false

	case m.MediaType == "video_message":
		att := r.attachment(m.File, m.FileName, m.MimeType)
		if img := r.image(m.Thumbnail); img != nil {
			rows = append(rows, r.imageRow(img, maxRoundSide, maxRoundSide, true, r.playOverlay("")))
			rows = append(rows, spacer(3))
		}
		sub := joinNonEmpty(" · ", formatDuration(m.Duration), sizeOrNote(m))
		rows = append(rows, r.cardRow("●", "Video message", sub, att, accent, width))
		return rows, false

	case m.MediaType == "video_file" || m.MediaType == "animation":
		att := r.attachment(m.File, m.FileName, m.MimeType)
		label := formatDuration(m.Duration)
		kind := "Video"
		if m.MediaType == "animation" {
			label, kind = "GIF", "GIF"
		}
		if img := r.image(m.Thumbnail); img != nil {
			rows = append(rows, r.imageRow(img, width, maxPhotoHeight, false, r.playOverlay(label)))
			rows = append(rows, spacer(3))
		}
		title := m.FileName
		if title == "" {
			title = kind
		}
		sub := joinNonEmpty(" · ", kind, durationIf(m.Duration), sizeOrNote(m))
		rows = append(rows, r.cardRow("▶", title, sub, att, accent, width))
		return rows, false

	case m.MediaType == "voice_message":
		att := r.attachment(m.File, m.FileName, m.MimeType)
		sub := joinNonEmpty(" · ", formatDuration(m.Duration), sizeOrNote(m))
		return []row{r.cardRow("🎤", "Voice message", sub, att, accent, width)}, false

	case m.MediaType == "audio_file":
		att := r.attachment(m.File, m.FileName, m.MimeType)
		title := joinNonEmpty(" — ", m.Performer, m.Title)
		if title == "" {
			title = m.FileName
		}
		if title == "" {
			title = "Audio"
		}
		sub := joinNonEmpty(" · ", durationIf(m.Duration), sizeOrNote(m))
		return []row{r.cardRow("♫", title, sub, att, accent, width)}, false

	case m.File != "":
		att := r.attachment(m.File, m.FileName, m.MimeType)
		if isImageFile(m.File) && m.FileSize < 20<<20 {
			if img := r.image(m.File); img != nil {
				rows = append(rows, r.imageRow(img, width, maxPhotoHeight, false, nil), spacer(3))
			}
		}
		title := m.FileName
		if title == "" {
			title = filepath.Base(m.File)
			if skipped(m.File) {
				title = "File"
			}
		}
		rows = append(rows, r.cardRow("🗎", title, sizeOrNote(m), att, accent, width))
		return rows, false

	case m.ContactInfo != nil:
		c := m.ContactInfo
		name := joinNonEmpty(" ", c.FirstName, c.LastName)
		att := r.attachment(m.ContactVCard, "", "text/vcard")
		return []row{r.cardRow("👤", name, c.PhoneNumber, att, accent, width)}, false

	case m.LocationInfo != nil:
		l := m.LocationInfo
		title := "Location"
		if m.LivePeriod > 0 {
			title = "Live location"
		}
		if m.PlaceName != "" {
			title = m.PlaceName
		}
		coords := fmt.Sprintf("%.6f, %.6f", l.Latitude, l.Longitude)
		sub := joinNonEmpty(" · ", m.Address, coords)
		card := r.cardRow("📍", title, sub, nil, accent, width)
		url := fmt.Sprintf("https://www.openstreetmap.org/?mlat=%.6f&mlon=%.6f#map=16/%.6f/%.6f", l.Latitude, l.Longitude, l.Latitude, l.Longitude)
		draw := card.draw
		card.draw = func(p *pdf.Page, x, y, w float64) {
			draw(p, x, y, w)
			p.LinkURI(x, y, card.w, card.h, url)
		}
		return []row{card}, false

	case m.PlaceName != "":
		return []row{r.cardRow("📍", m.PlaceName, m.Address, nil, accent, width)}, false

	case m.Poll != nil:
		return r.pollRows(m.Poll, width, accent), false

	case m.TodoList != nil:
		return r.todoRows(m.TodoList, width), false

	case m.GameTitle != "":
		return []row{r.cardRow("🎮", m.GameTitle, m.GameDescription, nil, accent, width)}, false

	case m.Invoice != "":
		var inv struct {
			Title       string `json:"title"`
			Description string `json:"description"`
			Amount      int64  `json:"amount"`
			Currency    string `json:"currency"`
		}
		_ = json.Unmarshal([]byte(m.Invoice), &inv)
		sub := joinNonEmpty(" · ", inv.Description, fmt.Sprintf("%.2f %s", float64(inv.Amount)/100, inv.Currency))
		return []row{r.cardRow("🧾", joinNonEmpty("", inv.Title, "Invoice"), sub, nil, accent, width)}, false

	case m.PaidStars > 0:
		return []row{r.cardRow("⭐", "Paid media", fmt.Sprintf("%d stars", m.PaidStars), nil, accent, width)}, false
	}
	return nil, false
}

func isImageFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp":
		return !skipped(path)
	}
	return false
}

func durationIf(sec int) string {
	if sec <= 0 {
		return ""
	}
	return formatDuration(sec)
}

func sizeOrNote(m *Message) string {
	if note := notIncluded(m.File); note != "" {
		if m.FileSize > 0 {
			return formatSize(m.FileSize) + ", " + note
		}
		return note
	}
	if m.FileSize > 0 {
		return formatSize(m.FileSize)
	}
	return ""
}

func (r *renderer) pollRows(poll *Poll, width float64, accent pdf.Color) []row {
	head := r.style(8)
	head.Color = colMuted
	q := r.style(bodySize)
	q.Bold = true
	label := "Poll"
	if poll.Closed {
		label = "Final results"
	}
	rows := r.textRows([]Span{{Text: label, Style: head}}, width)
	rows = append(rows, r.textRows([]Span{{Text: rawText(poll.Question), Style: q}}, width)...)
	rows = append(rows, spacer(3))
	total := poll.TotalVoters
	for _, a := range poll.Answers {
		pct := 0
		if total > 0 {
			pct = a.Voters * 100 / total
		}
		text := fmt.Sprintf("%d%%  %s", pct, rawText(a.Text))
		if a.Chosen {
			text += "  ✓"
		}
		rows = append(rows, r.textRows([]Span{{Text: text, Style: r.style(9)}}, width)...)
		frac := float64(pct) / 100
		rows = append(rows, row{h: 7, w: min(width, 220), draw: func(p *pdf.Page, x, y, w float64) {
			p.SetFill(colRule)
			p.RoundRect(x, y+1, w, 3, 1.5, true)
			if frac > 0 {
				p.SetFill(accent)
				p.RoundRect(x, y+1, max(3, w*frac), 3, 1.5, true)
			}
		}})
	}
	rows = append(rows, r.textRows([]Span{{Text: plural(total, "vote", "votes"), Style: head}}, width)...)
	return rows
}

func (r *renderer) todoRows(todo *Todo, width float64) []row {
	head := r.style(bodySize)
	head.Bold = true
	rows := r.textRows([]Span{{Text: rawText(todo.Title), Style: head}}, width)
	for _, item := range todo.Answers {
		rows = append(rows, r.textRows([]Span{{Text: "☐  " + rawText(item.Text), Style: r.style(9.5)}}, width)...)
	}
	return rows
}
