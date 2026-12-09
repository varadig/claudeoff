package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// RecentWriteWindow: ennyin belüli módosítás esetén a sessiont futónak tekintjük, ha a
// ~/.claude/sessions alapján nem dönthető el.
const RecentWriteWindow = 30 * time.Second

// Activity azt írja le, miért tekintjük a sessiont futónak.
type Activity struct {
	Active bool
	PID    int    // ha a ~/.claude/sessions/<pid>.json alapján él
	Reason string // ember számára olvasható magyar indoklás
}

// pidAlive platformonként (alive_unix.go, alive_windows.go); tesztben cserélhető.
var pidAlive = processAlive

// DetectActivity megnézi, fut-e még a session: elsődlegesen a Claude Code
// ~/.claude/sessions/<pid>.json fájljai alapján (sessionId egyezik és a pid él),
// másodlagosan a session-fájl friss módosítása alapján.
// A mellettük lévő *.key fájlokat szándékosan nem olvassuk (titkot tartalmaznak).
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
