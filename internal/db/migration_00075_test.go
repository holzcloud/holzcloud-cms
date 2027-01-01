// SPDX-FileCopyrightText: 2027 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package db

import (
	"context"
	"path/filepath"
	"testing"
)

// TestMigration00075DownAndUp drives both halves: a key and a code from before
// have the customer-data permission off afterwards, and rolling back removes
// what was added and keeps the keys.
func TestMigration00075DownAndUp(t *testing.T) {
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
	rollBackTo(t, ctx, provider, 74)

	exec := func(query string) {
		t.Helper()
		if _, err := database.Write.ExecContext(ctx, query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	number := func(query string) int {
		t.Helper()
		var n int
		if err := database.Read.QueryRowContext(ctx, query).Scan(&n); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return n
	}
	added := func() int {
		t.Helper()
		return number(`SELECT
			(SELECT COUNT(*) FROM pragma_table_info('ai_tokens') WHERE name = 'can_read_customers') +
			(SELECT COUNT(*) FROM pragma_table_info('oauth_codes') WHERE name = 'can_read_customers') +
			(SELECT COUNT(*) FROM sqlite_master WHERE name = 'oauth_refresh_used')`)
	}

	exec(`INSERT INTO users (name, email, password, role) VALUES ('A', 'a@example.org', 'x', 'admin')`)
	exec(`INSERT INTO oauth_clients (client_id, name, redirect_uris) VALUES ('c', 'c', 'https://x.example/cb')`)
	exec(`INSERT INTO ai_tokens (name, token_hash, is_admin) VALUES ('alt', 'h', 1)`)
	exec(`INSERT INTO oauth_codes (code_hash, client_id, redirect_uri, challenge, can_write, user_id, expires_at)
		VALUES ('code', 'c', 'https://x.example/cb', 'x', 1, 1, '2027-01-01T00:00:00Z')`)

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	if got := added(); got != 3 {
		t.Fatalf("Up added %d of 3", got)
	}
	if got := number(`SELECT (SELECT can_read_customers FROM ai_tokens) + (SELECT can_read_customers FROM oauth_codes)`); got != 0 {
		t.Errorf("the permission is on for what existed before")
	}
	exec(`INSERT INTO oauth_refresh_used (refresh_hash, token_id, used_at) SELECT 'r', id, '2027-01-01T00:00:00Z' FROM ai_tokens`)

	rollBackTo(t, ctx, provider, 74)
	if got := added(); got != 0 {
		t.Errorf("Down left %d behind", got)
	}
	if got := number(`SELECT COUNT(*) FROM ai_tokens WHERE name = 'alt'`); got != 1 {
		t.Errorf("Down lost the key")
	}

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations again: %v", err)
	}
	if got := added(); got != 3 {
		t.Errorf("Up again added %d of 3", got)
	}
}
