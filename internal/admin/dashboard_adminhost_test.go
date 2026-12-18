// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alexedwards/scs/v2"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/user"
)

// dashboardOnHost renders the dashboard for a user of the role, requested
// with the given Host header.
func dashboardOnHost(t *testing.T, h *Handler, sm *scs.SessionManager, userID int64, role, host string) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.Host = host
	rec := httptest.NewRecorder()
	sm.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sm.Put(r.Context(), auth.SessionKeyUserID, userID)
		sm.Put(r.Context(), auth.SessionKeyUserRole, role)
		if err := h.HandleDashboard(w, r); err != nil {
			t.Errorf("HandleDashboard: %v", err)
		}
	})).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", rec.Code)
	}
	return rec.Body.String()
}

// noticeBlock returns the element with id admin-host-notice, or "".
func noticeBlock(body string) string {
	i := strings.Index(body, `id="admin-host-notice"`)
	if i < 0 {
		return ""
	}
	end := strings.Index(body[i:], "</div>")
	if end < 0 {
		return body[i:]
	}
	return body[i : i+end]
}

func TestAnAdministratorIsToldTheAdminHostIsUnset(t *testing.T) {
	h, sm, database, ws := newTestAdmin(t)
	users := user.NewStore(database, cheapHashing)
	adminID, err := users.Create(t.Context(), "Admin", "chef@example.com", "passwort123", user.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	editorID := editorWithoutPublishing(t, database, ws.ID)
	sentence := retentionSays("The administration, its sign-in and the AI access answer on every domain of this server, the websites' own included. Set the line below in the service's environment and restart it, and they stay on the address in use now.")
	signInThere := retentionSays("Single sign-on returns to the address in HOLZCLOUD_OIDC_REDIRECT_URL, so the administration has to be set to that host or the service will not start. Open the administration on that host and sign in there first, then set the line and restart.")

	t.Run("unset, with the host in use", func(t *testing.T) {
		body := dashboardOnHost(t, h, sm, adminID, user.RoleAdmin, "Admin.Example.CH:8443")
		block := noticeBlock(body)
		if block == "" {
			t.Fatal("an administrator's dashboard has no admin-host-notice")
		}
		if !strings.Contains(block, sentence) {
			t.Errorf("the notice lacks its sentence:\n%s", block)
		}
		if !strings.Contains(block, "<code>HOLZCLOUD_ADMIN_HOST=admin.example.ch</code>") {
			t.Errorf("the notice lacks the line for the host in use:\n%s", block)
		}
		if strings.Contains(block, "<form") || strings.Contains(block, "<button") {
			t.Error("the notice holds a form or a button; it must not be dismissible")
		}
		if strings.Contains(block, signInThere) {
			t.Error("the sign-in-there warning shows without single sign-on")
		}
	})

	t.Run("an editor never sees it", func(t *testing.T) {
		if noticeBlock(dashboardOnHost(t, h, sm, editorID, user.RoleEditor, "admin.example.ch")) != "" {
			t.Error("an editor's dashboard shows the admin-host notice")
		}
	})

	t.Run("an IPv6 literal gives no line", func(t *testing.T) {
		block := noticeBlock(dashboardOnHost(t, h, sm, adminID, user.RoleAdmin, "[::1]:8080"))
		if block == "" {
			t.Fatal("the notice is missing")
		}
		if strings.Contains(block, "HOLZCLOUD_ADMIN_HOST=") {
			t.Errorf("the notice proposes a value for an IPv6 literal:\n%s", block)
		}
	})

	t.Run("single sign-on on another host", func(t *testing.T) {
		h.cfg.OIDCEnabled = true
		h.cfg.OIDCRedirectURL = "https://sso.example.ch/admin/oidc/callback"
		defer func() { h.cfg.OIDCEnabled, h.cfg.OIDCRedirectURL = false, "" }()

		block := noticeBlock(dashboardOnHost(t, h, sm, adminID, user.RoleAdmin, "admin.example.ch"))
		if !strings.Contains(block, "<code>HOLZCLOUD_ADMIN_HOST=sso.example.ch</code>") {
			t.Errorf("the notice does not propose the redirect URL's host:\n%s", block)
		}
		if strings.Contains(block, "HOLZCLOUD_ADMIN_HOST=admin.example.ch") {
			t.Error("the notice proposes a value that would stop the service at start")
		}
		if !strings.Contains(block, signInThere) {
			t.Error("the sign-in-there-first warning is missing")
		}

		block = noticeBlock(dashboardOnHost(t, h, sm, adminID, user.RoleAdmin, "sso.example.ch"))
		if !strings.Contains(block, "<code>HOLZCLOUD_ADMIN_HOST=sso.example.ch</code>") {
			t.Errorf("on the redirect URL's own host the line is missing:\n%s", block)
		}
		if strings.Contains(block, signInThere) {
			t.Error("the warning shows although the administrator is on the redirect URL's host")
		}

		h.cfg.OIDCRedirectURL = "://not a url"
		block = noticeBlock(dashboardOnHost(t, h, sm, adminID, user.RoleAdmin, "admin.example.ch"))
		if !strings.Contains(block, signInThere) {
			t.Error("with an unreadable redirect URL the warning is missing")
		}
		if strings.Contains(block, "HOLZCLOUD_ADMIN_HOST=") {
			t.Errorf("with an unreadable redirect URL a line is proposed:\n%s", block)
		}
	})

	t.Run("set", func(t *testing.T) {
		h.cfg.AdminHost = "admin.example.ch"
		defer func() { h.cfg.AdminHost = "" }()
		if noticeBlock(dashboardOnHost(t, h, sm, adminID, user.RoleAdmin, "admin.example.ch")) != "" {
			t.Error("the notice shows although the variable is set")
		}
	})
}
