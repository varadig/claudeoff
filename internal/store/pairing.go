package store

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"math/big"
	"time"
)

// PairingCodeLen is the number of digits of a pairing code (an authenticator code has 6, so they cannot be confused).
const PairingCodeLen = 8

// Pairing is the state of the dashboard's pairing code.
type Pairing struct {
	Code      string
	ExpiresAt time.Time
	Remaining int
	Active    bool
}

// CreatePairing makes a new single-purpose code for `count` machines, valid for ttl; it replaces any earlier one.
func (s *Store) CreatePairing(ctx context.Context, ttl time.Duration, count int) (string, error) {
	if ttl <= 0 || count < 1 {
		return "", errors.New("pairing: ttl and count must be positive")
	}
	code := ""
	for i := 0; i < PairingCodeLen; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		code += string(rune('0' + n.Int64()))
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO pairing(id, code, expires_at, remaining) VALUES (1, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET code = excluded.code, expires_at = excluded.expires_at, remaining = excluded.remaining`,
		code, ms(s.now().Add(ttl)), count)
	return code, err
}

// PairingState returns the current code, if one is still usable.
func (s *Store) PairingState(ctx context.Context) (Pairing, error) {
	var p Pairing
	var exp int64
	err := s.db.QueryRowContext(ctx, `SELECT code, expires_at, remaining FROM pairing WHERE id = 1`).Scan(&p.Code, &exp, &p.Remaining)
	if errors.Is(err, sql.ErrNoRows) {
		return Pairing{}, nil
	}
	if err != nil {
		return Pairing{}, err
	}
	p.ExpiresAt = time.UnixMilli(exp)
	p.Active = p.Remaining > 0 && p.ExpiresAt.After(s.now())
	if !p.Active {
		return Pairing{}, nil
	}
	return p, nil
}

// ConsumePairing uses one slot of the code if it is right and still valid.
func (s *Store) ConsumePairing(ctx context.Context, code string) (bool, error) {
	p, err := s.PairingState(ctx)
	if err != nil || !p.Active || subtle.ConstantTimeCompare([]byte(code), []byte(p.Code)) != 1 {
		return false, err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE pairing SET remaining = remaining - 1
		WHERE id = 1 AND code = ? AND remaining > 0 AND expires_at > ?`, p.Code, ms(s.now()))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// RestorePairing gives a slot back (the registration failed after the code was consumed).
func (s *Store) RestorePairing(ctx context.Context, code string) {
	s.db.ExecContext(ctx, `UPDATE pairing SET remaining = remaining + 1 WHERE id = 1 AND code = ?`, code)
}

// ClosePairing drops the code.
func (s *Store) ClosePairing(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM pairing`)
	return err
}
