package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/varadig/claudeoff/internal/protocol"
)

// ProjectSummary egy projekt a legutóbbi handoffjával.
type ProjectSummary struct {
	protocol.Project
	HandoffCount int
	LastAt       time.Time
	LastID       string
	LastTitle    string
	LastDevice   string
	LastWarnings []string // a legutóbbi handoff figyelmeztetés-kódjai
}

// Projects a projektek, legutóbbi aktivitás szerint.
func (s *Store) Projects(ctx context.Context) ([]ProjectSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.key, p.display_name, p.remote_url, p.is_github, c.n, h.created_at, h.id, h.title, d.name,
			(SELECT group_concat(w.code) FROM warnings w WHERE w.handoff_seq = h.seq)
		FROM projects p
		JOIN (SELECT project_id, count(*) n, max(seq) last_seq FROM handoffs GROUP BY project_id) c ON c.project_id = p.id
		JOIN handoffs h ON h.seq = c.last_seq
		JOIN devices d ON d.id = h.device_id
		ORDER BY h.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectSummary
	for rows.Next() {
		var p ProjectSummary
		var at int64
		var codes sql.NullString
		if err := rows.Scan(&p.Key, &p.DisplayName, &p.RemoteURL, &p.IsGitHub, &p.HandoffCount, &at,
			&p.LastID, &p.LastTitle, &p.LastDevice, &codes); err != nil {
			return nil, err
		}
		p.LastAt = time.UnixMilli(at).UTC()
		if codes.String != "" {
			p.LastWarnings = strings.Split(codes.String, ",")
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
