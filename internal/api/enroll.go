package api

import (
	"encoding/json"
	"errors"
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

const enrollHint = "enrollment is closed: open a window on the dashboard (Machines page) or on the server: claudeoffd enroll open"

// enroll registers the calling machine and returns its token. It needs no token itself, so access is
// controlled by the mode, the LAN filter and (in window mode) a short, single-use window.
func (s *Server) enroll(w http.ResponseWriter, r *http.Request) {
	mode := s.opt.Enrollment
	if mode == EnrollOff {
		writeError(w, http.StatusForbidden, "enrollment is disabled on this server")
		return
	}
	ctx := r.Context()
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
		writeError(w, http.StatusUnauthorized, "wrong or already used code")
		return false
	}
	return true
}
