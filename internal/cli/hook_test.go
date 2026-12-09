package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const hookSID = "11111111-2222-4333-8444-555555555555"

func TestBuildHookCommand(t *testing.T) {
	if c, w := buildHookCommand(`C:\x\claudeoff.exe`, true); c != "claudeoff hook session-end" || w != "" {
		t.Errorf("on PATH: %q %q", c, w)
	}
	if c, w := buildHookCommand(`C:\Users\a\bin\claudeoff.exe`, false); c != "C:/Users/a/bin/claudeoff.exe hook session-end" || w == "" {
		t.Errorf("absolute: %q %q", c, w)
	}
	if c, w := buildHookCommand(`C:\Users\First Last\claudeoff.exe`, false); !strings.HasPrefix(c, `"C:/Users/First Last/claudeoff.exe" `) || !strings.Contains(w, "spaces") {
		t.Errorf("spaces: %q %q", c, w)
	}
}

func TestResumeEnv(t *testing.T) {
	got := resumeEnv([]string{"A=1", EnvResumeSession + "=old", "B=2"}, hookSID)
	if len(got) != 3 || got[2] != EnvResumeSession+"="+hookSID || got[0] != "A=1" {
		t.Errorf("got %v", got)
	}
}

func TestHookSessionEnd(t *testing.T) {
	t.Setenv("CLAUDEOFF_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	type call struct {
		exe  string
		args []string
	}
	var calls []call
	spawnDetached = func(exe string, args []string, _ string) error {
		calls = append(calls, call{exe, args})
		return nil
	}
	t.Cleanup(func() { spawnDetached = startDetached })

	run := func(input string, env ...string) {
		t.Helper()
		calls = nil
		if err := hookSessionEnd(context.Background(), strings.NewReader(input), env); err != nil {
			t.Fatalf("the hook must never fail loudly: %v", err)
		}
	}
	in := func(sid, reason string) string {
		return `{"session_id":"` + sid + `","cwd":"/work/proj","reason":"` + reason + `","hook_event_name":"SessionEnd","transcript_path":"/x"}`
	}
	other := "22222222-2222-4333-8444-555555555555"

	// Taken over through claudeoff and exited normally: a detached push is started.
	run(in(hookSID, "prompt_input_exit"), EnvResumeSession+"="+hookSID)
	if len(calls) != 1 {
		t.Fatalf("expected one spawn, got %d", len(calls))
	}
	joined := strings.Join(calls[0].args, " ")
	for _, want := range []string{"push", "--session " + hookSID, "--yes", "--after-exit", "--dir /work/proj"} {
		if !strings.Contains(joined, want) {
			t.Errorf("push args %q lack %q", joined, want)
		}
	}
	// Not started through claudeoff: nothing happens.
	run(in(hookSID, "other"))
	if len(calls) != 0 {
		t.Error("a session not resumed via claudeoff must not be pushed")
	}
	// A different session than the one taken over (e.g. switched with /resume inside Claude Code).
	run(in(other, "other"), EnvResumeSession+"="+hookSID)
	if len(calls) != 0 {
		t.Error("another session must not be pushed")
	}
	// /clear keeps the user working; opt-out variable; garbage input.
	run(in(hookSID, "clear"), EnvResumeSession+"="+hookSID)
	run(in(hookSID, "other"), EnvResumeSession+"="+hookSID, EnvNoAutoPush+"=1")
	run("not json", EnvResumeSession+"="+hookSID)
	run(in("../../etc", "other"), EnvResumeSession+"=../../etc")
	if len(calls) != 0 {
		t.Errorf("unexpected spawn: %v", calls)
	}
	// The decisions leave a trace in the log for diagnosis.
	b, _ := os.ReadFile(hookLogPath())
	if !strings.Contains(string(b), "started a background push") || !strings.Contains(string(b), "not the session taken over") {
		t.Errorf("log: %s", b)
	}
}

func TestHookInstallUninstallStatus(t *testing.T) {
	t.Setenv("CLAUDEOFF_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
	t.Setenv("NO_COLOR", "1")
	settings := filepath.Join(t.TempDir(), "settings.json")
	os.WriteFile(settings, []byte(`{"model":"x","hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo hi"}]}]}}`), 0o600)

	if code, out := run(t, "hook", "status", "--settings", settings); code != 0 || !strings.Contains(out, "not installed") {
		t.Fatalf("status before: %d %s", code, out)
	}
	if code, out := run(t, "hook", "install", "--settings", settings); code != 0 || !strings.Contains(out, "Hook installed") {
		t.Fatalf("install: %d %s", code, out)
	}
	if code, out := run(t, "hook", "install", "--settings", settings); code != 0 || !strings.Contains(out, "already installed") {
		t.Errorf("second install: %d %s", code, out)
	}
	b, _ := os.ReadFile(settings)
	if !strings.Contains(string(b), "echo hi") || !strings.Contains(string(b), "hook session-end") {
		t.Errorf("settings: %s", b)
	}
	if code, out := run(t, "hook", "status", "--settings", settings); code != 0 || !strings.Contains(out, "installed") || strings.Contains(out, "not installed") {
		t.Errorf("status after: %d %s", code, out)
	}
	if code, out := run(t, "hook", "uninstall", "--settings", settings); code != 0 || !strings.Contains(out, "removed") {
		t.Errorf("uninstall: %d %s", code, out)
	}
	if b, _ := os.ReadFile(settings); strings.Contains(string(b), "session-end") || !strings.Contains(string(b), "echo hi") {
		t.Errorf("after uninstall: %s", b)
	}
	if code, _ := run(t, "hook"); code == 0 {
		t.Error("hook without a subcommand must fail")
	}
	if code, _ := run(t, "hook", "bogus", "--settings", settings); code == 0 {
		t.Error("unknown subcommand must fail")
	}
}
