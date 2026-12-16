// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
)

// openCheckout is the GET of the checkout with that basket token, or without a
// basket cookie when it is empty.
func openCheckout(t *testing.T, h *Handler, ws *domain.Website, token string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := h.HandleCheckout(rec, checkoutRequest(http.MethodGet, ws, token, nil)); err != nil {
		t.Fatalf("open checkout: %v", err)
	}
	return rec
}

// The stamp is the fourth public cookie. It is set only for a visitor who has
// something in a basket.
func TestTheCheckoutSetsItsStampOnlyWithABasket(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, _ := basketWith(t, database, ws, 5)

	rec := openCheckout(t, h, ws, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET with a basket = %d; want 200", rec.Code)
	}
	set := rec.Result().Cookies()
	if len(set) != 1 || set[0].Name != shop.CheckoutStampCookieName {
		t.Fatalf("Set-Cookie = %q; want exactly %s", rec.Header().Values("Set-Cookie"), shop.CheckoutStampCookieName)
	}
	c := set[0]
	if c.Path != "/kasse" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 7200 {
		t.Errorf("cookie = path %q, HttpOnly %v, SameSite %v, Max-Age %d; want /kasse, true, Lax, 7200",
			c.Path, c.HttpOnly, c.SameSite, c.MaxAge)
	}
	if got := h.stampCheck(checkoutStampLabel(ws.ID), c.Value, time.Now().Add(10*time.Second)); got != stampFresh {
		t.Errorf("the stamp's verdict ten seconds later = %d; want fresh", got)
	}

	for name, basket := range map[string]string{"no basket cookie": "", "a cookie naming no basket": "nothing-by-that-name"} {
		rec := openCheckout(t, h, ws, basket)
		if rec.Code != http.StatusSeeOther {
			t.Errorf("%s: status %d; want 303", name, rec.Code)
		}
		if got := rec.Header().Values("Set-Cookie"); len(got) != 0 {
			t.Errorf("%s: set cookies %q", name, got)
		}
	}
}

