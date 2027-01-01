// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package db

import (
	"context"
	"testing"
)

// TestSSOSubjectMigrationOnAPopulatedDatabase carries accounts of before across
// the migration that pins identities: a confirmed factor stays, an unfinished
// setup goes, and exactly the accounts single sign-on created are marked.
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
	created := func(id int64, email, metadata string) {
		t.Helper()
		mustExec(t, conn,
			`INSERT INTO activity_log (actor_email, action, entity_type, entity_id, metadata)
			 VALUES ($1, 'user.create', 'user', $2, $3)`, email, id, metadata)
	}

	enrolled := account("enrolled@test", "")
	mustExec(t, conn, `UPDATE users SET totp_secret = 'CONFIRMED', totp_pending_secret = 'PARKED',
		totp_confirmed_at = '2026-01-01T00:00:00Z' WHERE id = $1`, enrolled)

	marked := map[int64]bool{enrolled: false}
	sso := account("sso@test", "sso")
	created(sso, "SSO@test", `{"via":"sso"}`)
	marked[sso] = true
	oidc := account("oidc@test", "oidc")
	created(oidc, "oidc@test", `{"via":"oidc"}`)
	marked[oidc] = true
	byHand := account("hand@test", "hand")
	marked[byHand] = false
	byAdmin := account("admin-made@test", "admin-made")
	created(byAdmin, "admin-made@test", `{}`)
	marked[byAdmin] = false
	// An id that was somebody else's before.
	reused := account("new@test", "new")
	created(reused, "old@test", `{"via":"sso"}`)
	marked[reused] = false
	broken := account("broken@test", "broken")
	created(broken, "broken@test", `{not json`)
	marked[broken] = false
	unlinked := account("unlinked@test", "")
	created(unlinked, "unlinked@test", `{"via":"sso"}`)
	marked[unlinked] = false

	check := func() {
		t.Helper()
		for id, want := range marked {
			var only bool
			var subject, issuer any
			if err := conn.QueryRowContext(ctx,
				`SELECT sso_only, sso_issuer, sso_subject FROM users WHERE id = $1`, id).
				Scan(&only, &issuer, &subject); err != nil {
				t.Fatalf("read account %d: %v", id, err)
			}
			if only != want {
				t.Errorf("account %d: sso_only = %v, want %v", id, only, want)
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
