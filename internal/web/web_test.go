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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/varadig/claudeoff/internal/bundle"
	"github.com/varadig/claudeoff/internal/gitinfo"
	"github.com/varadig/claudeoff/internal/passhash"
	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/session"
	"github.com/varadig/claudeoff/internal/store"
	"github.com/varadig/claudeoff/internal/totp"
	"github.com/varadig/claudeoff/internal/warning"
)

const sid = "11111111-2222-4333-8444-555555555555"

const xss = `<script>alert("x")</script>`

// setup returns a dashboard that is logged in; setupRaw leaves the login to the test.
func setup(t *testing.T) (http.Handler, *store.Store, string) {
	t.Helper()
	h, st, id := setupRaw(t)
	ctx := context.Background()
	hash, _ := passhash.Hash("correct horse battery")
	st.SetDashboardPasswordHash(ctx, hash)
	tok := "test-session-token"
	st.CreateWebSession(ctx, tok)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie(sessionCookie); err != nil {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: tok})
		}
		h.ServeHTTP(w, r)
	}), st, id
}

func setupRaw(t *testing.T) (http.Handler, *store.Store, string) {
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
		"/h/" + id, "/projects", "/devices", "/security", "/howto"} {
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
	h, st, _ := setup(t)
	post := func(action, cookie, field string) int {
		r := httptest.NewRequest("POST", "/devices/enroll/"+action, strings.NewReader(url.Values{"csrf": {field}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: csrfCookie, Value: cookie})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	tok := strings.Repeat("a", 43)
	if c := post("pair", tok, "wrong"); c != http.StatusForbidden {
		t.Errorf("bad csrf: %d", c)
	}
	if c := post("pair", tok, tok); c != http.StatusSeeOther {
		t.Fatalf("pair: %d", c)
	}
	p, _ := st.PairingState(context.Background())
	if !p.Active || len(p.Code) != store.PairingCodeLen {
		t.Fatalf("no pairing code: %+v", p)
	}
	body := get(h, "/devices").Body.String()
	if !strings.Contains(body, p.Code) || !strings.Contains(body, "-s -- --code "+p.Code) || !strings.Contains(body, "-Code "+p.Code) {
		t.Error("the pairing code and the ready-made commands are not on the Machines page")
	}
	if c := post("close", tok, tok); c != http.StatusSeeOther {
		t.Errorf("close: %d", c)
	}
	if p, _ := st.PairingState(context.Background()); p.Active {
		t.Error("code still active after cancel")
	}
}

func TestLogin(t *testing.T) {
	h, st, id := setupRaw(t)
	ctx := context.Background()
	hash, _ := passhash.Hash("correct horse battery")
	if w := get(h, "/"); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/setup" {
		t.Fatalf("no password set: every page must lead to /setup, got %d %s", w.Code, w.Header().Get("Location"))
	}
	st.SetDashboardPasswordHash(ctx, hash)

	if w := get(h, "/h/"+id); w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/login?next=") {
		t.Fatalf("protected page: %d %s", w.Code, w.Header().Get("Location"))
	}
	// Static files, the login page and downloads stay reachable without a login.
	for _, p := range []string{"/login", "/static/app.js", "/download/setup.sh"} {
		if w := get(h, p); w.Code != 200 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}

	tok := strings.Repeat("a", 43)
	login := func(pw, code, next string) *httptest.ResponseRecorder {
		form := url.Values{"csrf": {tok}, "username": {"admin"}, "password": {pw}, "code": {code}, "next": {next}}
		r := httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: csrfCookie, Value: tok})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := login("wrong password!", "", "/"); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password: %d", w.Code)
	}
	w := login("correct horse battery", "", "https://evil.example/")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("login must not redirect off-site: %d %s", w.Code, w.Header().Get("Location"))
	}
	var sess *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie {
			sess = c
		}
	}
	if sess == nil || !sess.HttpOnly || sess.SameSite != http.SameSiteLaxMode {
		t.Fatalf("session cookie: %+v", sess)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(sess)
	rw := httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	if rw.Code != 200 {
		t.Fatalf("with session: %d", rw.Code)
	}
	// Logout ends the session server-side.
	r = httptest.NewRequest("POST", "/logout", nil)
	r.AddCookie(sess)
	h.ServeHTTP(httptest.NewRecorder(), r)
	r = httptest.NewRequest("GET", "/", nil)
	r.AddCookie(sess)
	rw = httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("after logout: %d", rw.Code)
	}
	// Login without the CSRF cookie is refused.
	r = httptest.NewRequest("POST", "/login", strings.NewReader("password=correct+horse+battery"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rw = httptest.NewRecorder()
	h.ServeHTTP(rw, r)
	if rw.Code != http.StatusForbidden {
		t.Errorf("no csrf: %d", rw.Code)
	}
}

func TestLoginTOTPAndLockout(t *testing.T) {
	h, st, _ := setupRaw(t)
	ctx := context.Background()
	hash, _ := passhash.Hash("correct horse battery")
	st.SetDashboardPasswordHash(ctx, hash)
	secret, _ := totp.NewSecret()
	st.SetTOTPSecret(ctx, secret)
	tok := strings.Repeat("a", 43)
	login := func(pw, code string) int {
		form := url.Values{"csrf": {tok}, "username": {"admin"}, "password": {pw}, "code": {code}}
		r := httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: csrfCookie, Value: tok})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	good, _ := totp.Code(secret, totp.Step(time.Now()))
	if c := login("correct horse battery", ""); c != http.StatusUnauthorized {
		t.Fatalf("password without code: %d", c)
	}
	if c := login("correct horse battery", good); c != http.StatusSeeOther {
		t.Fatalf("password + code: %d", c)
	}
	if c := login("correct horse battery", good); c != http.StatusUnauthorized {
		t.Fatalf("a code works once: %d", c)
	}
	for i := 0; i < 5; i++ {
		login("nope nope nope", "000000")
	}
	if c := login("correct horse battery", good); c != http.StatusTooManyRequests {
		t.Fatalf("lockout: %d", c)
	}
}

