package session

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fixtureID = "11111111-2222-4333-8444-555555555555"

func TestSummarizeBasic(t *testing.T) {
	f, err := os.Open("testdata/basic.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s, err := Summarize(f)
	if err != nil {
		t.Fatal(err)
	}
	ts := func(v string) time.Time { x, _ := time.Parse(time.RFC3339Nano, v); return x }
	checks := []struct {
		name      string
		got, want any
	}{
		{"SessionID", s.SessionID, fixtureID},
		{"Cwd", s.Cwd, "/Users/demo/Develop/sample"},
		{"LastCwd", s.LastCwd, "/Users/demo/Develop/sample"},
		{"RelocatedCwd", s.RelocatedCwd, "/Users/demo/Develop/sample"},
		{"ProjectCwd", s.ProjectCwd(), "/Users/demo/Develop/sample"},
		{"GitBranch", s.GitBranch, "main"},
		{"ClaudeVersion", s.ClaudeVersion, "2.1.329"},
		{"FirstTS", s.FirstTS, ts("2026-12-01T09:00:00.000Z")},
		{"LastTS", s.LastTS, ts("2026-12-01T10:05:01.000Z")},
		{"Title", s.Title, "Összeadó függvény"},
		{"TitleSource", s.TitleSource, "ai-title"},
		{"FirstPrompt", s.FirstPrompt, "Írj egy függvényt, ami összead két számot."},
		{"LastUserMsg", s.LastUserMsg, "Most tegyél bele tesztet is."},
		{"LastAssistantMsg", s.LastAssistantMsg, "Kész: az <b>add.go</b> létrejött."},
		{"MsgCount", s.MsgCount, 7},
		{"Lines", s.Lines, 18},
		{"BadLines", s.BadLines, 1},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %#v, want %#v", c.name, c.got, c.want)
		}
	}
}

func TestSummarizeCRLFAndCustomTitle(t *testing.T) {
	b, err := os.ReadFile("testdata/crlf_custom.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Summarize(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "Egyedi cím" || s.TitleSource != "custom-title" {
		t.Errorf("custom-title precedence: got %q (%s)", s.Title, s.TitleSource)
	}
	if s.BadLines != 0 {
		t.Errorf("CRLF lines must not count as bad, BadLines=%d", s.BadLines)
	}
}

func TestSummarizeFallbacks(t *testing.T) {
	long := strings.Repeat("á", 500)
	in := `{"type":"user","message":{"role":"user","content":"` + long + `"},"timestamp":"nem-dátum"}` + "\n"
	s, err := Summarize(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if s.TitleSource != "first-prompt" {
		t.Errorf("TitleSource = %q", s.TitleSource)
	}
	if n := len([]rune(s.Title)); n != titleMaxRunes {
		t.Errorf("title length %d runes, want %d", n, titleMaxRunes)
	}
	if !s.LastTS.IsZero() {
		t.Errorf("an invalid timestamp must not count")
	}
	// Fields that are entirely empty / of the wrong type do not cause errors either.
	if _, err := Summarize(strings.NewReader(`{"type":5,"cwd":["x"]}` + "\n\n[]\nnull\n")); err != nil {
		t.Fatal(err)
	}
}

func TestSummarizeFileCustomTitleJSON(t *testing.T) {
	dir := t.TempDir()
	b, _ := os.ReadFile("testdata/basic.jsonl")
	jsonl := filepath.Join(dir, fixtureID+".jsonl")
	aux := filepath.Join(dir, fixtureID)
	must(t, os.WriteFile(jsonl, b, 0o600))
	must(t, os.Mkdir(aux, 0o700))
	must(t, os.WriteFile(filepath.Join(aux, "custom-title.json"), []byte(`{"customTitle":"Fájlból jövő cím"}`), 0o600))
	f, err := stat(dir, fixtureID)
	if err != nil {
		t.Fatal(err)
	}
	s, err := SummarizeFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if s.Title != "Fájlból jövő cím" || s.TitleSource != "custom-title" {
		t.Errorf("got %q (%s)", s.Title, s.TitleSource)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
