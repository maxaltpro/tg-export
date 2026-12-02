// Package ui implements the terminal I/O conventions of tg-export.
//
// The rules are simple and script friendly:
//   - stdout carries data only (chat lists, produced paths), one record per line;
//   - stderr carries human-oriented messages: status, warnings, progress;
//   - colors and the in-place progress line are used only when stderr is a
//     terminal, and never when NO_COLOR is set or TERM=dumb.
package ui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

// ColorMode selects when ANSI colors are used.
type ColorMode int

// Color modes.
const (
	ColorAuto ColorMode = iota
	ColorAlways
	ColorNever
)

// ParseColorMode parses "auto", "always" or "never".
func ParseColorMode(s string) (ColorMode, error) {
	switch strings.ToLower(s) {
	case "", "auto":
		return ColorAuto, nil
	case "always", "yes", "on":
		return ColorAlways, nil
	case "never", "no", "off":
		return ColorNever, nil
	}
	return ColorAuto, fmt.Errorf("invalid color mode %q (want auto, always or never)", s)
}

// Level is a verbosity level.
type Level int

// Verbosity levels.
const (
	LevelQuiet Level = iota - 1
	LevelNormal
	LevelVerbose
)

// UI writes data to stdout and messages to stderr.
type UI struct {
	mu sync.Mutex

	out io.Writer
	err io.Writer

	errFd    int
	errTTY   bool
	color    bool
	level    Level
	progress string // currently displayed progress line, if any
	lastDraw time.Time
}

// New creates UI over the process standard streams.
func New(mode ColorMode, level Level) *UI {
	return NewWith(os.Stdout, os.Stderr, mode, level)
}

// NewWith creates UI over arbitrary writers. Terminal detection works only
// when stderr is an *os.File.
func NewWith(stdout, stderr io.Writer, mode ColorMode, level Level) *UI {
	u := &UI{out: stdout, err: stderr, errFd: -1, level: level}
	if f, ok := stderr.(*os.File); ok {
		u.errFd = int(f.Fd())
		u.errTTY = term.IsTerminal(u.errFd)
	}
	switch mode {
	case ColorAlways:
		u.color = true
	case ColorNever:
		u.color = false
	default:
		u.color = u.errTTY && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
	}
	return u
}

// Interactive reports whether stderr is a terminal (progress is shown).
func (u *UI) Interactive() bool { return u.errTTY && os.Getenv("TERM") != "dumb" }

// DataIsTerminal reports whether stdout is a terminal (for human-friendly
// formatting of data, such as aligned columns).
func (u *UI) DataIsTerminal() bool {
	f, ok := u.out.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// Verbose reports whether verbose output is enabled.
func (u *UI) Verbose() bool { return u.level >= LevelVerbose }

// ANSI styles.
const (
	styleReset  = "\x1b[0m"
	styleBold   = "\x1b[1m"
	styleDim    = "\x1b[2m"
	styleRed    = "\x1b[31m"
	styleGreen  = "\x1b[32m"
	styleYellow = "\x1b[33m"
	styleBlue   = "\x1b[34m"
	styleCyan   = "\x1b[36m"
)

func (u *UI) style(style, s string) string {
	if !u.color || s == "" {
		return s
	}
	return style + s + styleReset
}

// Bold returns s in bold (when colors are enabled).
func (u *UI) Bold(s string) string { return u.style(styleBold, s) }

// Dim returns s dimmed (when colors are enabled).
func (u *UI) Dim(s string) string { return u.style(styleDim, s) }

// Accent returns s highlighted (when colors are enabled).
func (u *UI) Accent(s string) string { return u.style(styleCyan, s) }

// Data writes one record to stdout.
func (u *UI) Data(format string, args ...any) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.clearLocked()
	fmt.Fprintf(u.out, format+"\n", args...)
	u.redrawLocked()
}

// DataWriter returns the stdout writer (for bulk output). Callers must not
// mix it with progress output.
func (u *UI) DataWriter() io.Writer { return u.out }

func (u *UI) message(minLevel Level, prefix, style, format string, args []any) {
	if u.level < minLevel {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.clearLocked()
	text := fmt.Sprintf(format, args...)
	if prefix != "" {
		prefix = u.style(style, prefix) + " "
	}
	fmt.Fprintf(u.err, "%s%s\n", prefix, text)
	u.redrawLocked()
}

// Info prints an informational message.
func (u *UI) Info(format string, args ...any) {
	u.message(LevelNormal, "", "", format, args)
}

// Step prints a message announcing an operation.
func (u *UI) Step(format string, args ...any) {
	u.message(LevelNormal, "::", styleBlue+styleBold, format, args)
}

// Success prints a completion message.
func (u *UI) Success(format string, args ...any) {
	u.message(LevelNormal, "ok", styleGreen+styleBold, format, args)
}

// Debug prints a message in verbose mode only.
func (u *UI) Debug(format string, args ...any) {
	u.message(LevelVerbose, "..", styleDim, u.Dim(format), args)
}

// Warn prints a warning. Warnings are shown even in quiet mode.
func (u *UI) Warn(format string, args ...any) {
	u.message(LevelQuiet, "warning:", styleYellow+styleBold, format, args)
}

// Error prints an error. Errors are shown even in quiet mode.
func (u *UI) Error(format string, args ...any) {
	u.message(LevelQuiet, "error:", styleRed+styleBold, format, args)
}

// Progress updates the in-place progress line. It is a no-op when stderr is
// not a terminal or in quiet mode. Updates are throttled.
func (u *UI) Progress(format string, args ...any) {
	if !u.Interactive() || u.level < LevelNormal {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now()
	if u.progress != "" && now.Sub(u.lastDraw) < 100*time.Millisecond {
		u.progress = fmt.Sprintf(format, args...)
		return
	}
	u.clearLocked()
	u.progress = fmt.Sprintf(format, args...)
	u.lastDraw = now
	u.redrawLocked()
}

// EndProgress removes the progress line.
func (u *UI) EndProgress() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.clearLocked()
	u.progress = ""
}

func (u *UI) clearLocked() {
	if u.progress != "" {
		fmt.Fprint(u.err, "\r\x1b[K")
	}
}

func (u *UI) redrawLocked() {
	if u.progress == "" {
		return
	}
	line := u.progress
	if w, _, err := term.GetSize(u.errFd); err == nil && w > 1 {
		line = truncate(line, w-1)
	}
	fmt.Fprint(u.err, u.style(styleDim, line))
}

// truncate shortens s to at most n runes, marking the cut with an ellipsis.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	if n <= 1 {
		return "…"
	}
	runes := []rune(s)
	return string(runes[:n-1]) + "…"
}

// FormatBytes formats a byte count for humans (binary units).
func FormatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// FormatDuration formats a duration as h:mm:ss or m:ss.
func FormatDuration(d time.Duration) string {
	s := int64(d.Round(time.Second) / time.Second)
	h, m := s/3600, s/60%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s%60)
	}
	return fmt.Sprintf("%d:%02d", m, s%60)
}