func TestDeviceButtons(t *testing.T) {
	h, st, _ := setup(t) // setup() has handoffs from "mac-intel", so that machine is in use
	ctx := context.Background()
	ds, _ := st.Devices(ctx)
	mac := ds[0]
	spare, _, _ := st.AddDevice(ctx, "spare")
	tok := strings.Repeat("a", 43)
	post := func(id int64, action, field string) (int, string) {
		r := httptest.NewRequest("POST", "/devices/"+strconv.FormatInt(id, 10)+"/"+action, strings.NewReader(url.Values{"csrf": {field}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: csrfCookie, Value: tok})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Header().Get("Location")
	}
	if c, _ := post(spare.ID, "revoke", "wrong"); c != http.StatusForbidden {
		t.Fatalf("csrf: %d", c)
	}
	if _, loc := post(spare.ID, "delete", tok); !strings.Contains(loc, "not-revoked") {
		t.Errorf("delete while active: %s", loc)
	}
	post(spare.ID, "revoke", tok)
	if _, loc := post(spare.ID, "delete", tok); !strings.Contains(loc, "deleted") {
		t.Errorf("delete revoked: %s", loc)
	}
	post(mac.ID, "revoke", tok)
	if _, loc := post(mac.ID, "delete", tok); !strings.Contains(loc, "in-use") {
		t.Errorf("a machine with history must stay: %s", loc)
	}
	if c, _ := post(9999, "revoke", tok); c != http.StatusNotFound {
		t.Errorf("unknown machine: %d", c)
	}
}

func TestSecurityPage2FA(t *testing.T) {
	h, st, _ := setup(t)
	ctx := context.Background()
	tok := strings.Repeat("a", 43)
	post := func(action string, form url.Values) *httptest.ResponseRecorder {
		form.Set("csrf", tok)
		r := httptest.NewRequest("POST", "/security/"+action, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: csrfCookie, Value: tok})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := post("start", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("start: %d", w.Code)
	}
	if s, _ := st.TOTPSecret(ctx); s != "" {
		t.Fatal("secret active before confirmation")
	}
	pending, _ := st.PendingTOTP(ctx)
	if body := get(h, "/security").Body.String(); !strings.Contains(body, "data:image/png;base64,") {
		t.Error("no QR code on the page")
	}
	if w := post("enable", url.Values{"code": {"000000"}}); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong code: %d", w.Code)
	}
	good, _ := totp.Code(pending, totp.Step(time.Now()))
	if w := post("enable", url.Values{"code": {good}}); w.Code != http.StatusSeeOther {
		t.Fatalf("enable: %d", w.Code)
	}
	if s, _ := st.TOTPSecret(ctx); s != pending {
		t.Fatal("secret not activated")
	}
	if w := post("disable", url.Values{"code": {good}}); w.Code != http.StatusUnauthorized {
		t.Fatalf("the confirming code must not disable (already used): %d", w.Code)
	}
	next, _ := totp.Code(pending, totp.Step(time.Now())+1)
	if w := post("disable", url.Values{"code": {next}}); w.Code != http.StatusSeeOther {
		t.Fatalf("disable: %d", w.Code)
	}
	if s, _ := st.TOTPSecret(ctx); s != "" {
		t.Fatal("secret still active")
	}
}

