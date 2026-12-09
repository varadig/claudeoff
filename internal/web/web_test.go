package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/varadig/claudeoff/internal/bundle"
	"github.com/varadig/claudeoff/internal/gitinfo"
	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/session"
	"github.com/varadig/claudeoff/internal/store"
	"github.com/varadig/claudeoff/internal/warning"
)

const sid = "11111111-2222-4333-8444-555555555555"

const xss = `<script>alert("x")</script>`

func setup(t *testing.T) (http.Handler, *store.Store, string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	dev, _, _ := st.AddDevice(ctx, "mac-intel")

	// A real bundle in the blob store, so the preview runs too.
	dir := t.TempDir()
	jsonl := filepath.Join(dir, sid+".jsonl")
	line := `{"type":"user","message":{"role":"user","content":"` + strings.ReplaceAll(xss, `"`, `\"`) + ` kérdés"},"timestamp":"2026-12-01T10:00:00.000Z"}` + "\n" +
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"válasz"},{"type":"tool_use","name":"Bash","id":"t","input":{}}]},"timestamp":"2026-12-01T10:00:01.000Z"}` + "\n"
	os.WriteFile(jsonl, []byte(line), 0o600)
	var buf bytes.Buffer
	if err := bundle.Write(&buf, session.File{ID: sid, JSONL: jsonl}, bundle.Options{}); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	sha := hex.EncodeToString(sum[:])
	p, err := st.Blobs.Receive(bytes.NewReader(buf.Bytes()), 1<<20, sha)
	if err != nil {
		t.Fatal(err)
	}
	p.Commit()

	id, _, err := st.CreateHandoff(ctx, dev, protocol.HandoffMeta{
		SessionID: sid, Cwd: "/Users/demo/Develop/Wanderer", OS: "darwin", Title: "Cím " + xss,
		FirstPrompt: xss, Git: gitinfo.Info{IsRepo: true, ProjectKey: "wanderer", Branch: "main"},
		Warnings:     []warning.Warning{{Code: warning.NoGitHubRemote, Message: "no GitHub " + xss, Hint: "to do"}},
		BundleSHA256: sha, BundleSize: int64(buf.Len()), ContextTokens: 182000,
	})
	if err != nil {
		t.Fatal(err)
	}
	dl := t.TempDir()
	os.WriteFile(filepath.Join(dl, "claudeoff-windows-amd64.exe"), []byte("MZ"), 0o644)
	os.WriteFile(filepath.Join(dl, "titok.txt"), []byte("titok"), 0o644)
	os.WriteFile(filepath.Join(dl, "setup.ps1"), []byte("Write-Host 'ő'"), 0o644)
	os.WriteFile(filepath.Join(dl, "setup.sh"), []byte("echo 'ő'"), 0o644)
	d, err := New(st, slog.New(slog.NewTextHandler(io.Discard, nil)), dl)
	if err != nil {
		t.Fatal(err)
	}
	return d.Handler(), st, id
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func TestPagesRenderAndEscape(t *testing.T) {
	h, _, id := setup(t)
	for _, path := range []string{"/", "/?q=cim&warning=any&since=7d", "/?warning=NO_GITHUB_REMOTE&device=mac-intel",
		"/h/" + id, "/projects", "/devices", "/howto"} {
		w := get(h, path)
		body := w.Body.String()
		if w.Code != 200 {
			t.Errorf("%s: %d", path, w.Code)
		}
		if strings.Contains(body, xss) {
			t.Errorf("%s: escape-eletlen <script> a kimenetben", path)
		}
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), "default-src 'self'") || w.Header().Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: missing security headers", path)
		}
	}
	list := get(h, "/").Body.String()
	for _, want := range []string{"No GitHub repo", "mac-intel", "wanderer", "waiting", "context ~182k", "warn-text"} {
		if !strings.Contains(list, want) {
			t.Errorf("missing from the list: %q", want)
		}
	}
	det := get(h, "/h/"+id).Body.String()
	for _, want := range []string{"claudeoff pull " + id + " --resume", "válasz", "1 tool call(s)", "Bash", "What to do", "~182k tokens", "consider /compact"} {
		if !strings.Contains(det, want) {
			t.Errorf("missing from the details: %q", want)
		}
	}
	howto := get(h, "/howto").Body.String()
	for _, want := range []string{"How it works", "claudeoff push", "claudeoff resume", "Uncommitted changes", "How to"} {
		if !strings.Contains(howto, want) {
			t.Errorf("missing from the how-to page: %q", want)
		}
	}
	if !strings.Contains(howto, "http://example.com") {
		t.Error("the how-to examples must use the address the browser used")
	}
	if !strings.Contains(get(h, "/?q=nincstalalat").Body.String(), "No handoffs match the filters.") {
		t.Error("empty result message")
	}
}

func TestNotFoundAndTraversal(t *testing.T) {
	h, _, _ := setup(t)
	for _, path := range []string{"/h/nem-uuid", "/h/" + sid, "/nincs", "/static/../web.go", "/static/%2e%2e/web.go"} {
		if w := get(h, path); w.Code != 404 && (w.Code < 300 || w.Code > 399) {
			t.Errorf("%s: %d", path, w.Code)
		} else if strings.Contains(w.Body.String(), "package web") {
			t.Errorf("%s: a source file leaked", path)
		}
	}
	if w := get(h, "/download/claudeoff-windows-amd64.exe"); w.Code != 200 || w.Body.String() != "MZ" {
		t.Errorf("download: %d", w.Code)
	}
	if w := get(h, "/download/setup.ps1"); w.Code != 200 || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Errorf("setup script: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	if w := get(h, "/download/setup.sh"); w.Code != 200 || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Errorf("macOS setup script: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	for _, p := range []string{"/download/titok.txt", "/download/..%2Ftitok.txt", "/download/claudeoff-windows-amd64.exe%2F..%2F..%2Ftitok.txt"} {
		if w := get(h, p); w.Code == 200 || strings.Contains(w.Body.String(), "titok") && !strings.Contains(w.Body.String(), "<html") {
			t.Errorf("%s: must not be served (%d)", p, w.Code)
		}
	}
	if !strings.Contains(get(h, "/devices").Body.String(), "claudeoff-windows-amd64.exe") || strings.Contains(get(h, "/devices").Body.String(), "titok.txt") {
		t.Error("the download list on the Machines page")
	}
	if w := get(h, "/static/style.css"); w.Code != 200 || !strings.Contains(w.Body.String(), "--bg") {
		t.Errorf("static: %d", w.Code)
	}
}

func TestArchiveCSRF(t *testing.T) {
	h, st, id := setup(t)
	post := func(cookie, field string) int {
		form := url.Values{"csrf": {field}}
		r := httptest.NewRequest("POST", "/h/"+id+"/archive", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: csrfCookie, Value: cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	tok := strings.Repeat("a", 43)
	if c := post("", tok); c != 403 {
		t.Errorf("without a cookie: %d", c)
	}
	if c := post(tok, strings.Repeat("b", 43)); c != 403 {
		t.Errorf("different token: %d", c)
	}
	if hh, _ := st.Handoff(context.Background(), id); hh.Status != "waiting" {
		t.Fatal("must not archive without CSRF")
	}
	if c := post(tok, tok); c != http.StatusSeeOther {
		t.Errorf("valid token: %d", c)
	}
	if hh, _ := st.Handoff(context.Background(), id); hh.Status != "archived" {
		t.Errorf("status: %s", hh.Status)
	}
	// The detail page sets an HttpOnly + SameSite=Strict CSRF cookie.
	w := get(h, "/h/"+id)
	ck := w.Result().Cookies()
	if len(ck) != 1 || !ck[0].HttpOnly || ck[0].SameSite != http.SameSiteStrictMode {
		t.Errorf("csrf cookie: %+v", ck)
	}
}

func TestEnrollButton(t *testing.T) {
	h, _, _ := setup(t)
	post := func(action, cookie, field string) int {
		r := httptest.NewRequest("POST", "/devices/enroll/"+action, strings.NewReader(url.Values{"csrf": {field}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: csrfCookie, Value: cookie})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	tok := strings.Repeat("a", 43)
	// setup() leaves the mode unset: the window buttons only work in "window" mode.
	if c := post("open", tok, tok); c != http.StatusConflict {
		t.Errorf("mode not window: %d", c)
	}
}
