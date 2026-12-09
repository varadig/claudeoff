// Package store a szerver SQLite adatbázisa és blob-tára.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // tiszta Go driver: nincs cgo, keresztfordítható
)

// ErrNotFound: a keresett rekord nem létezik.
var ErrNotFound = errors.New("nem található")

// Store az adatbázis és a blob-tár.
type Store struct {
	db    *sql.DB
	Blobs *Blobs
	now   func() time.Time
}

// Open megnyitja (szükség esetén létrehozza) a data könyvtárat, és lefuttatja a migrációkat.
func Open(ctx context.Context, dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	blobs, err := NewBlobs(filepath.Join(dataDir, "blobs"))
	if err != nil {
		return nil, err
	}
	// _txlock=immediate: az írási tranzakció rögtön zárol, így nincs „database is locked”
	// a read→write zárolás-emelésnél párhuzamos kéréseknél.
	dsn := "file:" + filepath.ToSlash(filepath.Join(dataDir, "claudeoff.db")) +
		"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, Blobs: blobs, now: time.Now}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("migráció: %w", err)
	}
	return s, nil
}

// Close lezárja az adatbázist.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func ms(t time.Time) int64 { return t.UnixMilli() }

func fromMS(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.UnixMilli(v.Int64).UTC()
	return &t
}

func nullMS(t time.Time) sql.NullInt64 {
	if t.IsZero() {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: ms(t), Valid: true}
}
