// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/user"
)

// Saving the user form unchanged must not change what somebody may reach.
//
// Since migration 00052 an editor can be limited to no website at all: the
// only website they were limited to was deleted, and a limited account whose
// last row goes reaches nothing. The user form could not show that state. It
// knew two answers — ticks, or no tick meaning every website — so it showed
// such an editor without ticks, and an administrator who opened the form and
// saved it without touching anything turned "no website" into "every website".
// Before 00052 the state was not reachable; the change that made a deleted
// website fail closed made it reachable, and this is the edge of that change.
func TestSavingTheUserFormUnchangedKeepsWhatAnEditorMayReach(t *testing.T) {
	h, sm, database, siteA := newTestAdmin(t)
	ctx := context.Background()
	domains := domain.NewStore(database)
	siteB, err := domains.CreateWebsite(ctx, "Seite B", "")
	if err != nil {
		t.Fatalf("create Seite B: %v", err)
	}

	limited := seedAccount(t, database, "begrenzt@example.com", user.RoleEditor)
	if err := h.users.SetRights(ctx, limited,
		user.Rights{MayPublish: true, Websites: []int64{siteA.ID}}); err != nil {
		t.Fatalf("limit the editor to %q: %v", siteA.Name, err)
	}
	if err := domains.DeleteWebsite(ctx, siteA.ID); err != nil {
		t.Fatalf("delete %q: %v", siteA.Name, err)
	}
	// The control: somebody nobody ever limited, whose form carries no ticks.
	unlimited := seedAccount(t, database, "offen@example.com", user.RoleEditor)

	lookup := NewWebsiteAccessLookup(database)
	if lookup(ctx, limited, siteB.ID) {
		t.Fatal("before the form is saved, the editor whose only website was deleted already reaches " +
			"Seite B; this test would be measuring the cascade, not the form")
	}
	if !lookup(ctx, unlimited, siteB.ID) {
		t.Fatal("before the form is saved, an editor nobody limited cannot reach Seite B")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/users/{id}/edit", h.ErrHandler(h.HandleUserEdit))
	mux.HandleFunc("POST /admin/users/{id}/edit", h.ErrHandler(h.HandleUserEdit))
	handler := sm.LoadAndSave(mux)

	for _, tc := range []struct {
		name  string
		id    int64
		wantB bool
	}{
		{"an editor limited to no website stays limited to none", limited, false},
		// The ticks are the whole answer since the two "nothing ticked"
		// buttons were taken away: an editor nobody limited is shown without
		// ticks, and saving that unchanged means no website. Fail-closed, and
		// chosen on purpose — the operator ticks the websites to give access.
		{"an editor nobody limited is shown without ticks and saved as none", unlimited, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := "/admin/users/" + strconv.FormatInt(tc.id, 10) + "/edit"
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s answered %d", path, rec.Code)
			}
			form := formAsShown(t, rec.Body.String())

			post := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
			post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec = httptest.NewRecorder()
			handler.ServeHTTP(rec, post)
			if rec.Code != http.StatusSeeOther {
				t.Fatalf("POST %s answered %d; want 303 (form sent: %v)", path, rec.Code, form)
			}

			if got := lookup(ctx, tc.id, siteB.ID); got != tc.wantB {
				t.Errorf("after the form was saved exactly as it was shown, the editor reaches Seite B = %v; "+
					"want %v (form sent: %v)", got, tc.wantB, form)
			}
		})
	}
}

var (
	userEditForm = regexp.MustCompile(`(?s)<form\b[^>]*action="/admin/users/\d+/edit"[^>]*>.*?</form>`)
	inputTag     = regexp.MustCompile(`<input\b[^>]*>`)
	tagAttr      = regexp.MustCompile(`\b(name|value|type)="([^"]*)"`)
	checkedAttr  = regexp.MustCompile(`\bchecked\b`)
	roleSelect   = regexp.MustCompile(`(?s)<select\b[^>]*name="role"[^>]*>(.*?)</select>`)
	selectedRole = regexp.MustCompile(`<option\b[^>]*value="([^"]*)"[^>]*\bselected\b`)
)

// formAsShown reads back what the user edit form would send if it were
// submitted untouched: fields with their values, checkboxes and radio buttons
// only when checked, and the selected role. It reads the template's own
// output, which is what a browser would submit, rather than rebuilding the
// request from what the handler was expected to render.
func formAsShown(t *testing.T, body string) url.Values {
	t.Helper()
	formHTML := userEditForm.FindString(body)
	if formHTML == "" {
		t.Fatal("the page carries no user edit form")
	}
	vals := url.Values{}
	for _, tag := range inputTag.FindAllString(formHTML, -1) {
		a := map[string]string{}
		for _, m := range tagAttr.FindAllStringSubmatch(tag, -1) {
			a[m[1]] = html.UnescapeString(m[2])
		}
		if a["name"] == "" {
			continue
		}
		switch a["type"] {
		case "checkbox", "radio":
			if checkedAttr.MatchString(tag) {
				vals.Add(a["name"], a["value"])
			}
		case "submit", "button":
		default:
			vals.Add(a["name"], a["value"])
		}
	}
	if sel := roleSelect.FindStringSubmatch(formHTML); sel != nil {
		if opt := selectedRole.FindStringSubmatch(sel[1]); opt != nil {
			vals.Set("role", opt[1])
		}
	}
	return vals
}

