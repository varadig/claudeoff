package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/store"
	"github.com/varadig/claudeoff/internal/totp"
)

// Enrollment modes (server.toml: enrollment).
const (
	EnrollOff    = "off"    // the endpoint always refuses
	EnrollWindow = "window" // only while a window opened from the dashboard / `claudeoffd enroll open` is active
	EnrollOpen   = "open"   // any machine on the LAN can register at any time
	EnrollTOTP   = "totp"   // any time, but only with a valid two-factor code (needs `claudeoffd totp setup`)
)

// Whenever a TOTP secret is set, every enrollment (in any mode but "off") must carry a valid code.
var errCodeRequired = "a verification code from your authenticator app is required"

// limiter allows at most max events per minute; used for enrollments without a window and for failed codes.
type limiter struct {
	mu   sync.Mutex
	hits []time.Time
	max  int
}

func (l *limiter) full(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(now)
	return len(l.hits) >= l.max
}

func (l *limiter) add(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hits = append(l.hits, now)
}

func (l *limiter) prune(now time.Time) {
	keep := l.hits[:0]
	for _, t := range l.hits {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	l.hits = keep
}

func (l *limiter) allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune(now)
	if len(l.hits) >= l.max {
		return false
	}
	l.hits = append(l.hits, now)
	return true
}

const enrollHint = "registration needs a pairing code: press \"Add a machine\" on the dashboard (Machines page) and use the command it shows (or on the server: claudeoffd enroll open)"

// enroll registers the calling machine and returns its token. It needs no token itself, so access is
// controlled by the mode, the LAN filter and (in window mode) a short, single-use window.
func (s *Server) enroll(w http.ResponseWriter, r *http.Request) {
	mode := s.enrollMode(r.Context())
	if mode == EnrollOff {
		writeError(w, http.StatusForbidden, "enrollment is disabled on this server")
		return
	}
	ctx := r.Context()
	if s.enrollWithPairing(w, r) {
		return
	}
	secret, err := s.store.TOTPSecret(ctx)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if mode == EnrollTOTP && secret == "" {
		writeError(w, http.StatusForbidden, "enrollment needs two-factor codes, but none are set up: run claudeoffd totp setup")
		return
	}
	now := time.Now()
	if mode != EnrollWindow && !s.openLimit.allow(now) {
		writeError(w, http.StatusTooManyRequests, "too many enrollments, try again in a minute")
		return
	}
	if mode == EnrollWindow {
		if win, err := s.store.Enrollment(ctx); err != nil {
			s.internal(w, r, err)
			return
		} else if !win.Open {
			writeError(w, http.StatusForbidden, enrollHint)
			return
		}
	}
	var req protocol.EnrollRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if secret != "" && !s.checkCode(w, r, secret, req.Code) {
		return
	}
	dev, token, err := s.store.Enroll(ctx, req.Name, mode == EnrollWindow)
	switch {
	case errors.Is(err, store.ErrEnrollClosed):
		writeError(w, http.StatusForbidden, enrollHint)
		return
	case err != nil && !errors.Is(err, store.ErrNameTaken):
		if !store.ValidDeviceName(req.Name) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.internal(w, r, err)
		return
	case err != nil:
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.log.Warn("machine enrolled", "device", dev.Name, "remote", r.RemoteAddr, "mode", mode, "totp", secret != "")
	writeJSON(w, http.StatusOK, protocol.EnrollResponse{Device: dev, Token: token})
}

// enrollMode is the mode chosen on the dashboard, or the one from server.toml.
func (s *Server) enrollMode(ctx context.Context) string {
	if m, err := s.store.EnrollmentMode(ctx); err == nil && m != "" {
		return m
	}
	return s.opt.Enrollment
}

// enrollWithPairing handles a request that carries a pairing code made on the (logged-in) dashboard. The
// admin already proved themselves there, so no authenticator code is asked for. It reports true when it has
// answered the request. Pairing codes have 8 digits, authenticator codes 6, so the two never get mixed up.
func (s *Server) enrollWithPairing(w http.ResponseWriter, r *http.Request) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return true
	}
	r.Body = io.NopCloser(bytes.NewReader(body)) // the normal path reads it again
	var req protocol.EnrollRequest
	if json.Unmarshal(body, &req) != nil {
		return false
	}
	code := strings.Join(strings.Fields(req.Code), "")
	if len(code) != store.PairingCodeLen {
		return false
	}
	ctx := r.Context()
	now := time.Now()
	if s.codeFails.full(now) {
		writeError(w, http.StatusTooManyRequests, "too many wrong codes, try again in a minute")
		return true
	}
	ok, err := s.store.ConsumePairing(ctx, code)
	if err != nil {
		s.internal(w, r, err)
		return true
	}
	if !ok {
		s.codeFails.add(now)
		s.log.Warn("enrollment: wrong or expired pairing code", "remote", r.RemoteAddr)
		writeError(w, http.StatusUnauthorized, "wrong or expired pairing code: create a new one on the dashboard (Machines page)")
		return true
	}
	dev, token, err := s.store.Enroll(ctx, req.Name, false)
	switch {
	case errors.Is(err, store.ErrNameTaken):
		s.store.RestorePairing(ctx, code)
		writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		s.store.RestorePairing(ctx, code)
		if !store.ValidDeviceName(req.Name) {
			writeError(w, http.StatusBadRequest, err.Error())
		} else {
			s.internal(w, r, err)
		}
	default:
		s.log.Warn("machine enrolled", "device", dev.Name, "remote", r.RemoteAddr, "mode", "pairing")
		writeJSON(w, http.StatusOK, protocol.EnrollResponse{Device: dev, Token: token})
	}
	return true
}

// checkCode verifies the two-factor code (single use) and writes the error response itself.
// Wrong codes are counted globally: five a minute lock all enrollments for the rest of that minute,
// so a 6-digit code cannot be brute-forced from the LAN.
func (s *Server) checkCode(w http.ResponseWriter, r *http.Request, secret, code string) bool {
	now := time.Now()
	if s.codeFails.full(now) {
		writeError(w, http.StatusTooManyRequests, "too many wrong codes, try again in a minute")
		return false
	}
	if strings.TrimSpace(code) == "" {
		writeError(w, http.StatusUnauthorized, errCodeRequired)
		return false
	}
	step, ok := totp.Verify(secret, code, now)
	if ok {
		fresh, err := s.store.UseTOTPStep(r.Context(), step)
		if err != nil {
			s.internal(w, r, err)
			return false
		}
		ok = fresh
	}
	if !ok {
		s.codeFails.add(now)
		s.log.Warn("enrollment: wrong or reused code", "remote", r.RemoteAddr)
		writeError(w, http.StatusUnauthorized, "wrong or already used code (each code works once: wait for the next one, and check the clock of your phone)")
		return false
	}
	return true
}
