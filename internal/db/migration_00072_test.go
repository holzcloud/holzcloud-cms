// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package db

import (
	"context"
	"path/filepath"
	"testing"
)

// TestMigration00072DownAndUp drives both halves of the change to hashed session
// tokens: each empties the sessions table, because a row written on one side
// names nothing, or names a cookie value, on the other.
func TestMigration00072DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}
	rollBackTo(t, ctx, provider, 71)

	insert := func(token string) {
		t.Helper()
		if _, err := database.Write.ExecContext(ctx,
			`INSERT INTO sessions (token, data, expiry) VALUES ($1, x'00', julianday('now', '+1 day'))`,
			token); err != nil {
			t.Fatalf("insert a session: %v", err)
		}
	}
	rows := func() int {
		t.Helper()
		var n int
		if err := database.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	insert("a-token-as-the-cookie-carries-it")
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	if got := rows(); got != 0 {
		t.Errorf("%d sessions of before survive Up, want none", got)
	}

	insert("a-hashed-key")
	rollBackTo(t, ctx, provider, 71)
	if got := rows(); got != 0 {
		t.Errorf("%d hashed sessions survive Down, want none", got)
	}

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after Down: %v", err)
	}
}
