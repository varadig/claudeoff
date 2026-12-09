package session

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// Summary a sessionből kinyert metaadat. Hiányzó mező nem hiba, csak üres érték.
type Summary struct {
	SessionID        string
	Cwd              string // az első sor cwd-je (a projekt gyökere)
	LastCwd          string
	RelocatedCwd     string // az utolsó `relocated` sor célja (a Claude Code saját áthelyezése)
	GitBranch        string // az utolsó ismert érték
	ClaudeVersion    string // az utolsó ismert érték
	FirstTS          time.Time
	LastTS           time.Time // „mikori állapot”: a legkésőbbi timestamp
	Title            string
	TitleSource      string // custom-title | ai-title | first-prompt
	FirstPrompt      string
	LastUserMsg      string
	LastAssistantMsg string
	MsgCount         int // nem-sidechain user + assistant sorok
	Lines            int
	BadLines         int // nem parse-olható sorok (változatlanul maradnak)
}

const (
	titleMaxRunes   = 80
	excerptMaxRunes = 300
)

// record csak az általunk használt mezőket írja le; minden más mezőt figyelmen kívül hagy.
type record struct {
	Type             string          `json:"type"`
	SessionID        string          `json:"sessionId"`
	Cwd              string          `json:"cwd"`
	GitBranch        string          `json:"gitBranch"`
	Timestamp        string          `json:"timestamp"`
	Version          string          `json:"version"`
	IsMeta           bool            `json:"isMeta"`
	IsSidechain      bool            `json:"isSidechain"`
	IsCompactSummary bool            `json:"isCompactSummary"`
	ToolUseResult    json.RawMessage `json:"toolUseResult"`
	Message          *struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	CustomTitle  string `json:"customTitle"`
	AITitle      string `json:"aiTitle"`
	RelocatedCwd string `json:"relocatedCwd"`
}

// ProjectCwd a session projektgyökere: az áthelyezés célja, ha volt, különben az első cwd.
func (s Summary) ProjectCwd() string {
	if s.RelocatedCwd != "" {
		return s.RelocatedCwd
	}
	return s.Cwd
}

// SummarizeFile összefoglalja a session-fájlt, a custom-title.json-t is figyelembe véve.
func SummarizeFile(f File) (Summary, error) {
	fh, err := os.Open(f.JSONL)
	if err != nil {
		return Summary{}, err
	}
	defer fh.Close()
	s, err := Summarize(fh)
	if err != nil {
		return s, err
	}
	if s.SessionID == "" {
		s.SessionID = f.ID
	}
	if s.TitleSource != "custom-title" {
		if t := ReadCustomTitle(f.AuxDir); t != "" {
			s.Title, s.TitleSource = truncateRunes(t, titleMaxRunes), "custom-title"
		}
	}
	return s, nil
}

// Summarize toleránsan végigolvassa a JSONL-t.
func Summarize(r io.Reader) (Summary, error) {
	var s Summary
	var customTitle, aiTitle string
	err := ForEachLine(r, func(raw []byte) error {
		s.Lines++
		line := TrimEOL(raw)
		if len(strings.TrimSpace(string(line))) == 0 {
			return nil
		}
		var rec record
		if json.Unmarshal(line, &rec) != nil {
			s.BadLines++
			return nil
		}
		s.apply(&rec)
		switch rec.Type {
		case "custom-title":
			if t := strings.TrimSpace(rec.CustomTitle); t != "" {
				customTitle = t
			}
		case "ai-title":
			if t := strings.TrimSpace(rec.AITitle); t != "" {
				aiTitle = t
			}
		}
		return nil
	})
	switch {
	case customTitle != "":
		s.Title, s.TitleSource = customTitle, "custom-title"
	case aiTitle != "":
		s.Title, s.TitleSource = aiTitle, "ai-title"
	case s.FirstPrompt != "":
		s.Title, s.TitleSource = s.FirstPrompt, "first-prompt"
	}
	s.Title = truncateRunes(s.Title, titleMaxRunes)
	return s, err
}

func (s *Summary) apply(rec *record) {
	if s.SessionID == "" {
		s.SessionID = rec.SessionID
	}
	if rec.Cwd != "" {
		if s.Cwd == "" {
			s.Cwd = rec.Cwd
		}
		s.LastCwd = rec.Cwd
	}
	if rec.Type == "relocated" && rec.RelocatedCwd != "" {
		s.RelocatedCwd = rec.RelocatedCwd
	}
	if rec.GitBranch != "" {
		s.GitBranch = rec.GitBranch
	}
	if rec.Version != "" {
		s.ClaudeVersion = rec.Version
	}
	if ts, err := time.Parse(time.RFC3339Nano, rec.Timestamp); err == nil {
		if s.FirstTS.IsZero() || ts.Before(s.FirstTS) {
			s.FirstTS = ts
		}
		if ts.After(s.LastTS) {
			s.LastTS = ts
		}
	}
	if rec.IsSidechain || rec.Message == nil {
		return
	}
	switch rec.Type {
	case "user":
		s.MsgCount++
		if p := userPrompt(rec); p != "" {
			if s.FirstPrompt == "" {
				s.FirstPrompt = excerpt(p, excerptMaxRunes)
			}
			s.LastUserMsg = excerpt(p, excerptMaxRunes)
		}
	case "assistant":
		s.MsgCount++
		if t := contentText(rec.Message.Content); t != "" {
			s.LastAssistantMsg = excerpt(t, excerptMaxRunes)
		}
	}
}

// userPrompt a valódi, ember által írt prompt szövege; rendszer-injektált, tool-eredmény
// és <tag>-gel kezdődő (parancs, értesítés) üzenetnél "".
func userPrompt(rec *record) string {
	hasToolResult := len(rec.ToolUseResult) > 0 && string(rec.ToolUseResult) != "null"
	if rec.IsMeta || rec.IsCompactSummary || hasToolResult {
		return ""
	}
	t := strings.TrimSpace(contentText(rec.Message.Content))
	if strings.HasPrefix(t, "<") {
		return ""
	}
	return t
}

// contentText a message.content szöveges részeit adja: string, vagy a lista "text" elemei.
func contentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return str
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// excerpt egysorossá teszi a szöveget és rövidíti.
func excerpt(s string, max int) string {
	return truncateRunes(strings.Join(strings.Fields(s), " "), max)
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max-1])) + "…"
}
