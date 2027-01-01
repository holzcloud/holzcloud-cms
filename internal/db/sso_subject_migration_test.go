// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package db

import (
	"context"
	"testing"
)

// TestSSOSubjectMigrationOnAPopulatedDatabase carries accounts of before across
// the migration that pins identities: a confirmed factor stays, an unfinished
// setup goes, and no account is marked as single sign-on only, because one that
// single sign-on created may have been given a password since.
func TestSSOSubjectMigrationOnAPopulatedDatabase(t *testing.T) {
	ctx := context.Background()
	conn := atVersion(t, 71)

	account := func(email, linked string) int64 {
		t.Helper()
		var name any
		if linked != "" {
			name = linked
		}
		return mustExec(t, conn,
			`INSERT INTO users (name, email, password, role, sso_username) VALUES ('T', $1, 'x', 'editor', $2)`,
			email, name)
	}
	enrolled := account("enrolled@test", "")
	mustExec(t, conn, `UPDATE users SET totp_secret = 'CONFIRMED', totp_pending_secret = 'PARKED',
		totp_confirmed_at = '2026-01-01T00:00:00Z' WHERE id = $1`, enrolled)

	// An account single sign-on created, as the activity log remembers it. A
	// password set later with "user passwd" leaves no trace there.
	sso := account("sso@test", "sso")
	mustExec(t, conn,
		`INSERT INTO activity_log (actor_email, action, entity_type, entity_id, metadata)
		 VALUES ('sso@test', 'user.create', 'user', $1, '{"via":"sso"}')`, sso)
	accounts := []int64{enrolled, sso, account("hand@test", "hand"), account("unlinked@test", "")}

	check := func() {
		t.Helper()
		for _, id := range accounts {
			var only bool
			var subject, issuer any
			if err := conn.QueryRowContext(ctx,
				`SELECT sso_only, sso_issuer, sso_subject FROM users WHERE id = $1`, id).
				Scan(&only, &issuer, &subject); err != nil {
				t.Fatalf("read account %d: %v", id, err)
			}
			if only {
				t.Errorf("account %d: marked as single sign-on only", id)
			}
			if issuer != nil || subject != nil {
				t.Errorf("account %d has a pinned identity %v %v, want none", id, issuer, subject)
			}
		}
		var secret, pending string
		if err := conn.QueryRowContext(ctx,
			`SELECT totp_secret, totp_pending_secret FROM users WHERE id = $1`, enrolled).
			Scan(&secret, &pending); err != nil {
			t.Fatal(err)
		}
		if secret != "CONFIRMED" || pending != "" {
			t.Errorf("secret %q, pending %q; want the confirmed factor kept and the parked one gone", secret, pending)
		}
	}

	migrateToHead(t, conn)
	check()

	provider, err := migrationProvider(conn)
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	rollBackTo(t, ctx, provider, 71)
	migrateToHead(t, conn)
	check()
}
