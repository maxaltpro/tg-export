// Package cli implements the tg-export command line interface.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"maxalt.pro/tg-export/internal/config"
	"maxalt.pro/tg-export/internal/ui"
)

// Version is set at build time.
var Version = "dev"

const usage = `tg-export — export Telegram chats in Telegram Desktop's format, and convert them to PDF.

Usage:
  tg-export <command> [flags] [arguments]

Commands:
  login       Authorize your Telegram account (phone code or QR code)
  logout      Log out and delete the local session
  whoami      Show the logged in account
  chats       List your chats (ID, type, name)
  export      Export chats (result.json + media, like Telegram Desktop)
  pdf         Convert an export into a self-contained PDF
  version     Show version information

Global flags (accepted by every command):
  --config DIR     configuration directory (default: ~/.config/tg-export,
                   or $TG_EXPORT_CONFIG_DIR)
  --color WHEN     colorize messages: auto, always, never (default: auto)
  -v, --verbose    more output
  -q, --quiet      only errors and warnings

Run "tg-export <command> -h" for help on a command.

Data goes to stdout, messages and progress to stderr, so the tool composes
with pipes, e.g.:
  tg-export chats | grep personal_chat | cut -f1 | tg-export export -o ~/backup -
`

// globals are flags shared by all commands.
type globals struct {
	configDir string
	color     string
	verbose   bool
	quiet     bool
}

func (g *globals) register(fs *flag.FlagSet) {
	fs.StringVar(&g.configDir, "config", "", "configuration directory")
	fs.StringVar(&g.color, "color", "auto", "colorize messages: auto, always, never")
	fs.BoolVar(&g.verbose, "v", false, "verbose output")
	fs.BoolVar(&g.verbose, "verbose", false, "verbose output")
	fs.BoolVar(&g.quiet, "q", false, "quiet output")
	fs.BoolVar(&g.quiet, "quiet", false, "quiet output")
}

// env is the execution environment of a command.
type env struct {
	ctx   context.Context
	ui    *ui.UI
	store *config.Store
	g     *globals
}

type command struct {
	name    string
	summary string
	usage   string
	flags   func(fs *flag.FlagSet) func(e *env, args []string) error
}

var commands = []command{loginCommand, logoutCommand, whoamiCommand, chatsCommand, exportCommand, pdfCommand, versionCommand}

// errUsage is returned for invalid invocations (exit code 2).
type errUsage struct{ msg string }

func (e errUsage) Error() string { return e.msg }

func usageError(format string, args ...any) error { return errUsage{fmt.Sprintf(format, args...)} }

// Main runs the CLI and returns the process exit code.
func Main(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	name := args[0]
	switch name {
	case "-h", "--help", "help":
		if len(args) > 1 {
			return Main([]string{args[1], "-h"})
		}
		fmt.Fprint(os.Stdout, usage)
		return 0
	case "--version", "-version":
		name = "version"
	}
	var cmd *command
	for i := range commands {
		if commands[i].name == name {
			cmd = &commands[i]
		}
	}
	if cmd == nil {
		fmt.Fprintf(os.Stderr, "tg-export: unknown command %q\n\n%s", name, usage)
		return 2
	}

	g := &globals{}
	fs := flag.NewFlagSet("tg-export "+cmd.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	g.register(fs)
	run := cmd.flags(fs)
	positional, err := parseInterspersed(fs, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintf(os.Stdout, "%s\n", strings.TrimSpace(cmd.usage))
		return 0
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "tg-export %s: %v\nRun \"tg-export %s -h\" for help.\n", cmd.name, err, cmd.name)
		return 2
	}

	mode, err := ui.ParseColorMode(g.color)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tg-export: %v\n", err)
		return 2
	}
	level := ui.LevelNormal
	switch {
	case g.quiet:
		level = ui.LevelQuiet
	case g.verbose:
		level = ui.LevelVerbose
	}
	u := ui.New(mode, level)
	store, err := config.Open(g.configDir)
	if err != nil {
		u.Error("%v", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err = run(&env{ctx: ctx, ui: u, store: store, g: g}, positional)
	u.EndProgress()
	switch {
	case err == nil:
		return 0
	case errors.As(err, new(errUsage)):
		u.Error("%v", err)
		fmt.Fprintf(os.Stderr, "Run \"tg-export %s -h\" for help.\n", cmd.name)
		return 2
	case errors.Is(err, context.Canceled):
		u.Error("interrupted")
		return 130
	}
	u.Error("%v", humanize(err))
	return 1
}

// parseInterspersed parses flags that may appear before, between or after
// positional arguments. "--" ends flag parsing; "-" is a positional argument.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}
		if args[0] == "--" {
			return append(positional, args[1:]...), nil
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

// stringList is a repeatable string flag.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}
