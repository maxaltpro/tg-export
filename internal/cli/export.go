package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"

	"maxalt.pro/tg-export/internal/export"
	"maxalt.pro/tg-export/internal/tgclient"
	"maxalt.pro/tg-export/internal/ui"
)

var exportCommand = command{
	name:    "export",
	summary: "Export chats",
	usage: `
Usage: tg-export export [flags] CHAT...
       tg-export export --resume EXPORT_DIR...

Exports chats in the JSON format of Telegram Desktop ("Export chat history"
→ Machine-readable JSON): a result.json file plus media folders (photos/,
files/, video_files/, voice_messages/, round_video_messages/, stickers/,
animations/, contacts/).

CHAT is a chat ID from "tg-export chats", user123/chat123/channel123,
@username, a t.me link, or "me" for Saved Messages. "-" reads chats from
stdin, one per line (the first tab-separated field is used, so the output of
"tg-export chats" can be piped in).

Each chat is exported into its own directory: the output directory itself
when it is empty and only one chat is exported, otherwise a new
ChatExport_YYYY-MM-DD subdirectory, as Telegram Desktop does. The export
directories are printed to stdout.

Long chats: like Telegram Desktop, the export runs in a Telegram "takeout"
session (relaxed rate limits), fetches history in slices of 100 messages and
streams them to disk, downloading media in order. Rate limits are waited
out automatically. On top of that the export is checkpointed after every
slice: if it is interrupted (Ctrl+C, network loss), continue it with
--resume. Telegram may ask you to confirm a takeout session in another
logged-in app first.

Flags:
  -o, --output DIR      output directory (default: current directory)
  --media TYPES         media to download, comma-separated: photo, video,
                        voice, round, sticker, gif, file; or all, none
                        (default: all)
  --max-size SIZE       skip files larger than SIZE, e.g. 50M, 2G
                        (default and maximum: 4000M)
  --from DATE           only messages sent on or after DATE (YYYY-MM-DD or
                        RFC 3339, local time)
  --till DATE           only messages sent on or before DATE
  --threads N           connections per large file download (default 4)
  --no-takeout          use regular requests instead of a takeout session
                        (no confirmation needed, but stricter rate limits)
  --pdf                 also convert each export to PDF (see "tg-export pdf")
  --resume              continue interrupted exports in the given directories
`,
	flags: func(fs *flag.FlagSet) func(*env, []string) error {
		var (
			output    string
			media     = fs.String("media", "all", "")
			maxSize   = fs.String("max-size", "", "")
			from      = fs.String("from", "", "")
			till      = fs.String("till", "", "")
			threads   = fs.Int("threads", 4, "")
			noTakeout = fs.Bool("no-takeout", false, "")
			toPDF     = fs.Bool("pdf", false, "")
			resume    = fs.Bool("resume", false, "")
		)
		fs.StringVar(&output, "o", ".", "")
		fs.StringVar(&output, "output", ".", "")
		return func(e *env, args []string) error {
			if *resume {
				if len(args) == 0 {
					return usageError("--resume needs export directories")
				}
				return runResume(e, args, *toPDF)
			}
			selectors, err := readSelectors(args)
			if err != nil {
				return err
			}
			if len(selectors) == 0 {
				return usageError("no chats given (see: tg-export chats)")
			}
			opts := export.Options{Takeout: !*noTakeout, Threads: *threads}
			if opts.Media, err = parseMedia(*media); err != nil {
				return usageError("%v", err)
			}
			if *maxSize != "" {
				if opts.SizeLimit, err = parseSize(*maxSize); err != nil {
					return usageError("--max-size: %v", err)
				}
			}
			if *from != "" {
				t, err := parseDate(*from, false)
				if err != nil {
					return usageError("--from: %v", err)
				}
				opts.From = int(t.Unix())
			}
			if *till != "" {
				t, err := parseDate(*till, true)
				if err != nil {
					return usageError("--till: %v", err)
				}
				opts.Till = int(t.Unix())
			}
			if opts.From != 0 && opts.Till != 0 && opts.Till <= opts.From {
				return usageError("--till must be after --from")
			}
			if *threads < 1 || *threads > 16 {
				return usageError("--threads must be between 1 and 16")
			}
			return runExport(e, selectors, output, opts, *toPDF)
		}
	},
}

