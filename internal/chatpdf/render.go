// Package chatpdf converts Telegram Desktop JSON exports into self-contained
// PDF documents: messages are laid out as chat bubbles, pictures are drawn
// inline, and other media (videos, voice messages, documents…) are embedded
// as PDF file attachments, so the PDF alone preserves the whole chat.
package chatpdf

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"maxalt.pro/tg-export/internal/assets"
	"maxalt.pro/tg-export/internal/pdf"
)

// Page sizes in points.
var (
	PageA4     = [2]float64{595.28, 841.89}
	PageLetter = [2]float64{612, 792}
)

// Options configure the conversion.
type Options struct {
	PageSize      [2]float64
	Attach        bool  // embed non-image media as attachments
	MaxAttachSize int64 // skip larger attachments (0 = no limit)
	ExtraFonts    [][]byte
	// SelfID marks messages from this peer (e.g. "user123") as outgoing.
	// For personal chats it is detected automatically.
	SelfID   string
	Creator  string
	Progress func(done, total int)
	Warn     func(format string, args ...any)
}

// Summary describes a chat found in an export.
type Summary struct {
	Info         ChatInfo
	Messages     int
	First, Last  time.Time
	replyTargets map[int64]bool
}

// Scan reads an export and summarizes its chats (first pass).
func Scan(exportDir string) ([]*Summary, error) {
	var list []*Summary
	err := WalkFile(filepath.Join(exportDir, "result.json"), func(info ChatInfo, msgs *MessageReader) error {
		s := &Summary{Info: info, replyTargets: map[int64]bool{}}
		for {
			m, err := msgs.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return err
			}
			s.Messages++
			if t, ok := parseDate(m.Date); ok {
				if s.First.IsZero() {
					s.First = t
				}
				s.Last = t
			}
			if m.ReplyToMessageID != 0 && m.ReplyToPeerID == "" {
				s.replyTargets[m.ReplyToMessageID] = true
			}
			if m.Type == "service" && m.Action == "pin_message" {
				if id, err := strconv.ParseInt(m.Field("message_id"), 10, 64); err == nil {
					s.replyTargets[id] = true
				}
			}
		}
		list = append(list, s)
		return nil
	})
	return list, err
}

func parseDate(s string) (time.Time, bool) {
	t, err := time.ParseInLocation("2006-01-02T15:04:05", s, time.UTC)
	return t, err == nil
}

// Convert renders one chat of the export into a PDF file at outPath.
func Convert(exportDir string, chat *Summary, outPath string, opts Options) (err error) {
	if opts.PageSize[0] == 0 {
		opts.PageSize = PageA4
	}
	if opts.Warn == nil {
		opts.Warn = func(string, ...any) {}
	}
	tmp := outPath + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(tmp)
		}
	}()

	title := chat.Info.Name
	if title == "" {
		title = KindLabel(chat.Info.Type)
	}
	w := pdf.New(f, pdf.Info{
		Title:    title,
		Subject:  "Telegram chat export",
		Creator:  opts.Creator,
		Producer: opts.Creator,
	})
	fs, err := loadFonts(w, opts.ExtraFonts)
	if err != nil {
		return err
	}
	r := newRenderer(w, fs, exportDir, chat, opts)
	r.begin()
	err = WalkFile(filepath.Join(exportDir, "result.json"), func(info ChatInfo, msgs *MessageReader) error {
		if info.Index != chat.Info.Index {
			return nil
		}
		for {
			m, err := msgs.Next()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			r.message(m)
			r.done++
			if opts.Progress != nil && (r.done%200 == 0 || r.done == chat.Messages) {
				opts.Progress(r.done, chat.Messages)
			}
		}
	})
	if err != nil {
		return err
	}
	r.end()
	if err := w.Close(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, outPath)
}

func loadFonts(w *pdf.Writer, extra [][]byte) (*FontSet, error) {
	add := func(data []byte) (*pdf.Font, error) { return w.AddFont(data) }
	var (
		fs  FontSet
		err error
	)
	for _, item := range []struct {
		dst  **pdf.Font
		data func() []byte
	}{
		{&fs.Regular, assets.SansRegular}, {&fs.Bold, assets.SansBold},
		{&fs.Italic, assets.SansItalic}, {&fs.BoldItalic, assets.SansBoldItalic},
		{&fs.Mono, assets.Mono}, {&fs.Emoji, assets.Emoji},
	} {
		if *item.dst, err = add(item.data()); err != nil {
			return nil, err
		}
	}
	for _, data := range extra {
		f, err := add(data)
		if err != nil {
			return nil, fmt.Errorf("extra font: %w", err)
		}
		fs.Fallbacks = append(fs.Fallbacks, f)
	}
	for _, data := range []func() []byte{assets.Symbols2, assets.Symbols} {
		f, err := add(data())
		if err != nil {
			return nil, err
		}
		fs.Fallbacks = append(fs.Fallbacks, f)
	}
	return &fs, nil
}

