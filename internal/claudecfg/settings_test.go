package claudecfg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

const cmd = `claudeoff hook session-end`

// existing mimics a real settings file: key order, other hooks and other events must survive.
const existing = `{
  "model": "opusplan",
  "env": {"A": "1"},
  "hooks": {
    "PostToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "node x.js", "async": true}]}],
    "SessionEnd": [{"hooks": [{"type": "command", "command": "echo bye"}]}]
  },
  "permissions": {"allow": ["Bash(git status)"]}
}`

func write(t *testing.T, s string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInstallPreservesEverything(t *testing.T) {
	p := write(t, existing)
	changed, err := Install(p, cmd, now)
	if err != nil || !changed {
		t.Fatalf("Install: %v %v", changed, err)
	}
	got := read(t, p)
	var v map[string]any
	if err := json.Unmarshal([]byte(got), &v); err != nil {
		t.Fatalf("result is not valid JSON: %v\n%s", err, got)
	}
	// Key order is preserved (model, env, hooks, permissions), not alphabetized.
	last := -1
	for _, k := range []string{`"model"`, `"env"`, `"hooks"`, `"permissions"`} {
		i := strings.Index(got, k)
		if i < last {
			t.Errorf("key order changed around %s:\n%s", k, got)
		}
		last = i
	}
	for _, want := range []string{"node x.js", "echo bye", `"async": true`, "Bash(git status)", `"command": "` + cmd + `"`} {
		if !strings.Contains(got, want) {
			t.Errorf("lost or missing %q:\n%s", want, got)
		}
	}
	if ok, _ := Installed(p); !ok {
		t.Error("Installed = false after Install")
	}
	// A backup of the original was made.
	baks, _ := filepath.Glob(p + ".bak-*")
	if len(baks) != 1 || read(t, baks[0]) != existing {
		t.Errorf("backup: %v", baks)
	}
	// Idempotent: a second install changes nothing and makes no second backup.
	before := read(t, p)
	if changed, err := Install(p, cmd, now.Add(time.Second)); err != nil || changed || read(t, p) != before {
		t.Errorf("second Install: changed=%v err=%v", changed, err)
	}
	if baks, _ := filepath.Glob(p + ".bak-*"); len(baks) != 1 {
		t.Errorf("a no-op install must not make a backup: %v", baks)
	}
}

func TestInstallIntoEmptyAndMissing(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "sub", "settings.json")
	if changed, err := Install(missing, cmd, now); err != nil || !changed {
		t.Fatalf("missing file: %v %v", changed, err)
	}
	if ok, _ := Installed(missing); !ok {
		t.Error("not installed in the new file")
	}
	for _, content := range []string{"", "{}", `{"hooks":{}}`, `{"hooks":{"Stop":[]}}`} {
		p := write(t, content)
		if changed, err := Install(p, cmd, now); err != nil || !changed {
			t.Errorf("%q: %v %v", content, changed, err)
		}
		if ok, err := Installed(p); err != nil || !ok {
			t.Errorf("%q: Installed = %v %v", content, ok, err)
		}
	}
}

func TestRemoveOnlyOurs(t *testing.T) {
	p := write(t, existing)
	if _, err := Install(p, cmd, now); err != nil {
		t.Fatal(err)
	}
	changed, err := Remove(p, now.Add(time.Second))
	if err != nil || !changed {
		t.Fatalf("Remove: %v %v", changed, err)
	}
	got := read(t, p)
	if strings.Contains(got, "claudeoff") || !strings.Contains(got, "echo bye") || !strings.Contains(got, "node x.js") {
		t.Errorf("Remove touched the wrong things:\n%s", got)
	}
	if changed, _ := Remove(p, now); changed {
		t.Error("second Remove must be a no-op")
	}
	// If ours was the only entry, the empty containers disappear again.
	p2 := write(t, `{"model":"x"}`)
	Install(p2, cmd, now)
	Remove(p2, now.Add(time.Second))
	var v map[string]any
	json.Unmarshal([]byte(read(t, p2)), &v)
	if _, ok := v["hooks"]; ok || v["model"] != "x" {
		t.Errorf("empty hooks left behind: %v", v)
	}
}

func TestRefusesInvalidFiles(t *testing.T) {
	for _, content := range []string{`{not json`, `[]`, `{"hooks": 5}`, `{"hooks": {"SessionEnd": "x"}}`} {
		p := write(t, content)
		if _, err := Install(p, cmd, now); err == nil {
			t.Errorf("%q: expected an error", content)
		}
		if read(t, p) != content {
			t.Errorf("%q: the file must stay untouched", content)
		}
	}
}
