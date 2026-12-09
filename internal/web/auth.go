package web

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/varadig/claudeoff/internal/passhash"
	"github.com/varadig/claudeoff/internal/store"
	"github.com/varadig/claudeoff/internal/totp"
)

const (
	sessionCookie  = "claudeoff_session"
	loggedInCookie = "claudeoff_loggedin" // readable by app.js, only to show the "Log out" button
)

// failLimiter: five failed logins a minute lock the login for the rest of the minute. It is global, not
// per address, because behind a reverse proxy every request comes from the proxy.
type failLimiter struct {
	mu   sync.Mutex
	hits []time.Time
}

func (l *failLimiter) locked(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	keep := l.hits[:0]
	for _, t := range l.hits {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	l.hits = keep
	return len(l.hits) >= 5
}

func (l *failLimiter) fail(now time.Time) {
	l.mu.Lock()
	l.hits = append(l.hits, now)
	l.mu.Unlock()
}

// requireLogin: the dashboard always needs a password. Until one is chosen (setup page) every page leads
// to /setup. The static files, the login page and the downloads (setup scripts and CLI binaries, which new
// machines fetch before they have any credentials) stay open; the API has its own token authentication.
func (d *Dashboard) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/login" || p == "/setup" || strings.HasPrefix(p, "/static/") || strings.HasPrefix(p, "/download/") {
			next.ServeHTTP(w, r)
			return
		}
		hash, err := d.store.DashboardPasswordHash(r.Context())
		if err != nil {
			d.internal(w, r, err)
			return
		}
		if hash == "" {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		if c, err := r.Cookie(sessionCookie); err == nil {
			if ok, err := d.store.ValidWebSession(r.Context(), c.Value); err == nil && ok {
				next.ServeHTTP(w, r)
				return
			}
		}
		to := "/login"
		if r.Method == http.MethodGet {
			to += "?next=" + url.QueryEscape(r.URL.RequestURI())
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	})
}

// safeNext only allows paths on this site, so the login cannot redirect to another origin.
func safeNext(n string) string {
	if !strings.HasPrefix(n, "/") || strings.HasPrefix(n, "//") || strings.HasPrefix(n, "/\\") || strings.ContainsAny(n, "\r\n") {
		return "/"
	}
	return n
}

func (d *Dashboard) loginPage(w http.ResponseWriter, r *http.Request, status int, msg string) {
	secret, _ := d.store.TOTPSecret(r.Context())
	d.render(w, "login", status, map[string]any{"Title": "Log in", "Nav": "login", "CSRF": csrfToken(w, r),
		"Next": safeNext(r.FormValue("next")), "NeedCode": secret != "", "Error": msg})
}

func (d *Dashboard) loginGet(w http.ResponseWriter, r *http.Request) {
	d.loginPage(w, r, http.StatusOK, "")
}

func (d *Dashboard) loginPost(w http.ResponseWriter, r *http.Request) {
	if !checkCSRF(r) {
		d.fail(w, r, http.StatusForbidden, "Invalid form (CSRF). Reload the page and try again.")
		return
	}
	now := time.Now()
	if d.loginFails.locked(now) {
		d.loginPage(w, r, http.StatusTooManyRequests, "Too many failed attempts. Try again in a minute.")
		return
	}
	hash, err := d.store.DashboardPasswordHash(r.Context())
	if err != nil {
		d.internal(w, r, err)
		return
	}
	if hash == "" {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	secret, err := d.store.TOTPSecret(r.Context())
	if err != nil {
		d.internal(w, r, err)
		return
	}
	// Both factors are always checked and reported together, so the error does not reveal which one was wrong.
	wantUser, err := d.store.DashboardUser(r.Context())
	if err != nil {
		d.internal(w, r, err)
		return
	}
	userOK := subtle.ConstantTimeCompare([]byte(strings.TrimSpace(r.PostFormValue("username"))), []byte(wantUser)) == 1
	ok := passhash.Verify(r.PostFormValue("password"), hash) && userOK
	if secret != "" {
		step, codeOK := totp.Verify(secret, r.PostFormValue("code"), now)
		if codeOK {
			fresh, err := d.store.UseTOTPStep(r.Context(), step)
			if err != nil {
				d.internal(w, r, err)
				return
			}
			codeOK = fresh
		}
		ok = ok && codeOK
	}
	if !ok {
		d.loginFails.fail(now)
		d.log.Warn("dashboard login failed", "remote", r.RemoteAddr)
		d.loginPage(w, r, http.StatusUnauthorized, "Wrong user name, password or code.")
		return
	}
	if !d.startSession(w, r) {
		return
	}
	d.log.Info("dashboard login", "remote", r.RemoteAddr)
	http.Redirect(w, r, safeNext(r.PostFormValue("next")), http.StatusSeeOther)
}

// startSession creates a login session and sets the cookies; false if it failed (the error page is written).
func (d *Dashboard) startSession(w http.ResponseWriter, r *http.Request) bool {
	b := make([]byte, 32)
	rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b)
	if err := d.store.CreateWebSession(r.Context(), token); err != nil {
		d.internal(w, r, err)
		return false
	}
	exp := time.Now().Add(store.SessionLifetime)
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Expires: exp})
	http.SetCookie(w, &http.Cookie{Name: loggedInCookie, Value: "1", Path: "/", SameSite: http.SameSiteLaxMode, Expires: exp})
	return true
}

// logout needs no CSRF token: the session cookie is SameSite=Lax, so a cross-site POST carries no session
// and cannot end anyone's login.
func (d *Dashboard) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		d.store.DeleteWebSession(r.Context(), c.Value)
	}
	for _, n := range []string{sessionCookie, loggedInCookie} {
		http.SetCookie(w, &http.Cookie{Name: n, Value: "", Path: "/", MaxAge: -1})
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