// Layout constants (points).
const (
	marginX      = 36.0
	marginTop    = 40.0
	marginBottom = 46.0
	bubblePadX   = 8.0
	bubblePadY   = 6.0
	bubbleRadius = 9.0
	bodySize     = 10.0
	leading      = 1.18
)

// Colors.
var (
	colText      = pdf.RGB(0x1F, 0x23, 0x28)
	colMuted     = pdf.RGB(0x70, 0x7A, 0x86)
	colLink      = pdf.RGB(0x16, 0x7B, 0xC6)
	colInBubble  = pdf.RGB(0xF0, 0xF2, 0xF5)
	colOutBubble = pdf.RGB(0xE1, 0xF3, 0xD2)
	colService   = pdf.RGB(0xE7, 0xEB, 0xEF)
	colCodeBack  = pdf.RGB(0xE3, 0xE7, 0xEC)
	colSpoiler   = pdf.RGB(0xD5, 0xD9, 0xDE)
	colRule      = pdf.RGB(0xD0, 0xD5, 0xDB)
	colCard      = pdf.RGB(0xFF, 0xFF, 0xFF)
	colWhite     = pdf.RGB(0xFF, 0xFF, 0xFF)
)

// peerColors are Telegram's name colors.
var peerColors = []pdf.Color{
	pdf.RGB(0xCC, 0x50, 0x49), // red
	pdf.RGB(0xD6, 0x77, 0x22), // orange
	pdf.RGB(0x95, 0x5C, 0xDB), // violet
	pdf.RGB(0x40, 0xA9, 0x20), // green
	pdf.RGB(0x30, 0x9E, 0xBA), // cyan
	pdf.RGB(0x36, 0x8A, 0xD1), // blue
	pdf.RGB(0xC7, 0x50, 0x8B), // pink
}

func peerColor(peerID string) pdf.Color {
	digits := strings.TrimLeft(peerID, "abcdefghijklmnopqrstuvwxyz")
	id, _ := strconv.ParseInt(digits, 10, 64)
	if id < 0 {
		id = -id
	}
	order := []int{0, 7, 4, 1, 6, 3, 5}
	return peerColors[order[id%7]%len(peerColors)]
}

type snippet struct {
	sender string
	color  pdf.Color
	text   string
}

type renderer struct {
	w    *pdf.Writer
	fs   *FontSet
	dir  string
	chat *Summary
	opts Options

	page          *pdf.Page
	pageW, pageH  float64
	y             float64
	contentW      float64
	bubbleMax     float64
	pageHasBlocks bool

	selfID   string
	done     int
	snippets map[int64]snippet
	images   map[string]*pdf.Image
	attached map[string]*pdf.EmbeddedFile

	lastDay    string
	pendingDay time.Time
	lastYear   string
	lastMonth  string
	lastSender string
	lastTime   time.Time
	lastKind   string
}

func newRenderer(w *pdf.Writer, fs *FontSet, dir string, chat *Summary, opts Options) *renderer {
	r := &renderer{
		w: w, fs: fs, dir: dir, chat: chat, opts: opts,
		pageW: opts.PageSize[0], pageH: opts.PageSize[1],
		snippets: map[int64]snippet{},
		images:   map[string]*pdf.Image{},
		attached: map[string]*pdf.EmbeddedFile{},
		selfID:   opts.SelfID,
	}
	r.contentW = r.pageW - 2*marginX
	r.bubbleMax = r.contentW * 0.8
	return r
}

func (r *renderer) style(size float64) Style { return Style{Size: size, Color: colText} }

func (r *renderer) newPage() {
	if r.page != nil {
		r.page.Close()
	}
	r.page = r.w.NewPage(r.pageW, r.pageH)
	r.y = marginTop
	r.pageHasBlocks = false
	// Footer.
	foot := r.style(7.5)
	foot.Color = colMuted
	num := strconv.Itoa(r.page.Number())
	r.drawText(num, foot, r.pageW-marginX-r.fs.measure(num, foot), r.pageH-24)
	title := r.chat.Info.Name
	if title == "" {
		title = KindLabel(r.chat.Info.Type)
	}
	name := r.fs.truncateText(title, foot, r.contentW*0.7)
	r.drawText(name, foot, marginX, r.pageH-24)
}

