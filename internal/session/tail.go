package session

import (
	"encoding/json"
	"io"
	"strings"
	"time"
)

// Message is a message extracted for the preview: only text and the names of tool calls.
type Message struct {
	Role      string // user | assistant
	Time      time.Time
	Text      string
	ToolNames []string
}

const previewMaxRunes = 1500

// Tail returns the session's last n "visible" messages: real user prompts and assistant replies
// (text and/or tool calls). Tool results, meta and sidechain lines are skipped.
func Tail(r io.Reader, n int) ([]Message, error) {
	ring := make([]Message, 0, n)
	err := ForEachLine(r, func(raw []byte) error {
		var rec record
		if json.Unmarshal(TrimEOL(raw), &rec) != nil || rec.IsSidechain || rec.Message == nil {
			return nil
		}
		ts, _ := time.Parse(time.RFC3339Nano, rec.Timestamp)
		var m Message
		switch rec.Type {
		case "user":
			p := userPrompt(&rec)
			if p == "" {
				return nil
			}
			m = Message{Role: "user", Time: ts, Text: p}
		case "assistant":
			m = Message{Role: "assistant", Time: ts, Text: strings.TrimSpace(contentText(rec.Message.Content)),
				ToolNames: toolNames(rec.Message.Content)}
			if m.Text == "" && len(m.ToolNames) == 0 {
				return nil
			}
		default:
			return nil
		}
		m.Text = truncateRunes(m.Text, previewMaxRunes)
		// Consecutive assistant lines (one reply in several blocks) are merged.
		if k := len(ring); k > 0 && m.Role == "assistant" && ring[k-1].Role == "assistant" {
			prev := &ring[k-1]
			if m.Text != "" {
				prev.Text = strings.TrimSpace(prev.Text + "\n\n" + m.Text)
			}
			prev.ToolNames = append(prev.ToolNames, m.ToolNames...)
			prev.Time = m.Time
			return nil
		}
		if len(ring) == n {
			copy(ring, ring[1:])
			ring = ring[:n-1]
		}
		ring = append(ring, m)
		return nil
	})
	return ring, err
}

func toolNames(raw json.RawMessage) []string {
	var blocks []struct {
		Type string `json:"type"`
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return nil
	}
	var out []string
	for _, b := range blocks {
		if b.Type == "tool_use" && b.Name != "" {
			out = append(out, b.Name)
		}
	}
	return out
}
