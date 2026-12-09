package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/totp"
)

func (e *env) enroll(mode, name, remote string) (int, protocol.EnrollResponse) {
	e.t.Helper()
	srv := New(e.st, slog.New(slog.NewJSONHandler(e.logs, nil)), Options{MaxUploadBytes: 1 << 20, MaxUnpackedSize: 4 << 20, Enrollment: mode})
	h := srv.Handler(nil)
	w := (&env{t: e.t, st: e.st, h: h, token: e.token, logs: e.logs}).do("POST", "/api/v1/enroll",
		strings.NewReader(`{"name":"`+name+`"}`), "application/json", remote, false)
	var out protocol.EnrollResponse
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestEnrollWindow(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	lan := "192.168.1.20:5000"

	if code, _ := e.enroll(EnrollWindow, "laptop", lan); code != http.StatusForbidden {
		t.Fatalf("closed window: %d", code)
	}
	if err := e.st.OpenEnrollment(ctx, time.Minute, 1); err != nil {
		t.Fatal(err)
	}
	if code, _ := e.enroll(EnrollWindow, "laptop", "8.8.8.8:5000"); code != http.StatusForbidden {
		t.Fatalf("non-LAN source: %d", code)
	}
	code, res := e.enroll(EnrollWindow, "laptop", lan)
	if code != http.StatusOK || res.Token == "" || res.Device.Name != "laptop" {
		t.Fatalf("enroll: %d %+v", code, res)
	}
	// The token works.
	if _, err := e.st.DeviceByToken(ctx, res.Token); err != nil {
		t.Fatal(err)
	}
	// Single use: the window is now used up.
	if code, _ := e.enroll(EnrollWindow, "second", lan); code != http.StatusForbidden {
		t.Fatalf("used-up window: %d", code)
	}
	if w, _ := e.st.Enrollment(ctx); w.Open {
		t.Error("window still open after use")
	}
}

func TestEnrollNameAndModes(t *testing.T) {
	e := newEnv(t) // already has an active device "mac"
	lan := "10.0.0.7:1234"
	if code, res := e.enroll(EnrollOpen, "mac", lan); code != http.StatusOK || res.Device.Name != "mac-2" {
		t.Fatalf("name clash must get a suffix, never take over the existing machine: %d %+v", code, res)
	}
	if code, _ := e.enroll(EnrollOpen, "bad name!", lan); code != http.StatusBadRequest {
		t.Fatalf("invalid name: %d", code)
	}
	if code, _ := e.enroll(EnrollOff, "x", lan); code != http.StatusForbidden {
		t.Fatalf("off: %d", code)
	}
	// A failed enrollment must not burn the window slot.
	e.st.OpenEnrollment(context.Background(), time.Minute, 1)
	e.enroll(EnrollWindow, "bad name!", lan)
	if w, _ := e.st.Enrollment(context.Background()); !w.Open || w.Remaining != 1 {
		t.Errorf("slot lost: %+v", w)
	}
}

func TestEnrollOpenRateLimit(t *testing.T) {
	e := newEnv(t)
	srv := New(e.st, slog.New(slog.NewJSONHandler(e.logs, nil)), Options{MaxUploadBytes: 1 << 20, MaxUnpackedSize: 4 << 20, Enrollment: EnrollOpen})
	h := &env{t: t, st: e.st, h: srv.Handler(nil), logs: e.logs}
	got429 := false
	for i := 0; i < 12; i++ {
		w := h.do("POST", "/api/v1/enroll", strings.NewReader(`{"name":"m`+string(rune('a'+i))+`"}`), "application/json", "10.0.0.7:1", false)
		got429 = got429 || w.Code == http.StatusTooManyRequests
	}
	if !got429 {
		t.Error("open mode must rate-limit")
	}
}

func (e *env) enrollCode(mode, name, code string) int {
	e.t.Helper()
	srv := New(e.st, slog.New(slog.NewJSONHandler(e.logs, nil)), Options{MaxUploadBytes: 1 << 20, MaxUnpackedSize: 4 << 20, Enrollment: mode})
	h := &env{t: e.t, st: e.st, h: srv.Handler(nil), logs: e.logs}
	body := `{"name":"` + name + `","code":"` + code + `"}`
	return h.do("POST", "/api/v1/enroll", strings.NewReader(body), "application/json", "10.0.0.7:1", false).Code
}

func TestEnrollTOTP(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if code := e.enrollCode(EnrollTOTP, "a", ""); code != http.StatusForbidden {
		t.Fatalf("totp mode without a secret: %d", code)
	}
	secret, _ := totp.NewSecret()
	e.st.SetTOTPSecret(ctx, secret)

	if code := e.enrollCode(EnrollTOTP, "a", ""); code != http.StatusUnauthorized {
		t.Fatalf("missing code: %d", code)
	}
	good, _ := totp.Code(secret, totp.Step(time.Now()))
	if code := e.enrollCode(EnrollTOTP, "a", good); code != http.StatusOK {
		t.Fatalf("valid code: %d", code)
	}
	// The same code cannot be used twice.
	if code := e.enrollCode(EnrollTOTP, "b", good); code != http.StatusUnauthorized {
		t.Fatalf("replayed code: %d", code)
	}
	// Window mode needs the window AND the code once a secret exists.
	e.st.OpenEnrollment(ctx, time.Minute, 1)
	if code := e.enrollCode(EnrollWindow, "c", ""); code != http.StatusUnauthorized {
		t.Fatalf("window + no code: %d", code)
	}
	if w, _ := e.st.Enrollment(ctx); !w.Open {
		t.Error("a missing code must not burn the window")
	}
}

func TestEnrollCodeLockout(t *testing.T) {
	e := newEnv(t)
	secret, _ := totp.NewSecret()
	e.st.SetTOTPSecret(context.Background(), secret)
	srv := New(e.st, slog.New(slog.NewJSONHandler(e.logs, nil)), Options{MaxUploadBytes: 1 << 20, MaxUnpackedSize: 4 << 20, Enrollment: EnrollOpen})
	h := &env{t: t, st: e.st, h: srv.Handler(nil), logs: e.logs}
	try := func(code string) int {
		return h.do("POST", "/api/v1/enroll", strings.NewReader(`{"name":"x","code":"`+code+`"}`), "application/json", "10.0.0.7:1", false).Code
	}
	for i := 0; i < 5; i++ {
		if c := try("000000"); c != http.StatusUnauthorized {
			t.Fatalf("wrong code %d: %d", i, c)
		}
	}
	good, _ := totp.Code(secret, totp.Step(time.Now()))
	if c := try(good); c != http.StatusTooManyRequests {
		t.Fatalf("after five wrong codes even the right one must wait: %d", c)
	}
}

func TestHealthAdvertisesCode(t *testing.T) {
	e := newEnv(t)
	has := func() bool {
		return strings.Contains(e.do("GET", "/api/v1/health", nil, "", "10.0.0.7:1", false).Body.String(), "enroll_code_required")
	}
	if has() {
		t.Fatal("no secret: must not advertise a code")
	}
	e.st.SetTOTPSecret(context.Background(), "JBSWY3DPEHPK3PXP")
	if !has() {
		t.Fatal("secret set: health must say a code is required")
	}
}

func TestEnrollWithPairingCode(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	lan := "192.168.1.20:5000"
	secret, _ := totp.NewSecret()
	e.st.SetTOTPSecret(ctx, secret) // an authenticator code is NOT needed with a pairing code
	srv := New(e.st, slog.New(slog.NewJSONHandler(e.logs, nil)), Options{MaxUploadBytes: 1 << 20, MaxUnpackedSize: 4 << 20, Enrollment: EnrollWindow})
	h := srv.Handler(nil)
	do := func(name, code string) (int, protocol.EnrollResponse) {
		w := (&env{t: e.t, st: e.st, h: h, token: e.token, logs: e.logs}).do("POST", "/api/v1/enroll",
			strings.NewReader(`{"name":"`+name+`","code":"`+code+`"}`), "application/json", lan, false)
		var out protocol.EnrollResponse
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if c, _ := do("a", "12345678"); c != http.StatusUnauthorized {
		t.Fatalf("no pairing code exists: %d", c)
	}
	code, err := e.st.CreatePairing(ctx, time.Minute, 1)
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := do("a", "00000000"); c != http.StatusUnauthorized {
		t.Fatalf("wrong code: %d", c)
	}
	c, res := do("laptop", code)
	if c != http.StatusOK || res.Token == "" {
		t.Fatalf("pairing: %d %+v", c, res)
	}
	if c, _ := do("second", code); c != http.StatusUnauthorized {
		t.Fatalf("a pairing code is single use: %d", c)
	}
	// A name that cannot be registered gives the slot back.
	code, _ = e.st.CreatePairing(ctx, time.Minute, 1)
	if c, _ := do("bad name!", code); c != http.StatusBadRequest {
		t.Fatalf("invalid name: %d", c)
	}
	if c, _ := do("ok-name", code); c != http.StatusOK {
		t.Fatalf("the slot was not restored: %d", c)
	}
}
