package web

import (
	"encoding/base64"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"

	"github.com/varadig/claudeoff/internal/passhash"
	"github.com/varadig/claudeoff/internal/store"
	"github.com/varadig/claudeoff/internal/totp"
)

var securityNotices = map[string]string{
	"enabled":   "Two-factor codes are on.",
	"disabled":  "Two-factor codes are off.",
	"cancelled": "Setup cancelled.",
	"password":  "Password changed. Other logins were ended.",
	"mode":      "Registration mode saved.",
}

var modeLabels = map[string]string{
	"window": "Pairing code (recommended): a machine can register only with a code made on the Machines page",
	"totp":   "Authenticator code: any machine can register at any time, with a code from your authenticator app",
	"open":   "Open: any machine on the network can register at any time (least safe)",
	"off":    "Off: nobody can register themselves; add machines by hand",
}

type modeOption struct{ Value, Label string }

func (d *Dashboard) security(w http.ResponseWriter, r *http.Request) {
	secret, err := d.store.TOTPSecret(r.Context())
	if err != nil {
		d.internal(w, r, err)
		return
	}
	pending, err := d.store.PendingTOTP(r.Context())
	if err != nil {
		d.internal(w, r, err)
		return
	}
	d.securityPage(w, r, http.StatusOK, secret != "", pending, securityNotices[r.URL.Query().Get("notice")], "")
}

func (d *Dashboard) securityPage(w http.ResponseWriter, r *http.Request, status int, enabled bool, pending, notice, errMsg string) {
	data := map[string]any{"Title": "Security", "Nav": "security", "CSRF": csrfToken(w, r),
		"Enabled": enabled, "Notice": notice, "Error": errMsg, "Mode": d.mode(r.Context()), "MinLen": passhash.MinLength,
		"Modes": []modeOption{}}
	data["User"], _ = d.store.DashboardUser(r.Context())
	for _, m := range store.EnrollModes {
		data["Modes"] = append(data["Modes"].([]modeOption), modeOption{m, modeLabels[m]})
	}
	if pending != "" && !enabled {
		uri := totp.URI("claudeoff", "server", pending)
		if png, err := qrcode.Encode(uri, qrcode.Medium, 256); err == nil {
			// data: URL built from our own PNG bytes; the CSP allows img data:.
			data["QR"] = template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(png))
		}
		data["Secret"], data["URI"] = totp.Group(pending), uri
	}
	d.render(w, "security", status, data)
}

// securityAction handles start (new unconfirmed secret), enable (confirm it with a code), cancel and disable.
// Turning the codes off needs a current code, so a stray click or a passer-by on the LAN cannot weaken the setup.
func (d *Dashboard) securityAction(w http.ResponseWriter, r *http.Request) {
	if !checkCSRF(r) {
		d.fail(w, r, http.StatusForbidden, "Invalid form (CSRF). Reload the page and try again.")
		return
	}
	ctx := r.Context()
	secret, err := d.store.TOTPSecret(ctx)
	if err != nil {
		d.internal(w, r, err)
		return
	}
	pending, err := d.store.PendingTOTP(ctx)
	if err != nil {
		d.internal(w, r, err)
		return
	}
	done := func(notice string) { http.Redirect(w, r, "/security?notice="+notice, http.StatusSeeOther) }
	retry := func(status int, msg string) { d.securityPage(w, r, status, secret != "", pending, "", msg) }

	switch r.PathValue("action") {
	case "password":
		hash, err := d.store.DashboardPasswordHash(ctx)
		if err != nil {
			d.internal(w, r, err)
			return
		}
		if d.loginFails.locked(time.Now()) || !passhash.Verify(r.PostFormValue("current"), hash) {
			d.loginFails.fail(time.Now())
			retry(http.StatusUnauthorized, "The current password is wrong.")
			return
		}
		pw := r.PostFormValue("password")
		if pw != r.PostFormValue("password2") {
			retry(http.StatusBadRequest, "The two new passwords differ.")
			return
		}
		nh, err := passhash.Hash(pw)
		if err != nil {
			retry(http.StatusBadRequest, err.Error())
			return
		}
		user, err := d.store.DashboardUser(ctx)
		if err != nil {
			d.internal(w, r, err)
			return
		}
		if u := strings.TrimSpace(r.PostFormValue("username")); u != "" {
			user = u
		}
		if err := d.store.SetDashboardCredentials(ctx, user, nh); err != nil {
			retry(http.StatusBadRequest, err.Error())
			return
		}
		// Changing the password ended every login, this one included: start a fresh one.
		if !d.startSession(w, r) {
			return
		}
		done("password")
	case "mode":
		m := r.PostFormValue("mode")
		if _, ok := modeLabels[m]; !ok {
			d.fail(w, r, http.StatusBadRequest, "Unknown mode.")
			return
		}
		if m == "totp" && secret == "" {
			retry(http.StatusConflict, "Set up two-factor codes first (below), then choose this mode.")
			return
		}
		if err := d.store.SetEnrollmentMode(ctx, m); err != nil {
			d.internal(w, r, err)
			return
		}
		done("mode")
	case "start":
		if secret != "" {
			d.fail(w, r, http.StatusConflict, "Two-factor codes are already on.")
			return
		}
		s, err := totp.NewSecret()
		if err == nil {
			err = d.store.SetPendingTOTP(ctx, s)
		}
		if err != nil {
			d.internal(w, r, err)
			return
		}
		http.Redirect(w, r, "/security", http.StatusSeeOther)
	case "cancel":
		if err := d.store.ClearPendingTOTP(ctx); err != nil {
			d.internal(w, r, err)
			return
		}
		done("cancelled")
	case "enable":
		if secret != "" || pending == "" {
			d.fail(w, r, http.StatusConflict, "Nothing to confirm. Start the setup first.")
			return
		}
		step, ok := d.checkCode(w, r, pending)
		if !ok {
			retry(http.StatusUnauthorized, "Wrong code. Check the app and the clock, then try again.")
			return
		}
		if err := d.store.SetTOTPSecret(ctx, pending); err != nil {
			d.internal(w, r, err)
			return
		}
		// The confirming code must not also work for the next login.
		d.store.UseTOTPStep(ctx, step)
		d.store.ClearPendingTOTP(ctx)
		done("enabled")
	case "disable":
		if secret == "" {
			d.fail(w, r, http.StatusConflict, "Two-factor codes are not on.")
			return
		}
		if _, ok := d.checkCode(w, r, secret); !ok {
			retry(http.StatusUnauthorized, "Wrong code.")
			return
		}
		if err := d.store.ClearTOTP(ctx); err != nil {
			d.internal(w, r, err)
			return
		}
		done("disabled")
	default:
		d.fail(w, r, http.StatusNotFound, "No such page.")
	}
}

// checkCode verifies the submitted code against secret. Wrong attempts share the login lockout; for an
// active secret a code is single-use (the step is recorded), a pending secret has no history to replay.
func (d *Dashboard) checkCode(w http.ResponseWriter, r *http.Request, secret string) (int64, bool) {
	now := time.Now()
	if d.loginFails.locked(now) {
		return 0, false
	}
	step, ok := totp.Verify(secret, r.PostFormValue("code"), now)
	if ok {
		active, _ := d.store.TOTPSecret(r.Context())
		if active == secret {
			fresh, err := d.store.UseTOTPStep(r.Context(), step)
			ok = err == nil && fresh
		}
	}
	if !ok {
		d.loginFails.fail(now)
		d.log.Warn("security code failed", "remote", r.RemoteAddr)
	}
	return step, ok
}
