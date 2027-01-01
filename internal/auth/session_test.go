// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alexedwards/scs/v2"
	"github.com/alexedwards/scs/v2/memstore"
)

// newSession creates a stored session for userID and returns its token.
//
// The token only exists once LoadAndSave commits the session on the way out, so
// it is read from the Set-Cookie header rather than from inside the handler.
func newSession(t *testing.T, sm *scs.SessionManager, userID int64) string {
	t.Helper()

	handler := sm.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sm.Put(r.Context(), SessionKeyUserID, userID)
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))

	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == sm.Cookie.Name {
			return cookie.Value
		}
	}
	t.Fatal("no session cookie was issued")
	return ""
}

// newPendingSession creates a stored session that passed the password of userID
// and still owes the second factor, and returns its token.
func newPendingSession(t *testing.T, sm *scs.SessionManager, userID int64) string {
	t.Helper()

	handler := sm.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := BeginPendingSignIn(r.Context(), sm, userID); err != nil {
			t.Errorf("BeginPendingSignIn: %v", err)
		}
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))

	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == sm.Cookie.Name {
			return cookie.Value
		}
	}
	t.Fatal("no session cookie was issued")
	return ""
}

// sessionExists reports whether the cookie still loads a session. It asks the
// manager and not the store, whose key is not the cookie value when the manager
// hashes its tokens.
func sessionExists(t *testing.T, sm *scs.SessionManager, token string) bool {
	t.Helper()
	ctx, err := sm.Load(context.Background(), token)
	if err != nil {
		t.Fatalf("load session: %v", err)
	}
	return len(sm.Keys(ctx)) > 0
}

// onBothManagers runs a session test on a plain memstore manager, which keeps
// the token as it is, and on the manager the program uses, over SQLite.
func onBothManagers(t *testing.T, test func(t *testing.T, sm *scs.SessionManager)) {
	t.Helper()
	t.Run("plain memstore", func(t *testing.T) {
		sm := scs.New()
		sm.Store = memstore.New()
		test(t, sm)
	})
	t.Run("session manager over SQLite", func(t *testing.T) {
		test(t, NewSessionManager(NewSQLiteStore(setupTestDB(t)), false))
	})
}

// A copy of the database must not hold a value that works as a cookie. This
// also pins our copy of the library's hash (storedToken): a change there fails
// here instead of silently breaking "keep the current session".
func TestASessionRowIsKeyedByAHashOfTheCookie(t *testing.T) {
	database := setupTestDB(t)
	sm := NewSessionManager(NewSQLiteStore(database), false)

	cookie := newSession(t, sm, 1)

	var key string
	if err := database.QueryRow("SELECT token FROM sessions").Scan(&key); err != nil {
		t.Fatalf("read the session row: %v", err)
	}
	if key == cookie {
		t.Error("the row is keyed by the cookie value itself")
	}
	if want := storedToken(sm, cookie); key != want {
		t.Errorf("the row is keyed by %q, storedToken says %q", key, want)
	}
}

// Changing a password is how someone locks out an attacker who already holds a
// session cookie, so the other sessions have to go.
func TestDestroyUserSessionsEndsEveryOtherSession(t *testing.T) {
	onBothManagers(t, func(t *testing.T, sm *scs.SessionManager) {
		victimA := newSession(t, sm, 1)
		victimB := newSession(t, sm, 1)
		other := newSession(t, sm, 2)

		if err := DestroyUserSessions(context.Background(), sm, 1, ""); err != nil {
			t.Fatalf("DestroyUserSessions: %v", err)
		}

		if sessionExists(t, sm, victimA) || sessionExists(t, sm, victimB) {
			t.Error("a session of the target user survived")
		}
		if !sessionExists(t, sm, other) {
			t.Error("another user's session was destroyed")
		}
	})
}

// A user changing their own password must stay signed in.
func TestDestroyUserSessionsKeepsTheExemptedToken(t *testing.T) {
	onBothManagers(t, func(t *testing.T, sm *scs.SessionManager) {
		keep := newSession(t, sm, 1)
		drop := newSession(t, sm, 1)

		if err := DestroyUserSessions(context.Background(), sm, 1, keep); err != nil {
			t.Fatalf("DestroyUserSessions: %v", err)
		}

		if !sessionExists(t, sm, keep) {
			t.Error("the current session was destroyed")
		}
		if sessionExists(t, sm, drop) {
			t.Error("the other session survived")
		}
	})
}

