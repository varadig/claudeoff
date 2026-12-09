package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/varadig/claudeoff/internal/protocol"
)

// HashToken is the token's sha256. The token is 32 random bytes, so no slow KDF is needed:
// it cannot be guessed, only recovered from a leaked database — which the hash prevents.
func HashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// NewToken is a 32-random-byte, base64url-encoded token.
func NewToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ValidDeviceName: 1–64 characters, letters, digits, '-', '_', '.'.
func ValidDeviceName(n string) bool {
	if n == "" || len(n) > 64 {
		return false
	}
	return strings.IndexFunc(n, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')
	}) < 0
}

// ErrNameTaken: an active machine already has this name.
var ErrNameTaken = errors.New("machine name already in use")

type nameTakenError struct{ name string }

func (e nameTakenError) Error() string {
	return fmt.Sprintf("an active machine named %q already exists (first: device revoke %s)", e.name, e.name)
}
func (e nameTakenError) Unwrap() error { return ErrNameTaken }

// AddDevice registers a new device; the raw token is returned only here, the server stores only its hash.
func (s *Store) AddDevice(ctx context.Context, name string) (protocol.Device, string, error) {
	if !ValidDeviceName(name) {
		return protocol.Device{}, "", fmt.Errorf("invalid machine name: %q (letters, digits, -, _, . — max 64)", name)
	}
	token, err := NewToken()
	if err != nil {
		return protocol.Device{}, "", err
	}
	now := s.now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO devices(name, token_hash, created_at) VALUES (?, ?, ?)`,
		name, HashToken(token), ms(now))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return protocol.Device{}, "", nameTakenError{name}
		}
		return protocol.Device{}, "", err
	}
	id, _ := res.LastInsertId()
	return protocol.Device{ID: id, Name: name, CreatedAt: now.UTC()}, token, nil
}

// DeviceByToken returns the active device for the token; a revoked or unknown token → ErrNotFound.
func (s *Store) DeviceByToken(ctx context.Context, token string) (protocol.Device, error) {
	if token == "" {
		return protocol.Device{}, ErrNotFound
	}
	return s.scanDevice(s.db.QueryRowContext(ctx, deviceCols+` WHERE token_hash = ? AND revoked_at IS NULL`, HashToken(token)))
}

// TouchDevice updates the last activity and (if known) the OS, architecture and CLI version.
func (s *Store) TouchDevice(ctx context.Context, id int64, os, arch, version string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET last_seen_at = ?,
		os = CASE WHEN ? <> '' THEN ? ELSE os END, arch = CASE WHEN ? <> '' THEN ? ELSE arch END,
		client_version = CASE WHEN ? <> '' THEN ? ELSE client_version END WHERE id = ?`,
		ms(s.now()), os, os, arch, arch, version, version, id)
	return err
}

// RevokeDevice revokes the token of the active device with the given name.
func (s *Store) RevokeDevice(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE devices SET revoked_at = ? WHERE name = ? AND revoked_at IS NULL`, ms(s.now()), name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("no active machine named %q: %w", name, ErrNotFound)
	}
	return nil
}

// ErrDeviceInUse: the machine still has handoffs or pickups, so deleting it would orphan them.
var ErrDeviceInUse = errors.New("the machine still has handoffs or pickups")

// ErrDeviceActive: only revoked machines can be deleted.
var ErrDeviceActive = errors.New("the machine is still active")

// RevokeDeviceByID revokes an active device (the dashboard button).
func (s *Store) RevokeDeviceByID(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE devices SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, ms(s.now()), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteDevice removes a revoked device that has no handoffs or pickups; anything else is kept, so history
// never loses its machine name.
func (s *Store) DeleteDevice(ctx context.Context, id int64) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var revoked sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT revoked_at FROM devices WHERE id = ?`, id).Scan(&revoked); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM handoffs WHERE device_id = ?) +
			(SELECT count(*) FROM pickups WHERE device_id = ?)`, id, id).Scan(&n); err != nil {
			return err
		}
		if !revoked.Valid {
			return ErrDeviceActive
		}
		if n > 0 {
			return ErrDeviceInUse
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, id)
		return err
	})
}

// Devices returns all devices (revoked ones too), by name.
func (s *Store) Devices(ctx context.Context) ([]protocol.Device, error) {
	rows, err := s.db.QueryContext(ctx, deviceCols+` ORDER BY revoked_at IS NOT NULL, name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.Device{}
	for rows.Next() {
		d, err := s.scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

const deviceCols = `SELECT id, name, os, arch, created_at, last_seen_at, revoked_at, client_version FROM devices`

type scanner interface{ Scan(...any) error }

func (s *Store) scanDevice(r scanner) (protocol.Device, error) {
	var d protocol.Device
	var created int64
	var seen, revoked sql.NullInt64
	err := r.Scan(&d.ID, &d.Name, &d.OS, &d.Arch, &created, &seen, &revoked, &d.ClientVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	d.CreatedAt = *fromMS(sql.NullInt64{Int64: created, Valid: true})
	d.LastSeenAt, d.RevokedAt = fromMS(seen), fromMS(revoked)
	return d, nil
}
