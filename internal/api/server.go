package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/store"
	"github.com/varadig/claudeoff/internal/version"
)

// Options are the server's limits.
type Options struct {
	MaxUploadBytes  int64  // size limit of the bundle
	MaxUnpackedSize int64  // limit of the unpacked content (against gzip bombs)
	Enrollment      string // EnrollOff | EnrollWindow | EnrollOpen; "" = EnrollWindow
}

// Server holds the API handlers.
type Server struct {
	store     *store.Store
	log       *slog.Logger
	opt       Options
	started   time.Time
	openLimit limiter
	codeFails limiter
}

// New assembles the server.
func New(st *store.Store, log *slog.Logger, opt Options) *Server {
	if opt.Enrollment == "" {
		opt.Enrollment = EnrollWindow
	}
	return &Server{store: st, log: log, opt: opt, started: time.Now(),
		openLimit: limiter{max: 10}, codeFails: limiter{max: 5}}
}

// Handler is the full HTTP handler: LAN filter → logging → routes.
// The dashboard (phase 4) is plugged in through the dashboard parameter; nil means a placeholder.
func (s *Server) Handler(dashboard http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", s.health)
	mux.HandleFunc("POST /api/v1/enroll", s.enroll)
	mux.HandleFunc("POST /api/v1/handoffs", s.requireDevice(s.createHandoff))
	mux.HandleFunc("GET /api/v1/handoffs", s.requireDevice(s.listHandoffs))
	mux.HandleFunc("GET /api/v1/handoffs/{id}", s.requireDevice(s.getHandoff))
	mux.HandleFunc("GET /api/v1/handoffs/{id}/bundle", s.requireDevice(s.getBundle))
	mux.HandleFunc("POST /api/v1/handoffs/{id}/pickup", s.requireDevice(s.pickup))
	mux.HandleFunc("POST /api/v1/handoffs/{id}/archive", s.requireDevice(s.archive))
	mux.HandleFunc("GET /api/v1/devices", s.requireDevice(s.devices))
	mux.HandleFunc("GET /api/v1/whoami", s.requireDevice(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, deviceFrom(r.Context()))
	}))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "unknown API endpoint")
	})
	if dashboard == nil {
		dashboard = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Write([]byte("claudeoff " + version.Version + " — dashboard not available.\n"))
		})
	}
	mux.Handle("/", dashboard)
	return LANOnly(s.log, s.logRequests(mux))
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	secret, _ := s.store.TOTPSecret(r.Context())
	pairing, _ := s.store.PairingState(r.Context())
	writeJSON(w, http.StatusOK, protocol.Health{
		EnrollCodeRequired: secret != "" || pairing.Active,
		Service:            protocol.ServiceName, Version: version.Version, APIVersion: protocol.APIVersion,
		UptimeSec: int64(time.Since(s.started).Seconds()),
	})
}

func (s *Server) internal(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("internal error", "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// logRequests logs metadata only: not the query string (search text) and not the body.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		// Authentication happens in an inner handler; the device name comes back through this pointer.
		var device string
		next.ServeHTTP(sw, r.WithContext(context.WithValue(r.Context(), logNameKey, &device)))
		s.log.Info("request", "method", r.Method, "path", r.URL.Path, "status", sw.status,
			"ms", time.Since(start).Milliseconds(), "remote", r.RemoteAddr, "device", device)
	})
}
