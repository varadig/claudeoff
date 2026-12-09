package web

import (
	"fmt"
	"html/template"
	"time"

	"github.com/varadig/claudeoff/internal/protocol"
)

// Short labels of the warning codes and their severity (badge color).
var warnLabels = map[string]string{
	"NO_GIT":           "No git repo",
	"NO_GITHUB_REMOTE": "No GitHub repo",
	"DIRTY_TREE":       "Uncommitted changes",
	"UNPUSHED":         "Unpushed work",
	"SESSION_ACTIVE":   "Pushed while running",
	"VERSION_MISMATCH": "Claude version mismatch",
}

// warnText is the English explanation shown on the dashboard. The CLI stores its own
// message with each warning; the dashboard deliberately ignores it and explains by code instead.
var warnText = map[string]struct{ message, hint string }{
	"NO_GIT": {"The project is not a git repository, so its code will not reach another machine.",
		"Create a repository (git init) and push it to GitHub, or copy the code over by hand."},
	"NO_GITHUB_REMOTE": {"There is no GitHub remote (origin), so the code cannot be fetched from GitHub on another machine.",
		"Create a GitHub repository and push: git remote add origin <url> && git push -u origin <branch>."},
	"DIRTY_TREE": {"There were uncommitted changes when the session was pushed; they do not reach another machine.",
		"Commit and push them (git commit, git push) before continuing elsewhere."},
	"UNPUSHED": {"There are commits that were not pushed (or the branch has no upstream, or HEAD is detached).",
		"Push the work: git push -u origin <branch>."},
	"SESSION_ACTIVE": {"The session was still running when it was pushed, so the uploaded state may be incomplete.",
		"Exit Claude Code (/exit) and push again."},
	"VERSION_MISMATCH": {"The Claude Code versions of the source and the target machine differ.",
		"It usually works; if resume fails, update both machines (claude update)."},
}

var statusLabels = map[string]string{
	"waiting":    "waiting",
	"picked":     "picked up",
	"superseded": "superseded",
	"archived":   "archived",
}

var osLabels = map[string]string{"darwin": "macOS", "windows": "Windows", "linux": "Linux"}

var funcs = template.FuncMap{
	"ago":         func(t time.Time) string { return ago(t, time.Now()) },
	"agoPtr":      func(t *time.Time) string { return agoPtr(t) },
	"exact":       func(t time.Time) string { return exact(t) },
	"exactPtr":    func(t *time.Time) string { return exactPtr(t) },
	"warnLabel":   func(c string) string { return labelOr(warnLabels, c) },
	"warnMessage": func(c string) string { return warnText[c].message },
	"warnHint":    func(c string) string { return warnText[c].hint },
	"warnClass":   warnClass,
	"statusLabel": func(s string) string { return labelOr(statusLabels, s) },
	"osLabel":     func(s string) string { return labelOr(osLabels, s) },
	"short":       func(s string) string { return clip(s, 8) },
	"bytes":       humanBytes,
	"tokens":      protocol.FormatTokens,
	"largeCtx":    func(n int) bool { return n >= protocol.ContextLargeTokens },
	"lastPickup": func(ps []protocol.Pickup) string {
		if len(ps) == 0 {
			return ""
		}
		return ps[len(ps)-1].Device
	},
}

func warnClass(code string) string {
	if code == "NO_GIT" || code == "NO_GITHUB_REMOTE" {
		return "bad"
	}
	return "warn"
}

func labelOr(m map[string]string, k string) string {
	if v, ok := m[k]; ok {
		return v
	}
	return k
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func ago(t, now time.Time) string {
	if t.IsZero() {
		return "–"
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 60*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
	return t.Local().Format("2006-01-02")
}

func agoPtr(t *time.Time) string {
	if t == nil {
		return "–"
	}
	return ago(*t, time.Now())
}

func exact(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func exactPtr(t *time.Time) string {
	if t == nil {
		return ""
	}
	return exact(*t)
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
