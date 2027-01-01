// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/money"
	"github.com/holzcloud/holzcloud-cms/internal/payrexx"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
)

// fakePayrexx answers Gateway reads with whatever a test set up.
//
// Only GET is answered: the tests here are about what the shop believes after
// asking the provider, and CreateGateway is covered in the payrexx package
// against a stand-in that checks the signature.
type fakePayrexx struct {
	status   string
	amount   int64
	currency string
	ref      string
	calls    int
	fail     bool
}

func (f *fakePayrexx) client(t *testing.T) *payrexx.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls++
		if f.fail {
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, "kaputt")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"status":"success","data":[{"id":4711,"status":"`+f.status+
			`","referenceId":"`+f.ref+`","amount":`+strconv.FormatInt(f.amount, 10)+
			`,"currency":"`+f.currency+`"}]}`)
	}))
	t.Cleanup(srv.Close)
	return &payrexx.Client{Instance: "example", Secret: "geheim", BaseURL: srv.URL}
}

// shopSite turns a seeded website into one that sells, and wires the stores.
func shopSite(t *testing.T, h *Handler, database *db.DB, ws *domain.Website) {
	t.Helper()
	if _, err := database.Write.ExecContext(context.Background(),
		`UPDATE websites SET shop_base = 'shop', currency = 'CHF',
		 shipping_gross = 0, shipping_tax_bp = 810, price_display = 'private'
		 WHERE id = ?`, ws.ID); err != nil {
		t.Fatalf("shop einschalten: %v", err)
	}
	ws.ShopBase = "shop"
	ws.Currency = "CHF"
	ws.PriceDisplay = "private"
	ws.ShippingTaxBP = 810

	products := shop.NewStore(database)
	carts := shop.NewCartStore(products)
	h.SetProductStore(products)
	h.SetCartStore(carts)
	h.SetOrderStore(shop.NewOrderStore(carts))
}

// placeTestOrder writes one order paid by card, in the state it is in the
// moment the customer is sent off to the payment page.
func placeTestOrder(t *testing.T, h *Handler, database *db.DB, ws *domain.Website) *shop.Order {
	t.Helper()
	ctx := context.Background()

	products := shop.NewStore(database)
	id, err := products.Create(ctx, &shop.Product{
		WebsiteID: ws.ID, Slug: "tisch", Title: "Tisch",
		PriceGross: 4900, TaxRate: money.RateStandard, Status: "published",
	})
	if err != nil {
		t.Fatalf("Produkt anlegen: %v", err)
	}

	carts := shop.NewCartStore(products)
	cart, _, err := carts.Ensure(ctx, ws.ID, "")
	if err != nil {
		t.Fatalf("Warenkorb: %v", err)
	}
	if err := carts.Add(ctx, cart.ID, id, 1); err != nil {
		t.Fatalf("in den Warenkorb: %v", err)
	}
	full, err := carts.Get(ctx, ws.ID, cart.Token)
	if err != nil {
		t.Fatalf("Warenkorb lesen: %v", err)
	}

	orders := shop.NewOrderStore(carts)
	order, err := orders.Place(ctx, ws.ID, shopSettings(ws), shop.Private, full, shop.Customer{
		Email: "kundin@example.ch", Name: "Anna Meier",
		Street: "Seestrasse 4", PostalCode: "8002", City: "Zürich", Country: "CH",
	}, shop.PayPayrexx)
	if err != nil {
		t.Fatalf("Bestellung: %v", err)
	}
	// What startPayment writes before the redirect.
	if err := orders.SetPayment(ctx, order.ID, shop.PaymentOpen, "4711"); err != nil {
		t.Fatalf("Referenz merken: %v", err)
	}
	order.PaymentReference = "4711"
	return order
}

func reload(t *testing.T, h *Handler, ws *domain.Website, number string) *shop.Order {
	t.Helper()
	o, err := h.orders.ByNumber(context.Background(), ws.ID, number)
	if err != nil || o == nil {
		t.Fatalf("Bestellung %s nachlesen: %v", number, err)
	}
	return o
}

