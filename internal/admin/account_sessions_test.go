// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alexedwards/scs/v2"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
)

// postFromDevice runs one handler as the browser holding token, and returns the
// warning it left in that session.
func postFromDevice(t *testing.T, sm *scs.SessionManager, token string, fn func(http.ResponseWriter, *http.Request) error, req *http.Request) string {
	t.Helper()
	req.AddCookie(&http.Cookie{Name: sm.Cookie.Name, Value: token})
	var warning string
	sm.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A warning of an earlier request is taken out first: the session is
		// committed when the redirect is written, so one popped afterwards
		// would still be there.
		sm.Remove(r.Context(), auth.SessionKeyFlashWarning)
		if err := fn(w, r); err != nil {
			t.Errorf("handler: %v", err)
		}
		warning = sm.GetString(r.Context(), auth.SessionKeyFlashWarning)
	})).ServeHTTP(httptest.NewRecorder(), req)
	return warning
}

// The account screen names sessions by id. One's own is refused, another one is
// ended, and "everywhere else" keeps the device asking.
func TestEndingSessionsFromTheAccountScreen(t *testing.T) {
	h, sm, _, admin := userAdmin(t)
	ctx := context.Background()

	here := signedInAs(t, sm, admin)
	phone := signedInAs(t, sm, admin)

	list, err := auth.ListUserSessions(ctx, sm, admin, here)
	if err != nil {
		t.Fatalf("ListUserSessions: %v", err)
	}
	if len(list) != 2 || !list[0].Current {
		t.Fatalf("the list of sessions is %+v, want two with the current one first", list)
	}
	end := func(id string) string {
		return postFromDevice(t, sm, here, h.HandleAccountSessionEnd,
			postForm("/admin/konto/sessions/"+id+"/delete", nil, map[string]string{"session": id}))
	}

	if got := end(list[0].ID); got != "That is this device. Sign out with the button in the corner." {
		t.Errorf("ending one's own session was answered with %q", got)
	}
	if !sessionStored(t, sm, here) || !sessionStored(t, sm, phone) {
		t.Fatal("ending one's own id ended a session")
	}

	if got := end(list[1].ID); got != "" {
		t.Errorf("ending another device was answered with the warning %q", got)
	}
	if sessionStored(t, sm, phone) {
		t.Error("the other device is still signed in")
	}
	if !sessionStored(t, sm, here) {
		t.Fatal("the current device was signed out")
	}

	tablet := signedInAs(t, sm, admin)
	postFromDevice(t, sm, here, h.HandleAccountSessionsEnd,
		postForm("/admin/konto/sessions/delete", nil, nil))
	if sessionStored(t, sm, tablet) {
		t.Error("signing out everywhere else left a session")
	}
	if !sessionStored(t, sm, here) {
		t.Error("signing out everywhere else ended the current session")
	}
}
