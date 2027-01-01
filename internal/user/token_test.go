// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package user

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/db/dbtest"
)

func newTestStore(t *testing.T) (*Store, int64) {
	t.Helper()
	database := dbtest.Open(t)
	// Cheap Argon2 parameters: these tests are about tokens, not hashing costs.
	s := NewStore(database, auth.Argon2Params{
		Memory: 8, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
	})
	id, err := s.Create(context.Background(), "Max", "max@example.de", "passwort123", RoleEditor)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return s, id
}

// A link has to work exactly once: an invitation forwarded to a group chat must
// not still work after the intended person used it.
func TestTokenWorksOnlyOnce(t *testing.T) {
	s, id := newTestStore(t)
	ctx := context.Background()

	secret, _, err := s.IssueToken(ctx, id, PurposeInvite)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	u, err := s.RedeemToken(ctx, secret, PurposeInvite)
	if err != nil {
		t.Fatalf("RedeemToken: %v", err)
	}
	if u.ID != id {
		t.Fatalf("redeemed the wrong user: %+v", u)
	}
	if err := s.SetPasswordWithToken(ctx, secret, PurposeInvite, "first password"); err != nil {
		t.Fatalf("SetPasswordWithToken: %v", err)
	}

	if _, err := s.RedeemToken(ctx, secret, PurposeInvite); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("a used token still works: %v", err)
	}
	if err := s.SetPasswordWithToken(ctx, secret, PurposeInvite, "second password"); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("a used token could be consumed twice: %v", err)
	}
	if !hasPassword(t, s, id, "first password") {
		t.Error("a used link changed the password")
	}
}

// The raw secret must never be in the database: a stolen copy of the file must
// not yield working links.
func TestOnlyTheHashIsStored(t *testing.T) {
	s, id := newTestStore(t)
	ctx := context.Background()

	secret, _, err := s.IssueToken(ctx, id, PurposeReset)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	var stored string
	if err := s.DB.Read.QueryRowContext(ctx,
		`SELECT token_hash FROM user_tokens WHERE user_id = $1`, id).Scan(&stored); err != nil {
		t.Fatalf("read token: %v", err)
	}
	if stored == secret {
		t.Fatal("the raw secret is in the database")
	}
	if stored != hashToken(secret) {
		t.Errorf("stored value is neither the secret nor its hash: %q", stored)
	}
}

func TestExpiredTokenIsRefused(t *testing.T) {
	s, id := newTestStore(t)
	ctx := context.Background()

	secret, _, err := s.IssueToken(ctx, id, PurposeReset)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	past := time.Now().UTC().Add(-time.Minute).Format(tokenTimeLayout)
	if _, err := s.DB.Write.ExecContext(ctx,
		`UPDATE user_tokens SET expires_at = $1 WHERE user_id = $2`, past, id); err != nil {
		t.Fatalf("backdate: %v", err)
	}

	if _, err := s.RedeemToken(ctx, secret, PurposeReset); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("an expired token still works: %v", err)
	}
}

// An invitation link must not double as a reset link, and vice versa.
func TestTokenIsBoundToItsPurpose(t *testing.T) {
	s, id := newTestStore(t)
	ctx := context.Background()

	secret, _, err := s.IssueToken(ctx, id, PurposeInvite)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	if _, err := s.RedeemToken(ctx, secret, PurposeReset); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("an invitation worked as a reset: %v", err)
	}
}

// Issuing a new link has to retire the old one, or a superseded invitation
// stays usable indefinitely.
func TestIssuingRetiresThePreviousLink(t *testing.T) {
	s, id := newTestStore(t)
	ctx := context.Background()

	first, _, _ := s.IssueToken(ctx, id, PurposeReset)
	second, _, err := s.IssueToken(ctx, id, PurposeReset)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	if _, err := s.RedeemToken(ctx, first, PurposeReset); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("the superseded link still works: %v", err)
	}
	if _, err := s.RedeemToken(ctx, second, PurposeReset); err != nil {
		t.Errorf("the new link does not work: %v", err)
	}
}

func TestTokensAreUnpredictable(t *testing.T) {
	s, id := newTestStore(t)
	ctx := context.Background()

	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		secret, _, err := s.IssueToken(ctx, id, PurposeReset)
		if err != nil {
			t.Fatalf("IssueToken: %v", err)
		}
		if len(secret) < 40 {
			t.Fatalf("token %q is only %d characters", secret, len(secret))
		}
		if seen[secret] {
			t.Fatal("the same token was issued twice")
		}
		seen[secret] = true
	}
}

