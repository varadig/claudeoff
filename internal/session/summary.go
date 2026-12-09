package session

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// Summary is the metadata extracted from a session. A missing field is not an error, just an empty value.
type Summary struct {
	SessionID        string
	Cwd              string // the first line's cwd (the project root)
	LastCwd          string
	RelocatedCwd     string // target of the last `relocated` line (Claude Code's own relocation)
	GitBranch        string // the last known value
	ClaudeVersion    string // the last known value
	FirstTS          time.Time
	LastTS           time.Time // "state as of": the latest timestamp
	Title            string
	TitleSource      string // custom-title | ai-title | first-prompt
	FirstPrompt      string
	LastUserMsg      string
	LastAssistantMsg string
	MsgCount         int // non-sidechain user + assistant lines
	// ContextTokens is the size of the model context at the last assistant reply: input + cache
	// read + cache creation tokens from its usage. 0 = unknown (no reply yet, or the session was
	// compacted since the last reply).
	ContextTokens int
	// JustCompacted: the last thing in the session was a compaction, so the next reply will start from a small context.
	JustCompacted bool
	Lines         int
	BadLines      int // unparseable lines (left unchanged)
}

const (
	titleMaxRunes   = 80
	excerptMaxRunes = 300
)

// record describes only the fields we use; every other field is ignored.
type record struct {
	Type             string          `json:"type"`
	Subtype          string          `json:"subtype"`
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
		Usage   *struct {
			Input         int `json:"input_tokens"`
			CacheRead     int `json:"cache_read_input_tokens"`
			CacheCreation int `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
	CustomTitle  string `json:"customTitle"`
	AITitle      string `json:"aiTitle"`
	RelocatedCwd string `json:"relocatedCwd"`
}

// ProjectCwd is the session's project root: the relocation target if there was one, otherwise the first cwd.
func (s Summary) ProjectCwd() string {
	if s.RelocatedCwd != "" {
		return s.RelocatedCwd
	}
	return s.Cwd
}

// SummarizeFile summarizes the session file, taking custom-title.json into account too.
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

// Summarize reads through the JSONL tolerantly.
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
	if rec.IsSidechain {
		return
	}
	if rec.Type == "system" && rec.Subtype == "compact_boundary" {
		s.ContextTokens, s.JustCompacted = 0, true
		return
	}
	if rec.Message == nil {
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
		if u := rec.Message.Usage; u != nil {
			if n := u.Input + u.CacheRead + u.CacheCreation; n > 0 {
				s.ContextTokens, s.JustCompacted = n, false
			}
		}
		if t := contentText(rec.Message.Content); t != "" {
			s.LastAssistantMsg = excerpt(t, excerptMaxRunes)
		}
	}
}

// userPrompt is the text of a real, human-written prompt; "" for system-injected, tool-result
// and <tag>-prefixed (command, notification) messages.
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

// contentText returns the text parts of message.content: a string, or the list's "text" items.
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

// excerpt makes the text single-line and shortens it.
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
