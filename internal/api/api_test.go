package api

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/netip"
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

type env struct {
	t     *testing.T
	st    *store.Store
	h     http.Handler
	token string
	logs  *bytes.Buffer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	_, tok, err := st.AddDevice(context.Background(), "mac")
	if err != nil {
		t.Fatal(err)
	}
	logs := &bytes.Buffer{}
	srv := New(st, slog.New(slog.NewJSONHandler(logs, nil)), Options{MaxUploadBytes: 1 << 20, MaxUnpackedSize: 4 << 20})
	return &env{t: t, st: st, h: srv.Handler(nil), token: tok, logs: logs}
}

// do runs a request from the given source address.
func (e *env) do(method, target string, body io.Reader, contentType, remote string, auth bool) *httptest.ResponseRecorder {
	e.t.Helper()
	r := httptest.NewRequest(method, target, body)
	r.RemoteAddr = remote
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	if auth {
		r.Header.Set("Authorization", "Bearer "+e.token)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *env) lan(method, target string, body io.Reader, ct string) *httptest.ResponseRecorder {
	return e.do(method, target, body, ct, "192.168.1.50:51000", true)
}

// makeBundle is a real bundle built with bundle.Write.
func makeBundle(t *testing.T, content string) []byte {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, sid+".jsonl")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := bundle.Write(&buf, session.File{ID: sid, JSONL: p}, bundle.Options{}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func shaHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func testMeta(b []byte) protocol.HandoffMeta {
	return protocol.HandoffMeta{
		SessionID: sid, Cwd: "/Users/demo/Develop/Wanderer", OS: "darwin", Arch: "amd64",
		Title: "Összeadó <script>alert(1)</script>", FirstPrompt: "Írj egy függvényt",
		Git:          gitinfo.Info{IsRepo: true, ProjectKey: "github.com/demo/wanderer", IsGitHub: true, Branch: "main", DirtyCount: 2},
		Warnings:     []warning.Warning{{Code: warning.DirtyTree, Message: "2 uncommitted changes", Hint: "commit them"}},
		BundleSHA256: shaHex(b), BundleSize: int64(len(b)),
	}
}

// multipartBody builds the push request; the order of the parts is configurable.
func multipartBody(t *testing.T, m any, b []byte, bundleFirst bool) (io.Reader, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	writeMeta := func() {
		w, _ := mw.CreateFormField("meta")
		json.NewEncoder(w).Encode(m)
	}
	writeBundle := func() {
		w, _ := mw.CreateFormFile("bundle", "bundle.tar.gz")
		w.Write(b)
	}
	if bundleFirst {
		writeBundle()
		writeMeta()
	} else {
		writeMeta()
		writeBundle()
	}
	mw.Close()
	return &buf, mw.FormDataContentType()
}

func (e *env) push(m protocol.HandoffMeta, b []byte) *httptest.ResponseRecorder {
	body, ct := multipartBody(e.t, m, b, false)
	return e.lan("POST", "/api/v1/handoffs", body, ct)
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("JSON: %v (%s)", err, w.Body.String())
	}
	return v
}

func TestLANFilter(t *testing.T) {
	e := newEnv(t)
	cases := map[string]int{
		"192.168.1.50:1":         200,
		"10.1.2.3:1":             200,
		"172.20.0.5:1":           200,
		"127.0.0.1:1":            200,
		"169.254.10.1:1":         200,
		"[::1]:1":                200,
		"[fe80::1]:1":            200,
		"[fd12:3456::1]:1":       200,
		"8.8.8.8:1":              403,
		"172.32.0.1:1":           403,
		"[::ffff:8.8.8.8]:1":     403,
		"[2001:4860::8888]:1":    403,
		"[::ffff:192.168.1.1]:1": 200,
		"garbage":                403,
	}
	for remote, want := range cases {
		if w := e.do("GET", "/api/v1/health", nil, "", remote, false); w.Code != want {
			t.Errorf("%s: %d, want %d", remote, w.Code, want)
		}
	}
	// X-Forwarded-For does not count.
	r := httptest.NewRequest("GET", "/api/v1/health", nil)
	r.RemoteAddr = "8.8.8.8:1"
	r.Header.Set("X-Forwarded-For", "192.168.1.2")
	r.Header.Set("X-Real-IP", "192.168.1.2")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("X-Forwarded-For: %d", w.Code)
	}
	// The dashboard placeholder is filtered too.
	if w := e.do("GET", "/", nil, "", "8.8.8.8:1", false); w.Code != 403 {
		t.Errorf("dashboard from a public IP: %d", w.Code)
	}
}

