// Package cli a claudeoff parancssori felülete (a cmd/claudeoff csak ezt hívja).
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

// UI a ki- és bemenet; tesztben bufferekre cserélhető.
type UI struct {
	In          io.Reader
	Out, Err    io.Writer
	Color       bool
	Interactive bool // van-e kit megkérdezni (stdin terminál)
	reader      *bufio.Reader
}

// SetupConsole előkészíti a terminált (Windows: UTF-8 kódlap); a visszaadott függvény visszaállítja.
func SetupConsole() (restore func()) { return setupConsole() }

// NewStdUI a valódi terminálhoz.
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

// Warnings jól láthatóan kiírja a figyelmeztetéseket (kód, magyarázat, teendő).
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

// Confirm igen/nem kérdés; nem interaktív módban hamis (a hívó --yes-t javasol).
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

// ago emberi relatív idő („5 perce”).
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
