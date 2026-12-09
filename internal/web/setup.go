package web

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/varadig/claudeoff/internal/passhash"
	"github.com/varadig/claudeoff/internal/store"
)

// The first-run page: choosing the dashboard password. It is guarded by a one-time token (store.SetupToken),
// because otherwise the first visitor on the LAN would own the dashboard.
func (d *Dashboard) setupGet(w http.ResponseWriter, r *http.Request) {
	d.setupPage(w, r, http.StatusOK, "")
}

func (d *Dashboard) setupPage(w http.ResponseWriter, r *http.Request, status int, msg string) {
	hash, err := d.store.DashboardPasswordHash(r.Context())
	if err != nil {
		d.internal(w, r, err)
		return
	}
	if hash != "" {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ok, err := d.store.CheckSetupToken(r.Context(), r.FormValue("token"))
	if err != nil {
		d.internal(w, r, err)
		return
	}
	d.render(w, "setup", status, map[string]any{"Title": "First-time setup", "Nav": "login", "CSRF": csrfToken(w, r),
		"Token": r.FormValue("token"), "Unlocked": ok, "Error": msg, "MinLen": passhash.MinLength})
}

func (d *Dashboard) setupPost(w http.ResponseWriter, r *http.Request) {
	if !checkCSRF(r) {
		d.fail(w, r, http.StatusForbidden, "Invalid form (CSRF). Reload the page and try again.")
		return
	}
	now := time.Now()
	if d.loginFails.locked(now) {
		d.setupPage(w, r, http.StatusTooManyRequests, "Too many failed attempts. Try again in a minute.")
		return
	}
	ok, err := d.store.CheckSetupToken(r.Context(), r.PostFormValue("token"))
	if err != nil {
		d.internal(w, r, err)
		return
	}
	if !ok {
		d.loginFails.fail(now)
		d.log.Warn("setup with a wrong token", "remote", r.RemoteAddr)
		d.setupPage(w, r, http.StatusForbidden, "")
		return
	}
	pw := r.PostFormValue("password")
	if pw != r.PostFormValue("password2") {
		d.setupPage(w, r, http.StatusBadRequest, "The two passwords differ.")
		return
	}
	user := strings.TrimSpace(r.PostFormValue("username"))
	if !store.ValidDashboardUser(user) {
		d.setupPage(w, r, http.StatusBadRequest, "The user name may contain letters, digits, . _ - @ (1-64 characters).")
		return
	}
	hash, err := passhash.Hash(pw)
	if err != nil {
		d.setupPage(w, r, http.StatusBadRequest, "The password must be at least "+strconv.Itoa(passhash.MinLength)+" characters.")
		return
	}
	if err := d.store.SetDashboardCredentials(r.Context(), user, hash); err != nil {
		d.internal(w, r, err)
		return
	}
	if !d.startSession(w, r) {
		return
	}
	d.log.Info("dashboard password set through the setup page", "remote", r.RemoteAddr)
	http.Redirect(w, r, "/devices", http.StatusSeeOther)
}
