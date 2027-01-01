// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"
)

// ErrSessionEnded is what Delete answers for a session that had already been
// ended: signed out, renewed or revoked while the request that asks was running.
// It keeps such a request from carrying the session on under a new token.
var ErrSessionEnded = errors.New("the session has already been ended")

// SQLiteStore implements scs.Store for modernc.org/sqlite (no CGO).
type SQLiteStore struct {
	db *sql.DB
}

// NewSQLiteStore creates a session store backed by the given *sql.DB.
// Pass the write pool (DB.Write) — sessions do writes.
// The caller schedules DeleteExpired through internal/jobs rather than the
// store spawning its own goroutine, so cleanup stops with the rest of the
// process on SIGTERM.
func NewSQLiteStore(db *sql.DB) *SQLiteStore {
	return &SQLiteStore{db: db}
}

// DeleteExpired removes sessions whose expiry has passed. A row stays a
// quarter of an hour beyond it: Commit needs it to refuse a request that is
// still running.
func (s *SQLiteStore) DeleteExpired(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE expiry < julianday('now', '-15 minutes')")
	return err
}

// Find returns the session data for the given token, if it exists, has not
// expired and has not been ended.
func (s *SQLiteStore) Find(token string) ([]byte, bool, error) {
	row := s.db.QueryRow(
		"SELECT data FROM sessions WHERE token = $1 AND ended = 0 AND julianday('now') < expiry", token)
	var data []byte
	err := row.Scan(&data)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// Commit inserts a session, or updates one that is still alive.
//
// A request commits the session it loaded when it ends, and the session may
// have been ended in the meantime: signed out, revoked by a password change, or
// expired. Writing it then would bring it back, so nothing is written. That is
// no error: the request itself was allowed, and its answer stands.
func (s *SQLiteStore) Commit(token string, data []byte, expiry time.Time) error {
	_, err := s.db.Exec(
		`INSERT INTO sessions (token, data, expiry) VALUES ($1, $2, julianday($3))
		 ON CONFLICT (token) DO UPDATE SET data = excluded.data, expiry = excluded.expiry
		 WHERE sessions.ended = 0 AND julianday('now') < sessions.expiry`,
		token, data, expiry.UTC().Format("2006-01-02T15:04:05.999"))
	return err
}

// Delete ends a session. The row stays, emptied, as long as any session can
// live, so that no request still holding the token can write it again.
func (s *SQLiteStore) Delete(token string) error {
	res, err := s.db.Exec(
		"UPDATE sessions SET ended = 1, data = x'', expiry = julianday('now', $2) WHERE token = $1 AND ended = 0",
		token, "+"+strconv.Itoa(int(SessionLifetime/time.Second))+" seconds")
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	var ended bool
	err = s.db.QueryRow("SELECT ended FROM sessions WHERE token = $1", token).Scan(&ended)
	if err == sql.ErrNoRows {
		// Never stored: a token made in this request and not committed yet.
		return nil
	}
	if err != nil {
		return err
	}
	if ended {
		return ErrSessionEnded
	}
	return nil
}

// All returns every live session. Required by the scs.IterableStore interface.
func (s *SQLiteStore) All() (map[string][]byte, error) {
	rows, err := s.db.Query(
		"SELECT token, data FROM sessions WHERE ended = 0 AND julianday('now') < expiry")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := make(map[string][]byte)
	for rows.Next() {
		var token string
		var data []byte
		if err := rows.Scan(&token, &data); err != nil {
			return nil, err
		}
		sessions[token] = data
	}
	return sessions, rows.Err()
}