func TestCheckListen(t *testing.T) {
	for addr, ok := range map[string]bool{
		":7777": true, "0.0.0.0:7777": true, "[::]:7777": true, "127.0.0.1:7777": true,
		"192.168.1.10:7777": true, "localhost:7777": true, "[fd00::1]:7777": true,
		"8.8.8.8:7777": false, "[2001:db8::1]:7777": false, "example.com:7777": false, "7777": false,
	} {
		if err := CheckListen(addr); (err == nil) != ok {
			t.Errorf("CheckListen(%q) = %v, want ok=%v", addr, err, ok)
		}
	}
	if !AllowedSource(netip.MustParseAddr("192.168.0.1")) || AllowedSource(netip.MustParseAddr("1.1.1.1")) {
		t.Error("AllowedSource")
	}
}

func TestAuth(t *testing.T) {
	e := newEnv(t)
	if w := e.do("GET", "/api/v1/health", nil, "", "192.168.1.2:1", false); w.Code != 200 {
		t.Errorf("health without a token: %d", w.Code)
	}
	endpoints := [][2]string{
		{"GET", "/api/v1/handoffs"}, {"POST", "/api/v1/handoffs"}, {"GET", "/api/v1/devices"}, {"GET", "/api/v1/whoami"},
		{"GET", "/api/v1/handoffs/" + sid}, {"GET", "/api/v1/handoffs/" + sid + "/bundle"},
		{"POST", "/api/v1/handoffs/" + sid + "/pickup"}, {"POST", "/api/v1/handoffs/" + sid + "/archive"},
	}
	for _, ep := range endpoints {
		if w := e.do(ep[0], ep[1], nil, "", "192.168.1.2:1", false); w.Code != 401 {
			t.Errorf("%s %s without a token: %d", ep[0], ep[1], w.Code)
		}
	}
	good := e.token
	e.token = "rossz"
	if w := e.lan("GET", "/api/v1/devices", nil, ""); w.Code != 401 {
		t.Errorf("rossz token: %d", w.Code)
	}
	e.token = good
	if w := e.lan("GET", "/api/v1/devices", nil, ""); w.Code != 200 {
		t.Errorf("good token: %d", w.Code)
	}
	if err := e.st.RevokeDevice(context.Background(), "mac"); err != nil {
		t.Fatal(err)
	}
	if w := e.lan("GET", "/api/v1/devices", nil, ""); w.Code != 401 {
		t.Errorf("visszavont token: %d", w.Code)
	}
	if strings.Contains(e.logs.String(), good) {
		t.Error("the token ended up in the log")
	}
}

func TestPushListPickupFlow(t *testing.T) {
	e := newEnv(t)
	b := makeBundle(t, "{\"type\":\"user\"}\n")
	w := e.push(testMeta(b), b)
	if w.Code != 201 {
		t.Fatalf("push: %d %s", w.Code, w.Body)
	}
	cr := decode[protocol.CreateResponse](t, w)
	if !session.ValidID(cr.ID) || len(cr.Warnings) != 1 {
		t.Fatalf("CreateResponse: %+v", cr)
	}

	w = e.lan("GET", "/api/v1/handoffs?warning=DIRTY_TREE&q=fuggveny&project=github.com/demo/wanderer", nil, "")
	l := decode[protocol.HandoffList](t, w)
	if w.Code != 200 || len(l.Handoffs) != 1 || l.Handoffs[0].ID != cr.ID || l.Handoffs[0].Device != "mac" {
		t.Fatalf("list: %d %+v", w.Code, l)
	}
	if !strings.Contains(e.logs.String(), `"device":"mac"`) {
		t.Error("the log has no machine name")
	}
	if strings.Contains(e.logs.String(), "fuggveny") {
		t.Error("the search text ended up in the log")
	}

	w = e.lan("GET", "/api/v1/handoffs/"+cr.ID+"/bundle", nil, "")
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), b) || w.Header().Get(protocol.HeaderSHA256) != shaHex(b) {
		t.Fatalf("bundle download: %d, sha %q", w.Code, w.Header().Get(protocol.HeaderSHA256))
	}

	w = e.lan("POST", "/api/v1/handoffs/"+cr.ID+"/pickup", strings.NewReader(`{"target_cwd":"C:\\Users\\varad\\Develop\\Wanderer"}`), "application/json")
	if w.Code != 200 {
		t.Fatalf("pickup: %d %s", w.Code, w.Body)
	}
	if w := e.lan("POST", "/api/v1/handoffs/"+cr.ID+"/pickup", strings.NewReader(`{}`), "application/json"); w.Code != 400 {
		t.Errorf("pickup without target_cwd: %d", w.Code)
	}
	h := decode[protocol.Handoff](t, e.lan("GET", "/api/v1/handoffs/"+cr.ID, nil, ""))
	if h.Status != protocol.StatusPicked || len(h.Pickups) != 1 || h.Title != "Összeadó <script>alert(1)</script>" || h.Git.DirtyCount != 2 {
		t.Fatalf("details: %+v", h)
	}

	// Another push from the same session: the old one becomes superseded.
	b2 := makeBundle(t, "{\"type\":\"user\"}\n{\"type\":\"assistant\"}\n")
	cr2 := decode[protocol.CreateResponse](t, e.push(testMeta(b2), b2))
	if len(cr2.Superseded) != 1 || cr2.Superseded[0] != cr.ID {
		t.Errorf("superseded: %+v", cr2)
	}
	if w := e.lan("POST", "/api/v1/handoffs/"+cr2.ID+"/archive", nil, ""); w.Code != 200 {
		t.Errorf("archive: %d", w.Code)
	}
	l = decode[protocol.HandoffList](t, e.lan("GET", "/api/v1/handoffs?status=archived", nil, ""))
	if len(l.Handoffs) != 1 || l.Handoffs[0].ID != cr2.ID {
		t.Errorf("archived filter: %+v", l)
	}

	if me := decode[protocol.Device](t, e.lan("GET", "/api/v1/whoami", nil, "")); me.Name != "mac" {
		t.Errorf("whoami: %+v", me)
	}
	devs := e.lan("GET", "/api/v1/devices", nil, "")
	if devs.Code != 200 || strings.Contains(devs.Body.String(), "token") || strings.Contains(devs.Body.String(), store.HashToken(e.token)) {
		t.Errorf("devices response contains a token: %s", devs.Body)
	}
}

