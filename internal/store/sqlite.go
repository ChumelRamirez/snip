package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go driver: no CGO, so the binary stays static
)

// SQLite stores links in a single file.
type SQLite struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS links (
	code       TEXT PRIMARY KEY,
	url        TEXT NOT NULL,
	clicks     INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	expires_at INTEGER
);`

func OpenSQLite(path string) (*SQLite, error) {
	// WAL lets readers run while a write is in progress; busy_timeout waits
	// for a lock instead of failing immediately.
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite allows one writer at a time
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	return &SQLite{db: db}, nil
}

func (s *SQLite) Create(ctx context.Context, l Link) error {
	var exp sql.NullInt64
	if l.ExpiresAt != nil {
		exp = sql.NullInt64{Int64: l.ExpiresAt.UnixMilli(), Valid: true}
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO links (code, url, clicks, created_at, expires_at) VALUES (?, ?, 0, ?, ?)`,
		l.Code, l.URL, l.CreatedAt.UnixMilli(), exp)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrCodeTaken
	}
	return err
}

func (s *SQLite) scan(row *sql.Row) (Link, error) {
	var l Link
	var created int64
	var exp sql.NullInt64
	err := row.Scan(&l.Code, &l.URL, &l.Clicks, &created, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return Link{}, ErrNotFound
	}
	if err != nil {
		return Link{}, err
	}
	l.CreatedAt = time.UnixMilli(created).UTC()
	if exp.Valid {
		t := time.UnixMilli(exp.Int64).UTC()
		l.ExpiresAt = &t
	}
	return l, nil
}

const cols = `code, url, clicks, created_at, expires_at`

func (s *SQLite) Get(ctx context.Context, code string) (Link, error) {
	return s.scan(s.db.QueryRowContext(ctx, `SELECT `+cols+` FROM links WHERE code = ?`, code))
}

// Hit uses UPDATE ... RETURNING so the increment and read are one statement.
func (s *SQLite) Hit(ctx context.Context, code string) (Link, error) {
	return s.scan(s.db.QueryRowContext(ctx,
		`UPDATE links SET clicks = clicks + 1 WHERE code = ? RETURNING `+cols, code))
}

func (s *SQLite) Delete(ctx context.Context, code string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM links WHERE code = ?`, code)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *SQLite) Close() error { return s.db.Close() }