func TestPaymentReturnSettlesAConfirmedPayment(t *testing.T) {
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	order := placeTestOrder(t, h, database, ws)

	fake := &fakePayrexx{status: "confirmed", amount: int64(order.Totals.TotalGross),
		currency: "CHF", ref: order.Number}
	h.SetPayments(fake.client(t))

	rec := requestWithPath(t, h.HandlePaymentReturn, ws, "GET",
		paymentReturnPath+"/"+order.Token, map[string]string{"token": order.Token})

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("Status = %d, erwartet 303", rec.Code)
	}
	if got := rec.Header().Get("Location"); got != thanksPath+"/"+order.Token {
		t.Errorf("Weiterleitung = %q", got)
	}

	got := reload(t, h, ws, order.Number)
	if got.PaymentStatus != shop.PaymentPaid {
		t.Errorf("Zahlungsstatus = %q, erwartet %q", got.PaymentStatus, shop.PaymentPaid)
	}
	if got.Status != shop.OrderPaid {
		t.Errorf("Bestellstatus = %q, erwartet %q", got.Status, shop.OrderPaid)
	}
}

// The test this whole file exists for. A gateway confirmed over one franc must
// never settle an order of forty-nine — that is the first thing anyone who can
// open gateways on their own Payrexx account would try.
func TestPaymentForTheWrongAmountIsRefused(t *testing.T) {
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	order := placeTestOrder(t, h, database, ws)

	fake := &fakePayrexx{status: "confirmed", amount: 100, currency: "CHF", ref: order.Number}
	h.SetPayments(fake.client(t))

	if _, err := requestWithPathErr(h.HandlePaymentReturn, ws, "GET",
		paymentReturnPath+"/"+order.Token, map[string]string{"token": order.Token}); err != nil {
		t.Fatalf("HandlePaymentReturn: %v", err)
	}

	got := reload(t, h, ws, order.Number)
	if got.PaymentStatus == shop.PaymentPaid {
		t.Fatal("a payment of 1.00 marked an order of 49.00 as paid")
	}
	if got.Status == shop.OrderPaid {
		t.Error("die Bestellung wurde trotzdem auf bezahlt gesetzt")
	}
}

func TestPaymentInTheWrongCurrencyIsRefused(t *testing.T) {
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	order := placeTestOrder(t, h, database, ws)

	// The same number of minor units, in a currency worth more.
	fake := &fakePayrexx{status: "confirmed", amount: int64(order.Totals.TotalGross),
		currency: "EUR", ref: order.Number}
	h.SetPayments(fake.client(t))

	if _, err := requestWithPathErr(h.HandlePaymentReturn, ws, "GET",
		paymentReturnPath+"/"+order.Token, map[string]string{"token": order.Token}); err != nil {
		t.Fatalf("HandlePaymentReturn: %v", err)
	}

	if got := reload(t, h, ws, order.Number); got.PaymentStatus == shop.PaymentPaid {
		t.Error("a payment in another currency was accepted")
	}
}

func TestFailedPaymentIsRecordedAndTheOrderStays(t *testing.T) {
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	order := placeTestOrder(t, h, database, ws)

	fake := &fakePayrexx{status: "cancelled", amount: int64(order.Totals.TotalGross),
		currency: "CHF", ref: order.Number}
	h.SetPayments(fake.client(t))

	if _, err := requestWithPathErr(h.HandlePaymentReturn, ws, "GET",
		paymentReturnPath+"/"+order.Token, map[string]string{"token": order.Token}); err != nil {
		t.Fatalf("HandlePaymentReturn: %v", err)
	}

	got := reload(t, h, ws, order.Number)
	if got.PaymentStatus != shop.PaymentFailed {
		t.Errorf("Zahlungsstatus = %q, erwartet %q", got.PaymentStatus, shop.PaymentFailed)
	}
	// A customer who cancelled may still want the goods on account. Deleting
	// their order is the one thing that makes that impossible.
	if got.Status != shop.OrderNew {
		t.Errorf("order status = %q; a failed payment must not remove the order", got.Status)
	}
}