func TestDestroyUserSessionsWithNoMatchesIsANoOp(t *testing.T) {
	onBothManagers(t, func(t *testing.T, sm *scs.SessionManager) {
		token := newSession(t, sm, 2)

		if err := DestroyUserSessions(context.Background(), sm, 99, ""); err != nil {
			t.Fatalf("DestroyUserSessions: %v", err)
		}
		if !sessionExists(t, sm, token) {
			t.Error("an unrelated session was destroyed")
		}
	})
}

// A sign-in that passed the password and still owes the second factor was
// opened with the old password as much as a finished one.
func TestDestroyUserSessionsEndsPendingSignIns(t *testing.T) {
	onBothManagers(t, func(t *testing.T, sm *scs.SessionManager) {
		pending := newPendingSession(t, sm, 1)
		others := newPendingSession(t, sm, 2)

		if err := DestroyUserSessions(context.Background(), sm, 1, ""); err != nil {
			t.Fatalf("DestroyUserSessions: %v", err)
		}
		if sessionExists(t, sm, pending) {
			t.Error("the pending sign-in of the user survived")
		}
		if !sessionExists(t, sm, others) {
			t.Error("another user's pending sign-in was ended")
		}

		keep := newPendingSession(t, sm, 1)
		if err := DestroyUserSessions(context.Background(), sm, 1, keep); err != nil {
			t.Fatalf("DestroyUserSessions: %v", err)
		}
		if !sessionExists(t, sm, keep) {
			t.Error("the exempted pending sign-in was ended")
		}
	})
}

// A session with no user reads 0 for both keys, so 0 names nobody.
func TestDestroyUserSessionsForNobodyEndsNothing(t *testing.T) {
	onBothManagers(t, func(t *testing.T, sm *scs.SessionManager) {
		var anonymous string
		rec := httptest.NewRecorder()
		sm.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sm.Put(r.Context(), SessionKeyFlashSuccess, "hello")
		})).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
		for _, cookie := range rec.Result().Cookies() {
			if cookie.Name == sm.Cookie.Name {
				anonymous = cookie.Value
			}
		}
		signedIn := newSession(t, sm, 1)

		if err := DestroyUserSessions(context.Background(), sm, 0, ""); err != nil {
			t.Fatalf("DestroyUserSessions: %v", err)
		}
		if !sessionExists(t, sm, anonymous) || !sessionExists(t, sm, signedIn) {
			t.Error("user id 0 ended a session")
		}
	})
}

// The account screen marks the current session and ends another one by its id.
func TestListUserSessionsAndEndingOneByItsID(t *testing.T) {
	onBothManagers(t, func(t *testing.T, sm *scs.SessionManager) {
		ctx := context.Background()
		current := newSession(t, sm, 1)
		elsewhere := newSession(t, sm, 1)
		newPendingSession(t, sm, 1)
		newSession(t, sm, 2)

		list, err := ListUserSessions(ctx, sm, 1, current)
		if err != nil {
			t.Fatalf("ListUserSessions: %v", err)
		}
		if len(list) != 2 {
			t.Fatalf("%d sessions listed, want the 2 signed-in ones", len(list))
		}
		if !list[0].Current || list[1].Current {
			t.Fatalf("the current session is not the one marked: %+v", list)
		}

		requestCtx, err := sm.Load(ctx, current)
		if err != nil {
			t.Fatalf("load the current session: %v", err)
		}
		if got := CurrentSessionID(requestCtx, sm); got != list[0].ID {
			t.Errorf("CurrentSessionID = %q, the current entry is %q", got, list[0].ID)
		}

		found, err := DestroyUserSession(ctx, sm, 1, list[1].ID)
		if err != nil || !found {
			t.Fatalf("DestroyUserSession = %v, %v", found, err)
		}
		if sessionExists(t, sm, elsewhere) {
			t.Error("the session named by its id survived")
		}
		if !sessionExists(t, sm, current) {
			t.Error("the current session was ended instead")
		}
	})
}
