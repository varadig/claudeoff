package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/google/uuid"

	"github.com/varadig/claudeoff/internal/gitinfo"
	"github.com/varadig/claudeoff/internal/protocol"
	"github.com/varadig/claudeoff/internal/warning"
)

// CreateHandoff stores a new handoff. Earlier, still live (waiting/picked) handoffs of the
// same session get the superseded status; their ids are returned too.
func (s *Store) CreateHandoff(ctx context.Context, dev protocol.Device, m protocol.HandoffMeta) (id string, superseded []string, err error) {
	id = uuid.NewString()
	gitJSON, err := json.Marshal(m.Git)
	if err != nil {
		return "", nil, err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		projectID, projectName, err := upsertProject(ctx, tx, m.Git)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `UPDATE handoffs SET status = 'superseded'
			WHERE session_id = ? AND status IN ('waiting','picked') RETURNING id`, m.SessionID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var old string
			if err := rows.Scan(&old); err != nil {
				rows.Close()
				return err
			}
			superseded = append(superseded, old)
		}
		rows.Close()

		res, err := tx.ExecContext(ctx, `INSERT INTO handoffs (id, session_id, project_id, device_id, created_at,
			session_last_ts, cwd, os, git_branch, git_commit, git_dirty, git_ahead, git_behind, git_json,
			has_patch, has_history, title, first_prompt, last_user_msg, last_assistant_msg, msg_count,
			context_tokens, claude_version, note, blob_sha256, blob_size, status)
			VALUES (?,?,?,?,?, ?,?,?,?,?,?,?,?,?, ?,?,?,?,?,?,?, ?, ?,?,?,?, 'waiting')`,
			id, m.SessionID, projectID, dev.ID, ms(s.now()),
			nullMS(m.SessionLastTS), m.Cwd, m.OS, m.Git.Branch, m.Git.Commit, m.Git.DirtyCount, m.Git.Ahead, m.Git.Behind, string(gitJSON),
			m.HasPatch, m.HasHistory, m.Title, m.FirstPrompt, m.LastUserMsg, m.LastAssistantMsg, m.MsgCount,
			max(m.ContextTokens, 0), m.ClaudeVersion, m.Note, m.BundleSHA256, m.BundleSize)
		if err != nil {
			return err
		}
		seq, _ := res.LastInsertId()
		for _, w := range dedupWarnings(m.Warnings) {
			if _, err := tx.ExecContext(ctx, `INSERT INTO warnings (handoff_seq, code, message, hint) VALUES (?,?,?,?)`,
				seq, string(w.Code), w.Message, w.Hint); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO handoffs_fts (rowid, title, first_prompt, last_user_msg,
			last_assistant_msg, note, project, branch, device) VALUES (?,?,?,?,?,?,?,?,?)`,
			seq, m.Title, m.FirstPrompt, m.LastUserMsg, m.LastAssistantMsg, m.Note,
			m.Git.ProjectKey+" "+projectName, m.Git.Branch, dev.Name)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	return id, superseded, nil
}

func upsertProject(ctx context.Context, tx *sql.Tx, g gitinfo.Info) (int64, string, error) {
	key := g.ProjectKey
	if key == "" {
		key = "(unknown)"
	}
	name := path.Base(strings.ReplaceAll(key, `\`, "/"))
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO projects (key, display_name, remote_url, is_github) VALUES (?,?,?,?)
		ON CONFLICT(key) DO UPDATE SET remote_url = excluded.remote_url, is_github = excluded.is_github
		RETURNING id`, key, name, g.RemoteURL, g.IsGitHub).Scan(&id)
	return id, name, err
}

func dedupWarnings(ws []warning.Warning) []warning.Warning {
	seen := map[warning.Code]bool{}
	var out []warning.Warning
	for _, w := range ws {
		if !seen[w.Code] {
			seen[w.Code] = true
			out = append(out, w)
		}
	}
	return out
}

// Handoff returns a handoff with its warnings and pickups.
func (s *Store) Handoff(ctx context.Context, id string) (protocol.Handoff, error) {
	h, err := s.scanHandoff(s.db.QueryRowContext(ctx, handoffCols+` WHERE h.id = ?`, id))
	if err != nil {
		return h, err
	}
	hs := []*protocol.Handoff{&h}
	if err := s.attachWarnings(ctx, hs); err != nil {
		return h, err
	}
	return h, s.attachPickups(ctx, hs)
}