func readSelectors(args []string) ([]string, error) {
	var out []string
	for _, a := range args {
		if a != "-" {
			out = append(out, a)
			continue
		}
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			field, _, _ := strings.Cut(line, "\t")
			if field = strings.TrimSpace(field); field != "" && field != "ID" {
				out = append(out, field)
			}
		}
		if err := sc.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

var mediaNames = map[string]export.MediaType{
	"photo":         export.MediaPhoto,
	"video":         export.MediaVideo,
	"voice":         export.MediaVoice,
	"round":         export.MediaVideoMessage,
	"video_message": export.MediaVideoMessage,
	"sticker":       export.MediaSticker,
	"gif":           export.MediaGIF,
	"animation":     export.MediaGIF,
	"file":          export.MediaFile,
	"all":           export.MediaAll,
	"none":          0,
}

func parseMedia(s string) (export.MediaType, error) {
	var m export.MediaType
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(strings.ToLower(part))
		if part == "" {
			continue
		}
		v, ok := mediaNames[strings.TrimSuffix(part, "s")]
		if !ok {
			v, ok = mediaNames[part]
		}
		if !ok {
			return 0, fmt.Errorf("unknown media type %q", part)
		}
		m |= v
	}
	return m, nil
}

func parseSize(s string) (int64, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.TrimSuffix(strings.TrimSuffix(s, "B"), "I")
	mult := int64(1)
	if n := len(s); n > 0 {
		switch s[n-1] {
		case 'K':
			mult, s = 1<<10, s[:n-1]
		case 'M':
			mult, s = 1<<20, s[:n-1]
		case 'G':
			mult, s = 1<<30, s[:n-1]
		}
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v < 0 {
		return 0, fmt.Errorf("invalid size %q", s)
	}
	return int64(v * float64(mult)), nil
}

// parseDate parses YYYY-MM-DD (local time) or RFC 3339. With endOfDay, a
// plain date means the end of that day.
func parseDate(s string, endOfDay bool) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		return t, fmt.Errorf("invalid date %q (want YYYY-MM-DD)", s)
	}
	if endOfDay {
		t = t.AddDate(0, 0, 1)
	}
	return t, nil
}

// reporter shows export progress.
type reporter struct {
	ui        *ui.UI
	chat      string
	done      int
	total     int
	file      string
	fileDone  int64
	fileTotal int64
	lastLog   time.Time
	started   time.Time
}

func (r *reporter) ChatStarted(info *export.DialogInfo, dir string, total int, resumed bool) {
	r.chat, r.total, r.done, r.started = info.Name, total, 0, time.Now()
	if r.chat == "" {
		r.chat = info.Kind
	}
	verb := "exporting"
	if resumed {
		verb = "resuming"
	}
	r.ui.Step("%s %s (%s, %s) → %s", verb, r.ui.Bold(r.chat), info.Kind, countText(total), dir)
}

func countText(n int) string {
	if n == 1 {
		return "1 message"
	}
	return strconv.Itoa(n) + " messages"
}

func (r *reporter) Messages(done, total int) {
	r.done, r.total = done, total
	r.draw()
	if !r.ui.Interactive() && r.ui.Verbose() && time.Since(r.lastLog) > 10*time.Second {
		r.lastLog = time.Now()
		r.ui.Debug("%d/%d messages", done, total)
	}
}

func (r *reporter) File(path string, done, total int64) {
	r.file, r.fileDone, r.fileTotal = path, done, total
	r.draw()
}

func (r *reporter) draw() {
	pct := 100
	if r.total > 0 {
		pct = min(100, r.done*100/r.total)
	}
	line := fmt.Sprintf("[%3d%%] %d/%d messages", pct, r.done, r.total)
	if r.file != "" && r.fileTotal > 0 && r.fileDone < r.fileTotal {
		line += fmt.Sprintf(" · %s %s/%s", filepath.Base(r.file), ui.FormatBytes(r.fileDone), ui.FormatBytes(r.fileTotal))
	}
	r.ui.Progress("%s", line)
}

func (r *reporter) Warn(format string, args ...any)  { r.ui.Warn(format, args...) }
func (r *reporter) Debug(format string, args ...any) { r.ui.Debug(format, args...) }

func (r *reporter) TakeoutConfirmation(wait time.Duration) {
	r.ui.Warn("Telegram requires confirming this data export.")
	r.ui.Info("  Open Telegram on another device: a message from Telegram about a data export")
	r.ui.Info("  request has arrived — confirm it there. Without confirmation, Telegram allows")
	r.ui.Info("  the export in %s. Waiting… (Ctrl+C to stop; run the same command later)", humanWait(wait))
}

func humanWait(d time.Duration) string {
	switch {
	case d >= time.Hour:
		return fmt.Sprintf("%.0f h", d.Hours())
	case d >= time.Minute:
		return fmt.Sprintf("%.0f min", d.Minutes())
	}
	return d.String()
}

