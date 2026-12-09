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

// HashToken a token sha256-ja. A token 32 véletlen bájt, ezért lassú KDF nem kell:
// kitalálni nem lehet, csak a szivárgott adatbázisból visszafejteni — azt a hash megakadályozza.
func HashToken(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// NewToken 32 véletlen bájtos, base64url kódolású token.
func NewToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ValidDeviceName: 1–64 karakter, betű, szám, '-', '_', '.'.
func ValidDeviceName(n string) bool {
	if n == "" || len(n) > 64 {
		return false
	}
	return strings.IndexFunc(n, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')
	}) < 0
}

// AddDevice új gépet vesz fel; a nyers tokent csak itt adja vissza, a szerver csak a hash-ét tárolja.
func (s *Store) AddDevice(ctx context.Context, name string) (protocol.Device, string, error) {
	if !ValidDeviceName(name) {
		return protocol.Device{}, "", fmt.Errorf("érvénytelen gépnév: %q (betű, szám, -, _, . — max. 64)", name)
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
			return protocol.Device{}, "", fmt.Errorf("már van aktív %q nevű gép (előbb: device revoke %s)", name, name)
		}
		return protocol.Device{}, "", err
	}
	id, _ := res.LastInsertId()
	return protocol.Device{ID: id, Name: name, CreatedAt: now.UTC()}, token, nil
}

// DeviceByToken a tokenhez tartozó aktív gép; visszavont vagy ismeretlen token → ErrNotFound.
func (s *Store) DeviceByToken(ctx context.Context, token string) (protocol.Device, error) {
	if token == "" {
		return protocol.Device{}, ErrNotFound
	}
	return s.scanDevice(s.db.QueryRowContext(ctx, deviceCols+` WHERE token_hash = ? AND revoked_at IS NULL`, HashToken(token)))
}

// TouchDevice frissíti az utolsó aktivitást és (ha ismert) az OS-t / architektúrát.
func (s *Store) TouchDevice(ctx context.Context, id int64, os, arch string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET last_seen_at = ?,
		os = CASE WHEN ? <> '' THEN ? ELSE os END, arch = CASE WHEN ? <> '' THEN ? ELSE arch END WHERE id = ?`,
		ms(s.now()), os, os, arch, arch, id)
	return err
}

// RevokeDevice visszavonja a név szerinti aktív gép tokenjét.
func (s *Store) RevokeDevice(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE devices SET revoked_at = ? WHERE name = ? AND revoked_at IS NULL`, ms(s.now()), name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("nincs aktív %q nevű gép: %w", name, ErrNotFound)
	}
	return nil
}

// Devices az összes gép (a visszavontak is), név szerint.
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

const deviceCols = `SELECT id, name, os, arch, created_at, last_seen_at, revoked_at FROM devices`

type scanner interface{ Scan(...any) error }

func (s *Store) scanDevice(r scanner) (protocol.Device, error) {
	var d protocol.Device
	var created int64
	var seen, revoked sql.NullInt64
	err := r.Scan(&d.ID, &d.Name, &d.OS, &d.Arch, &created, &seen, &revoked)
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
