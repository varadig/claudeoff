package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"

	"github.com/varadig/claudeoff/internal/bundle"
	"github.com/varadig/claudeoff/internal/session"
)

// PreviewMessages is how many last messages go into the preview.
const PreviewMessages = 8

// Preview returns the handoff's last messages. If not stored yet, it computes them from the bundle
// (streaming) and saves them. A missing blob (retention) is ErrNotFound.
func (s *Store) Preview(ctx context.Context, id string) ([]session.Message, error) {
	var stored sql.NullString
	var sha, sessionID string
	err := s.db.QueryRowContext(ctx, `SELECT preview_json, blob_sha256, session_id FROM handoffs WHERE id = ?`, id).
		Scan(&stored, &sha, &sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if stored.Valid {
		var msgs []session.Message
		if json.Unmarshal([]byte(stored.String), &msgs) == nil {
			return msgs, nil
		}
	}
	f, err := s.Blobs.Open(sha)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var msgs []session.Message
	err = bundle.OpenJSONL(f, sessionID, func(r io.Reader) error {
		var err error
		msgs, err = session.Tail(r, PreviewMessages)
		return err
	})
	if err != nil {
		return nil, err
	}
	if b, err := json.Marshal(msgs); err == nil {
		_, err = s.db.ExecContext(ctx, `UPDATE handoffs SET preview_json = ? WHERE id = ?`, string(b), id)
		if err != nil {
			return msgs, err
		}
	}
	return msgs, nil
}