func TestPurgeRemovesUsedAndExpiredTokens(t *testing.T) {
	s, id := newTestStore(t)
	ctx := context.Background()

	used, _, _ := s.IssueToken(ctx, id, PurposeInvite)
	if err := s.SetPasswordWithToken(ctx, used, PurposeInvite, "passwort456"); err != nil {
		t.Fatalf("SetPasswordWithToken: %v", err)
	}
	live, _, _ := s.IssueToken(ctx, id, PurposeReset)

	if _, err := s.PurgeExpiredTokens(ctx); err != nil {
		t.Fatalf("PurgeExpiredTokens: %v", err)
	}
	if _, err := s.RedeemToken(ctx, live, PurposeReset); err != nil {
		t.Errorf("the purge removed a live token: %v", err)
	}

	var n int
	s.DB.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_tokens`).Scan(&n)
	if n != 1 {
		t.Errorf("%d tokens survived the purge, want 1", n)
	}
}

func TestRecordLoginStoresTheTimestamp(t *testing.T) {
	s, id := newTestStore(t)
	ctx := context.Background()

	if err := s.RecordLogin(ctx, id); err != nil {
		t.Fatalf("RecordLogin: %v", err)
	}
	var last string
	if err := s.DB.Read.QueryRowContext(ctx,
		`SELECT COALESCE(last_login_at, '') FROM users WHERE id = $1`, id).Scan(&last); err != nil {
		t.Fatalf("read last_login_at: %v", err)
	}
	if last == "" {
		t.Error("last_login_at was not recorded")
	}
}

// hasPassword reports whether password opens the account.
func hasPassword(t *testing.T, s *Store, id int64, password string) bool {
	t.Helper()
	u, err := s.GetByID(context.Background(), id)
	if err != nil || u == nil {
		t.Fatalf("read the account: %v, %v", u, err)
	}
	ok, err := auth.VerifyPassword(password, u.Password)
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	return ok
}

// Of several submissions of one link at once exactly one sets the password. The
// others are told the link no longer works and write nothing.
func TestOneLinkSetsOnePasswordHoweverManyRace(t *testing.T) {
	s, id := newTestStore(t)
	ctx := context.Background()
	secret, _, err := s.IssueToken(ctx, id, PurposeReset)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	const racers = 8
	var start, done sync.WaitGroup
	start.Add(1)
	errs := make([]error, racers)
	for i := range racers {
		done.Add(1)
		go func() {
			defer done.Done()
			start.Wait()
			errs[i] = s.SetPasswordWithToken(ctx, secret, PurposeReset, fmt.Sprintf("password number %d", i))
		}()
	}
	start.Done()
	done.Wait()

	winner, winners := -1, 0
	for i, err := range errs {
		switch {
		case err == nil:
			winner = i
			winners++
		case !errors.Is(err, ErrTokenInvalid):
			t.Errorf("submission %d: %v, want ErrTokenInvalid", i, err)
		}
	}
	if winners != 1 {
		t.Fatalf("%d submissions set the password, want exactly 1", winners)
	}
	if !hasPassword(t, s, id, fmt.Sprintf("password number %d", winner)) {
		t.Error("the stored password is not the one of the submission that succeeded")
	}
}

// A link that does not work leaves the password as it was.
func TestALinkThatDoesNotWorkChangesNothing(t *testing.T) {
	s, id := newTestStore(t)
	ctx := context.Background()

	used, _, _ := s.IssueToken(ctx, id, PurposeInvite)
	if err := s.SetPasswordWithToken(ctx, used, PurposeInvite, "the real password"); err != nil {
		t.Fatalf("SetPasswordWithToken: %v", err)
	}
	expired, _, _ := s.IssueToken(ctx, id, PurposeReset)
	past := time.Now().UTC().Add(-time.Minute).Format(tokenTimeLayout)
	if _, err := s.DB.Write.ExecContext(ctx,
		`UPDATE user_tokens SET expires_at = $1 WHERE token_hash = $2`, past, hashToken(expired)); err != nil {
		t.Fatalf("backdate: %v", err)
	}
	// An invitation that is still good, offered as a reset.
	other, err := s.Create(ctx, "Erika", "erika@example.de", "passwort123", RoleEditor)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	invite, _, _ := s.IssueToken(ctx, other, PurposeInvite)

	for name, link := range map[string]struct{ secret, purpose string }{
		"used":          {used, PurposeInvite},
		"expired":       {expired, PurposeReset},
		"unknown":       {"no-such-link", PurposeReset},
		"wrong purpose": {invite, PurposeReset},
	} {
		err := s.SetPasswordWithToken(ctx, link.secret, link.purpose, "somebody elses password")
		if !errors.Is(err, ErrTokenInvalid) {
			t.Errorf("%s link: %v, want ErrTokenInvalid", name, err)
		}
	}
	if !hasPassword(t, s, id, "the real password") {
		t.Error("a link that does not work changed the password")
	}
	if !hasPassword(t, s, other, "passwort123") {
		t.Error("a link of the wrong purpose changed the password")
	}
}

// A refusal before anything is written leaves the link usable, and a password
// set through a link is not one that has to be changed again.
func TestAFailedAttemptDoesNotUseTheLinkUp(t *testing.T) {
	s, id := newTestStore(t)
	ctx := context.Background()
	if err := s.SetMustChangePassword(ctx, id, true); err != nil {
		t.Fatalf("SetMustChangePassword: %v", err)
	}
	secret, _, err := s.IssueToken(ctx, id, PurposeReset)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	if err := s.SetPasswordWithToken(ctx, secret, PurposeReset, "short"); err == nil {
		t.Fatal("a password that is too short was accepted")
	}

	gate := auth.NewGate(1, 10*time.Millisecond, 10*time.Millisecond)
	previous := auth.SetArgon2Gate(gate)
	t.Cleanup(func() { auth.SetArgon2Gate(previous) })
	release, err := gate.Acquire(0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetPasswordWithToken(ctx, secret, PurposeReset, "a fine password"); !errors.Is(err, auth.ErrBusy) {
		t.Fatalf("with every slot taken: %v, want auth.ErrBusy", err)
	}
	release()

	if err := s.SetPasswordWithToken(ctx, secret, PurposeReset, "a fine password"); err != nil {
		t.Fatalf("the link no longer works after two refusals: %v", err)
	}
	var must int
	if err := s.DB.Read.QueryRowContext(ctx,
		`SELECT must_change_password FROM users WHERE id = $1`, id).Scan(&must); err != nil {
		t.Fatal(err)
	}
	if must != 0 {
		t.Errorf("must_change_password = %d after setting a password, want 0", must)
	}
}
