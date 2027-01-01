// SPDX-FileCopyrightText: 2027 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alexedwards/scs/v2"
)

const revokedUser = int64(7)

// revocationSetup is a session manager over a database that the second one, the
// command line's, shares.
func revocationSetup(t *testing.T) (*sql.DB, *scs.SessionManager) {
	t.Helper()
	database := setupTestDB(t)
	// One connection: a second one to ":memory:" would be another database.
	database.SetMaxOpenConns(1)
	return database, NewSessionManager(NewSQLiteStore(database), false)
}

// withSession runs fn as a request of the browser holding token and returns the
// token the answer's cookie carries.
func withSession(sm *scs.SessionManager, token string, fn func(context.Context)) string {
	req := httptest.NewRequest(http.MethodGet, "/admin/", nil)
	if token != "" {
		req.AddCookie(&http.Cookie{Name: sm.Cookie.Name, Value: token})
	}
	rec := httptest.NewRecorder()
	sm.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fn(r.Context())
	})).ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.Name == sm.Cookie.Name {
			return c.Value
		}
	}
	return ""
}

func signInForTest(sm *scs.SessionManager, key string) string {
	return withSession(sm, "", func(ctx context.Context) { sm.Put(ctx, key, revokedUser) })
}

func userOf(sm *scs.SessionManager, token string) (id int64) {
	withSession(sm, token, func(ctx context.Context) {
		id = sm.GetInt64(ctx, SessionKeyUserID) + sm.GetInt64(ctx, SessionKeyPendingUserID)
	})
	return id
}

// inFlight starts a request holding token, runs meanwhile while it is in the
// handler, then lets it finish with then.
func inFlight(sm *scs.SessionManager, token string, meanwhile func(), then func(context.Context)) {
	loaded, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		withSession(sm, token, func(ctx context.Context) {
			close(loaded)
			<-release
			if then != nil {
				then(ctx)
			}
		})
	}()
	<-loaded
	meanwhile()
	close(release)
	<-done
}

// A request commits the session it loaded when it ends. One that was running
// while the session was revoked must not write it back.
func TestARequestInFlightDoesNotBringARevokedSessionBack(t *testing.T) {
	ctx := context.Background()
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	revocations := map[string]func(t *testing.T, database *sql.DB, sm *scs.SessionManager, token string){
		"all sessions of the account": func(t *testing.T, _ *sql.DB, sm *scs.SessionManager, _ string) {
			must(t, DestroyUserSessions(ctx, sm, revokedUser, ""))
		},
		"from another process": func(t *testing.T, database *sql.DB, _ *scs.SessionManager, _ string) {
			cli := NewSessionManager(NewSQLiteStore(database), false)
			must(t, DestroyUserSessions(ctx, cli, revokedUser, ""))
		},
		"one session from the list": func(t *testing.T, _ *sql.DB, sm *scs.SessionManager, token string) {
			found, err := DestroyUserSession(ctx, sm, revokedUser, sessionID(storedToken(sm, token)))
			must(t, err)
			if !found {
				t.Fatal("the session was not found")
			}
		},
		"sign-out in another tab": func(t *testing.T, _ *sql.DB, sm *scs.SessionManager, token string) {
			withSession(sm, token, func(ctx context.Context) { must(t, sm.Destroy(ctx)) })
		},
		"token renewal in another tab": func(t *testing.T, _ *sql.DB, sm *scs.SessionManager, token string) {
			withSession(sm, token, func(ctx context.Context) { must(t, sm.RenewToken(ctx)) })
		},
	}
	for name, revoke := range revocations {
		t.Run(name, func(t *testing.T) {
			database, sm := revocationSetup(t)
			token := signInForTest(sm, SessionKeyUserID)

			inFlight(sm, token, func() { revoke(t, database, sm, token) }, nil)

			if got := userOf(sm, token); got != 0 {
				t.Errorf("the revoked session is signed in as %d again", got)
			}
		})
	}
}

// Renewing the token of a session revoked in the meantime would carry it on
// under a name the revocation never saw. A pending sign-in does this when the
// code of the second step arrives.
func TestARevokedSessionCannotRenewItsToken(t *testing.T) {
	_, sm := revocationSetup(t)
	token := signInForTest(sm, SessionKeyPendingUserID)

	var renewed error
	inFlight(sm, token,
		func() {
			if err := DestroyUserSessions(context.Background(), sm, revokedUser, ""); err != nil {
				t.Fatal(err)
			}
		},
		func(ctx context.Context) {
			if renewed = sm.RenewToken(ctx); renewed == nil {
				sm.Put(ctx, SessionKeyUserID, revokedUser)
			}
		})

	if !errors.Is(renewed, ErrSessionEnded) {
		t.Errorf("RenewToken answered %v, want ErrSessionEnded", renewed)
	}
	all, err := sm.Store.(scs.IterableStore).All()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 0 {
		t.Errorf("%d sessions are alive after the revocation, want none", len(all))
	}
}

// The session a person keeps goes on, is written as before and can renew its
// token.
func TestTheKeptSessionGoesOn(t *testing.T) {
	_, sm := revocationSetup(t)
	here := signInForTest(sm, SessionKeyUserID)
	phone := signInForTest(sm, SessionKeyUserID)

	var renewed error
	next := ""
	inFlight(sm, here,
		func() {
			if err := DestroyUserSessions(context.Background(), sm, revokedUser, here); err != nil {
				t.Fatal(err)
			}
		},
		func(ctx context.Context) {
			sm.Put(ctx, "note", "kept")
		})
	next = withSession(sm, here, func(ctx context.Context) {
		if got := sm.GetString(ctx, "note"); got != "kept" {
			t.Errorf("the kept session was not written: note = %q", got)
		}
		renewed = sm.RenewToken(ctx)
	})

	if renewed != nil {
		t.Fatalf("RenewToken: %v", renewed)
	}
	if got := userOf(sm, next); got != revokedUser {
		t.Errorf("the renewed session is signed in as %d, want %d", got, revokedUser)
	}
	if got := userOf(sm, here); got != 0 {
		t.Error("the token from before the renewal still works")
	}
	if got := userOf(sm, phone); got != 0 {
		t.Error("the other device is still signed in")
	}
}

// A session that runs out while a request is in the handler is not listed by a
// revocation, so the request must not give it a new period either, also when
// the hourly clean-up ran in between.
func TestARequestInFlightDoesNotReviveAnExpiredSession(t *testing.T) {
	database, sm := revocationSetup(t)
	token := signInForTest(sm, SessionKeyUserID)

	inFlight(sm, token, func() {
		if _, err := database.Exec(`UPDATE sessions SET expiry = julianday('now', '-1 second')`); err != nil {
			t.Fatal(err)
		}
		if err := sm.Store.(*SQLiteStore).DeleteExpired(context.Background()); err != nil {
			t.Fatal(err)
		}
	}, nil)

	if got := userOf(sm, token); got != 0 {
		t.Errorf("the expired session is signed in as %d again", got)
	}
}
