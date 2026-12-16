// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/db/dbtest"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/media"
	"github.com/holzcloud/holzcloud-cms/internal/menu"
	"github.com/holzcloud/holzcloud-cms/internal/money"
	"github.com/holzcloud/holzcloud-cms/internal/outbox"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/sharelink"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
	"github.com/holzcloud/holzcloud-cms/internal/snippet"
	tmpl "github.com/holzcloud/holzcloud-cms/internal/template"
	"github.com/holzcloud/holzcloud-cms/internal/value"
)

// newCheckoutHandler builds a handler the way newTestHandler does, over testFS
// plus the views the basket and the checkout are drawn with, for a website with
// the shop switched on and the outbox attached.
func newCheckoutHandler(t *testing.T) (*Handler, *db.DB, *domain.Website) {
	t.Helper()

	dir := t.TempDir()
	database := dbtest.OpenAt(t, filepath.Join(dir, "test.sqlite"))

	fsys := testFS()
	fsys["checkout.html"] = &fstest.MapFile{Data: []byte(
		`{{define "content"}}<p class="notice">{{.Checkout.Notice}}</p>` +
			`{{range $field, $message := .Checkout.Errors}}<p class="error" data-field="{{$field}}">{{$message}}</p>{{end}}` +
			`<form method="POST" action="{{.Checkout.Action}}">` +
			`<input name="name" value="{{index .Checkout.Values "name"}}"></form>{{end}}`)}
	fsys["cart.html"] = &fstest.MapFile{Data: []byte(
		`{{define "content"}}<p class="lines">{{len .Cart.Lines}}</p>{{end}}`)}
	fsys["lang/de.json"] = &fstest.MapFile{Data: []byte(
		`{"Your order cannot be taken just now. Please try again later or contact the shop.":` +
			`"` + refusalInGerman + `",` +
			`"Please check your details and send the order again.":` +
			`"` + stampRefusalInGerman + `",` +
			`"An entry is too long. Please shorten it and send the order again.":` +
			`"` + tooLongInGerman + `",` +
			`"` + soldOutKey + `":` +
			`"` + soldOutInGerman + `"}`)}
	fsys["lang/it.json"] = &fstest.MapFile{Data: []byte(
		`{"` + soldOutKey + `":"` + soldOutInItalian + `"}`)}

	loader := tmpl.NewLoader(dir, fsys, nil, nil)
	h := NewHandler(page.NewStore(database), menu.NewStore(database), media.NewStore(database), snippet.NewStore(database), loader, nil, dir, fsys, false)
	h.SetValueStore(value.NewStore(database))

	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	h.SetOutbox(outbox.NewStore(database))
	h.SetOptOutSigner(sharelink.New([]byte("checkout-test")))
	return h, database, ws
}

// refusalInGerman is what the test theme says for an order that a limit on the
// confirmations refuses.
const refusalInGerman = "Ihre Bestellung kann im Moment nicht angenommen werden. " +
	"Bitte versuchen Sie es später noch einmal oder melden Sie sich beim Shop."

// stampRefusalInGerman is what the test theme says for an order that comes
// without the checkout's stamp.
const stampRefusalInGerman = "Bitte prüfen Sie Ihre Angaben und senden Sie die Bestellung noch einmal ab."

// tooLongInGerman is what the test theme says for a field over its cap.
const tooLongInGerman = "Eine Angabe ist zu lang. Bitte kürzen Sie sie und senden Sie die Bestellung noch einmal ab."

// soldOutKey is what the program says when an article in the basket has run
// out; the article's title goes where the %s is.
const soldOutKey = "%s is no longer available in the quantity needed. Please adjust your cart."

// soldOutInGerman is what the test theme says in German for a sold-out article.
const soldOutInGerman = "%s ist nicht mehr in der benötigten Menge verfügbar. Bitte passen Sie den Warenkorb an."

