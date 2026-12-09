// Package web is the claudeoffd dashboard: server-side html/template + embedded static files.
package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/varadig/claudeoff/internal/store"
)

//go:embed templates/*.html static/*
var assets embed.FS

// Dashboard is the web UI.
type Dashboard struct {
	store      *store.Store
	log        *slog.Logger
	tmpl       map[string]*template.Template
	downloads  string // directory of the CLI binaries (uploaded by the deploy script); "" = none
	enrollMode string // off | window | open | totp, from server.toml
	retention  int    // days a bundle is kept; 0 = unknown
	loginFails failLimiter
}

// SetEnrollmentMode tells the Machines page how self-enrollment is configured.
func (d *Dashboard) SetEnrollmentMode(m string) { d.enrollMode = m }

// mode is the registration mode in force: the dashboard's choice, else server.toml's.
func (d *Dashboard) mode(ctx context.Context) string {
	if m, err := d.store.EnrollmentMode(ctx); err == nil && m != "" {
		return m
	}
	return d.enrollMode
}

// SetRetentionDays tells the Machines page how long bundles are kept.
func (d *Dashboard) SetRetentionDays(n int) { d.retention = n }

// New assembles the dashboard.
func New(st *store.Store, log *slog.Logger, downloads string) (*Dashboard, error) {
	d := &Dashboard{store: st, log: log, tmpl: map[string]*template.Template{}, downloads: downloads}
	for _, page := range []string{"list", "detail", "projects", "devices", "security", "howto", "login", "setup", "error"} {
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(assets, "templates/layout.html", "templates/"+page+".html")
		if err != nil {
			return nil, err
		}
		d.tmpl[page] = t
	}
	return d, nil
}

// Handler returns the routes; the caller (api.Server) wraps them with the LAN filter and logging.
func (d *Dashboard) Handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /login", d.loginGet)
	mux.HandleFunc("POST /login", d.loginPost)
	mux.HandleFunc("GET /setup", d.setupGet)
	mux.HandleFunc("POST /setup", d.setupPost)
	mux.HandleFunc("POST /logout", d.logout)
	mux.HandleFunc("GET /{$}", d.list)
	mux.HandleFunc("GET /h/{id}", d.detail)
	mux.HandleFunc("POST /h/{id}/archive", d.archive)
	mux.HandleFunc("GET /projects", d.projects)
	mux.HandleFunc("GET /devices", d.devices)
	mux.HandleFunc("POST /devices/enroll/{action}", d.enrollAction)
	mux.HandleFunc("POST /devices/{id}/{action}", d.deviceAction)
	mux.HandleFunc("GET /security", d.security)
	mux.HandleFunc("POST /security/{action}", d.securityAction)
	mux.HandleFunc("GET /howto", d.howto)
	mux.HandleFunc("GET /download/{name}", d.download)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		d.fail(w, r, http.StatusNotFound, "No such page.")
	})
	return securityHeaders(d.requireLogin(mux))
}

// securityHeaders: scripts/styles load only from our own origin, and the page cannot be framed.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

const csrfCookie = "claudeoff_csrf"

// csrfToken is a double-submit token: an HttpOnly + SameSite=Strict cookie, and the same value in the form.
func csrfToken(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(csrfCookie); err == nil && len(c.Value) >= 32 {
		return c.Value
	}
	b := make([]byte, 32)
	rand.Read(b)
	tok := base64.RawURLEncoding.EncodeToString(b)
	http.SetCookie(w, &http.Cookie{Name: csrfCookie, Value: tok, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	return tok
}

func checkCSRF(r *http.Request) bool {
	c, err := r.Cookie(csrfCookie)
	if err != nil || len(c.Value) < 32 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(r.PostFormValue("csrf"))) == 1
}

func (d *Dashboard) render(w http.ResponseWriter, page string, status int, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := d.tmpl[page].ExecuteTemplate(w, "layout.html", data); err != nil {
		d.log.Error("template", "page", page, "err", err)
	}
}

func (d *Dashboard) fail(w http.ResponseWriter, r *http.Request, status int, msg string) {
	d.render(w, "error", status, map[string]any{"Title": "Error", "Message": msg, "Nav": ""})
}

func (d *Dashboard) internal(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		d.fail(w, r, http.StatusNotFound, "No such handoff.")
		return
	}
	d.log.Error("dashboard error", "path", r.URL.Path, "err", err)
	d.fail(w, r, http.StatusInternalServerError, "Internal error.")
}