// Held money is not arrived money.
func TestAuthorizedIsNotPaid(t *testing.T) {
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	order := placeTestOrder(t, h, database, ws)

	fake := &fakePayrexx{status: "authorized", amount: int64(order.Totals.TotalGross),
		currency: "CHF", ref: order.Number}
	h.SetPayments(fake.client(t))

	if _, err := requestWithPathErr(h.HandlePaymentReturn, ws, "GET",
		paymentReturnPath+"/"+order.Token, map[string]string{"token": order.Token}); err != nil {
		t.Fatalf("HandlePaymentReturn: %v", err)
	}

	got := reload(t, h, ws, order.Number)
	if got.PaymentStatus != shop.PaymentOpen {
		t.Errorf("payment status = %q; reserved money is not received money", got.PaymentStatus)
	}
}

// A settled order must not be asked about again, and a refund recorded by hand
// must not be overwritten by an old "confirmed".
func TestSettledPaymentIsNotAskedAboutAgain(t *testing.T) {
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	order := placeTestOrder(t, h, database, ws)

	if err := h.orders.SetPayment(context.Background(), order.ID, shop.PaymentRefunded, "4711"); err != nil {
		t.Fatalf("SetPayment: %v", err)
	}

	fake := &fakePayrexx{status: "confirmed", amount: int64(order.Totals.TotalGross),
		currency: "CHF", ref: order.Number}
	h.SetPayments(fake.client(t))

	if _, err := requestWithPathErr(h.HandlePaymentReturn, ws, "GET",
		paymentReturnPath+"/"+order.Token, map[string]string{"token": order.Token}); err != nil {
		t.Fatalf("HandlePaymentReturn: %v", err)
	}

	if fake.calls != 0 {
		t.Errorf("the provider was asked %d times although the payment is complete", fake.calls)
	}
	if got := reload(t, h, ws, order.Number); got.PaymentStatus != shop.PaymentRefunded {
		t.Errorf("payment status = %q; a refund was overwritten", got.PaymentStatus)
	}
}

// A provider that cannot be reached must not turn the customer's return into an
// error page. Their order exists and the confirmation has to show it.
func TestUnreachableProviderStillShowsTheOrder(t *testing.T) {
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	order := placeTestOrder(t, h, database, ws)

	fake := &fakePayrexx{fail: true}
	h.SetPayments(fake.client(t))

	rec, err := requestWithPathErr(h.HandlePaymentReturn, ws, "GET",
		paymentReturnPath+"/"+order.Token, map[string]string{"token": order.Token})
	if err != nil {
		t.Fatalf("HandlePaymentReturn: %v", err)
	}
	if rec.Code != http.StatusSeeOther {
		t.Errorf("status = %d, expected 303 to the confirmation", rec.Code)
	}
	if got := reload(t, h, ws, order.Number); got.PaymentStatus != shop.PaymentOpen {
		t.Errorf("Zahlungsstatus = %q, erwartet offen", got.PaymentStatus)
	}
}

// An unknown order number must not say whether it exists.
func TestPaymentReturnForAnUnknownOrder(t *testing.T) {
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	h.SetPayments((&fakePayrexx{status: "confirmed"}).client(t))

	rec, err := requestWithPathErr(h.HandlePaymentReturn, ws, "GET",
		paymentReturnPath+"/2099-9999", map[string]string{"token": "2099-9999"})
	if err != nil {
		t.Fatalf("HandlePaymentReturn: %v", err)
	}
	if rec.Code != http.StatusNotFound {
		t.Errorf("Status = %d, erwartet 404", rec.Code)
	}
}

// Without keys the payment routes must not exist at all.
func TestPaymentRoutesAreClosedWithoutKeys(t *testing.T) {
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	order := placeTestOrder(t, h, database, ws)
	h.SetPayments(&payrexx.Client{})

	rec, err := requestWithPathErr(h.HandlePaymentReturn, ws, "GET",
		paymentReturnPath+"/"+order.Token, map[string]string{"token": order.Token})
	if err != nil {
		t.Fatalf("HandlePaymentReturn: %v", err)
	}
	if rec.Code != http.StatusNotFound {
		t.Errorf("the return address answers with %d although no access is set up", rec.Code)
	}

	rec, err = postHook(h, ws, `{"transaction":{"id":4711}}`)
	if err != nil {
		t.Fatalf("HandlePaymentHook: %v", err)
	}
	if rec.Code != http.StatusNotFound {
		t.Errorf("the webhook answers with %d although no access is set up", rec.Code)
	}
}