// soldOutInItalian is what the test theme says in Italian for a sold-out article.
const soldOutInItalian = "%s non è più disponibile nella quantità richiesta. Modifichi il carrello."

// queueConfirmations puts that many order confirmations to one address into the
// website's outbox, stamped now, as earlier orders would have.
func queueConfirmations(t *testing.T, database *db.DB, ws *domain.Website, recipient string, n int) {
	t.Helper()
	box := outbox.NewStore(database)
	for range n {
		if _, err := box.Queue(context.Background(), outbox.Mail{
			WebsiteID: ws.ID, Kind: outbox.KindOrderCustomer, Recipient: recipient,
			Subject: "Ihre Bestellung", Body: "Vielen Dank.",
		}); err != nil {
			t.Fatalf("queue mail: %v", err)
		}
	}
}

// basketWith seeds a product with that much stock and puts one of it into a
// fresh basket. It returns the basket's token and the product's id.
func basketWith(t *testing.T, database *db.DB, ws *domain.Website, stock int) (string, int64) {
	t.Helper()
	ctx := context.Background()

	products := shop.NewStore(database)
	id, err := products.Create(ctx, &shop.Product{
		WebsiteID: ws.ID, Slug: "hocker", Title: "Hocker",
		PriceGross: 4900, TaxRate: money.RateStandard, Stock: &stock, Status: "published",
	})
	if err != nil {
		t.Fatalf("create product: %v", err)
	}
	carts := shop.NewCartStore(products)
	cart, token, err := carts.Ensure(ctx, ws.ID, "")
	if err != nil {
		t.Fatalf("create basket: %v", err)
	}
	if err := carts.Add(ctx, cart.ID, id, 1); err != nil {
		t.Fatalf("add to basket: %v", err)
	}
	return token, id
}

// checkoutAddresses numbers the addresses checkoutPost makes up.
var checkoutAddresses atomic.Int64

// checkoutForm is one complete order form. An empty email gets a new address on
// every call, so that no test meets a limit per address by accident.
func checkoutForm(email string) url.Values {
	if email == "" {
		email = fmt.Sprintf("kundin%d@example.ch", checkoutAddresses.Add(1))
	}
	return url.Values{
		"email": {email}, "name": {"Anna Meier"},
		"strasse": {"Seestrasse 4"}, "plz": {"8002"}, "ort": {"Zürich"}, "land": {"CH"},
		"zahlungsart": {shop.PayInvoice}, "bestaetigt": {"1"},
	}
}

// stampCookie carries a checkout stamp as the browser sends it back.
func stampCookie(value string) *http.Cookie {
	return &http.Cookie{Name: shop.CheckoutStampCookieName, Value: value}
}

// readStamp is the cookie of a visitor who opened the checkout ten seconds ago.
func readStamp(h *Handler, ws *domain.Website) *http.Cookie {
	return stampCookie(CheckoutStamp(h.optoutSigner, ws.ID, time.Now().Add(-10*time.Second)))
}

// checkoutRequest is a request to the checkout of that website, in the main
// language, with the basket's cookie and whatever else the caller adds.
func checkoutRequest(method string, ws *domain.Website, token string, body io.Reader, cookies ...*http.Cookie) *http.Request {
	req := httptest.NewRequest(method, checkoutPath, body)
	req.Host = "demo.test"
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: shop.CartCookieName, Value: token})
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	ctx := withPageLocale(req.Context(), ws, "")
	return req.WithContext(domain.WebsiteToContext(ctx, ws))
}

// sendCheckout posts form with the basket's cookie and the given further
// cookies.
func sendCheckout(h *Handler, ws *domain.Website, token string, form url.Values, cookies ...*http.Cookie) (*httptest.ResponseRecorder, error) {
	return sendCheckoutFrom(h, ws, token, form, nil, cookies...)
}