func (r *renderer) bottom() float64 { return r.pageH - marginBottom }

func (r *renderer) drawText(text string, st Style, x, baseline float64) float64 {
	lines := r.fs.Layout([]Span{{Text: text, Style: st}}, 1e9)
	if len(lines) == 0 {
		return 0
	}
	drawLine(r.page, &lines[0], x, baseline)
	return lines[0].Width
}

func (r *renderer) begin() {
	r.newPage()
	info := r.chat.Info
	titleStyle := r.style(18)
	titleStyle.Bold = true
	name := info.Name
	if name == "" {
		name = KindLabel(info.Type)
	}
	for _, l := range r.fs.Layout([]Span{{Text: name, Style: titleStyle}}, r.contentW) {
		r.y += l.Ascent
		drawLine(r.page, &l, marginX, r.y)
		r.y += l.Descent + 2
	}
	sub := r.style(9)
	sub.Color = colMuted
	parts := []string{KindLabel(info.Type)}
	parts = append(parts, plural(r.chat.Messages, "message", "messages"))
	if !r.chat.First.IsZero() {
		parts = append(parts, formatDay(r.chat.First)+" – "+formatDay(r.chat.Last))
	}
	for _, text := range []string{
		strings.Join(parts, "  ·  "),
		"Exported from Telegram · converted " + time.Now().Format("2 January 2006"),
	} {
		for _, l := range r.fs.Layout([]Span{{Text: text, Style: sub}}, r.contentW) {
			r.y += l.Ascent + 2
			drawLine(r.page, &l, marginX, r.y)
			r.y += l.Descent
		}
	}
	r.y += 8
	r.page.SetStroke(colRule)
	r.page.SetLineWidth(0.6)
	r.page.Line(marginX, r.y, r.pageW-marginX, r.y)
	r.y += 12

	if info.Type == "personal_chat" && r.selfID == "" {
		r.selfID = "*not user" + strconv.FormatInt(info.ID, 10)
	}
	if info.Type == "saved_messages" && r.selfID == "" {
		r.selfID = "*all"
	}
}

func (r *renderer) end() {
	if r.done == 0 {
		st := r.style(10)
		st.Color = colMuted
		r.drawText("No messages.", st, marginX, r.y+12)
	}
	r.page.Close()
}

func (r *renderer) isOutgoing(m *Message) bool {
	switch {
	case r.selfID == "*all":
		return true
	case strings.HasPrefix(r.selfID, "*not "):
		return m.FromID != "" && m.FromID != strings.TrimPrefix(r.selfID, "*not ")
	}
	return r.selfID != "" && m.FromID == r.selfID
}

// message renders one message.
func (r *renderer) message(m *Message) {
	t, _ := parseDate(m.Date)
	r.daySeparator(t)
	switch m.Type {
	case "service":
		r.service(m, t)
		r.lastSender, r.lastKind = "", "service"
	case "unsupported":
		r.serviceText("Unsupported message", m.ID, nil)
		r.lastSender, r.lastKind = "", "service"
	default:
		r.bubble(m, t)
		r.lastSender, r.lastKind = m.FromID, "message"
	}
	r.lastTime = t
}

// daySeparator schedules a date pill before the next block when the day
// changes. It is drawn by reserve, together with that block, so it is never
// left alone at the bottom of a page.
func (r *renderer) daySeparator(t time.Time) {
	if t.IsZero() {
		return
	}
	day := t.Format("2006-01-02")
	if day == r.lastDay {
		return
	}
	r.lastDay = day
	r.lastSender = ""
	r.pendingDay = t
}

const (
	separatorH   = 17.0
	separatorGap = 8.0
	// Blocks up to this height are moved to the next page as a whole
	// rather than split.
	keepTogether = 160.0
)

// reserve prepares room for a block: it starts a new page when the first
// need points of the block (plus a pending date pill) don't fit, draws the
// pending date pill, and adds gap above the block unless at the top of a
// page.
func (r *renderer) reserve(gap, need float64) {
	sep := 0.0
	if !r.pendingDay.IsZero() {
		sep = separatorH + 2*separatorGap
	}
	if r.y+sep+gap+need > r.bottom() && r.pageHasBlocks {
		r.newPage()
	}
	if !r.pendingDay.IsZero() {
		r.drawSeparator(r.pendingDay)
		r.pendingDay = time.Time{}
	}
	if r.pageHasBlocks {
		r.y += gap
	}
}