// The webhook is the whole reason the amount check exists: this body is what a
// stranger would post. It names an order and calls it confirmed — and none of
// that is believed, because the gateway is read from the provider instead.
func TestWebhookIsVerifiedAgainstTheProvider(t *testing.T) {
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	order := placeTestOrder(t, h, database, ws)

	// The provider says the payment is still waiting.
	fake := &fakePayrexx{status: "waiting", amount: int64(order.Totals.TotalGross),
		currency: "CHF", ref: order.Number}
	h.SetPayments(fake.client(t))

	forged := `{"transaction":{"id":4711,"status":"confirmed","amount":` +
		strconv.FormatInt(int64(order.Totals.TotalGross), 10) +
		`,"invoice":{"paymentRequestId":4711}}}`

	rec, err := postHook(h, ws, forged)
	if err != nil {
		t.Fatalf("HandlePaymentHook: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("Status = %d, erwartet 200", rec.Code)
	}
	if fake.calls == 0 {
		t.Error("the provider was not asked at all — the payload was believed")
	}
	if got := reload(t, h, ws, order.Number); got.PaymentStatus != shop.PaymentOpen {
		t.Errorf("payment status = %q; the webhook's body was taken as proof", got.PaymentStatus)
	}
}

func TestWebhookSettlesWhenTheProviderConfirms(t *testing.T) {
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	order := placeTestOrder(t, h, database, ws)

	fake := &fakePayrexx{status: "confirmed", amount: int64(order.Totals.TotalGross),
		currency: "CHF", ref: order.Number}
	h.SetPayments(fake.client(t))

	if _, err := postHook(h, ws, `{"transaction":{"id":4711,"invoice":{"paymentRequestId":4711}}}`); err != nil {
		t.Fatalf("HandlePaymentHook: %v", err)
	}

	if got := reload(t, h, ws, order.Number); got.PaymentStatus != shop.PaymentPaid {
		t.Errorf("Zahlungsstatus = %q, erwartet %q", got.PaymentStatus, shop.PaymentPaid)
	}
}

// Rubbish must be answered with 200 and forgotten. An error makes the provider
// retry, and retrying will not turn rubbish into a payment.
func TestWebhookRubbishIsAccepted(t *testing.T) {
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	placeTestOrder(t, h, database, ws)

	fake := &fakePayrexx{status: "confirmed"}
	h.SetPayments(fake.client(t))

	for _, body := range []string{"", "kein json", "{}", `{"transaction":{}}`} {
		rec, err := postHook(h, ws, body)
		if err != nil {
			t.Fatalf("HandlePaymentHook(%q): %v", body, err)
		}
		if rec.Code != http.StatusOK {
			t.Errorf("%q: Status = %d, erwartet 200", body, rec.Code)
		}
	}
	if fake.calls != 0 {
		t.Errorf("the provider was asked %d times because of an unreadable payload", fake.calls)
	}
}

// A body naming an order of another website must not settle it. Payrexx names
// the order; the website comes from the host the notification arrived on.
func TestWebhookCannotReachAnotherWebsitesOrder(t *testing.T) {
	h, database := newTestHandler(t)
	seller := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, seller)
	order := placeTestOrder(t, h, database, seller)

	other := seedWebsite(t, database, "Anderer Laden")
	shopSite(t, h, database, other)

	fake := &fakePayrexx{status: "confirmed", amount: int64(order.Totals.TotalGross),
		currency: "CHF", ref: order.Number}
	h.SetPayments(fake.client(t))

	// Posted to the other website's host.
	rec, err := postHook(h, other, `{"transaction":{"id":4711,"invoice":{"paymentRequestId":4711}}}`)
	if err != nil {
		t.Fatalf("HandlePaymentHook: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("Status = %d", rec.Code)
	}
	if got := reload(t, h, seller, order.Number); got.PaymentStatus == shop.PaymentPaid {
		t.Error("another website's order was marked as paid")
	}
}

func TestPaymentMethodsDependOnConfiguration(t *testing.T) {
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)

	h.SetPayments(&payrexx.Client{})
	for _, m := range h.paymentMethods() {
		if m.Value == shop.PayPayrexx {
			t.Fatal("online payment is offered although no access is set up")
		}
	}

	h.SetPayments(&payrexx.Client{Instance: "example", Secret: "geheim"})
	var found bool
	for _, m := range h.paymentMethods() {
		if m.Value == shop.PayPayrexx {
			found = true
		}
	}
	if !found {
		t.Error("online payment is missing although the access is set up")
	}
}