// sendCheckoutFrom is sendCheckout from the client address prepare puts into
// the request (from, via); nil leaves httptest's own.
func sendCheckoutFrom(h *Handler, ws *domain.Website, token string, form url.Values,
	prepare func(*http.Request), cookies ...*http.Cookie) (*httptest.ResponseRecorder, error) {
	req := checkoutRequest(http.MethodPost, ws, token, strings.NewReader(form.Encode()), cookies...)
	if prepare != nil {
		prepare(req)
	}
	rec := httptest.NewRecorder()
	err := h.HandleCheckout(rec, req)
	return rec, err
}

// checkoutPost sends one complete checkout form as a visitor does who opened
// the checkout ten seconds ago. It reports the error instead of failing the
// test, because tests call it from their own goroutines.
func checkoutPost(h *Handler, ws *domain.Website, token, email string) (*httptest.ResponseRecorder, error) {
	return sendCheckout(h, ws, token, checkoutForm(email), readStamp(h, ws))
}

// checkoutPostFrom is checkoutPost from a client address of the test's choice,
// which is what decides the network a checkout counts under.
func checkoutPostFrom(h *Handler, ws *domain.Website, token, email string,
	prepare func(*http.Request)) (*httptest.ResponseRecorder, error) {
	return sendCheckoutFrom(h, ws, token, checkoutForm(email), prepare, readStamp(h, ws))
}

// ordersStockAndMails reads what a checkout leaves behind.
func ordersStockAndMails(t *testing.T, database *db.DB, ws *domain.Website, productID int64) (orders, stock, mails int) {
	t.Helper()
	count := func(query string, args ...any) int {
		var n int
		if err := database.Read.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return n
	}
	return count(`SELECT COUNT(*) FROM orders WHERE website_id = $1`, ws.ID),
		count(`SELECT stock FROM products WHERE id = $1`, productID),
		count(`SELECT COUNT(*) FROM outbox WHERE website_id = $1 AND kind = $2`, ws.ID, outbox.KindOrderCustomer)
}

// The program says that an article has run out, the theme translates it, and
// the language that counts is the page's.
func TestASoldOutArticleIsNamedInThePagesLanguage(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, productID := basketWith(t, database, ws, 1)
	if _, err := database.Write.ExecContext(context.Background(),
		`UPDATE products SET stock = 0 WHERE id = $1`, productID); err != nil {
		t.Fatalf("sell out: %v", err)
	}

	// The test theme has no lang/en.json, so an English page shows the key.
	for tag, said := range map[string]string{"": soldOutInGerman, "it": soldOutInItalian, "en": soldOutKey} {
		req := checkoutRequest(http.MethodPost, ws, token,
			strings.NewReader(checkoutForm("").Encode()), readStamp(h, ws))
		req = req.WithContext(withPageLocale(req.Context(), ws, tag))
		rec := httptest.NewRecorder()
		if err := h.HandleCheckout(rec, req); err != nil {
			t.Fatalf("language %q: order: %v", tag, err)
		}
		if rec.Code != http.StatusOK {
			t.Errorf("language %q: status %d, want 200", tag, rec.Code)
		}
		body := rec.Body.String()
		if want := `<p class="notice">` + fmt.Sprintf(said, "Hocker") + `</p>`; !strings.Contains(body, want) {
			t.Errorf("language %q: the page lacks %s:\n%s", tag, want, body)
		}
		if tag != "" && strings.Contains(body, "benötigten") {
			t.Errorf("language %q: the page speaks German:\n%s", tag, body)
		}
		if !strings.Contains(body, `value="Anna Meier"`) {
			t.Errorf("language %q: the form lost the name:\n%s", tag, body)
		}
	}

	if orders, stock, mails := ordersStockAndMails(t, database, ws, productID); orders != 0 || stock != 0 || mails != 0 {
		t.Errorf("orders %d, stock %d, confirmations %d; want 0, 0, 0", orders, stock, mails)
	}
}

