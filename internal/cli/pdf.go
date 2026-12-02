package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"maxalt.pro/tg-export/internal/chatpdf"
	"maxalt.pro/tg-export/internal/ui"
)

type pdfFlags struct {
	output    string
	page      string
	attach    bool
	maxAttach int64
	fonts     []string
	self      string
}

var pdfCommand = command{
	name:    "pdf",
	summary: "Convert an export to PDF",
	usage: `
Usage: tg-export pdf [flags] EXPORT_DIR...

Converts Telegram Desktop JSON exports (made by "tg-export export" or by
Telegram Desktop itself, single-chat or full account exports) into
self-contained PDF files: messages are laid out as chat bubbles, photos and
stickers are drawn inline, and other media (videos, voice messages, music,
documents) are embedded into the PDF as file attachments, so the PDF alone
preserves the chat. Replies link to the quoted message; the outline
(bookmarks) has an entry for every month.

By default the PDF of a single-chat export is written next to its directory
(ChatExport_2026-01-31 → ChatExport_2026-01-31.pdf); chats of a full
account export are written into its directory. PDF paths are printed to
stdout.

Flags:
  -o, --output PATH          output file (one chat) or directory (several)
  --page SIZE                page size: a4 or letter (default a4)
  --no-attachments           do not embed media files (smaller PDF)
  --max-attachment-size SIZE do not embed files larger than SIZE (e.g. 100M)
  --font FILE                additional TrueType fallback font, e.g. for
                             CJK or other scripts (repeatable)
  --self ID                  your user ID: draws your messages on the right
                             in group chats (detected for personal chats)
`,
	flags: func(fs *flag.FlagSet) func(*env, []string) error {
		f := pdfFlags{}
		fs.StringVar(&f.output, "o", "", "")
		fs.StringVar(&f.output, "output", "", "")
		fs.StringVar(&f.page, "page", "a4", "")
		noAttach := fs.Bool("no-attachments", false, "")
		maxAttach := fs.String("max-attachment-size", "", "")
		fs.Var((*stringList)(&f.fonts), "font", "")
		fs.StringVar(&f.self, "self", "", "")
		return func(e *env, args []string) error {
			if len(args) == 0 {
				return usageError("no export directory given")
			}
			f.attach = !*noAttach
			if *maxAttach != "" {
				v, err := parseSize(*maxAttach)
				if err != nil {
					return usageError("--max-attachment-size: %v", err)
				}
				f.maxAttach = v
			}
			if f.page != "a4" && f.page != "letter" {
				return usageError("--page must be a4 or letter")
			}
			return convertDirs(e, args, f)
		}
	},
}

func convertDirs(e *env, dirs []string, f pdfFlags) error {
	var extraFonts [][]byte
	for _, path := range f.fonts {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		extraFonts = append(extraFonts, data)
	}
	self := strings.TrimSpace(f.self)
	if self != "" && !strings.HasPrefix(self, "user") {
		if _, err := strconv.ParseInt(self, 10, 64); err != nil {
			return usageError("--self must be a numeric user ID")
		}
		self = "user" + self
	}
	page := chatpdf.PageA4
	if f.page == "letter" {
		page = chatpdf.PageLetter
	}

	type job struct {
		dir   string
		chat  *chatpdf.Summary
		multi bool
	}
	var jobs []job
	for _, d := range dirs {
		dir, err := filepath.Abs(d)
		if err != nil {
			return err
		}
		if st, err := os.Stat(dir); err == nil && !st.IsDir() && filepath.Base(dir) == "result.json" {
			dir = filepath.Dir(dir)
		}
		e.ui.Debug("scanning %s", dir)
		chats, err := chatpdf.Scan(dir)
		if err != nil {
			return fmt.Errorf("%s: %w", d, err)
		}
		for _, c := range chats {
			jobs = append(jobs, job{dir: dir, chat: c, multi: len(chats) > 1})
		}
	}
	outputIsDir := len(jobs) > 1
	if f.output != "" && outputIsDir {
		if err := os.MkdirAll(f.output, 0o755); err != nil {
			return err
		}
	}

	used := map[string]bool{}
	for _, j := range jobs {
		out := outputPath(f.output, outputIsDir, j.dir, j.chat, j.multi, used)
		name := j.chat.Info.Name
		if name == "" {
			name = chatpdf.KindLabel(j.chat.Info.Type)
		}
		e.ui.Step("converting %s (%d messages) → %s", e.ui.Bold(name), j.chat.Messages, out)
		start := time.Now()
		err := chatpdf.Convert(j.dir, j.chat, out, chatpdf.Options{
			PageSize:      page,
			Attach:        f.attach,
			MaxAttachSize: f.maxAttach,
			ExtraFonts:    extraFonts,
			SelfID:        self,
			Creator:       "tg-export " + Version,
			Progress: func(done, total int) {
				pct := 100
				if total > 0 {
					pct = done * 100 / total
				}
				e.ui.Progress("[%3d%%] %d/%d messages", pct, done, total)
			},
			Warn: func(format string, args ...any) { e.ui.Warn(format, args...) },
		})
		e.ui.EndProgress()
		if err != nil {
			return fmt.Errorf("convert %s: %w", j.dir, err)
		}
		size := ""
		if st, err := os.Stat(out); err == nil {
			size = ui.FormatBytes(st.Size())
		}
		e.ui.Success("wrote %s (%s) in %s", out, size, time.Since(start).Round(100*time.Millisecond))
		e.ui.Data("%s", out)
	}
	return nil
}

func outputPath(output string, outputIsDir bool, dir string, chat *chatpdf.Summary, multi bool, used map[string]bool) string {
	var path string
	switch {
	case output != "" && !outputIsDir:
		path = output
	case output != "":
		path = filepath.Join(output, pdfFileName(chat, filepath.Base(dir), multi))
	case multi:
		path = filepath.Join(dir, pdfFileName(chat, "", true))
	default:
		path = dir + ".pdf"
	}
	abs, err := filepath.Abs(path)
	if err == nil {
		path = abs
	}
	base := strings.TrimSuffix(path, ".pdf")
	for i := 2; used[path]; i++ {
		path = fmt.Sprintf("%s (%d).pdf", base, i)
	}
	used[path] = true
	return path
}

func pdfFileName(chat *chatpdf.Summary, prefix string, multi bool) string {
	name := chat.Info.Name
	if name == "" {
		name = chatpdf.KindLabel(chat.Info.Type)
	}
	clean := strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|':
			return '_'
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, name)
	clean = strings.TrimSpace(clean)
	if len(clean) > 80 {
		clean = string([]rune(clean)[:60])
	}
	parts := []string{}
	if prefix != "" {
		parts = append(parts, prefix)
	}
	if multi {
		parts = append(parts, fmt.Sprintf("%03d", chat.Info.Index+1))
	}
	parts = append(parts, clean)
	return strings.Join(parts, " - ") + ".pdf"
}