func TestSetupWizard(t *testing.T) {
	h, st, _ := setupRaw(t)
	ctx := context.Background()
	tok := strings.Repeat("a", 43)
	post := func(form url.Values) *httptest.ResponseRecorder {
		form.Set("csrf", tok)
		r := httptest.NewRequest("POST", "/setup", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: csrfCookie, Value: tok})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	// The admin pages, the enrollment button and the TOTP setup are all closed to a stranger.
	for _, p := range []string{"/", "/devices", "/security", "/h/x"} {
		if w := get(h, p); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/setup" {
			t.Errorf("%s: %d %s", p, w.Code, w.Header().Get("Location"))
		}
	}
	for _, p := range []string{"/devices/enroll/open", "/security/start", "/devices/1/revoke"} {
		r := httptest.NewRequest("POST", p, strings.NewReader(url.Values{"csrf": {tok}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: csrfCookie, Value: tok})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/setup" {
			t.Errorf("POST %s: %d %s", p, w.Code, w.Header().Get("Location"))
		}
	}
	if s, _ := st.PendingTOTP(ctx); s != "" {
		t.Fatal("a stranger started the TOTP setup")
	}
	// Without the token the page explains, but offers no form.
	if body := get(h, "/setup").Body.String(); strings.Contains(body, `name="password"`) {
		t.Error("the form is shown without a token")
	}
	setupToken, _ := st.SetupToken(ctx)
	if setupToken == "" {
		t.Fatal("no setup token")
	}
	if body := get(h, "/setup?token="+setupToken).Body.String(); !strings.Contains(body, `name="password"`) {
		t.Error("no form with the right token")
	}
	if w := post(url.Values{"token": {"wrong"}, "password": {"correct horse battery"}, "password2": {"correct horse battery"}}); w.Code != http.StatusForbidden {
		t.Errorf("wrong token: %d", w.Code)
	}
	if h, _ := st.DashboardPasswordHash(ctx); h != "" {
		t.Fatal("password set with a wrong token")
	}
	if w := post(url.Values{"token": {setupToken}, "password": {"short"}, "password2": {"short"}}); w.Code != http.StatusBadRequest {
		t.Errorf("short password: %d", w.Code)
	}
	if w := post(url.Values{"token": {setupToken}, "password": {"correct horse battery"}, "password2": {"different one here"}}); w.Code != http.StatusBadRequest {
		t.Errorf("mismatch: %d", w.Code)
	}
	if w := post(url.Values{"token": {setupToken}, "username": {"bad name!"}, "password": {"correct horse battery"}, "password2": {"correct horse battery"}}); w.Code != http.StatusBadRequest {
		t.Errorf("invalid user name: %d", w.Code)
	}
	w := post(url.Values{"token": {setupToken}, "username": {"gabor"}, "password": {"correct horse battery"}, "password2": {"correct horse battery"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("setup: %d", w.Code)
	}
	logged := false
	for _, c := range w.Result().Cookies() {
		logged = logged || c.Name == sessionCookie
	}
	if !logged {
		t.Error("not logged in after setup")
	}
	if t2, _ := st.SetupToken(ctx); t2 != "" {
		t.Error("the setup token must be gone once a password exists")
	}
	if w := get(h, "/setup"); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
		t.Errorf("setup after completion: %d %s", w.Code, w.Header().Get("Location"))
	}
}