// A double click on "order": two submits of one basket that have both read it
// before either of them has placed its order. One order, one article out of
// stock, one confirmation; the other submit lands on the empty basket.
func TestADoubleSubmitMakesOneOrderAndOneMail(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, productID := basketWith(t, database, ws, 5)

	// The write pool has one connection. Holding it keeps both submits waiting
	// in front of their order's transaction, after they have read the basket.
	hold, err := database.Write.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Rollback()
	waiting := database.Write.Stats().WaitCount

	type answer struct {
		rec *httptest.ResponseRecorder
		err error
	}
	answers := make(chan answer, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			rec, err := checkoutPost(h, ws, token, "")
			answers <- answer{rec, err}
		}()
	}
	close(start)

	deadline := time.After(10 * time.Second)
	for database.Write.Stats().WaitCount < waiting+2 {
		select {
		case <-deadline:
			t.Fatal("the two submits did not both get as far as placing their order")
		case <-time.After(time.Millisecond):
		}
	}
	if err := hold.Rollback(); err != nil {
		t.Fatal(err)
	}

	var placed, turnedBack int
	var seen []string
	for i := range 2 {
		select {
		case a := <-answers:
			if a.err != nil {
				t.Fatalf("checkout: %v", a.err)
			}
			to := a.rec.Header().Get("Location")
			seen = append(seen, fmt.Sprintf("%d %s", a.rec.Code, to))
			switch {
			case a.rec.Code == http.StatusSeeOther && strings.HasPrefix(to, thanksPath+"/"):
				placed++
			case a.rec.Code == http.StatusSeeOther && to == cartPath:
				turnedBack++
			}
		case <-deadline:
			t.Fatalf("only %d of 2 submits returned within the deadline", i)
		}
	}
	if placed != 1 || turnedBack != 1 {
		t.Errorf("answers = %q; want one 303 to %s/… and one 303 to %s", seen, thanksPath, cartPath)
	}

	orders, stock, mails := ordersStockAndMails(t, database, ws, productID)
	if orders != 1 {
		t.Errorf("%d orders, want 1", orders)
	}
	if stock != 4 {
		t.Errorf("stock is %d, want 4", stock)
	}
	if mails != 1 {
		t.Errorf("%d confirmations queued, want 1", mails)
	}
}

// The same form sent again after it succeeded, as a reload or a second click
// after the answer does: the basket is empty, and nothing else happens.
func TestTheSecondSubmitIsSentToTheEmptyBasket(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, productID := basketWith(t, database, ws, 5)

	first, err := checkoutPost(h, ws, token, "kundin@example.ch")
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	if to := first.Header().Get("Location"); first.Code != http.StatusSeeOther || !strings.HasPrefix(to, thanksPath+"/") {
		t.Fatalf("first submit = %d %q; want 303 to %s/…", first.Code, to, thanksPath)
	}

	second, err := checkoutPost(h, ws, token, "kundin@example.ch")
	if err != nil {
		t.Fatalf("second submit: %v", err)
	}
	if to := second.Header().Get("Location"); second.Code != http.StatusSeeOther || to != cartPath {
		t.Errorf("second submit = %d %q; want 303 to %s", second.Code, to, cartPath)
	}
	if c := second.Header().Values("Set-Cookie"); len(c) != 0 {
		t.Errorf("the second submit set cookies: %q", c)
	}
	if orders, _, _ := ordersStockAndMails(t, database, ws, productID); orders != 1 {
		t.Errorf("%d orders, want 1", orders)
	}
}