// A tick always limits, whatever "nothing ticked" is set to mean.
//
// The form's question about an empty selection must not become a way to widen
// a selection that is not empty: an administrator who ticks two websites for a
// new editor and leaves the button on "every website" has limited that editor
// to two websites. The obvious form of this control — "every website / only
// the ticked ones" — would have granted everything in exactly that case.
func TestATickAlwaysLimitsWhateverNothingTickedMeans(t *testing.T) {
	{
		t.Run("one website ticked", func(t *testing.T) {
			h, sm, database, siteA := newTestAdmin(t)
			ctx := context.Background()
			siteB, err := domain.NewStore(database).CreateWebsite(ctx, "Seite B", "")
			if err != nil {
				t.Fatalf("create Seite B: %v", err)
			}
			id := seedAccount(t, database, "ada@example.com", user.RoleEditor)

			form := url.Values{
				"name": {"Ada"}, "email": {"ada@example.com"}, "role": {"editor"},
				"websites": {strconv.FormatInt(siteA.ID, 10)},
			}
			mux := http.NewServeMux()
			mux.HandleFunc("POST /admin/users/{id}/edit", h.ErrHandler(h.HandleUserEdit))
			path := "/admin/users/" + strconv.FormatInt(id, 10) + "/edit"
			post := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
			post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			sm.LoadAndSave(mux).ServeHTTP(rec, post)
			if rec.Code != http.StatusSeeOther {
				t.Fatalf("POST answered %d", rec.Code)
			}

			lookup := NewWebsiteAccessLookup(database)
			if !lookup(ctx, id, siteA.ID) {
				t.Errorf("the editor cannot reach the website that was ticked")
			}
			if lookup(ctx, id, siteB.ID) {
				t.Errorf("with one website ticked the editor reaches an unticked website — " +
					"a tick has to limit")
			}
		})
	}
}

// A save the form reports as refused must not have changed anything.
//
// The edit used to store the rights first, in a transaction of their own, and
// the record second. An address somebody else already has failed the second
// step, the form said so — and the rights of the first step stood: an editor
// limited to one website and without the publishing right came out of a
// "failed" save with both limits gone.
func TestARefusedUserEditChangesNoRights(t *testing.T) {
	for _, tc := range []struct {
		name string
		form func(siteB int64) url.Values
	}{
		{"promoted to administrator", func(int64) url.Values {
			return url.Values{"name": {"Neu"}, "email": {"vergeben@example.com"}, "role": {"admin"}}
		}},
		{"another website and the publishing right ticked", func(siteB int64) url.Values {
			return url.Values{
				"name": {"Neu"}, "email": {"vergeben@example.com"}, "role": {"editor"},
				"websites": {strconv.FormatInt(siteB, 10)}, "darf_veroeffentlichen": {"1"},
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, sm, database, siteA := newTestAdmin(t)
			ctx := context.Background()
			siteB, err := domain.NewStore(database).CreateWebsite(ctx, "Seite B", "")
			if err != nil {
				t.Fatalf("create Seite B: %v", err)
			}
			seedAccount(t, database, "vergeben@example.com", user.RoleEditor)
			id := seedAccount(t, database, "begrenzt@example.com", user.RoleEditor)
			if err := h.users.SetRights(ctx, id, user.Rights{Websites: []int64{siteA.ID}}); err != nil {
				t.Fatalf("limit the editor to %q: %v", siteA.Name, err)
			}

			path := "/admin/users/" + strconv.FormatInt(id, 10) + "/edit"
			rec, bad, good := albumFlash(t, h, sm, h.HandleUserEdit,
				postForm(path, tc.form(siteB.ID), map[string]string{"id": strconv.FormatInt(id, 10)}))
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != path {
				t.Fatalf("status %d to %q, want 303 back to %q", rec.Code, rec.Header().Get("Location"), path)
			}
			if bad == "" || good != "" {
				t.Fatalf("the taken address was not refused: error %q, success %q", bad, good)
			}

			stored, err := h.users.GetByID(ctx, id)
			if err != nil || stored == nil {
				t.Fatalf("GetByID: %v", err)
			}
			if stored.Role != user.RoleEditor {
				t.Errorf("a refused save changed the role to %q", stored.Role)
			}
			if stored.Email != "begrenzt@example.com" {
				t.Errorf("a refused save changed the address to %q", stored.Email)
			}

			rights, err := h.users.Assignment(ctx, id)
			if err != nil {
				t.Fatalf("Assignment: %v", err)
			}
			if rights.MayPublish {
				t.Error("a refused save granted the publishing right")
			}
			if !rights.Limited() || len(rights.Websites) != 1 || rights.Websites[0] != siteA.ID {
				t.Errorf("a refused save changed the website assignment: limited %v, websites %v, want only %d",
					rights.Limited(), rights.Websites, siteA.ID)
			}
			if NewWebsiteAccessLookup(database)(ctx, id, siteB.ID) {
				t.Error("after a refused save the editor reaches Seite B, which was never theirs")
			}
		})
	}
}
