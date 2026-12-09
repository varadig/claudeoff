package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// RecentWriteWindow: a session modified within this window counts as running, if it cannot
// be decided from ~/.claude/sessions.
const RecentWriteWindow = 30 * time.Second

// Activity describes why the session counts as running.
type Activity struct {
	Active bool
	PID    int    // if alive according to ~/.claude/sessions/<pid>.json
	Reason string // human-readable Hungarian reason
}

// pidAlive is per platform (alive_unix.go, alive_windows.go); replaceable in tests.
var pidAlive = processAlive

// DetectActivity checks whether the session is still running: primarily from Claude Code's
// ~/.claude/sessions/<pid>.json files (sessionId matches and the pid is alive),
// secondarily from a recent modification of the session file.
// The *.key files next to them are deliberately never read (they contain secrets).
func DetectActivity(claudeHome string, f File, now time.Time) Activity {
	matches, _ := filepath.Glob(filepath.Join(claudeHome, "sessions", "*.json"))
	for _, m := range matches {
		b, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		var v struct {
			PID       int    `json:"pid"`
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(b, &v) != nil || v.SessionID != f.ID || v.PID <= 0 {
			continue
		}
		if pidAlive(v.PID) {
			return Activity{Active: true, PID: v.PID, Reason: "egy futó Claude Code folyamat (pid " + strconv.Itoa(v.PID) + ") használja"}
		}
	}
	if !f.ModTime.IsZero() && now.Sub(f.ModTime) < RecentWriteWindow {
		return Activity{Active: true, Reason: "a session-fájl az elmúlt 30 másodpercben módosult"}
	}
	return Activity{}
}