// The confirmation goes wherever the visitor says, so an address gets only so
// many of them a day. The order past that is refused whole: nothing stored,
// nothing taken from stock, nothing sent, and the form comes back with what was
// entered and a sentence in the page's language.
func TestAnOrderOverTheRecipientCapIsRefusedWithNothingStored(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, productID := basketWith(t, database, ws, 5)
	queueConfirmations(t, database, ws, "kunde@example.ch", 3)

	rec, err := checkoutPost(h, ws, token, "KUNDE@example.ch")
	if err != nil {
		t.Fatalf("checkout: %v", err)
	}
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("status = %d %q; want 429", rec.Code, rec.Header().Get("Location"))
	}
	if got := rec.Header().Get("Retry-After"); got != "3600" {
		t.Errorf("Retry-After = %q; want 3600", got)
	}
	body := rec.Body.String()
	if want := `<p class="notice">` + refusalInGerman + `</p>`; !strings.Contains(body, want) {
		t.Errorf("the form does not say %q:\n%s", want, body)
	}
	if !strings.Contains(body, `value="Anna Meier"`) {
		t.Errorf("the entered name is gone:\n%s", body)
	}
	if c := rec.Header().Values("Set-Cookie"); len(c) != 0 {
		t.Errorf("the refused order set cookies: %q", c)
	}

	orders, stock, mails := ordersStockAndMails(t, database, ws, productID)
	if orders != 0 {
		t.Errorf("%d orders, want 0", orders)
	}
	if stock != 5 {
		t.Errorf("stock is %d, want 5", stock)
	}
	if mails != 3 {
		t.Errorf("%d confirmations in the outbox, want the 3 from before", mails)
	}
}

// Which limit refused an order is nobody's business at the checkout: an answer
// that differed would say whether an address has ordered before.
func TestAnOrderOverTheHourlyCeilingIsRefusedTheSameWay(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	token, productID := basketWith(t, database, ws, 5)
	queueConfirmations(t, database, ws, "kunde@example.ch", 3)

	capped, err := checkoutPost(h, ws, token, "kunde@example.ch")
	if err != nil {
		t.Fatalf("checkout over the cap: %v", err)
	}
	// Three are queued already, so a ceiling of one is long reached.
	h.outbox.SetHourlyCeiling(1)
	full, err := checkoutPost(h, ws, token, "")
	if err != nil {
		t.Fatalf("checkout over the ceiling: %v", err)
	}

	if full.Code != http.StatusTooManyRequests || full.Code != capped.Code {
		t.Errorf("status = %d over the ceiling and %d over the cap; want 429 for both", full.Code, capped.Code)
	}
	if got := full.Header().Get("Retry-After"); got != "3600" || got != capped.Header().Get("Retry-After") {
		t.Errorf("Retry-After = %q over the ceiling and %q over the cap; want 3600 for both",
			got, capped.Header().Get("Retry-After"))
	}
	if !strings.Contains(full.Body.String(), refusalInGerman) {
		t.Errorf("the form does not say %q:\n%s", refusalInGerman, full.Body)
	}
	if full.Body.String() != capped.Body.String() {
		t.Errorf("the two refusals differ:\n%s\n%s", full.Body, capped.Body)
	}

	orders, stock, mails := ordersStockAndMails(t, database, ws, productID)
	if orders != 0 || stock != 5 || mails != 3 {
		t.Errorf("orders %d, stock %d, confirmations %d; want 0, 5 and 3", orders, stock, mails)
	}
}

// The sentence in the confirmation for somebody who did not order follows the
// page the order was placed on.
func TestTheConfirmationSpeaksThePagesLanguage(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	ws.Locale = "fr"
	token, _ := basketWith(t, database, ws, 5)

	rec, err := checkoutPost(h, ws, token, "kundin@example.ch")
	if err != nil || rec.Code != http.StatusSeeOther {
		t.Fatalf("checkout = %d, %v; want 303", rec.Code, err)
	}
	var body string
	if err := database.Read.QueryRowContext(context.Background(),
		`SELECT body FROM outbox WHERE website_id = $1 AND kind = $2`,
		ws.ID, outbox.KindOrderCustomer).Scan(&body); err != nil {
		t.Fatal(err)
	}
	const sentence = "If you did not place this order, pay nothing and reply to this e-mail to let us know."
	want := i18n.T("fr", sentence)
	if want == sentence || !strings.Contains(body, want) {
		t.Errorf("the confirmation does not say it in French:\n%s", body)
	}
}
