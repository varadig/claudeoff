package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"
)

const (
	keyTOTPSecret   = "totp_secret"
	keyTOTPLastStep = "totp_last_step"
	keyDashPassword = "dashboard_password_hash"
)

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

// SetDashboardPasswordHash stores the hash and ends every existing login session.
func (s *Store) SetDashboardPasswordHash(ctx context.Context, hash string) error {
	if err := s.setSetting(ctx, keyDashPassword, hash); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM web_sessions`)
	return err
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
