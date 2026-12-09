package store

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"regexp"
	"strconv"
	"time"
)

const (
	keyTOTPSecret   = "totp_secret"
	keyTOTPLastStep = "totp_last_step"
	keyTOTPPending  = "totp_pending"
	keyDashPassword = "dashboard_password_hash"
	keySetupToken   = "setup_token"
	keyEnrollMode   = "enrollment_mode"
	keyDashUser     = "dashboard_user"
)

// DefaultDashboardUser is the user name of dashboards that were set up before user names existed.
const DefaultDashboardUser = "admin"

var userRe = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

// ValidDashboardUser reports whether name is an acceptable dashboard user name.
func ValidDashboardUser(name string) bool { return userRe.MatchString(name) }

// DashboardUser returns the dashboard login name.
func (s *Store) DashboardUser(ctx context.Context) (string, error) {
	u, err := s.setting(ctx, keyDashUser)
	if u == "" {
		u = DefaultDashboardUser
	}
	return u, err
}

// SetDashboardCredentials stores the user name and the password hash together (and ends every login session).
func (s *Store) SetDashboardCredentials(ctx context.Context, user, hash string) error {
	if !ValidDashboardUser(user) {
		return errors.New("the user name may contain letters, digits, . _ - @ (1-64 characters)")
	}
	if err := s.setSetting(ctx, keyDashUser, user); err != nil {
		return err
	}
	return s.SetDashboardPasswordHash(ctx, hash)
}

// EnrollModes are the values of the registration mode (server.toml `enrollment`, or chosen on the dashboard).
var EnrollModes = []string{"window", "open", "totp", "off"}

// EnrollmentMode returns the mode chosen on the dashboard, or "" if none (then server.toml decides).
func (s *Store) EnrollmentMode(ctx context.Context) (string, error) {
	m, err := s.setting(ctx, keyEnrollMode)
	for _, ok := range EnrollModes {
		if m == ok {
			return m, err
		}
	}
	return "", err
}

// SetEnrollmentMode stores the dashboard's choice; it takes precedence over server.toml.
func (s *Store) SetEnrollmentMode(ctx context.Context, mode string) error {
	for _, ok := range EnrollModes {
		if mode == ok {
			return s.setSetting(ctx, keyEnrollMode, mode)
		}
	}
	return errors.New("unknown enrollment mode: " + mode)
}

func (s *Store) setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (s *Store) setSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// TOTPSecret returns the base32 TOTP secret, or "" if two-factor codes are not set up.
func (s *Store) TOTPSecret(ctx context.Context) (string, error) { return s.setting(ctx, keyTOTPSecret) }

// SetTOTPSecret stores a new secret and forgets the last used step.
func (s *Store) SetTOTPSecret(ctx context.Context, secret string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, keyTOTPLastStep); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, keyTOTPSecret, secret)
		return err
	})
}

// ClearTOTP removes the secret (two-factor codes are no longer required).
func (s *Store) ClearTOTP(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key IN (?, ?)`, keyTOTPSecret, keyTOTPLastStep)
	return err
}

// PendingTOTP is a secret generated on the dashboard that is not active until a code from it is confirmed.
func (s *Store) PendingTOTP(ctx context.Context) (string, error) {
	return s.setting(ctx, keyTOTPPending)
}

// SetPendingTOTP stores a not-yet-confirmed secret, replacing any earlier one.
func (s *Store) SetPendingTOTP(ctx context.Context, secret string) error {
	return s.setSetting(ctx, keyTOTPPending, secret)
}

// ClearPendingTOTP drops the unconfirmed secret.
func (s *Store) ClearPendingTOTP(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, keyTOTPPending)
	return err
}

// UseTOTPStep records a verified time step; false if it (or a later one) was already used, so a code
// that was observed once cannot be replayed within its validity window.
func (s *Store) UseTOTPStep(ctx context.Context, step int64) (bool, error) {
	ok := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		var v string
		err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, keyTOTPLastStep).Scan(&v)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if last, perr := strconv.ParseInt(v, 10, 64); err == nil && perr == nil && step <= last {
			return nil
		}
		ok = true
		_, err = tx.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, keyTOTPLastStep, strconv.FormatInt(step, 10))
		return err
	})
	return ok, err
}

// DashboardPasswordHash returns the stored hash, or "" if the dashboard has no login.
func (s *Store) DashboardPasswordHash(ctx context.Context) (string, error) {
	return s.setting(ctx, keyDashPassword)
}

// SetDashboardPasswordHash stores the hash, ends every existing login session and retires the setup token.
func (s *Store) SetDashboardPasswordHash(ctx context.Context, hash string) error {
	if err := s.setSetting(ctx, keyDashPassword, hash); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, keySetupToken); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM web_sessions`)
	return err
}

// SetupToken returns the one-time token that lets the first visitor choose the dashboard password;
// it is created on demand and only exists while no password is set. Whoever can read the server's
// logs or run `claudeoffd dashboard setup-url` has it, a stranger on the LAN does not.
func (s *Store) SetupToken(ctx context.Context) (string, error) {
	if h, err := s.DashboardPasswordHash(ctx); err != nil || h != "" {
		return "", err
	}
	if t, err := s.setting(ctx, keySetupToken); err != nil || t != "" {
		return t, err
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	t := base64.RawURLEncoding.EncodeToString(b)
	return t, s.setSetting(ctx, keySetupToken, t)
}

// CheckSetupToken reports whether tok is the current setup token.
func (s *Store) CheckSetupToken(ctx context.Context, tok string) (bool, error) {
	if tok == "" {
		return false, nil
	}
	want, err := s.setting(ctx, keySetupToken)
	if err != nil || want == "" {
		return false, err
	}
	return subtle.ConstantTimeCompare([]byte(tok), []byte(want)) == 1, nil
}

// ClearDashboardPassword turns the dashboard login off.
func (s *Store) ClearDashboardPassword(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, keyDashPassword); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM web_sessions`)
	return err
}

// SessionLifetime is how long a dashboard login lasts.
const SessionLifetime = 7 * 24 * time.Hour

// CreateWebSession stores a login session for the (random) token; only its hash is kept.
func (s *Store) CreateWebSession(ctx context.Context, token string) error {
	now := s.now()
	s.db.ExecContext(ctx, `DELETE FROM web_sessions WHERE expires_at < ?`, ms(now))
	_, err := s.db.ExecContext(ctx, `INSERT INTO web_sessions(token_hash, created_at, expires_at) VALUES (?, ?, ?)`,
		HashToken(token), ms(now), ms(now.Add(SessionLifetime)))
	return err
}

// ValidWebSession reports whether the token is a live login session.
func (s *Store) ValidWebSession(ctx context.Context, token string) (bool, error) {
	if token == "" {
		return false, nil
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM web_sessions WHERE token_hash = ? AND expires_at > ?`,
		HashToken(token), ms(s.now())).Scan(&n)
	return n > 0, err
}

// DeleteWebSession ends a login session.
func (s *Store) DeleteWebSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM web_sessions WHERE token_hash = ?`, HashToken(token))
	return err
}
