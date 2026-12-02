package ui

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// ErrNoTerminal is returned when input is required but no terminal is
// available to ask for it.
var ErrNoTerminal = errors.New("interactive input required, but no terminal is available")

// Prompter asks the user for input on the controlling terminal, so that
// prompts work even when stdin/stdout are redirected.
type Prompter struct {
	ui  *UI
	tty *os.File
	r   *bufio.Reader
}

// NewPrompter opens the controlling terminal. When there is none, stdin is
// used if it is a terminal; otherwise prompting fails with ErrNoTerminal.
func (u *UI) NewPrompter() *Prompter {
	p := &Prompter{ui: u}
	if f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0); err == nil {
		p.tty = f
	} else if term.IsTerminal(int(os.Stdin.Fd())) {
		p.tty = os.Stdin
	}
	if p.tty != nil {
		p.r = bufio.NewReader(p.tty)
	}
	return p
}

// Close releases the terminal.
func (p *Prompter) Close() {
	if p.tty != nil && p.tty != os.Stdin {
		_ = p.tty.Close()
	}
}

func (p *Prompter) writePrompt(label string) io.Writer {
	p.ui.EndProgress()
	var w io.Writer = p.ui.err
	if p.tty != nil && p.tty != os.Stdin {
		w = p.tty
	}
	fmt.Fprint(w, p.ui.style(styleBold, label))
	return w
}

// Line reads one line of input.
func (p *Prompter) Line(label string) (string, error) {
	if p.tty == nil {
		return "", ErrNoTerminal
	}
	p.writePrompt(label)
	line, err := p.r.ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && line != "") {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// Secret reads one line of input without echoing it.
func (p *Prompter) Secret(label string) (string, error) {
	if p.tty == nil {
		return "", ErrNoTerminal
	}
	w := p.writePrompt(label)
	b, err := term.ReadPassword(int(p.tty.Fd()))
	fmt.Fprintln(w)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// Writer returns the writer prompts are shown on (the terminal if present).
func (p *Prompter) Writer() io.Writer {
	if p.tty != nil && p.tty != os.Stdin {
		return p.tty
	}
	return p.ui.err
}
