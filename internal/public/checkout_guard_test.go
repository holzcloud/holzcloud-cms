// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/dsr"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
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

// paddedCheckout is a valid order form padded with a field nobody reads to
// exactly that many bytes.
func paddedCheckout(t *testing.T, size int) string {
	t.Helper()
	body := checkoutForm("").Encode() + "&fuellung="
	if size < len(body) {
		t.Fatalf("the form alone is %d bytes, over %d", len(body), size)
	}
	return body + strings.Repeat("a", size-len(body))
}

// unread fails the test when the handler reads the body it was told the size
// of.
type unread struct{ t *testing.T }

func (u unread) Read([]byte) (int, error) {
	u.t.Error("the body was read although its declared length is over the bound")
	return 0, io.EOF
}

func TestACheckoutBodyOverSixtyFourKiBIs413AndStoresNothing(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, productID := basketWith(t, database, ws, 5)

	const sentence = "The form could not be read."
	german := i18n.T("de", sentence)
	if german == sentence {
		t.Fatal("the catalogue does not translate the sentence")
	}
	const limit = 65536

	refused := []struct {
		name   string
		body   func(t *testing.T) io.Reader
		length int64 // the declared Content-Length, -1 for none
		status int
	}{
		{"one byte over", func(t *testing.T) io.Reader { return strings.NewReader(paddedCheckout(t, limit+1)) },
			limit + 1, http.StatusRequestEntityTooLarge},
		{"one byte over, length not declared", func(t *testing.T) io.Reader { return strings.NewReader(paddedCheckout(t, limit+1)) },
			-1, http.StatusRequestEntityTooLarge},
		{"a declared length over, refused unread", func(t *testing.T) io.Reader { return unread{t} },
			limit + 1, http.StatusRequestEntityTooLarge},
		{"an invalid percent escape", func(t *testing.T) io.Reader { return strings.NewReader("name=%zz") },
			8, http.StatusBadRequest},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			req := checkoutRequest(http.MethodPost, ws, token, c.body(t), readStamp(h, ws))
			req.ContentLength = c.length
			rec := httptest.NewRecorder()
			if err := h.HandleCheckout(rec, req); err != nil {
				t.Fatalf("checkout: %v", err)
			}
			if rec.Code != c.status {
				t.Errorf("status = %d; want %d", rec.Code, c.status)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != german {
				t.Errorf("body = %.200q; want %q", got, german)
			}
			if orders, stock, mails := ordersStockAndMails(t, database, ws, productID); orders != 0 || stock != 5 || mails != 0 {
				t.Errorf("orders %d, stock %d, confirmations %d; want 0, 5 and 0", orders, stock, mails)
			}
		})
	}

	// The control: exactly the bound places the order.
	req := checkoutRequest(http.MethodPost, ws, token, strings.NewReader(paddedCheckout(t, limit)), readStamp(h, ws))
	rec := httptest.NewRecorder()
	if err := h.HandleCheckout(rec, req); err != nil {
		t.Fatalf("checkout: %v", err)
	}
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), thanksPath+"/") {
		t.Errorf("a body of %d bytes = %d %q; want 303 to %s/…", limit, rec.Code, rec.Header().Get("Location"), thanksPath)
	}
}

// postOverlong sends the form with one field replaced and checks that it comes
// back with the sentence and nothing stored.
func postOverlong(t *testing.T, h *Handler, database *db.DB, ws *domain.Website, token string, productID int64, field, value string) {
	t.Helper()
	form := checkoutForm("")
	form.Set(field, value)
	rec, err := sendCheckout(h, ws, token, form, readStamp(h, ws))
	if err != nil {
		t.Fatalf("checkout: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("%s: status = %d %q; want 200", field, rec.Code, rec.Header().Get("Location"))
	}
	if want := `<p class="notice">` + tooLongInGerman + `</p>`; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("%s: the form does not say %q:\n%.600s", field, want, rec.Body)
	}
	if orders, stock, mails := ordersStockAndMails(t, database, ws, productID); orders != 0 || stock != 5 || mails != 0 {
		t.Errorf("%s: orders %d, stock %d, confirmations %d; want 0, 5 and 0", field, orders, stock, mails)
	}
}

// A cap counts characters and not bytes: "ä" is two bytes and one character. //nolint:german — the character the test counts
func TestAnOverlongFieldIsRefusedInRunes(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, productID := basketWith(t, database, ws, 5)

	postOverlong(t, h, database, ws, token, productID, "name", strings.Repeat("ä", 201))

	form := checkoutForm("")
	form.Set("name", strings.Repeat("ä", 200))
	rec, err := sendCheckout(h, ws, token, form, readStamp(h, ws))
	if err != nil {
		t.Fatalf("checkout: %v", err)
	}
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), thanksPath+"/") {
		t.Errorf("a name of 200 characters = %d %q; want 303 to %s/…", rec.Code, rec.Header().Get("Location"), thanksPath)
	}
}

