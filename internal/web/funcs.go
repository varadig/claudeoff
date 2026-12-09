package web

import (
	"fmt"
	"html/template"
	"time"

	"github.com/varadig/claudeoff/internal/protocol"
)

// Short Hungarian labels of the warning codes and their severity (badge color).
var warnLabels = map[string]string{
	"NO_GIT":           "Nincs git repó",
	"NO_GITHUB_REMOTE": "Nincs GitHub repó",
	"DIRTY_TREE":       "Commitolatlan változás",
	"UNPUSHED":         "Pusholatlan munka",
	"SESSION_ACTIVE":   "Futás közben feltöltve",
	"VERSION_MISMATCH": "Eltérő Claude verzió",
}

var statusLabels = map[string]string{
	"waiting":    "várakozik",
	"picked":     "átvéve",
	"superseded": "felülírva",
	"archived":   "archivált",
}

var osLabels = map[string]string{"darwin": "macOS", "windows": "Windows", "linux": "Linux"}

var funcs = template.FuncMap{
	"ago":         func(t time.Time) string { return ago(t, time.Now()) },
	"agoPtr":      func(t *time.Time) string { return agoPtr(t) },
	"exact":       func(t time.Time) string { return exact(t) },
	"exactPtr":    func(t *time.Time) string { return exactPtr(t) },
	"warnLabel":   func(c string) string { return labelOr(warnLabels, c) },
	"warnClass":   warnClass,
	"statusLabel": func(s string) string { return labelOr(statusLabels, s) },
	"osLabel":     func(s string) string { return labelOr(osLabels, s) },
	"short":       func(s string) string { return clip(s, 8) },
	"bytes":       humanBytes,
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
		return "épp most"
	case d < time.Hour:
		return fmt.Sprintf("%d perce", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d órája", int(d.Hours()))
	case d < 60*24*time.Hour:
		return fmt.Sprintf("%d napja", int(d.Hours()/24))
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
