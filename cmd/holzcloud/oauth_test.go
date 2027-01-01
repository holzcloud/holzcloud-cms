// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/alexedwards/scs/v2"

	"github.com/holzcloud/holzcloud-cms/internal/ai"
	"github.com/holzcloud/holzcloud-cms/internal/auth"
)

// The sign-in a hosted assistant makes, through the real route table: the
// authorisation address, the consent page with its guards and headers, the
// button, and the exchange at the token endpoint.

const oauthRedirect = "https://claude.ai/api/mcp/auth_callback"

func oauthRequest(handler http.Handler, method, target string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	var req *http.Request
	if form != nil {
		req = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	req.Host = "admin.test"
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func registerClient(t *testing.T, handler http.Handler) string {
	t.Helper()
	req := httptest.NewRequest("POST", "/oauth/register",
		strings.NewReader(`{"client_name":"Claude","redirect_uris":["`+oauthRedirect+`"],"token_endpoint_auth_method":"none"}`))
	req.Host = "admin.test"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register: %d %s", rec.Code, rec.Body)
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out["client_id"].(string)
}

func elevate(t *testing.T, sm *scs.SessionManager, cookie *http.Cookie) {
	t.Helper()
	ctx, err := sm.Load(context.Background(), cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	sm.Put(ctx, auth.SessionKeyElevated, time.Now().Unix())
	if _, _, err := sm.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestOAuthConsentThroughTheRouter(t *testing.T) {
	handler, sm, database := testRouterWith(t, routerTweaks{oauth: true})
	cookie := seedUser(t, handler, sm, database, "admin@example.org", "admin")
	// An administrator without a second factor is sent to set one up first;
	// that guard is not what this test is about.
	if _, err := database.Write.Exec(`UPDATE users SET totp_confirmed_at = '2026-01-01T00:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	clientID := registerClient(t, handler)

	verifier := strings.Repeat("k", 60)
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {oauthRedirect},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"state": {"s1"},
	}

	// The metadata names this host.
	rec := oauthRequest(handler, "GET", "/.well-known/oauth-authorization-server", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"authorization_endpoint":"http://admin.test/oauth/authorize"`) {
		t.Fatalf("metadata: %d %s", rec.Code, rec.Body)
	}

	// The authorisation address hands over to the consent page, and keeps the
	// window that opened it connected.
	rec = oauthRequest(handler, "GET", "/oauth/authorize?"+q.Encode(), nil, nil)
	consent := rec.Header().Get("Location")
	if rec.Code != http.StatusFound || !strings.HasPrefix(consent, "/admin/ai/verbinden?") {
		t.Fatalf("authorize: %d %q", rec.Code, consent)
	}
	if got := rec.Header().Get("Cross-Origin-Opener-Policy"); got != "unsafe-none" {
		t.Errorf("authorize COOP = %q", got)
	}

	// An editor is not asked.
	editor := seedUser(t, handler, sm, database, "editor@example.org", "editor")
	if rec := oauthRequest(handler, "GET", consent, nil, editor); rec.Code != http.StatusForbidden {
		t.Errorf("editor on the consent page: %d", rec.Code)
	}

	// The password first, and back to this very address afterwards.
	rec = oauthRequest(handler, "GET", consent, nil, cookie)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), auth.ConfirmPath+"?weiter=") {
		t.Fatalf("unconfirmed: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	back, _ := url.Parse(rec.Header().Get("Location"))
	if auth.SafeReturn(back.Query().Get("weiter")) != consent {
		t.Fatalf("the password prompt returns to %q, not the consent page", back.Query().Get("weiter"))
	}

	elevate(t, sm, cookie)
	rec = oauthRequest(handler, "GET", consent, nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("consent page: %d %s", rec.Code, rec.Body)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "form-action 'self' https://claude.ai;") {
		t.Errorf("the consent form cannot hand over to the client: %q", csp)
	}
	if got := rec.Header().Get("Cross-Origin-Opener-Policy"); got != "unsafe-none" {
		t.Errorf("consent COOP = %q", got)
	}
	if !strings.Contains(rec.Body.String(), "claude.ai") {
		t.Error("the page does not name where the browser returns to")
	}
	// Everywhere else the policy is as strict as it was.
	if rec := oauthRequest(handler, "GET", "/admin/ai", nil, cookie); rec.Header().Get("Cross-Origin-Opener-Policy") != "same-origin" ||
		strings.Contains(rec.Header().Get("Content-Security-Policy"), "claude.ai") {
		t.Errorf("the key screen lost its headers: %v", rec.Header())
	}

	form := q
	form.Set("website", "0")
	form.Set("rechte", "schreiben")
	rec = oauthRequest(handler, "POST", "/admin/ai/verbinden", form, cookie)
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(loc, oauthRedirect+"?") {
		t.Fatalf("connect: %d %q", rec.Code, loc)
	}
	u, _ := url.Parse(loc)
	if u.Query().Get("state") != "s1" || u.Query().Get("code") == "" {
		t.Fatalf("callback %q", loc)
	}

	rec = oauthRequest(handler, "POST", "/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {u.Query().Get("code")},
		"client_id": {clientID}, "redirect_uri": {oauthRedirect}, "code_verifier": {verifier},
	}, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"access_token":"hc_`) {
		t.Fatalf("token: %d %s", rec.Code, rec.Body)
	}
}

// A consent page reached while signed out comes back after signing in, with
// every parameter the assistant put into it.
func TestSignInReturnsToTheConsentPage(t *testing.T) {
	handler, sm, database := testRouterWith(t, routerTweaks{oauth: true})
	seedUser(t, handler, sm, database, "admin@example.org", "admin")
	target := "/admin/ai/verbinden?client_id=hcc_x&state=abc"

	rec := oauthRequest(handler, "GET", target, nil, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
		t.Fatalf("signed out: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	var session *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sm.Cookie.Name {
			session = c
		}
	}
	if session == nil {
		t.Fatal("the address was not remembered in a session")
	}
	if rec := oauthRequest(handler, "GET", "/admin/login", nil, session); rec.Header().Get("Cross-Origin-Opener-Policy") != "unsafe-none" {
		t.Errorf("the sign-in inside an OAuth window cuts it off from its opener")
	}

	rec = oauthRequest(handler, "POST", "/admin/login",
		url.Values{"email": {"admin@example.org"}, "password": {"ein sicheres passwort"}}, session)
	if got := rec.Header().Get("Location"); got != target {
		t.Fatalf("after signing in: %d %q, want %q", rec.Code, got, target)
	}
}

// The customers in orders are granted on the consent page by the operator and by
// nobody else, and the permission stays with the connection through a renewal.
func TestConsentGrantsCustomerDataOnlyWhenTicked(t *testing.T) {
	handler, sm, database := testRouterWith(t, routerTweaks{oauth: true})
	cookie := seedUser(t, handler, sm, database, "admin@example.org", "admin")
	if _, err := database.Write.Exec(`UPDATE users SET totp_confirmed_at = '2026-01-01T00:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	elevate(t, sm, cookie)
	tokens := ai.NewStore(database)
	verifier := strings.Repeat("k", 60)
	sum := sha256.Sum256([]byte(verifier))

	// connect walks one assistant through consent and hands back its refresh
	// secret and client id. extra is what the operator's form adds.
	connect := func(extra url.Values) (string, string) {
		t.Helper()
		clientID := registerClient(t, handler)
		q := url.Values{
			"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {oauthRedirect},
			"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		}
		// The assistant writes the field into its own link: the page ignores it.
		rec := oauthRequest(handler, "GET", "/admin/ai/verbinden?"+q.Encode()+"&kundendaten=1", nil, cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("consent page: %d", rec.Code)
		}
		inputs := regexp.MustCompile(`<input[^>]*name="kundendaten"[^>]*>`).FindAllString(rec.Body.String(), -1)
		if len(inputs) != 1 || !strings.Contains(inputs[0], `type="checkbox"`) || strings.Contains(inputs[0], "checked") {
			t.Fatalf("the consent page has %q, want one unticked checkbox", inputs)
		}

		form := q
		form.Set("website", "0")
		form.Set("rechte", "lesen")
		for k, v := range extra {
			form[k] = v
		}
		rec = oauthRequest(handler, "POST", "/admin/ai/verbinden", form, cookie)
		u, _ := url.Parse(rec.Header().Get("Location"))
		code := u.Query().Get("code")
		if rec.Code != http.StatusSeeOther || code == "" {
			t.Fatalf("connect: %d %q", rec.Code, rec.Header().Get("Location"))
		}
		rec = oauthRequest(handler, "POST", "/oauth/token", url.Values{
			"grant_type": {"authorization_code"}, "code": {code},
			"client_id": {clientID}, "redirect_uri": {oauthRedirect}, "code_verifier": {verifier},
		}, nil)
		var tok map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &tok)
		if rec.Code != http.StatusOK {
			t.Fatalf("token: %d %s", rec.Code, rec.Body)
		}
		return tok["refresh_token"].(string), clientID
	}
	newest := func() ai.Token {
		t.Helper()
		keys, err := tokens.List(context.Background())
		if err != nil || len(keys) == 0 {
			t.Fatalf("keys: %v, %v", keys, err)
		}
		return keys[0]
	}

	connect(nil)
	if newest().CustomerData {
		t.Error("a consent without the checkbox grants the customers")
	}
	refresh, clientID := connect(url.Values{"kundendaten": {"1"}})
	if !newest().CustomerData {
		t.Fatal("a ticked checkbox grants nothing")
	}
	rec := oauthRequest(handler, "POST", "/oauth/token", url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh: %d %s", rec.Code, rec.Body)
	}
	if !newest().CustomerData {
		t.Error("the permission is lost on renewal")
	}
}

// The key form grants the customers in orders with its checkbox, and the list
// says which key has them.
func TestKeyFormGrantsCustomerData(t *testing.T) {
	handler, sm, database := testRouterWith(t, routerTweaks{oauth: true})
	cookie := seedUser(t, handler, sm, database, "admin@example.org", "admin")
	if _, err := database.Write.Exec(`UPDATE users SET totp_confirmed_at = '2026-01-01T00:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	elevate(t, sm, cookie)

	for name, extra := range map[string]string{"ohne": "", "mit": "1"} {
		form := url.Values{"name": {name}, "website": {"0"}, "rechte": {"lesen"}, "tage": {"0"}}
		if extra != "" {
			form.Set("kundendaten", extra)
		}
		if rec := oauthRequest(handler, "POST", "/admin/ai/keys", form, cookie); rec.Code != http.StatusSeeOther {
			t.Fatalf("create %s: %d %s", name, rec.Code, rec.Body)
		}
	}
	keys, err := ai.NewStore(database).List(context.Background())
	if err != nil || len(keys) != 2 {
		t.Fatalf("keys: %v, %v", keys, err)
	}
	for _, k := range keys {
		if k.CustomerData != (k.Name == "mit") {
			t.Errorf("key %q: customer data %v", k.Name, k.CustomerData)
		}
	}

	rec := oauthRequest(handler, "GET", "/admin/ai", nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("key screen: %d", rec.Code)
	}
	rows := 0
	for _, row := range strings.Split(rec.Body.String(), "<tr>") {
		if !strings.Contains(row, "/revoke") {
			continue
		}
		rows++
		has := strings.Contains(row, "with customer data")
		if want := strings.Contains(row, "<td>mit"); has != want {
			t.Errorf("badge %v on the row %s", has, row)
		}
	}
	if rows != 2 {
		t.Errorf("%d key rows", rows)
	}
}