func runExport(e *env, selectors []string, output string, opts export.Options, toPDF bool) error {
	var dirs []string
	err := connectAuthorized(e, func(ctx context.Context, client *telegram.Client, self *tg.User) error {
		e.ui.Debug("logged in as %s", describeUser(self))
		dialogs, err := tgclient.ListDialogs(ctx, client.API())
		if err != nil {
			return err
		}
		var chats []tgclient.Dialog
		seen := map[string]bool{}
		for _, sel := range selectors {
			d, err := tgclient.Resolve(ctx, client.API(), sel, dialogs)
			if err != nil {
				return err
			}
			if !seen[d.Key()] {
				seen[d.Key()] = true
				chats = append(chats, d)
			}
		}
		kinds := make([]tgclient.Kind, len(chats))
		for i, d := range chats {
			kinds[i] = d.Kind
		}
		rep := &reporter{ui: e.ui}
		session, err := export.Begin(ctx, client, self, opts, rep, kinds, 0)
		if err != nil {
			return err
		}
		for _, d := range chats {
			dir, err := export.PrepareDir(output, len(chats) > 1)
			if err != nil {
				return err
			}
			if err := session.ExportChat(ctx, d, dir, nil); err != nil {
				return exportFailed(e, dir, err)
			}
			rep.finish(dir)
			e.ui.Data("%s", dir)
			dirs = append(dirs, dir)
		}
		if err := session.Finish(ctx); err != nil {
			e.ui.Debug("finish takeout session: %v", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if toPDF {
		return convertDirs(e, dirs, pdfFlags{attach: true, page: "a4"})
	}
	return nil
}

func (r *reporter) finish(dir string) {
	r.ui.EndProgress()
	elapsed := time.Since(r.started).Round(time.Second)
	r.ui.Success("exported %s (%s) in %s", r.ui.Bold(r.chat), countText(r.done), elapsed)
}

func exportFailed(e *env, dir string, err error) error {
	e.ui.EndProgress()
	if _, stateErr := export.LoadState(dir); stateErr == nil {
		e.ui.Info("The export can be continued with: %s", e.ui.Accent("tg-export export --resume "+shellQuote(dir)))
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	return fmt.Errorf("export to %s failed: %w", dir, err)
}

func shellQuote(s string) string {
	if strings.ContainsAny(s, " '\"$`\\!*?&;|<>()[]{}") {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}

func runResume(e *env, dirs []string, toPDF bool) error {
	type job struct {
		dir   string
		state *export.State
	}
	var jobs []job
	for _, d := range dirs {
		abs, err := filepath.Abs(d)
		if err != nil {
			return err
		}
		st, err := export.LoadState(abs)
		if err != nil {
			return fmt.Errorf("%s: %w", d, err)
		}
		jobs = append(jobs, job{abs, st})
	}
	first := jobs[0].state
	opts := export.Options{
		Media: first.Media, SizeLimit: first.SizeLimit, From: first.From, Till: first.Till,
		Takeout: first.Takeout, Threads: 4,
	}
	for _, j := range jobs[1:] {
		if j.state.Takeout != first.Takeout || j.state.Media != first.Media || j.state.SizeLimit != first.SizeLimit ||
			j.state.From != first.From || j.state.Till != first.Till {
			return usageError("exports with different settings must be resumed separately")
		}
	}
	var done []string
	err := connectAuthorized(e, func(ctx context.Context, client *telegram.Client, self *tg.User) error {
		dialogs, err := tgclient.ListDialogs(ctx, client.API())
		if err != nil {
			return err
		}
		var chats []tgclient.Dialog
		kinds := []tgclient.Kind{}
		for _, j := range jobs {
			d, err := tgclient.Resolve(ctx, client.API(), j.state.Chat, dialogs)
			if err != nil && j.state.Username != "" {
				d, err = tgclient.Resolve(ctx, client.API(), "@"+j.state.Username, dialogs)
			}
			if err != nil {
				return fmt.Errorf("%s: %w", j.dir, err)
			}
			chats = append(chats, d)
			kinds = append(kinds, d.Kind)
		}
		rep := &reporter{ui: e.ui}
		session, err := export.Begin(ctx, client, self, opts, rep, kinds, first.TakeoutID)
		if err != nil {
			return err
		}
		for i, j := range jobs {
			if err := session.ExportChat(ctx, chats[i], j.dir, j.state); err != nil {
				return exportFailed(e, j.dir, err)
			}
			rep.finish(j.dir)
			e.ui.Data("%s", j.dir)
			done = append(done, j.dir)
		}
		if err := session.Finish(ctx); err != nil {
			e.ui.Debug("finish takeout session: %v", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if toPDF {
		return convertDirs(e, done, pdfFlags{attach: true, page: "a4"})
	}
	return nil
}
