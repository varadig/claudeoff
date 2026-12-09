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
	Reason string // human-readable reason
}

// pidAlive is per platform (alive_unix.go, alive_windows.go); replaceable in tests.
var pidAlive = processAlive

// RunningPID returns the pid of a live Claude Code process that has the session open, or 0.
// Only the process registry is consulted (not the file's modification time), so it turns 0
// as soon as Claude Code has exited.
func RunningPID(claudeHome, sessionID string) int {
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
		if json.Unmarshal(b, &v) != nil || v.SessionID != sessionID || v.PID <= 0 {
			continue
		}
		if pidAlive(v.PID) {
			return v.PID
		}
	}
	return 0
}

// DetectActivity checks whether the session is still running: primarily from Claude Code's
// ~/.claude/sessions/<pid>.json files (sessionId matches and the pid is alive),
// secondarily from a recent modification of the session file.
// The *.key files next to them are deliberately never read (they contain secrets).
func DetectActivity(claudeHome string, f File, now time.Time) Activity {
	if pid := RunningPID(claudeHome, f.ID); pid != 0 {
		return Activity{Active: true, PID: pid, Reason: "a running Claude Code process (pid " + strconv.Itoa(pid) + ") is using it"}
	}
	if !f.ModTime.IsZero() && now.Sub(f.ModTime) < RecentWriteWindow {
		return Activity{Active: true, Reason: "the session file was modified in the last 30 seconds"}
	}
	return Activity{}
}
