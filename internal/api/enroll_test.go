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
