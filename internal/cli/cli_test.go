package cli

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/varadig/claudeoff/internal/api"
	"github.com/varadig/claudeoff/internal/session"
	"github.com/varadig/claudeoff/internal/store"
)

const sid = "11111111-2222-4333-8444-555555555555"

func run(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := Main(args, &UI{In: strings.NewReader(""), Out: &out, Err: &out})
	return code, out.String()
}

// TestLoginPushListPull is the full round trip against a real (in-test) server, with two separate
// "machines" (two Claude homes), without touching the user's real ~/.claude.
func TestLoginPushListPull(t *testing.T) {
	st, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_, tok, _ := st.AddDevice(context.Background(), "teszt-mac")
	srv := httptest.NewServer(api.New(st, slog.New(slog.NewTextHandler(io.Discard, nil)),
		api.Options{MaxUploadBytes: 10 << 20, MaxUnpackedSize: 50 << 20}).Handler(nil))
	defer srv.Close()

	base := t.TempDir()
	t.Setenv("CLAUDEOFF_CONFIG", filepath.Join(base, "config.toml"))
	t.Setenv("NO_COLOR", "1")

	// Source "machine": a non-git project with one session.
	src := filepath.Join(base, "src proj")
	srcHome := filepath.Join(base, "src-claude")
	os.MkdirAll(src, 0o700)
	srcReal, _ := filepath.EvalSymlinks(src)
	pdir := filepath.Join(srcHome, "projects", session.EncodeCwd(srcReal))
	os.MkdirAll(pdir, 0o700)
	line := func(cwd string) string {
		return `{"type":"user","message":{"role":"user","content":"Szia"},"cwd":` + strings.ReplaceAll(`"`+cwd+`"`, `\`, `\\`) + `,"sessionId":"` + sid + `","timestamp":"2026-12-01T10:00:00.000Z"}` + "\n"
	}
	os.WriteFile(filepath.Join(pdir, sid+".jsonl"), []byte(line(srcReal)), 0o600)
	t.Setenv("CLAUDE_CONFIG_DIR", srcHome)

	if code, out := run(t, "login", srv.URL, tok); code != 0 || !strings.Contains(out, "teszt-mac") {
		t.Fatalf("login: %d %s", code, out)
	}
	if st, _ := os.Stat(os.Getenv("CLAUDEOFF_CONFIG")); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("a konfig joga %v, nem 0600", st.Mode().Perm())
	}
	if code, out := run(t, "push", "--dir", src); code == 0 || !strings.Contains(out, "NO_GIT") || !strings.Contains(out, "--yes") {
		t.Errorf("with warnings and no --yes it must stop in non-interactive mode: %d %s", code, out)
	}
	code, out := run(t, "push", "--dir", src, "--yes", "--note", "teszt")
	if code != 0 || !strings.Contains(out, "NO_GIT") || !strings.Contains(out, "Handoff:") {
		t.Fatalf("push: %d %s", code, out)
	}
	if code, out := run(t, "list", "--warning", "NO_GIT"); code != 0 || !strings.Contains(out, "src proj") || !strings.Contains(out, "waiting") {
		t.Errorf("list: %d %s", code, out)
	}

	// Target "machine": another Claude home, another directory.
	dst := filepath.Join(base, "cél")
	os.MkdirAll(dst, 0o700)
	dstReal, _ := filepath.EvalSymlinks(dst)
	dstHome := filepath.Join(base, "dst-claude")
	t.Setenv("CLAUDE_CONFIG_DIR", dstHome)
	code, out = run(t, "pull", "--latest", "--into", dst)
	if code != 0 || !strings.Contains(out, "NO_GIT") || !strings.Contains(out, "sha256 ok") {
		t.Fatalf("pull: %d %s", code, out)
	}
	placed := filepath.Join(dstHome, "projects", session.EncodeCwd(dstReal), sid+".jsonl")
	b, err := os.ReadFile(placed)
	if err != nil || string(b) != line(dstReal) {
		t.Fatalf("elhelyezett session: %q %v\n want %q", b, err, line(dstReal))
	}
	if code, out := run(t, "list"); code != 0 || !strings.Contains(out, "picked up: teszt-mac") {
		t.Errorf("after pickup: %s", out)
	}
	// map + resume with the project key; without running claude (pull instead of --resume).
	if code, out := run(t, "map", "src proj", dst); code != 0 {
		t.Errorf("map: %s", out)
	}
	if code, out := run(t, "pull", "--latest", "--project", "src proj"); code != 0 || !strings.Contains(out, "up to date") {
		t.Errorf("pull into the mapped directory: %d %s", code, out)
	}
}

func TestReorder(t *testing.T) {
	tests := map[string][]string{
		"abc --resume":          {"--resume", "abc"},
		"--resume abc":          {"--resume", "abc"},
		"abc --into /x --force": {"--into", "/x", "--force", "abc"},
		"--project . --latest":  {"--project", ".", "--latest"},
		"--into=/x abc":         {"--into=/x", "abc"},
	}
	for in, want := range tests {
		if got := reorder(strings.Fields(in)); !reflect.DeepEqual(got, want) {
			t.Errorf("reorder(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestUnknownCommand(t *testing.T) {
	if code, _ := run(t, "nincsilyen"); code != 2 {
		t.Error("ismeretlen parancs: exit 2")
	}
	if code, out := run(t, "help"); code != 0 || !strings.Contains(out, "resume") {
		t.Error("help")
	}
}
