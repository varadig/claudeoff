package server

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	c, err := LoadConfig(filepath.Join(dir, "nincs.toml"), false)
	if err != nil || c != Defaults() {
		t.Fatalf("missing, not explicit: %+v %v", c, err)
	}
	if _, err := LoadConfig(filepath.Join(dir, "nincs.toml"), true); err == nil {
		t.Error("missing explicit config: an error is expected")
	}
	p := filepath.Join(dir, "server.toml")
	os.WriteFile(p, []byte("listen = \"192.168.1.10:7777\"\ndata_dir = \"/srv/claudeoff\"\nmax_upload_mb = 300\n"), 0o600)
	c, err = LoadConfig(p, true)
	if err != nil || c.Listen != "192.168.1.10:7777" || c.DataDir != "/srv/claudeoff" || c.MaxUploadMB != 300 || c.RetentionDays != 90 {
		t.Errorf("loading: %+v %v", c, err)
	}
	os.WriteFile(p, []byte("listn = \":1\"\n"), 0o600)
	if _, err := LoadConfig(p, true); err == nil || !strings.Contains(err.Error(), "listn") {
		t.Errorf("mistyped key: %v", err)
	}
	os.WriteFile(p, []byte("enrollment = \"sometimes\"\n"), 0o600)
	if _, err := LoadConfig(p, true); err == nil || !strings.Contains(err.Error(), "enrollment") {
		t.Errorf("invalid enrollment mode: %v", err)
	}
	os.WriteFile(p, []byte("max_upload_mb = 0\n"), 0o600)
	if _, err := LoadConfig(p, true); err == nil {
		t.Error("invalid value")
	}
}

func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Main(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestDeviceCommands(t *testing.T) {
	t.Setenv("CLAUDEOFF_CONFIG", "")
	data := t.TempDir()
	code, out, errs := run(t, "device", "add", "mac-intel", "--data", data)
	if code != 0 {
		t.Fatalf("add: %d %s", code, errs)
	}
	tok := regexp.MustCompile(`claudeoff login http://<server> (\S+)`).FindStringSubmatch(out)
	if tok == nil || len(tok[1]) < 40 {
		t.Fatalf("no login command in the output: %s", out)
	}
	if code, _, _ := run(t, "device", "add", "mac-intel", "--data", data); code == 0 {
		t.Error("duplicate name")
	}
	code, out, _ = run(t, "device", "list", "--data", data)
	if code != 0 || !strings.Contains(out, "mac-intel") || strings.Contains(out, tok[1]) {
		t.Errorf("list: %d %s", code, out)
	}
	if code, _, _ := run(t, "device", "revoke", "--data", data, "mac-intel"); code != 0 {
		t.Error("revoke (name after the flag)")
	}
	_, out, _ = run(t, "device", "list", "--data", data)
	if !strings.Contains(out, "revoked") {
		t.Errorf("list after revoke: %s", out)
	}
	if code, _, _ := run(t, "device", "revoke", "mac-intel", "--data", data); code == 0 {
		t.Error("second revoke")
	}
	if code, _, _ := run(t, "device"); code == 0 {
		t.Error("missing subcommand")
	}
}

func TestServeRefusesPublicListen(t *testing.T) {
	t.Setenv("CLAUDEOFF_CONFIG", "")
	code, _, errs := run(t, "serve", "--data", t.TempDir(), "--listen", "8.8.8.8:7777")
	if code == 0 || !strings.Contains(errs, "public address") {
		t.Errorf("public listen: %d %s", code, errs)
	}
	if code, _, _ := run(t, "ismeretlen"); code != 2 {
		t.Error("unknown command exits with 2")
	}
}

func TestEnrollCommands(t *testing.T) {
	t.Setenv("CLAUDEOFF_CONFIG", "")
	data := t.TempDir()
	if _, out, _ := run(t, "enroll", "status", "--data", data); !strings.Contains(out, "closed") {
		t.Errorf("initial status: %q", out)
	}
	if code, _, errs := run(t, "enroll", "open", "--ttl", "5m", "--count", "2", "--data", data); code != 0 {
		t.Fatalf("open: %s", errs)
	}
	if _, out, _ := run(t, "enroll", "status", "--data", data); !strings.Contains(out, "2 slot") {
		t.Errorf("status after open: %q", out)
	}
	run(t, "enroll", "close", "--data", data)
	if _, out, _ := run(t, "enroll", "status", "--data", data); !strings.Contains(out, "closed") {
		t.Errorf("status after close: %q", out)
	}
}