func TestPushRejects(t *testing.T) {
	e := newEnv(t)
	b := makeBundle(t, "{}\n")
	good := testMeta(b)

	badSHA := good
	badSHA.BundleSHA256 = shaHex([]byte("other"))
	badID := good
	badID.SessionID = "../../etc"
	badSize := good
	badSize.BundleSize = 1

	var slip bytes.Buffer
	gz := gzip.NewWriter(&slip)
	tw := tar.NewWriter(gz)
	for _, n := range []string{"session/" + sid + ".jsonl", "session/" + sid + "/../../../../etc/cron.d/x"} {
		tw.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeReg, Mode: 0o600, Size: 2})
		tw.Write([]byte("{}"))
	}
	tw.Close()
	gz.Close()
	slipMeta := good
	slipMeta.BundleSHA256, slipMeta.BundleSize = shaHex(slip.Bytes()), int64(slip.Len())

	big := bytes.Repeat([]byte{1}, 2<<20)
	bigMeta := good
	bigMeta.BundleSHA256, bigMeta.BundleSize = shaHex(big), int64(len(big))

	cases := []struct {
		name string
		meta protocol.HandoffMeta
		data []byte
		want int
	}{
		{"corrupt sha", badSHA, b, 400},
		{"rossz session id", badID, b, 400},
		{"wrong size", badSize, b, 400},
		{"zip-slip", slipMeta, slip.Bytes(), 400},
		{"too large", bigMeta, big, 413},
		{"nem tar.gz", func() protocol.HandoffMeta {
			m := good
			m.BundleSHA256, m.BundleSize = shaHex([]byte("xx")), 2
			return m
		}(), []byte("xx"), 400},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if w := e.push(c.meta, c.data); w.Code != c.want {
				t.Errorf("%d, want %d: %s", w.Code, c.want, w.Body)
			}
		})
	}
	body, ct := multipartBody(t, good, b, true)
	if w := e.lan("POST", "/api/v1/handoffs", body, ct); w.Code != 400 {
		t.Errorf("reversed part order: %d", w.Code)
	}
	if w := e.lan("POST", "/api/v1/handoffs", strings.NewReader("{}"), "application/json"); w.Code != 400 {
		t.Errorf("nem multipart: %d", w.Code)
	}
	l := decode[protocol.HandoffList](t, e.lan("GET", "/api/v1/handoffs", nil, ""))
	if len(l.Handoffs) != 0 {
		t.Errorf("a rejected upload must not produce a handoff: %d", len(l.Handoffs))
	}
}

func TestIDValidationAndBadQueries(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{
		"/api/v1/handoffs/nem-uuid",
		"/api/v1/handoffs/..%2F..%2Fclaudeoff.db/bundle",
		"/api/v1/handoffs/" + sid,
		"/api/v1/handoffs/" + sid + "/bundle",
	} {
		if w := e.lan("GET", p, nil, ""); w.Code != 404 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	for _, q := range []string{"status=xyz", "warning=bad-code", "limit=-1", "since=yesterday", "cursor=garbage"} {
		if w := e.lan("GET", "/api/v1/handoffs?"+q, nil, ""); w.Code != 400 {
			t.Errorf("%s: %d", q, w.Code)
		}
	}
	if w := e.lan("GET", "/api/v1/nincs", nil, ""); w.Code != 404 {
		t.Errorf("unknown endpoint: %d", w.Code)
	}
}
