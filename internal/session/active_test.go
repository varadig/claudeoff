package session

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDetectActivity(t *testing.T) {
	home := t.TempDir()
	must(t, os.MkdirAll(filepath.Join(home, "sessions"), 0o700))
	write := func(name, body string) {
		must(t, os.WriteFile(filepath.Join(home, "sessions", name), []byte(body), 0o600))
	}
	write("100.json", `{"pid":100,"sessionId":"`+fixtureID+`","status":"busy"}`)
	write("200.json", `{"pid":200,"sessionId":"22222222-2222-4333-8444-555555555555"}`)
	write("300.json", `nem json`)
	// The .key file must not be read; even if it were, the glob does not match it.
	write("100.abc.key", `{"pid":100,"sessionId":"`+fixtureID+`"}`)

	alive := map[int]bool{}
	pidAlive = func(pid int) bool { return alive[pid] }
	t.Cleanup(func() { pidAlive = processAlive })

	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	old := File{ID: fixtureID, ModTime: now.Add(-time.Hour)}

	if a := DetectActivity(home, old, now); a.Active {
		t.Errorf("dead pid + old file: not active, got %+v", a)
	}
	alive[100] = true
	if pid := RunningPID(home, fixtureID); pid != 100 {
		t.Errorf("RunningPID = %d, want 100", pid)
	}
	if pid := RunningPID(home, "33333333-2222-4333-8444-555555555555"); pid != 0 {
		t.Errorf("RunningPID of an unknown session = %d", pid)
	}
	if a := DetectActivity(home, old, now); !a.Active || a.PID != 100 {
		t.Errorf("live pid: active, got %+v", a)
	}
	alive[100] = false
	fresh := File{ID: fixtureID, ModTime: now.Add(-10 * time.Second)}
	if a := DetectActivity(home, fresh, now); !a.Active || a.PID != 0 {
		t.Errorf("fresh modification: active, got %+v", a)
	}
	// A live pid of another session does not count.
	alive[200] = true
	if a := DetectActivity(home, old, now); a.Active {
		t.Errorf("pid of another session: not active, got %+v", a)
	}
	// A missing sessions directory is not an error either.
	if a := DetectActivity(t.TempDir(), old, now); a.Active {
		t.Errorf("empty home: %+v", a)
	}
}

func TestProcessAliveSelf(t *testing.T) {
	if !processAlive(os.Getpid()) {
		t.Error("the own process must be alive")
	}
}

func TestParseClaudeVersion(t *testing.T) {
	for in, want := range map[string]string{
		"2.1.329 (Claude Code)\n": "2.1.329",
		"claude 10.20.30":         "10.20.30",
		"valami":                  "",
	} {
		if got := ParseClaudeVersion(in); got != want {
			t.Errorf("ParseClaudeVersion(%q) = %q, want %q", in, got, want)
		}
	}
}
