// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/user"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// A request that loaded a single sign-on session just before a parallel request
// ended it must not go on as that account.
func TestASessionEndedByAParallelRequestIsNotUsedFurther(t *testing.T) {
	for _, c := range []struct {
		name, identity string
		ssoEnabled     bool
	}{
		{"the proxy vouches for somebody unknown", "mallory", true},
		{"the proxy vouches for another account", "bea", true},
		{"single sign-on was switched off", "alice", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, sm, database := newForwardAuthAdmin(t, true)
			sm.Store = auth.NewSQLiteStore(database.Write)
			alice := seedAccount(t, database, "alice@test.local", "admin")
			seedAccount(t, database, "bea@test.local", "editor")

			rec, res := serveForwardAuth(t, h, sm, true, fwdRequest("alice", "alice@test.local", nil))
			if res.userID != alice {
				t.Fatalf("sign-in: user %d, want %d", res.userID, alice)
			}
			cookie := sessionCookie(t, sm, rec)
			h.cfg.SSOEnabled = c.ssoEnabled

			seen := int64(-1)
			probe := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				seen = sm.GetInt64(r.Context(), auth.SessionKeyUserID)
			})
			signIn := h.ForwardAuthSignIn(probe)
			// Loaded first, ended while this request is running.
			overtaken := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := auth.DestroyUserSessions(context.Background(), sm, alice, ""); err != nil {
					t.Fatal(err)
				}
				signIn.ServeHTTP(w, r)
			})
			chain := web.ForwardAuth(fwdTrusted(), web.ForwardAuthOptions{Enabled: true, Secret: fwdSecret})(
				sm.LoadAndSave(overtaken))
			chain.ServeHTTP(httptest.NewRecorder(), fwdRequest(c.identity, c.identity+"@test.local", cookie))

			if seen != 0 {
				t.Errorf("the handler behind saw user %d (alice is %d), want none", seen, alice)
			}
		})
	}
}

// A double click on the sign-in button sends the form twice with one session.
// The second answer is a way back to the sign-in, not an error page.
func TestADoubleSubmittedSignInIsNotAnError(t *testing.T) {
	h, sm, database := newLoginThrottleAdmin(t)
	sm.Store = auth.NewSQLiteStore(database.Write)
	seedSecondFactorAccount(t, h, "anna@test.local", user.RoleEditor)

	// The session the browser has before it signs in.
	seeded := httptest.NewRecorder()
	sm.LoadAndSave(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		sm.Put(r.Context(), auth.SessionKeyReturnTo, "/admin/konto")
	})).ServeHTTP(seeded, httptest.NewRequest(http.MethodGet, "/", nil))
	cookie := sessionCookie(t, sm, seeded)

	signIn := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := h.HandleLogin(w, r); err != nil {
			t.Errorf("HandleLogin: %v", err)
		}
	})
	post := func(handler http.Handler) *httptest.ResponseRecorder {
		req := postForm("/admin/login", url.Values{"email": {"anna@test.local"}, "password": {loginTestPassword}}, nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		sm.LoadAndSave(handler).ServeHTTP(rec, req)
		return rec
	}
	var first *httptest.ResponseRecorder
	second := post(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first = post(signIn) // the other submit, done while this one runs
		signIn.ServeHTTP(w, r)
	}))

	if first.Code != http.StatusSeeOther || first.Header().Get("Location") == "/admin/login" {
		t.Errorf("first submit: %d to %q, want signed in", first.Code, first.Header().Get("Location"))
	}
	if second.Code != http.StatusSeeOther || second.Header().Get("Location") != "/admin/login" {
		t.Errorf("second submit: %d to %q, want 303 to the sign-in", second.Code, second.Header().Get("Location"))
	}
	for _, c := range second.Result().Cookies() {
		if c.Name == sm.Cookie.Name {
			t.Errorf("the second answer set a session cookie, over the first one's")
		}
	}
}