// Pickup records a pickup; waiting → picked (superseded/archived do not change).
func (s *Store) Pickup(ctx context.Context, id string, dev protocol.Device, targetCwd string) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		var seq int64
		err := tx.QueryRowContext(ctx, `SELECT seq FROM handoffs WHERE id = ?`, id).Scan(&seq)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO pickups (handoff_seq, device_id, picked_at, target_cwd) VALUES (?,?,?,?)`,
			seq, dev.ID, ms(s.now()), targetCwd); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE handoffs SET status = 'picked' WHERE seq = ? AND status = 'waiting'`, seq)
		return err
	})
}

// Archive sets the handoff to archived.
func (s *Store) Archive(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE handoffs SET status = 'archived' WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const handoffCols = `SELECT h.seq, h.id, h.session_id, p.key, p.display_name, p.remote_url, p.is_github,
	d.name, d.os, h.created_at, h.session_last_ts, h.cwd, h.git_json, h.title, h.first_prompt,
	h.last_user_msg, h.last_assistant_msg, h.msg_count, h.context_tokens, h.claude_version, h.note, h.has_patch,
	h.has_history, h.blob_sha256, h.blob_size, h.blob_deleted_at, h.status
	FROM handoffs h JOIN projects p ON p.id = h.project_id JOIN devices d ON d.id = h.device_id`

type handoffRow struct {
	seq int64
	protocol.Handoff
}

func (s *Store) scanHandoff(r scanner) (protocol.Handoff, error) {
	row, err := scanHandoffRow(r)
	return row.Handoff, err
}

func scanHandoffRow(r scanner) (handoffRow, error) {
	var h handoffRow
	var created int64
	var lastTS, blobDeleted sql.NullInt64
	var gitJSON string
	err := r.Scan(&h.seq, &h.ID, &h.SessionID, &h.Project.Key, &h.Project.DisplayName, &h.Project.RemoteURL,
		&h.Project.IsGitHub, &h.Device, &h.DeviceOS, &created, &lastTS, &h.Cwd, &gitJSON, &h.Title, &h.FirstPrompt,
		&h.LastUserMsg, &h.LastAssistantMsg, &h.MsgCount, &h.ContextTokens, &h.ClaudeVersion, &h.Note, &h.HasPatch,
		&h.HasHistory, &h.BundleSHA256, &h.BundleSize, &blobDeleted, &h.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return h, ErrNotFound
	}
	if err != nil {
		return h, err
	}
	h.CreatedAt = *fromMS(sql.NullInt64{Int64: created, Valid: true})
	h.SessionLastTS = fromMS(lastTS)
	h.BundleAvailable = !blobDeleted.Valid
	if err := json.Unmarshal([]byte(gitJSON), &h.Git); err != nil {
		return h, fmt.Errorf("git_json: %w", err)
	}
	h.Warnings = []warning.Warning{}
	h.Pickups = []protocol.Pickup{}
	return h, nil
}

func (s *Store) attachPickups(ctx context.Context, hs []*protocol.Handoff) error {
	if len(hs) == 0 {
		return nil
	}
	ids, byID := idArgs(hs)
	rows, err := s.db.QueryContext(ctx, `SELECT h.id, d.name, p.picked_at, p.target_cwd FROM pickups p
		JOIN devices d ON d.id = p.device_id JOIN handoffs h ON h.seq = p.handoff_seq
		WHERE h.id IN (?`+strings.Repeat(",?", len(ids)-1)+`) ORDER BY p.picked_at, p.id`, ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var p protocol.Pickup
		var at int64
		if err := rows.Scan(&id, &p.Device, &at, &p.TargetCwd); err != nil {
			return err
		}
		p.PickedAt = *fromMS(sql.NullInt64{Int64: at, Valid: true})
		byID[id].Pickups = append(byID[id].Pickups, p)
	}
	return rows.Err()
}

func idArgs(hs []*protocol.Handoff) ([]any, map[string]*protocol.Handoff) {
	ids := make([]any, len(hs))
	byID := map[string]*protocol.Handoff{}
	for i, h := range hs {
		ids[i] = h.ID
		byID[h.ID] = h
	}
	return ids, byID
}

func (s *Store) attachWarnings(ctx context.Context, hs []*protocol.Handoff) error {
	if len(hs) == 0 {
		return nil
	}
	ids, byID := idArgs(hs)
	q := `SELECT h.id, w.code, w.message, w.hint FROM warnings w JOIN handoffs h ON h.seq = w.handoff_seq
		WHERE h.id IN (?` + strings.Repeat(",?", len(ids)-1) + `) ORDER BY w.rowid`
	rows, err := s.db.QueryContext(ctx, q, ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, code string
		var w warning.Warning
		if err := rows.Scan(&id, &code, &w.Message, &w.Hint); err != nil {
			return err
		}
		w.Code = warning.Code(code)
		byID[id].Warnings = append(byID[id].Warnings, w)
	}
	return rows.Err()
}
