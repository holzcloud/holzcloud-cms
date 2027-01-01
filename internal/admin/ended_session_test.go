// SPDX-FileCopyrightText: 2027 holzcloud.ch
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
)

// A reset link opened in a browser still signed in as the account ends that
// session with all the others; the confirmation has to arrive all the same.
func TestAResetLinkInASignedInBrowserSignsItOutAndSaysSo(t *testing.T) {
	h, sm, database, admin := userAdmin(t)
	// The program's own store: the one the other admin tests use would write
	// an ended session back.
	sm.Store = auth.NewSQLiteStore(database.Write)
	here := signedInAs(t, sm, admin)
	secret, _, err := h.users.IssueToken(context.Background(), admin, user.PurposeReset)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	req := postForm("/admin/reset/"+secret,
		url.Values{"password": {"a new password"}, "password_confirm": {"a new password"}},
		map[string]string{"token": secret})
	req.AddCookie(&http.Cookie{Name: sm.Cookie.Name, Value: here})
	rec := serve(t, h, sm, h.HandleSetPassword(user.PurposeReset), req)
	next := sessionCookie(t, sm, rec)
	if next == nil {
		t.Fatal("no session cookie in the answer")
	}

	if sessionStored(t, sm, here) {
		t.Error("the session from before the reset still works")
	}
	follow := httptest.NewRequest(http.MethodGet, "/admin/login", nil)
	follow.AddCookie(next)
	sm.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id := sm.GetInt64(r.Context(), auth.SessionKeyUserID); id != 0 {
			t.Errorf("the browser is still signed in as %d", id)
		}
		if sm.GetString(r.Context(), auth.SessionKeyFlashSuccess) == "" {
			t.Error("the confirmation was lost with the ended session")
		}
	})).ServeHTTP(httptest.NewRecorder(), follow)
}

// Signing out a session that another device ended a moment ago is no error.
func TestSigningOutASessionEndedInTheMeantime(t *testing.T) {
	h, sm, database := newLogoutAdmin(t, false)
	sm.Store = auth.NewSQLiteStore(database.Write)
	id := seedAccount(t, database, "twice@test", "admin")
	cookie := signedIn(t, sm, id, "twice@test", false)

	rec := serve(t, h, sm, func(w http.ResponseWriter, r *http.Request) error {
		if err := auth.DestroyUserSessions(r.Context(), sm, id, ""); err != nil {
			return err
		}
		return h.HandleLogout(w, r)
	}, logoutRequest(cookie, false))

	if rec.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
	if got := sessionUserID(t, sm, cookie); got != 0 {
		t.Errorf("the session is signed in as %d again", got)
	}
}
