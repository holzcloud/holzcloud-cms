// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexedwards/scs/v2"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/config"
	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/db/dbtest"
	"github.com/holzcloud/holzcloud-cms/internal/user"
)

// passwdFixture is a database with two accounts, as the running server sees it:
// its own session manager over the same database the subcommand opens.
type passwdFixture struct {
	database *db.DB
	store    *user.Store
	server   *scs.SessionManager
	owner    int64
	other    int64
}

func newPasswdFixture(t *testing.T) passwdFixture {
	t.Helper()
	ctx := context.Background()
	database := dbtest.OpenAt(t, filepath.Join(t.TempDir(), "test.sqlite"))
	store := user.NewStore(database, auth.Argon2Params{
		Memory: 8, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
	})
	owner, err := store.Create(ctx, "Owner", "owner@example.com", "old password", user.RoleAdmin)
	if err != nil {
		t.Fatalf("create the owner: %v", err)
	}
	other, err := store.Create(ctx, "Other", "other@example.com", "old password", user.RoleEditor)
	if err != nil {
		t.Fatalf("create the other account: %v", err)
	}
	return passwdFixture{
		database: database,
		store:    store,
		server:   auth.NewSessionManager(auth.NewSQLiteStore(database.Write), false),
		owner:    owner,
		other:    other,
	}
}

// session stores a session prepared by fill and returns its cookie value.
func (f passwdFixture) session(t *testing.T, fill func(ctx context.Context) error) string {
	t.Helper()
	ctx, err := f.server.Load(context.Background(), "")
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	if err := fill(ctx); err != nil {
		t.Fatalf("fill the session: %v", err)
	}
	token, _, err := f.server.Commit(ctx)
	if err != nil {
		t.Fatalf("commit the session: %v", err)
	}
	return token
}

func (f passwdFixture) signedIn(t *testing.T, id int64) string {
	t.Helper()
	return f.session(t, func(ctx context.Context) error {
		f.server.Put(ctx, auth.SessionKeyUserID, id)
		return nil
	})
}

// loads reports whether the server still finds a session behind the cookie.
func (f passwdFixture) loads(t *testing.T, token string) bool {
	t.Helper()
	ctx, err := f.server.Load(context.Background(), token)
	if err != nil {
		t.Fatalf("load the session: %v", err)
	}
	return len(f.server.Keys(ctx)) > 0
}

func (f passwdFixture) run(out *bytes.Buffer) error {
	return cmdUserPasswd(context.Background(), strings.NewReader("a brand new password\n"), out,
		config.Config{}, f.database, f.store, []string{"-email", "owner@example.com"})
}

// A password set from the shell is what an operator does when an account may be
// in somebody else's hands, so it has to end what that account has open.
func TestUserPasswdEndsTheSessionsOfTheAccount(t *testing.T) {
	f := newPasswdFixture(t)

	signedIn := f.signedIn(t, f.owner)
	pending := f.session(t, func(ctx context.Context) error {
		return auth.BeginPendingSignIn(ctx, f.server, f.owner)
	})
	bystander := f.signedIn(t, f.other)
	for _, token := range []string{signedIn, pending, bystander} {
		if !f.loads(t, token) {
			t.Fatal("a session of the fixture does not load before the command")
		}
	}

	var out bytes.Buffer
	if err := f.run(&out); err != nil {
		t.Fatalf("user passwd: %v", err)
	}

	if f.loads(t, signedIn) {
		t.Error("the signed-in session of the account survived")
	}
	if f.loads(t, pending) {
		t.Error("the half-finished sign-in of the account survived")
	}
	if !f.loads(t, bystander) {
		t.Error("another account's session was ended")
	}
	u, err := f.store.GetByID(context.Background(), f.owner)
	if err != nil {
		t.Fatalf("read the account: %v", err)
	}
	if ok, err := auth.VerifyPassword("a brand new password", u.Password); err != nil || !ok {
		t.Errorf("the new password does not verify: %v, %v", ok, err)
	}
	if !strings.Contains(out.String(), "every open session of this account has been ended") {
		t.Errorf("the output does not say the sessions were ended:\n%s", out.String())
	}
}

// When the sessions cannot be ended the command fails, and says that the
// password itself is already the new one.
func TestUserPasswdFailsWhenTheSessionsCannotBeEnded(t *testing.T) {
	f := newPasswdFixture(t)
	if _, err := f.database.Write.ExecContext(context.Background(), `DROP TABLE sessions`); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	err := f.run(&out)
	if err == nil || !strings.Contains(err.Error(), "password was changed") {
		t.Fatalf("user passwd = %v, want an error saying the password was changed", err)
	}
	if strings.Contains(out.String(), "has been ended") {
		t.Errorf("the output claims the sessions were ended:\n%s", out.String())
	}
}
