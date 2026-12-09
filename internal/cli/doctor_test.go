package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/varadig/claudeoff/internal/client"
)

func doctorOut(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := cmdDoctor(context.Background(), &UI{In: strings.NewReader(""), Out: &out, Err: &out}, args)
	return out.String(), err
}

func TestDoctorNoLogin(t *testing.T) {
	t.Setenv("CLAUDEOFF_CONFIG", filepath.Join(t.TempDir(), "none.toml"))
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	out, err := doctorOut(t)
	if err == nil || !strings.Contains(out, "not registered") || !strings.Contains(out, "claudeoff enroll") {
		t.Errorf("err=%v\n%s", err, out)
	}
}

func TestDoctorServerChecks(t *testing.T) {
	skew := time.Duration(0)
	token := "good"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", time.Now().Add(skew).UTC().Format(http.TimeFormat))
		switch r.URL.Path {
		case "/api/v1/health":
			w.Write([]byte(`{"service":"claudeoff","version":"v9.9.9","api_version":1}`))
		case "/api/v1/whoami":
			if r.Header.Get("Authorization") != "Bearer "+token {
				w.WriteHeader(401)
				w.Write([]byte(`{"error":"unknown or revoked token"}`))
				return
			}
			w.Write([]byte(`{"id":1,"name":"mac","created_at":"2026-12-01T10:00:00Z"}`))
		}
	}))
	defer srv.Close()
	cfg := filepath.Join(t.TempDir(), "c.toml")
	t.Setenv("CLAUDEOFF_CONFIG", cfg)
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	if err := (client.Config{Server: srv.URL, Token: "good", DeviceName: "mac"}).Save(cfg); err != nil {
		t.Fatal(err)
	}
	out, _ := doctorOut(t)
	for _, want := range []string{"answers", `this machine is "mac"`, "clock agrees"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	skew = 10 * time.Minute
	if out, _ := doctorOut(t); !strings.Contains(out, "clock differs") {
		t.Errorf("clock skew not reported:\n%s", out)
	}
	token = "other"
	out, err := doctorOut(t)
	if err == nil || !strings.Contains(out, "does not accept this machine's token") {
		t.Errorf("revoked token: %v\n%s", err, out)
	}
	srv.Close()
	if out, err := doctorOut(t); err == nil || !strings.Contains(out, "claudeoff enroll") {
		t.Errorf("server down: %v\n%s", err, out)
	}
	_ = os.Remove(cfg)
}