// A sender that did not load the checkout page, waited too long or did not
// wait at all gets the form back, and nothing happens.
func TestACheckoutWithoutItsStampIsRefusedAndSendsNothing(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, productID := basketWith(t, database, ws, 5)
	now := time.Now()

	cases := []struct {
		name     string
		cookies  []*http.Cookie
		noSigner bool
	}{
		{name: "no stamp cookie"},
		{name: "an empty one", cookies: []*http.Cookie{stampCookie("")}},
		{name: "a forged value", cookies: []*http.Cookie{stampCookie("1.2.forged")}},
		{name: "the opt-out form's stamp",
			cookies: []*http.Cookie{stampCookie(OptOutStamp(h.optoutSigner, ws.ID, now.Add(-10*time.Second)))}},
		{name: "issued three hours ago",
			cookies: []*http.Cookie{stampCookie(CheckoutStamp(h.optoutSigner, ws.ID, now.Add(-3*time.Hour)))}},
		{name: "issued this second",
			cookies: []*http.Cookie{stampCookie(CheckoutStamp(h.optoutSigner, ws.ID, now.Add(time.Second)))}},
		{name: "a handler without a form signer",
			cookies: []*http.Cookie{readStamp(h, ws)}, noSigner: true},
	}
	signer := h.optoutSigner
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h.SetOptOutSigner(signer)
			if c.noSigner {
				h.SetOptOutSigner(nil)
			}
			defer h.SetOptOutSigner(signer)

			rec, err := sendCheckout(h, ws, token, checkoutForm(""), c.cookies...)
			if err != nil {
				t.Fatalf("checkout: %v", err)
			}
			if rec.Code != http.StatusForbidden {
				t.Errorf("status = %d %q; want 403", rec.Code, rec.Header().Get("Location"))
			}
			body := rec.Body.String()
			if want := `<p class="notice">` + stampRefusalInGerman + `</p>`; !strings.Contains(body, want) {
				t.Errorf("the form does not say %q:\n%s", want, body)
			}
			if !strings.Contains(body, `value="Anna Meier"`) {
				t.Errorf("the entered name is gone:\n%s", body)
			}
			set := rec.Result().Cookies()
			switch {
			case c.noSigner:
				if len(set) != 0 {
					t.Errorf("set cookies without a signer: %q", rec.Header().Values("Set-Cookie"))
				}
			case len(set) != 1 || set[0].Name != shop.CheckoutStampCookieName:
				t.Errorf("Set-Cookie = %q; want a fresh %s", rec.Header().Values("Set-Cookie"), shop.CheckoutStampCookieName)
			case h.stampCheck(checkoutStampLabel(ws.ID), set[0].Value, time.Now().Add(10*time.Second)) != stampFresh:
				t.Error("the new stamp is not one the next submit is accepted with")
			}
			if orders, stock, mails := ordersStockAndMails(t, database, ws, productID); orders != 0 || stock != 5 || mails != 0 {
				t.Errorf("orders %d, stock %d, confirmations %d; want 0, 5 and 0", orders, stock, mails)
			}
			var queued int
			if err := database.Read.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM outbox`).Scan(&queued); err != nil {
				t.Fatal(err)
			}
			if queued != 0 {
				t.Errorf("%d mails in the outbox, want none", queued)
			}
		})
	}

	// The control: a stamp issued ten seconds ago places the order.
	rec, err := checkoutPost(h, ws, token, "")
	if err != nil {
		t.Fatalf("checkout: %v", err)
	}
	if to := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(to, thanksPath+"/") {
		t.Errorf("checkout with a stamp = %d %q; want 303 to %s/…", rec.Code, to, thanksPath)
	}
}

func TestAStampFromAnotherWebsiteIsRefused(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, productID := basketWith(t, database, ws, 5)
	other := seedWebsite(t, database, "Anderswo")

	rec, err := sendCheckout(h, ws, token, checkoutForm(""), readStamp(h, other))
	if err != nil {
		t.Fatalf("checkout: %v", err)
	}
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d; want 403", rec.Code)
	}
	if orders, stock, mails := ordersStockAndMails(t, database, ws, productID); orders != 0 || stock != 5 || mails != 0 {
		t.Errorf("orders %d, stock %d, confirmations %d; want 0, 5 and 0", orders, stock, mails)
	}
}

// The cookie must not outlive the check of the stamp in it, nor the reverse.
// Name and lifetime are published in the privacy text and pinned here.
func TestTheStampLivesAsLongAsItsCheck(t *testing.T) {
	if shop.CheckoutStampLifetime != optoutMaxAge {
		t.Errorf("cookie lifetime %v, stamp lifetime %v", shop.CheckoutStampLifetime, optoutMaxAge)
	}
	if shop.CheckoutStampCookieName != "hc_kasse" || shop.CheckoutStampLifetime != 2*time.Hour {
		t.Errorf("cookie %q for %v; want hc_kasse for 2h", shop.CheckoutStampCookieName, shop.CheckoutStampLifetime)
	}
}

// The form posts back to the address of the page's own language, so that a
// refusal is in the language the customer was reading; the stamp goes with it.
func TestACheckoutInAnotherLanguagePostsBackToItsOwnAddress(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, _ := basketWith(t, database, ws, 5)

	for tag, address := range map[string]string{"": "/kasse", "fr": "/fr/kasse"} {
		req := checkoutRequest(http.MethodGet, ws, token, nil)
		req = req.WithContext(withPageLocale(req.Context(), ws, tag))
		rec := httptest.NewRecorder()
		if err := h.HandleCheckout(rec, req); err != nil {
			t.Fatalf("open checkout %q: %v", tag, err)
		}
		if want := `action="` + address + `"`; !strings.Contains(rec.Body.String(), want) {
			t.Errorf("language %q: the form lacks %s:\n%s", tag, want, rec.Body)
		}
		set := rec.Result().Cookies()
		if len(set) != 1 || set[0].Path != address {
			t.Errorf("language %q: Set-Cookie = %q; want Path %s", tag, rec.Header().Values("Set-Cookie"), address)
		}
	}
}