// The form must not accept a method the page never offered.
func TestOnlinePaymentIsRejectedWhenNotConfigured(t *testing.T) {
	v := checkoutValues{
		Email: "kundin@example.ch", Name: "Anna Meier", Street: "Seestrasse 4",
		PostalCode: "8002", City: "Zürich", Country: "CH",
		Method: shop.PayPayrexx, Accepted: true,
	}

	if errs := v.validate(shop.Private, false); errs["zahlungsart"] == "" {
		t.Error("a payment method that is not configured was accepted")
	}
	if errs := v.validate(shop.Private, true); len(errs) != 0 {
		t.Errorf("the form was refused although everything is right: %v", errs)
	}
}

// An order is stored with one bare address: the confirmation goes there,
// and the person is found and erased by it later.
func TestTheCheckoutTakesOneBareAddress(t *testing.T) {
	v := checkoutValues{
		Name: "Anna Meier", Street: "Seestrasse 4",
		PostalCode: "8002", City: "Zürich", Country: "CH",
		Method: shop.PayInvoice, Accepted: true,
	}
	for _, bad := range []string{"Anna <kundin@example.ch>", "a/b@example.ch", "kundin@example.ch, bob@example.ch", "kundin@example.ch?bcc=x", "@@@@@"} {
		v.Email = bad
		if errs := v.validate(shop.Private, false); errs["email"] == "" {
			t.Errorf("the checkout took %q", bad)
		}
	}
	v.Email = "kundin@example.ch"
	if errs := v.validate(shop.Private, false); len(errs) != 0 {
		t.Errorf("the checkout refused a bare address: %v", errs)
	}
}

func TestPaymentNoteSpeaksToTheCustomer(t *testing.T) {
	cases := []struct {
		method, status string
		want           string
	}{
		{shop.PayPayrexx, shop.PaymentPaid, "eingegangen"},
		{shop.PayPayrexx, shop.PaymentFailed, "nicht abgeschlossen"},
		{shop.PayPayrexx, shop.PaymentOpen, "noch nicht bestätigt"},
		{shop.PayPrepay, shop.PaymentOpen, "Zahlungsangaben"},
		{shop.PayInvoice, shop.PaymentOpen, "Rechnung"},
	}
	for _, tc := range cases {
		got := paymentNote(&shop.Order{PaymentMethod: tc.method, PaymentStatus: tc.status})
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s/%s: %q does not contain %q", tc.method, tc.status, got, tc.want)
		}
	}
}

// requestWithPath runs a handler with path values set, the way the mux would.
func requestWithPath(t *testing.T, h func(http.ResponseWriter, *http.Request) error,
	ws *domain.Website, method, target string, values map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	rec, err := requestWithPathErr(h, ws, method, target, values)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	return rec
}

func requestWithPathErr(h func(http.ResponseWriter, *http.Request) error,
	ws *domain.Website, method, target string, values map[string]string) (*httptest.ResponseRecorder, error) {
	req := httptest.NewRequest(method, target, nil)
	req.Host = "demo.test"
	for k, v := range values {
		req.SetPathValue(k, v)
	}
	req = req.WithContext(domain.WebsiteToContext(req.Context(), ws))
	rec := httptest.NewRecorder()
	return rec, h(rec, req)
}

