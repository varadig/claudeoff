package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/store"
)

// Enrollment modes (server.toml: enrollment).
const (
	EnrollOff    = "off"    // the endpoint always refuses
	EnrollWindow = "window" // only while a window opened from the dashboard / `claudeoffd enroll open` is active
	EnrollOpen   = "open"   // any machine on the LAN can register at any time
)

// openLimiter caps enrollments in "open" mode, so a misbehaving host cannot flood the device list.
type openLimiter struct {
	mu   sync.Mutex
	hits []time.Time
}

func (l *openLimiter) allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	keep := l.hits[:0]
	for _, t := range l.hits {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	l.hits = keep
	if len(l.hits) >= 10 {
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
	if mode == EnrollOpen && !s.limiter.allow(time.Now()) {
		writeError(w, http.StatusTooManyRequests, "too many enrollments, try again in a minute")
		return
	}
	var req protocol.EnrollRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	dev, token, err := s.store.Enroll(r.Context(), req.Name, mode != EnrollOpen)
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
	s.log.Warn("machine enrolled", "device", dev.Name, "remote", r.RemoteAddr, "mode", mode)
	writeJSON(w, http.StatusOK, protocol.EnrollResponse{Device: dev, Token: token})
}
