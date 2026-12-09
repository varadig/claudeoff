package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/varadig/claudeoff/internal/protocol"
)

// ErrEnrollClosed: no enrollment window is open (or it is used up).
var ErrEnrollClosed = errors.New("enrollment is closed")

// EnrollWindow is the state of the self-enrollment window.
type EnrollWindow struct {
	Open      bool
	ExpiresAt time.Time
	Remaining int
}

// OpenEnrollment lets `count` machines register themselves within ttl; it replaces any earlier window.
func (s *Store) OpenEnrollment(ctx context.Context, ttl time.Duration, count int) error {
	if ttl <= 0 || count < 1 {
		return errors.New("enrollment: ttl and count must be positive")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO enroll_window(id, expires_at, remaining) VALUES (1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET expires_at = excluded.expires_at, remaining = excluded.remaining`,
		ms(s.now().Add(ttl)), count)
	return err
}

// CloseEnrollment ends the window.
func (s *Store) CloseEnrollment(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM enroll_window`)
	return err
}

// Enrollment returns the current window state.
func (s *Store) Enrollment(ctx context.Context) (EnrollWindow, error) {
	var exp int64
	var rem int
	err := s.db.QueryRowContext(ctx, `SELECT expires_at, remaining FROM enroll_window WHERE id = 1`).Scan(&exp, &rem)
	if errors.Is(err, sql.ErrNoRows) {
		return EnrollWindow{}, nil
	}
	if err != nil {
		return EnrollWindow{}, err
	}
	w := EnrollWindow{ExpiresAt: time.UnixMilli(exp), Remaining: rem}
	w.Open = rem > 0 && w.ExpiresAt.After(s.now())
	return w, nil
}

// Enroll registers a machine. With needWindow the call consumes one slot of the open window (atomically);
// without it (enrollment = "open") anyone on the LAN can register. A taken name gets a numeric suffix.
func (s *Store) Enroll(ctx context.Context, name string, needWindow bool) (protocol.Device, string, error) {
	if needWindow {
		res, err := s.db.ExecContext(ctx, `UPDATE enroll_window SET remaining = remaining - 1
			WHERE id = 1 AND remaining > 0 AND expires_at > ?`, ms(s.now()))
		if err != nil {
			return protocol.Device{}, "", err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return protocol.Device{}, "", ErrEnrollClosed
		}
	}
	dev, token, err := s.addUniqueDevice(ctx, name)
	if err != nil && needWindow {
		s.db.ExecContext(ctx, `UPDATE enroll_window SET remaining = remaining + 1 WHERE id = 1`)
	}
	return dev, token, err
}

func (s *Store) addUniqueDevice(ctx context.Context, name string) (protocol.Device, string, error) {
	if !ValidDeviceName(name) {
		return protocol.Device{}, "", fmt.Errorf("invalid machine name: %q (letters, digits, -, _, . — max 64)", name)
	}
	try := name
	for i := 2; i < 100; i++ {
		dev, token, err := s.AddDevice(ctx, try)
		if !errors.Is(err, ErrNameTaken) {
			return dev, token, err
		}
		suffix := fmt.Sprintf("-%d", i)
		try = name[:min(len(name), 64-len(suffix))] + suffix
	}
	return protocol.Device{}, "", ErrNameTaken
}