func TestEveryCheckoutFieldHasACap(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, productID := basketWith(t, database, ws, 5)

	caps := map[string]int{
		"email": 254, "name": 200, "firma": 200, "uid": 50, "telefon": 50, "strasse": 200,
		"plz": 20, "ort": 100, "land": 60, "bemerkung": 2000,
	}
	if len(checkoutCaps) != len(caps) {
		t.Errorf("%d fields have a cap, want %d", len(checkoutCaps), len(caps))
	}
	// Every field of the form is capped here, but for the payment method, which
	// is one of a list.
	fields := checkoutValues{}.byField()
	if len(fields) != len(caps)+1 {
		t.Errorf("the form has %d fields, want %d", len(fields), len(caps)+1)
	}
	for field := range fields {
		if _, capped := caps[field]; !capped && field != "zahlungsart" {
			t.Errorf("the field %q has no cap", field)
		}
	}

	for field, max := range caps {
		postOverlong(t, h, database, ws, token, productID, field, strings.Repeat("ä", max+1))

		form := checkoutForm("")
		form.Set(field, strings.Repeat("ä", max))
		req := checkoutRequest(http.MethodPost, ws, token, strings.NewReader(form.Encode()))
		if got := overlongField(readCheckout(req)); got != "" {
			t.Errorf("%s at its cap of %d characters: refused for %q", field, max, got)
		}
	}
}

// A field of one line takes one line: a line break or another control
// character in it would put a sender's own layout into the shop's mail and into
// its subject. The note is the one field of several lines.
func TestALineBreakInASingleLineFieldIsRefused(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, productID := basketWith(t, database, ws, 5)

	single := []string{"name", "firma", "uid", "telefon", "strasse", "plz", "ort", "land"}
	broken := []string{"\n", "\r\n", "\t", "\x00", "\u0085", "\u2028", "\u2029"}
	for _, field := range single {
		for _, b := range broken {
			form := checkoutForm("")
			form.Set(field, "80"+b+"02")
			rec, err := sendCheckout(h, ws, token, form, readStamp(h, ws))
			if err != nil {
				t.Fatalf("checkout: %v", err)
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("%s with %q: status = %d %q; want 200", field, b, rec.Code, rec.Header().Get("Location"))
			}
			if want := `<p class="notice">` + stampRefusalInGerman + `</p>`; !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s with %q: the form does not say %q:\n%.600s", field, b, want, rec.Body)
			}
		}
	}
	if orders, stock, mails := ordersStockAndMails(t, database, ws, productID); orders != 0 || stock != 5 || mails != 0 {
		t.Errorf("orders %d, stock %d, confirmations %d; want 0, 5 and 0", orders, stock, mails)
	}

	// The control: a note of several lines places the order.
	form := checkoutForm("")
	form.Set("bemerkung", "Bitte vormittags.\r\nZweiter Stock.")
	rec, err := sendCheckout(h, ws, token, form, readStamp(h, ws))
	if err != nil {
		t.Fatalf("checkout: %v", err)
	}
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), thanksPath+"/") {
		t.Errorf("a note of two lines = %d %q; want 303 to %s/…", rec.Code, rec.Header().Get("Location"), thanksPath)
	}
}

// A character nobody sees makes a second spelling of one mailbox, which a mail
// server may deliver to the first.
func TestAnAddressWithAnInvisibleCharacterIsRefused(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, productID := basketWith(t, database, ws, 5)

	for _, r := range []string{
		"\u00AD", // soft hyphen
		"\u200B", // zero-width space
		"\u200D", // zero-width joiner
		"\uFEFF", // byte order mark
		"\u00A0", // no-break space
		"\u3000", // ideographic space
		"\u2028", // line separator
		"\u0085", // next line
		"\x00",
		"\uFE0F", // variation selector
		"\u034F", // combining grapheme joiner
	} {
		form := checkoutForm("")
		form.Set("email", "victim@exam"+r+"ple.com")
		rec, err := sendCheckout(h, ws, token, form, readStamp(h, ws))
		if err != nil {
			t.Fatalf("checkout: %v", err)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("%+q in the address: status = %d %q; want 200", r, rec.Code, rec.Header().Get("Location"))
		}
		if !strings.Contains(rec.Body.String(), `data-field="email"`) {
			t.Errorf("%+q: the form says nothing about the address:\n%.600s", r, rec.Body)
		}
	}
	if orders, stock, mails := ordersStockAndMails(t, database, ws, productID); orders != 0 || stock != 5 || mails != 0 {
		t.Errorf("orders %d, stock %d, confirmations %d; want 0, 5 and 0", orders, stock, mails)
	}
}

// dsr.ValidEmail checks the shape of an address and not its length, and the
// privacy search takes no longer one than dsr.MaxEmail: a longer one would be
// an order that cannot be found or erased.
func TestAnOverlongAddressIsRefused(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, productID := basketWith(t, database, ws, 5)

	address := func(length int) string {
		const domain = "@example.ch"
		return strings.Repeat("a", length-len(domain)) + domain
	}
	tooLong := address(dsr.MaxEmail + 1)
	if !dsr.ValidEmail(tooLong) {
		t.Fatal("the address is not otherwise valid, so this would prove nothing")
	}
	postOverlong(t, h, database, ws, token, productID, "email", tooLong)

	rec, err := sendCheckout(h, ws, token, checkoutForm(address(dsr.MaxEmail)), readStamp(h, ws))
	if err != nil {
		t.Fatalf("checkout: %v", err)
	}
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), thanksPath+"/") {
		t.Errorf("an address of %d characters = %d %q; want 303 to %s/…",
			dsr.MaxEmail, rec.Code, rec.Header().Get("Location"), thanksPath)
	}
}
