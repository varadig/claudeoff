package api

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/session"
	"github.com/varadig/claudeoff/internal/store"
	"github.com/varadig/claudeoff/internal/warning"
)

var codeRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,39}$`)

// Field lengths: the client already shortens them; this is only a defensive upper bound.
const (
	maxShort = 256
	maxText  = 2000
	maxPath  = 4096
)

// sanitizeMeta checks the required fields and truncates overly long texts.
func sanitizeMeta(m *protocol.HandoffMeta) error {
	if !session.ValidID(m.SessionID) {
		return fmt.Errorf("invalid session_id")
	}
	m.SessionID = strings.ToLower(m.SessionID)
	if !store.ValidSHA256(m.BundleSHA256) {
		return fmt.Errorf("invalid bundle_sha256 (64 lowercase hex characters required)")
	}
	if m.Cwd == "" {
		return fmt.Errorf("missing cwd")
	}
	for _, f := range []struct {
		p   *string
		max int
	}{
		{&m.Cwd, maxPath}, {&m.OS, maxShort}, {&m.Arch, maxShort}, {&m.ClaudeVersion, maxShort},
		{&m.Title, maxShort}, {&m.FirstPrompt, maxText}, {&m.LastUserMsg, maxText},
		{&m.LastAssistantMsg, maxText}, {&m.Note, maxText},
		{&m.Git.Root, maxPath}, {&m.Git.ProjectKey, maxPath}, {&m.Git.RemoteURL, maxPath},
		{&m.Git.Branch, maxShort}, {&m.Git.Commit, maxShort}, {&m.Git.Upstream, maxShort},
	} {
		*f.p = clip(*f.p, f.max)
	}
	var ws []warning.Warning
	for _, w := range m.Warnings {
		if !codeRe.MatchString(string(w.Code)) || len(ws) >= 32 {
			continue
		}
		w.Message, w.Hint = clip(w.Message, maxText), clip(w.Hint, maxText)
		ws = append(ws, w)
	}
	m.Warnings = ws
	return nil
}

func clip(s string, max int) string {
	s = strings.ToValidUTF8(s, "�")
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
