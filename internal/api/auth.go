package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/store"
)

type ctxKey int

const (
	deviceKey ctxKey = iota + 1
	logNameKey
)

// deviceFrom returns the authenticated device from the request context.
func deviceFrom(ctx context.Context) protocol.Device {
	d, _ := ctx.Value(deviceKey).(protocol.Device)
	return d
}

// requireDevice requires a Bearer token; a revoked or unknown token → 401.
// The token is never logged.
func (s *Server) requireDevice(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || tok == "" {
			writeError(w, http.StatusUnauthorized, "missing token (Authorization: Bearer …)")
			return
		}
		dev, err := s.store.DeviceByToken(r.Context(), strings.TrimSpace(tok))
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "unknown or revoked token")
			return
		}
		if err != nil {
			s.internal(w, r, err)
			return
		}
		if err := s.store.TouchDevice(r.Context(), dev.ID, r.Header.Get("X-Claudeoff-OS"), r.Header.Get("X-Claudeoff-Arch"), clip(r.Header.Get("X-Claudeoff-Version"), 40)); err != nil {
			s.log.Warn("updating last_seen failed", "device", dev.Name, "err", err)
		}
		if name, ok := r.Context().Value(logNameKey).(*string); ok {
			*name = dev.Name
		}
		next(w, r.WithContext(context.WithValue(r.Context(), deviceKey, dev)))
	}
}
