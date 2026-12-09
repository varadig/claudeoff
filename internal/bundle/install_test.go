package bundle

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/varadig/claudeoff/internal/session"
)

// makeExtracted writes and unpacks a real bundle, the way pull does.
func makeExtracted(t *testing.T, content string) Extracted {
	t.Helper()
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, sid+".jsonl"), content)
	mustWrite(t, filepath.Join(src, sid, "subagents", "agent-1.jsonl"), `{"cwd":"/Users/a/proj/sub"}`+"\n")
	hist := filepath.Join(t.TempDir(), sid)
	mustWrite(t, filepath.Join(hist, "h@v1"), "rewind")
	var buf bytes.Buffer
	f := session.File{ID: sid, JSONL: filepath.Join(src, sid+".jsonl"), AuxDir: filepath.Join(src, sid)}
	if err := Write(&buf, f, Options{HistoryDir: hist}); err != nil {
		t.Fatal(err)
	}
	ex, err := Extract(bytes.NewReader(buf.Bytes()), sid, t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return ex
}

func TestInstall(t *testing.T) {
	home := t.TempDir()
	pdir := filepath.Join(home, "projects", session.EncodeCwd(`C:\Users\varad\proj`))
	opt := InstallOptions{ClaudeHome: home, ProjectDir: pdir, SessionID: sid, Now: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC),
		Mapper: session.NewPathMapper([]string{"/Users/a/proj"}, `C:\Users\varad\proj`, true)}
	content := `{"type":"user","cwd":"/Users/a/proj","x":"/Users/a/proj"}` + "\n"
	want := `{"type":"user","cwd":"C:\\Users\\varad\\proj","x":"/Users/a/proj"}` + "\n"

	res, err := Install(makeExtracted(t, content), opt)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(res.JSONL); string(b) != want || res.RewrittenLines != 1 {
		t.Fatalf("elhelyezett jsonl: %q (%d sor)", b, res.RewrittenLines)
	}
	if b, _ := os.ReadFile(filepath.Join(pdir, sid, "subagents", "agent-1.jsonl")); !strings.Contains(string(b), `C:\\Users\\varad\\proj\\sub`) {
		t.Errorf("subagent jsonl was not rewritten: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "file-history", sid, "h@v1")); string(b) != "rewind" || res.HistoryFiles != 1 {
		t.Errorf("rewind: %q", b)
	}

	// Same again: no change, no backup.
	res, err = Install(makeExtracted(t, content), opt)
	if err != nil || !res.Unchanged || len(res.Backups) != 0 {
		t.Fatalf("azonos: %+v %v", res, err)
	}

	// Continued locally after the pushed state (e.g. the background push after exit has not arrived yet):
	// the local file is kept untouched and there is no conflict.
	local := want + `{"type":"user","cwd":"C:\\Users\\varad\\proj","helyi":true}` + "\n"
	os.WriteFile(res.JSONL, []byte(local), 0o600)
	if r, err := Install(makeExtracted(t, content), opt); err != nil || !r.LocalNewer || !r.Unchanged {
		t.Fatalf("local newer: %+v %v", r, err)
	}
	if b, _ := os.ReadFile(res.JSONL); string(b) != local {
		t.Fatal("the newer local session was changed")
	}

	// Diverged (the server has a line the local file lacks): without --force it stops and writes nothing.
	content2 := content + `{"type":"user","cwd":"/Users/a/proj","server":true}` + "\n"
	want2 := want + `{"type":"user","cwd":"C:\\Users\\varad\\proj","server":true}` + "\n"
	if _, err := Install(makeExtracted(t, content2), opt); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflict: %v", err)
	}
	if b, _ := os.ReadFile(res.JSONL); string(b) != local {
		t.Fatal("the local session changed on conflict")
	}

	// --force: overwrites after a .bak backup; the backup holds the local version.
	opt.Force = true
	res, err = Install(makeExtracted(t, content2), opt)
	if err != nil || len(res.Backups) != 2 {
		t.Fatalf("force: %+v %v", res, err)
	}
	if b, _ := os.ReadFile(res.Backups[0]); string(b) != local {
		t.Errorf("the .bak is not the local version: %q", b)
	}
	if b, _ := os.ReadFile(res.JSONL); string(b) != want2 {
		t.Errorf("after force: %q", b)
	}
	// Rewind data is never overwritten.
	os.WriteFile(filepath.Join(home, "file-history", sid, "h@v1"), []byte("helyi"), 0o600)
	Install(makeExtracted(t, content), opt)
	if b, _ := os.ReadFile(filepath.Join(home, "file-history", sid, "h@v1")); string(b) != "helyi" {
		t.Error("the existing rewind file was overwritten")
	}
}