func postHook(h *Handler, ws *domain.Website, body string) (*httptest.ResponseRecorder, error) {
	req := httptest.NewRequest("POST", paymentHookPath, strings.NewReader(body))
	req.Host = "demo.test"
	req = req.WithContext(domain.WebsiteToContext(req.Context(), ws))
	rec := httptest.NewRecorder()
	return rec, h.HandlePaymentHook(rec, req)
}

// The confirmation page opens for the private token and for nothing else: the
// order number, which counts up, must answer 404.
func TestOrderConfirmationNeedsTheTokenNotTheNumber(t *testing.T) {
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	order := placeTestOrder(t, h, database, ws)

	rec := requestWithPath(t, h.HandleOrderConfirmation, ws, "GET",
		thanksPath+"/"+order.Token, map[string]string{"token": order.Token})
	if rec.Code != http.StatusOK {
		t.Fatalf("token: Status = %d, erwartet 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), order.Number) {
		t.Errorf("the order number is missing from the confirmation")
	}

	rec = requestWithPath(t, h.HandleOrderConfirmation, ws, "GET",
		thanksPath+"/"+order.Number, map[string]string{"token": order.Number})
	if rec.Code != http.StatusNotFound {
		t.Errorf("number: Status = %d, erwartet 404", rec.Code)
	}
}

// A verdict is applied only to an order that awaits money, and only from the
// gateway the order was sent to.
func TestApplyGatewayGuards(t *testing.T) {
	ctx := context.Background()
	paid := func(order *shop.Order, id int64) *payrexx.Gateway {
		return &payrexx.Gateway{ID: id, Status: payrexx.StatusConfirmed, ReferenceID: order.Number,
			Amount: int64(order.Totals.TotalGross), Currency: order.Currency}
	}

	for _, c := range []struct {
		name   string
		state  string
		gwID   int64
		settle bool
	}{
		{"open, same gateway", shop.PaymentOpen, 4711, true},
		{"failed attempt may be retried", shop.PaymentFailed, 4711, true},
		{"already paid", shop.PaymentPaid, 4711, false},
		{"refunded by hand", shop.PaymentRefunded, 4711, false},
		{"foreign gateway", shop.PaymentOpen, 9999, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, database := newTestHandler(t)
			ws := seedWebsite(t, database, "Laden")
			shopSite(t, h, database, ws)
			order := placeTestOrder(t, h, database, ws)
			if c.state != shop.PaymentOpen {
				if err := h.orders.SetPayment(ctx, order.ID, c.state, "4711"); err != nil {
					t.Fatal(err)
				}
			}
			order = reload(t, h, ws, order.Number)

			if err := h.applyGateway(ctx, order, paid(order, c.gwID)); err != nil {
				t.Fatalf("applyGateway: %v", err)
			}
			got := reload(t, h, ws, order.Number).PaymentStatus
			if c.settle && got != shop.PaymentPaid {
				t.Errorf("payment status = %q, want paid", got)
			}
			if !c.settle && got != c.state {
				t.Errorf("payment status = %q, want it untouched (%q)", got, c.state)
			}
		})
	}
}

