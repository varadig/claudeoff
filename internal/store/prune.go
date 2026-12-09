package store

import (
	"context"
	"time"
)

// PruneBlobs deletes the bundle files of handoffs created before cutoff and marks them deleted; the
// metadata (and the stored preview) stays, so the dashboard still lists them. A file shared with a
// younger handoff (same sha256) is kept.
func (s *Store) PruneBlobs(ctx context.Context, cutoff time.Time) (count int, freed int64, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq, blob_sha256, blob_size FROM handoffs
		WHERE blob_deleted_at IS NULL AND created_at < ?`, ms(cutoff))
	if err != nil {
		return 0, 0, err
	}
	type old struct {
		seq  int64
		sha  string
		size int64
	}
	var olds []old
	for rows.Next() {
		var o old
		if err := rows.Scan(&o.seq, &o.sha, &o.size); err != nil {
			rows.Close()
			return 0, 0, err
		}
		olds = append(olds, o)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, 0, err
	}
	rows.Close()
	for _, o := range olds {
		if _, err := s.db.ExecContext(ctx, `UPDATE handoffs SET blob_deleted_at = ? WHERE seq = ?`, ms(s.now()), o.seq); err != nil {
			return count, freed, err
		}
		count++
		var live int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM handoffs WHERE blob_sha256 = ? AND blob_deleted_at IS NULL`, o.sha).Scan(&live); err != nil {
			return count, freed, err
		}
		if live == 0 {
			if err := s.Blobs.Remove(o.sha); err != nil {
				return count, freed, err
			}
			freed += o.size
		}
	}
	return count, freed, nil
}