func (r *renderer) drawSeparator(t time.Time) {
	st := r.style(8.5)
	st.Bold = true
	st.Color = colMuted
	label := formatDay(t)
	w := r.fs.measure(label, st) + 20
	h := separatorH
	gap := separatorGap
	if r.pageHasBlocks {
		r.y += gap
	}
	x := (r.pageW - w) / 2
	r.page.SetFill(colService)
	r.page.RoundRect(x, r.y, w, h, h/2, true)
	r.drawText(label, st, x+10, r.y+12)

	year, month := t.Format("2006"), t.Format("January 2006")
	if year != r.lastYear {
		r.w.AddOutline(year, 0, r.page, r.y-gap)
		r.lastYear = year
	}
	if month != r.lastMonth {
		r.w.AddOutline(month, 1, r.page, r.y-gap)
		r.lastMonth = month
	}
	r.y += h + gap
	r.pageHasBlocks = true
}

// row is a horizontal strip of bubble content.
type row struct {
	h    float64
	w    float64 // natural width
	draw func(p *pdf.Page, x, y, width float64)
}

func spacer(h float64) row { return row{h: h, draw: func(*pdf.Page, float64, float64, float64) {}} }

// place lays out rows as a block, splitting it across pages when needed.
// With back set, rows are drawn on a rounded bubble background.
func (r *renderer) place(rows []row, right bool, back *pdf.Color, padX, padY, gap float64, anchor string, minW float64) {
	if len(rows) == 0 {
		return
	}
	total := 2 * padY
	for _, rw := range rows {
		total += rw.h
	}
	need := rows[0].h + 2*padY
	if total <= keepTogether {
		need = total
	}
	r.reserve(gap, need)

	inner := minW
	for _, rw := range rows {
		inner = max(inner, rw.w)
	}
	inner = min(inner, r.bubbleMax-2*padX)
	bw := inner + 2*padX
	x := marginX
	if right {
		x = r.pageW - marginX - bw
	}
	for i := 0; i < len(rows); {
		top := padY
		if i > 0 {
			top = padY / 2
		}
		avail := r.bottom() - r.y
		h := top
		j := i
		for j < len(rows) {
			bottom := padY / 2
			if j == len(rows)-1 {
				bottom = padY
			}
			if h+rows[j].h+bottom > avail {
				break
			}
			h += rows[j].h
			j++
		}
		if j == i {
			if r.pageHasBlocks {
				r.newPage()
				continue
			}
			h += rows[i].h // taller than a page: let it overflow
			j = i + 1
		}
		bottom := padY / 2
		if j == len(rows) {
			bottom = padY
		}
		h += bottom
		if back != nil {
			r.page.SetFill(*back)
			r.page.RoundRect(x, r.y, bw, h, bubbleRadius, true)
		}
		if anchor != "" && i == 0 {
			r.page.Dest(anchor, r.y-4)
		}
		yy := r.y + top
		for k := i; k < j; k++ {
			rows[k].draw(r.page, x+padX, yy, inner)
			yy += rows[k].h
		}
		r.y += h
		r.pageHasBlocks = true
		i = j
		if i < len(rows) {
			r.newPage()
		}
	}
}

// textRows lays out spans into one row per line.
func (r *renderer) textRows(spans []Span, width float64) []row {
	var rows []row
	for _, l := range r.fs.Layout(spans, width) {
		line := l
		h := line.Height(leading)
		rows = append(rows, row{h: h, w: line.Width, draw: func(p *pdf.Page, x, y, _ float64) {
			drawLine(p, &line, x, y+line.Ascent*leading)
		}})
	}
	return rows
}

func destName(id int64) string { return "m" + strconv.FormatInt(id, 10) }

func formatDay(t time.Time) string { return t.Format("2 January 2006") }

func plural(n int, one, many string) string {
	s := groupDigits(n)
	if n == 1 {
		return s + " " + one
	}
	return s + " " + many
}

func groupDigits(n int) string {
	s := strconv.Itoa(n)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// KindLabel returns a human-readable name of an export chat type.
func KindLabel(kind string) string {
	switch kind {
	case "saved_messages":
		return "Saved Messages"
	case "replies":
		return "Replies"
	case "verification_codes":
		return "Verification Codes"
	case "personal_chat":
		return "Personal chat"
	case "bot_chat":
		return "Bot chat"
	case "private_group":
		return "Private group"
	case "private_supergroup":
		return "Private supergroup"
	case "public_supergroup":
		return "Public supergroup"
	case "private_channel":
		return "Private channel"
	case "public_channel":
		return "Public channel"
	}
	return "Chat"
}

func formatSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func formatDuration(sec int) string {
	if sec >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", sec/3600, sec/60%60, sec%60)
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}