func TestSecuritySettings(t *testing.T) {
	h, st, _ := setup(t)
	ctx := context.Background()
	tok := strings.Repeat("a", 43)
	post := func(action string, form url.Values) *httptest.ResponseRecorder {
		form.Set("csrf", tok)
		r := httptest.NewRequest("POST", "/security/"+action, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: csrfCookie, Value: tok})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := post("mode", url.Values{"mode": {"totp"}}); w.Code != http.StatusConflict {
		t.Errorf("totp mode without 2FA: %d", w.Code)
	}
	if w := post("mode", url.Values{"mode": {"bogus"}}); w.Code != http.StatusBadRequest {
		t.Errorf("unknown mode: %d", w.Code)
	}
	if w := post("mode", url.Values{"mode": {"off"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("mode: %d", w.Code)
	}
	if m, _ := st.EnrollmentMode(ctx); m != "off" {
		t.Errorf("stored mode %q", m)
	}
	if body := get(h, "/devices").Body.String(); !strings.Contains(body, "Self-registration is disabled") {
		t.Error("the Machines page ignores the dashboard's mode")
	}

	good := url.Values{"current": {"correct horse battery"}, "password": {"another long passphrase"}, "password2": {"another long passphrase"}}
	if w := post("password", url.Values{"current": {"wrong password!!"}, "password": {"another long passphrase"}, "password2": {"another long passphrase"}}); w.Code != http.StatusUnauthorized {
		t.Errorf("wrong current password: %d", w.Code)
	}
	if w := post("password", url.Values{"current": {"correct horse battery"}, "password": {"short"}, "password2": {"short"}}); w.Code != http.StatusBadRequest {
		t.Errorf("short password: %d", w.Code)
	}
	w := post("password", good)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("password change: %d", w.Code)
	}
	hash, _ := st.DashboardPasswordHash(ctx)
	if !passhash.Verify("another long passphrase", hash) {
		t.Error("the new password is not stored")
	}
	fresh := false
	for _, c := range w.Result().Cookies() {
		fresh = fresh || c.Name == sessionCookie && c.Value != ""
	}
	if !fresh {
		t.Error("the user was logged out by changing their own password")
	}
}

func TestLoginNeedsTheUserName(t *testing.T) {
	h, st, _ := setupRaw(t)
	ctx := context.Background()
	hash, _ := passhash.Hash("correct horse battery")
	if err := st.SetDashboardCredentials(ctx, "gabor", hash); err != nil {
		t.Fatal(err)
	}
	tok := strings.Repeat("a", 43)
	login := func(user string) int {
		form := url.Values{"csrf": {tok}, "username": {user}, "password": {"correct horse battery"}}
		r := httptest.NewRequest("POST", "/login", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: csrfCookie, Value: tok})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, u := range []string{"admin", "", "Gabor"} {
		if c := login(u); c != http.StatusUnauthorized {
			t.Errorf("user %q with the right password: %d", u, c)
		}
	}
	if c := login("gabor"); c != http.StatusSeeOther {
		t.Errorf("right user: %d", c)
	}
}
