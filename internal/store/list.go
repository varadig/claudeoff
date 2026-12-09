package store

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/varadig/claudeoff/internal/protocol"
)

// ErrBadCursor: the paging cursor is invalid.
var ErrBadCursor = errors.New("érvénytelen cursor")

// Filter holds the list filters; an empty field does not filter.
type Filter struct {
	Project string // projekt kulcs
	Device  string // device name
	Status  string
	Warning string // warning code, or "any" = any warning
	Query   string // full-text search
	Since   time.Time
	Limit   int
	Cursor  string
}

const (
	DefaultLimit = 50
	MaxLimit     = 500
)

// ListHandoffs returns the filtered handoffs, newest first, with cursor paging.
func (s *Store) ListHandoffs(ctx context.Context, f Filter) (protocol.HandoffList, error) {
	out := protocol.HandoffList{Handoffs: []protocol.Handoff{}}
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	limit = min(limit, MaxLimit)

	var where []string
	var args []any
	add := func(cond string, a ...any) { where = append(where, cond); args = append(args, a...) }
	if f.Project != "" {
		add("p.key = ?", f.Project)
	}
	if f.Device != "" {
		add("d.name = ?", f.Device)
	}
	if f.Status != "" {
		add("h.status = ?", f.Status)
	}
	switch f.Warning {
	case "":
	case "any":
		add("EXISTS (SELECT 1 FROM warnings w WHERE w.handoff_seq = h.seq)")
	default:
		add("EXISTS (SELECT 1 FROM warnings w WHERE w.handoff_seq = h.seq AND w.code = ?)", f.Warning)
	}
	if !f.Since.IsZero() {
		add("h.created_at >= ?", ms(f.Since))
	}
	if q := ftsQuery(f.Query); q != "" {
		add("h.seq IN (SELECT rowid FROM handoffs_fts WHERE handoffs_fts MATCH ?)", q)
	}
	if f.Cursor != "" {
		created, seq, err := decodeCursor(f.Cursor)
		if err != nil {
			return out, err
		}
		add("(h.created_at < ? OR (h.created_at = ? AND h.seq < ?))", created, created, seq)
	}
	q := handoffCols
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY h.created_at DESC, h.seq DESC LIMIT ?"
	args = append(args, limit+1)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var rs []handoffRow
	for rows.Next() {
		r, err := scanHandoffRow(rows)
		if err != nil {
			return out, err
		}
		rs = append(rs, r)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(rs) > limit {
		rs = rs[:limit]
		last := rs[len(rs)-1]
		out.NextCursor = encodeCursor(ms(last.CreatedAt), last.seq)
	}
	ptrs := make([]*protocol.Handoff, len(rs))
	for i := range rs {
		ptrs[i] = &rs[i].Handoff
	}
	if err := s.attachWarnings(ctx, ptrs); err != nil {
		return out, err
	}
	if err := s.attachPickups(ctx, ptrs); err != nil {
		return out, err
	}
	for _, r := range rs {
		out.Handoffs = append(out.Handoffs, r.Handoff)
	}
	return out, nil
}

// ftsQuery builds a safe FTS5 expression from user text: every word is
// quoted (so FTS operators are not interpreted) and becomes a prefix search.
func ftsQuery(q string) string {
	words := strings.FieldsFunc(q, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	var parts []string
	for _, w := range words {
		if len(parts) == 16 {
			break
		}
		parts = append(parts, `"`+w+`"*`)
	}
	return strings.Join(parts, " ")
}

func encodeCursor(created, seq int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(created, 10) + "." + strconv.FormatInt(seq, 10)))
}

func decodeCursor(c string) (int64, int64, error) {
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err == nil {
		if a, z, ok := strings.Cut(string(b), "."); ok {
			created, err1 := strconv.ParseInt(a, 10, 64)
			seq, err2 := strconv.ParseInt(z, 10, 64)
			if err1 == nil && err2 == nil {
				return created, seq, nil
			}
		}
	}
	return 0, 0, ErrBadCursor
}
