// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/shop"
	tmpl "github.com/holzcloud/holzcloud-cms/internal/template"
)

// The checkout refuses an order that does not come from its own page. This is
// the other half: a person who does come from it still gets through, in every
// theme the program ships, through the router and with the stamp the page
// itself set.
func TestANormalCustomerCompletesCheckoutInEveryShippedTheme(t *testing.T) {
	handler, _, database := testRouterWith(t, routerTweaks{shop: true, secure: true, seed: seedThemeSites})

	const themes = 8
	if len(tmpl.BuiltinTemplates) != themes {
		t.Fatalf("%d shipped themes, this test expects %d", len(tmpl.BuiltinTemplates), themes)
	}

	send := func(method, host, path string, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		var body io.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		}
		req := httptest.NewRequest(method, path, body)
		req.Host = host
		if form != nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	cookie := func(rec *httptest.ResponseRecorder, name string) *http.Cookie {
		for _, c := range rec.Result().Cookies() {
			if c.Name == name {
				return c
			}
		}
		return nil
	}

	// Every customer first fills a basket and opens the checkout; then all of
	// them take the time the stamp asks for at once.
	type customer struct {
		theme         string
		basket, stamp *http.Cookie
	}
	var customers []customer
	for _, bt := range tmpl.BuiltinTemplates {
		host := bt.Slug + ".test"

		added := send(http.MethodPost, host, "/warenkorb/hinzufuegen",
			url.Values{"artikel": {cookieTestProductSlug}, "menge": {"1"}})
		basket := cookie(added, shop.CartCookieName)
		if added.Code != http.StatusSeeOther || basket == nil {
			t.Errorf("%s: adding to the basket: status %d, cookies %q", bt.Slug, added.Code, setCookies(added))
			continue
		}

		opened := send(http.MethodGet, host, "/kasse", nil, basket)
		if opened.Code != http.StatusOK {
			t.Errorf("%s: opening the checkout: status %d, want 200", bt.Slug, opened.Code)
			continue
		}
		page := opened.Body.String()
		for _, want := range []string{
			`action="/kasse"`, `name="email"`, `name="name"`, `name="strasse"`, `name="plz"`,
			`name="ort"`, `name="land"`, `name="zahlungsart"`, `name="bestaetigt"`,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("%s: the checkout form lacks %s", bt.Slug, want)
			}
		}
		stamp := cookie(opened, shop.CheckoutStampCookieName)
		if stamp == nil {
			t.Errorf("%s: opening the checkout set no %s: %q", bt.Slug, shop.CheckoutStampCookieName, setCookies(opened))
			continue
		}
		customers = append(customers, customer{theme: bt.Slug, basket: basket, stamp: stamp})
	}

	// The stamp is accepted from two seconds after it was drawn.
	time.Sleep(2100 * time.Millisecond)

	for _, c := range customers {
		host := c.theme + ".test"
		ordered := send(http.MethodPost, host, "/kasse", url.Values{
			"email": {"kundin@" + c.theme + ".example.ch"}, "name": {"Anna Meier"},
			"strasse": {"Seestrasse 4"}, "plz": {"8002"}, "ort": {"Zürich"}, "land": {"CH"},
			"zahlungsart": {shop.PayInvoice}, "bestaetigt": {"1"},
		}, c.basket, c.stamp)
		to := ordered.Header().Get("Location")
		if ordered.Code != http.StatusSeeOther || !strings.HasPrefix(to, "/bestellung/") {
			t.Errorf("%s: ordering: %d %q, want 303 to /bestellung/…", c.theme, ordered.Code, to)
			continue
		}

		var number string
		if err := database.Read.QueryRowContext(context.Background(),
			`SELECT number FROM orders WHERE email = $1`, "kundin@"+c.theme+".example.ch").Scan(&number); err != nil {
			t.Errorf("%s: the order is not stored: %v", c.theme, err)
			continue
		}
		confirmed := send(http.MethodGet, host, to, nil)
		if confirmed.Code != http.StatusOK || !strings.Contains(confirmed.Body.String(), number) {
			t.Errorf("%s: the confirmation: status %d, want 200 with order number %s", c.theme, confirmed.Code, number)
		}
	}
	if len(customers) != themes {
		t.Errorf("%d of %d themes got as far as ordering", len(customers), themes)
	}
}
