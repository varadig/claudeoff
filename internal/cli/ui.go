// Package cli is the claudeoff command-line interface (cmd/claudeoff only calls into this).
package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/varadig/claudeoff/internal/warning"
)

// UI is the input and output; tests replace it with buffers.
type UI struct {
	In          io.Reader
	Out, Err    io.Writer
	Color       bool
	Interactive bool // whether there is anyone to ask (stdin is a terminal)
	reader      *bufio.Reader
}

// SetupConsole prepares the terminal (Windows: UTF-8 code page); the returned function restores it.
func SetupConsole() (restore func()) { return setupConsole() }

// NewStdUI is for the real terminal.
func NewStdUI() *UI {
	return &UI{
		In: os.Stdin, Out: os.Stdout, Err: os.Stderr,
		Color:       isTerminal(os.Stdout) && os.Getenv("NO_COLOR") == "" && enableANSI(os.Stdout),
		Interactive: isTerminal(os.Stdin),
	}
}

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

const (
	cReset  = "\033[0m"
	cBold   = "\033[1m"
	cDim    = "\033[2m"
	cRed    = "\033[31m"
	cGreen  = "\033[32m"
	cYellow = "\033[33m"
	cCyan   = "\033[36m"
)

func (u *UI) c(code, s string) string {
	if !u.Color {
		return s
	}
	return code + s + cReset
}

func (u *UI) Printf(format string, a ...any) { fmt.Fprintf(u.Out, format, a...) }

// Warnings prints the warnings prominently (code, explanation, what to do).
func (u *UI) Warnings(ws []warning.Warning) {
	if len(ws) == 0 {
		u.Printf("%s\n", u.c(cGreen, "✓ Nincs figyelmeztetés: a kód GitHubon van, minden commitolva és pusholva."))
		return
	}
	u.Printf("\n%s\n", u.c(cBold+cYellow, fmt.Sprintf("⚠  %d FIGYELMEZTETÉS", len(ws))))
	for _, w := range ws {
		col := cYellow
		if w.Code == warning.NoGit || w.Code == warning.NoGitHubRemote {
			col = cRed
		}
		u.Printf("  %s %s\n", u.c(cBold+col, "["+string(w.Code)+"]"), w.Message)
		if w.Hint != "" {
			u.Printf("     %s %s\n", u.c(cDim, "→"), w.Hint)
		}
	}
	u.Printf("\n")
}

// Confirm asks a yes/no question; false in non-interactive mode (the caller suggests --yes).
func (u *UI) Confirm(q string) bool {
	if !u.Interactive {
		return false
	}
	u.Printf("%s [i/N] ", q)
	line, _ := u.line()
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "i", "igen", "y", "yes":
		return true
	}
	return false
}

func (u *UI) line() (string, error) {
	if u.reader == nil {
		u.reader = bufio.NewReader(u.In)
	}
	return u.reader.ReadString('\n')
}

// ago is a human relative time ("5 perce" = 5 minutes ago).
func ago(t time.Time, now time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "épp most"
	case d < time.Hour:
		return fmt.Sprintf("%d perce", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d órája", int(d.Hours()))
	default:
		return fmt.Sprintf("%d napja", int(d.Hours()/24))
	}
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