// expiredOrder is an online order of two of an article with five in stock,
// which nobody paid until the job cancelled it.
func expiredOrder(t *testing.T, h *Handler, database *db.DB, ws *domain.Website) (*shop.Order, int64) {
	t.Helper()
	ctx := context.Background()
	stock := 5
	products := shop.NewStore(database)
	id, err := products.Create(ctx, &shop.Product{
		WebsiteID: ws.ID, Slug: "hocker", Title: "Hocker",
		PriceGross: 4900, TaxRate: money.RateStandard, Stock: &stock, Status: "published",
	})
	if err != nil {
		t.Fatal(err)
	}
	carts := shop.NewCartStore(products)
	cart, _, err := carts.Ensure(ctx, ws.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := carts.Add(ctx, cart.ID, id, 2); err != nil {
		t.Fatal(err)
	}
	full, err := carts.Get(ctx, ws.ID, cart.Token)
	if err != nil {
		t.Fatal(err)
	}
	order, err := h.orders.Place(ctx, ws.ID, shopSettings(ws), shop.Private, full, shop.Customer{
		Email: "kundin@example.ch", Name: "Anna Meier",
		Street: "Seestrasse 4", PostalCode: "8002", City: "Zürich", Country: "CH",
	}, shop.PayPayrexx)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.orders.SetPayment(ctx, order.ID, shop.PaymentOpen, "4711"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Write.ExecContext(ctx,
		`UPDATE orders SET updated_at = '2020-01-01T00:00:00Z' WHERE id = $1`, order.ID); err != nil {
		t.Fatal(err)
	}
	waiting := &fakePayrexx{status: "waiting"}
	if n, err := h.orders.ExpireUnpaid(ctx, waiting.client(t)); n != 1 || err != nil {
		t.Fatalf("ExpireUnpaid = %d, %v", n, err)
	}
	return order, id
}

func TestALatePaymentBringsAnExpiredOrderBack(t *testing.T) {
	arrive := map[string]func(t *testing.T, h *Handler, ws *domain.Website, o *shop.Order){
		"return page": func(t *testing.T, h *Handler, ws *domain.Website, o *shop.Order) {
			requestWithPath(t, h.HandlePaymentReturn, ws, "GET",
				paymentReturnPath+"/"+o.Token, map[string]string{"token": o.Token})
		},
		"webhook": func(t *testing.T, h *Handler, ws *domain.Website, o *shop.Order) {
			if _, err := postHook(h, ws, `{"transaction":{"id":4711,"invoice":{"paymentRequestId":4711}}}`); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, by := range arrive {
		for _, soldOut := range []bool{false, true} {
			t.Run(name+" sold out "+strconv.FormatBool(soldOut), func(t *testing.T) {
				h, database := newTestHandler(t)
				ws := seedWebsite(t, database, "Laden")
				shopSite(t, h, database, ws)
				order, product := expiredOrder(t, h, database, ws)

				want, stock := shop.OrderPaid, 3
				if soldOut {
					if _, err := database.Write.Exec(`UPDATE products SET stock = 0 WHERE id = $1`, product); err != nil {
						t.Fatal(err)
					}
					want, stock = shop.OrderNew, 0
				}
				paid := &fakePayrexx{status: "confirmed", amount: int64(order.Totals.TotalGross),
					currency: "CHF", ref: order.Number}
				h.SetPayments(paid.client(t))
				by(t, h, ws, order)

				got := reload(t, h, ws, order.Number)
				if got.Status != want || got.PaymentStatus != shop.PaymentPaid {
					t.Errorf("status %q, payment %q; want %q and paid", got.Status, got.PaymentStatus, want)
				}
				var left int
				if err := database.Read.QueryRow(`SELECT stock FROM products WHERE id = $1`, product).Scan(&left); err != nil {
					t.Fatal(err)
				}
				if left != stock {
					t.Errorf("stock = %d, want %d", left, stock)
				}
			})
		}
	}
}

// The confirmation of a cancelled order must not promise that it goes to work
// once the money is there.
func TestPaymentNoteOfACancelledOrder(t *testing.T) {
	for _, method := range []string{shop.PayPayrexx, shop.PayPrepay, shop.PayInvoice} {
		open := paymentNote(&shop.Order{PaymentMethod: method, PaymentStatus: shop.PaymentOpen,
			Status: shop.OrderCancelled})
		if open != "Diese Bestellung wurde storniert." {
			t.Errorf("%s, open: %q", method, open)
		}
		paid := paymentNote(&shop.Order{PaymentMethod: method, PaymentStatus: shop.PaymentPaid,
			Status: shop.OrderCancelled})
		if !strings.Contains(paid, "storniert") || !strings.Contains(paid, "eingegangen") {
			t.Errorf("%s, paid: %q", method, paid)
		}
	}
	got := paymentNote(&shop.Order{PaymentMethod: shop.PayPayrexx, PaymentStatus: shop.PaymentRefunded,
		Status: shop.OrderCancelled})
	if !strings.Contains(got, "zurückerstattet") {
		t.Errorf("refunded: %q", got)
	}
}
