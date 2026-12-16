// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/money"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// stockedProduct is the article the budget tests order, with more of it than
// any of them takes.
func stockedProduct(t *testing.T, database *db.DB, ws *domain.Website) int64 {
	t.Helper()
	stock := 90
	id, err := shop.NewStore(database).Create(context.Background(), &shop.Product{
		WebsiteID: ws.ID, Slug: "bank", Title: "Bank",
		PriceGross: 4900, TaxRate: money.RateStandard, Stock: &stock, Status: "published",
	})
	if err != nil {
		t.Fatalf("create product: %v", err)
	}
	return id
}

// freshBasket is a new basket with one of that article in it.
func freshBasket(t *testing.T, database *db.DB, ws *domain.Website, productID int64) string {
	t.Helper()
	ctx := context.Background()
	carts := shop.NewCartStore(shop.NewStore(database))
	cart, token, err := carts.Ensure(ctx, ws.ID, "")
	if err != nil {
		t.Fatalf("create basket: %v", err)
	}
	if err := carts.Add(ctx, cart.ID, productID, 1); err != nil {
		t.Fatalf("add to basket: %v", err)
	}
	return token
}

// orderFrom checks a fresh basket out from the client address prepare sets.
func orderFrom(t *testing.T, h *Handler, database *db.DB, ws *domain.Website, productID int64,
	prepare func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	rec, err := checkoutPostFrom(h, ws, freshBasket(t, database, ws, productID), "", prepare)
	if err != nil {
		t.Fatalf("checkout: %v", err)
	}
	return rec
}

// placed reports whether the answer is the redirect to a confirmation.
func placed(rec *httptest.ResponseRecorder) bool {
	return rec.Code == http.StatusSeeOther &&
		strings.HasPrefix(rec.Header().Get("Location"), thanksPath+"/")
}

// placeOrders places n orders from one client address and requires each to go
// through.
func placeOrders(t *testing.T, h *Handler, database *db.DB, ws *domain.Website, productID int64,
	n int, prepare func(*http.Request)) {
	t.Helper()
	for i := 1; i <= n; i++ {
		if rec := orderFrom(t, h, database, ws, productID, prepare); !placed(rec) {
			t.Fatalf("order %d of %d = %d %q; want it placed", i, n, rec.Code, rec.Header().Get("Location"))
		}
	}
}

// One network places at most ten orders an hour. The eleventh is refused whole:
// 429, when to come back, the reason in the page's language, the form as it was
// filled in, and nothing stored.
func TestANetworkPlacesAtMostTenOrdersAnHour(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	productID := stockedProduct(t, database, ws)

	placeOrders(t, h, database, ws, productID, 10, from("203.0.113.10:5000"))
	rec := orderFrom(t, h, database, ws, productID, from("203.0.113.10:5001"))

	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("the eleventh order = %d %q; want 429", rec.Code, rec.Header().Get("Location"))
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
	if orders != 10 || stock != 80 || mails != 10 {
		t.Errorf("orders %d, stock %d, confirmations %d; want 10, 80 and 10", orders, stock, mails)
	}

	if rec := orderFrom(t, h, database, ws, productID, from("203.0.113.11:5000")); !placed(rec) {
		t.Errorf("another network = %d; want its order placed", rec.Code)
	}

	// An IPv6 network is its /64.
	placeOrders(t, h, database, ws, productID, 10, from("[2001:db8:1:2::ffff]:5000"))
	if rec := orderFrom(t, h, database, ws, productID, from("[2001:db8:1:2::1]:5000")); rec.Code != http.StatusTooManyRequests {
		t.Errorf("another address of the same /64 = %d; want 429", rec.Code)
	}
}

// The budget is what a network has ordered, not what it has tried. An order
// that fails, before the budget is reserved or after, leaves it as it was.
func TestAFailedOrderGivesTheNetworkBudgetBack(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	productID := stockedProduct(t, database, ws)
	soldOutToken, soldOutID := basketWith(t, database, ws, 1)
	if _, err := database.Write.ExecContext(context.Background(),
		`UPDATE products SET stock = 0 WHERE id = $1`, soldOutID); err != nil {
		t.Fatal(err)
	}
	queueConfirmations(t, database, ws, "kunde@example.ch", 3)
	network := from("203.0.113.20:5000")

	placeOrders(t, h, database, ws, productID, 9, network)

	soldOut, err := checkoutPostFrom(h, ws, soldOutToken, "", network)
	if err != nil {
		t.Fatalf("checkout of the sold-out article: %v", err)
	}
	if soldOut.Code != http.StatusOK || !strings.Contains(soldOut.Body.String(), "Hocker") {
		t.Fatalf("sold out = %d %s; want the form naming the article", soldOut.Code, soldOut.Body)
	}
	// Refused inside the transaction, after the network's budget was reserved.
	capped, err := checkoutPostFrom(h, ws, freshBasket(t, database, ws, productID), "kunde@example.ch", network)
	if err != nil {
		t.Fatalf("checkout over the recipient cap: %v", err)
	}
	if capped.Code != http.StatusTooManyRequests {
		t.Fatalf("over the recipient cap = %d; want 429", capped.Code)
	}

	if rec := orderFrom(t, h, database, ws, productID, network); !placed(rec) {
		t.Errorf("the tenth order after two failures = %d; want it placed", rec.Code)
	}
	if rec := orderFrom(t, h, database, ws, productID, network); rec.Code != http.StatusTooManyRequests {
		t.Errorf("the eleventh = %d; want 429", rec.Code)
	}
}

// Behind a proxy that is not trusted every visitor arrives as one address. A
// budget on it would let one stranger close the checkout for all of them.
func TestAnAddressThatNamesNoVisitorHasNoCheckoutBudget(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	h.SetClientIP(web.NewClientIPResolver([]netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}))
	productID := stockedProduct(t, database, ws)

	placeOrders(t, h, database, ws, productID, 12, from("10.0.0.5:5555"))

	// The same proxy shape, trusted: the visitor behind it has a budget.
	placeOrders(t, h, database, ws, productID, 10, via("203.0.113.14"))
	if rec := orderFrom(t, h, database, ws, productID, via("203.0.113.14")); rec.Code != http.StatusTooManyRequests {
		t.Errorf("the eleventh order behind the trusted proxy = %d; want 429", rec.Code)
	}
}

// A burst from one network places ten orders and not one more.
func TestParallelCheckoutsFromOneNetworkStayWithinTheBudget(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	productID := stockedProduct(t, database, ws)
	const burst = 15

	tokens := make([]string, burst)
	for i := range tokens {
		tokens[i] = freshBasket(t, database, ws, productID)
	}
	type answer struct {
		rec *httptest.ResponseRecorder
		err error
	}
	answers := make(chan answer, burst)
	start := make(chan struct{})
	for _, token := range tokens {
		go func() {
			<-start
			rec, err := checkoutPostFrom(h, ws, token, "", from("203.0.113.15:5000"))
			answers <- answer{rec, err}
		}()
	}
	close(start)

	var accepted, refused int
	for range burst {
		a := <-answers
		switch {
		case a.err != nil:
			t.Errorf("checkout: %v", a.err)
		case placed(a.rec):
			accepted++
		case a.rec.Code == http.StatusTooManyRequests:
			refused++
		}
	}
	if accepted != 10 || refused != 5 {
		t.Errorf("%d placed and %d refused; want 10 and 5", accepted, refused)
	}
	if orders, stock, _ := ordersStockAndMails(t, database, ws, productID); orders != 10 || stock != 80 {
		t.Errorf("orders %d, stock %d; want 10 and 80", orders, stock)
	}
}

// A double click on the tenth order: one order, and the second click lands on
// the empty basket, not on the refusal for a budget the first click used up.
func TestADoubleSubmitAsTheTenthOrderLandsOnTheEmptyBasket(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	productID := stockedProduct(t, database, ws)
	network := from("203.0.113.12:5000")
	placeOrders(t, h, database, ws, productID, 9, network)

	token := freshBasket(t, database, ws, productID)
	stamp := readStamp(h, ws)

	// Hold the only write connection until both submits have read the basket
	// and wait in front of their order's transaction.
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
			rec, err := sendCheckoutFrom(h, ws, token, checkoutForm(""), network, stamp)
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

	var confirmed, turnedBack int
	var seen []int
	for range 2 {
		a := <-answers
		if a.err != nil {
			t.Fatalf("checkout: %v", a.err)
		}
		seen = append(seen, a.rec.Code)
		switch {
		case placed(a.rec):
			confirmed++
		case a.rec.Code == http.StatusSeeOther && a.rec.Header().Get("Location") == cartPath:
			turnedBack++
		}
	}
	if confirmed != 1 || turnedBack != 1 {
		t.Errorf("answers = %v; want one confirmation and one redirect to %s", seen, cartPath)
	}
	if orders, _, _ := ordersStockAndMails(t, database, ws, productID); orders != 10 {
		t.Errorf("%d orders, want 10", orders)
	}
	if rec := orderFrom(t, h, database, ws, productID, network); rec.Code != http.StatusTooManyRequests {
		t.Errorf("a further order from the network = %d; want 429", rec.Code)
	}

	// The two submits above can also part at the handler's own look at the
	// basket, so the order of the reservation is shown here on its own: the
	// second placeOrder is given the basket as it was before the first one.
	other := from("203.0.113.13:5000")
	placeOrders(t, h, database, ws, productID, 9, other)
	req := checkoutRequest(http.MethodPost, ws, freshBasket(t, database, ws, productID), nil)
	other(req)
	cart, err := h.carts.Get(req.Context(), ws.ID, shop.TokenFrom(req))
	if err != nil || cart.Empty() {
		t.Fatalf("read the basket: %v", err)
	}
	set := shopSettings(ws)
	values := checkoutValues{
		Email: "zweimal@example.ch", Name: "Anna Meier", Street: "Seestrasse 4",
		PostalCode: "8002", City: "Zürich", Country: "CH", Method: shop.PayInvoice, Accepted: true,
	}
	for i, want := range []string{thanksPath + "/", cartPath} {
		rec := httptest.NewRecorder()
		if err := h.placeOrder(rec, req, ws, set, set.AudienceFor(req), cart, values); err != nil {
			t.Fatalf("placeOrder %d: %v", i+1, err)
		}
		if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), want) {
			t.Errorf("placeOrder %d = %d %q; want 303 to %s", i+1, rec.Code, rec.Header().Get("Location"), want)
		}
	}
}

// The network's budget, the recipient cap and the website's ceiling answer
// alike, so the answer says nothing about which of them it was.
func TestEveryLimitRefusesTheSameWay(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	productID := stockedProduct(t, database, ws)
	full := from("203.0.113.16:5000")
	placeOrders(t, h, database, ws, productID, 10, full)

	byNetwork := orderFrom(t, h, database, ws, productID, full)

	queueConfirmations(t, database, ws, "kunde@example.ch", 3)
	byRecipient, err := checkoutPostFrom(h, ws, freshBasket(t, database, ws, productID), "kunde@example.ch",
		from("203.0.113.17:5000"))
	if err != nil {
		t.Fatalf("checkout over the recipient cap: %v", err)
	}

	// Thirteen are queued by now.
	h.outbox.SetHourlyCeiling(13)
	byWebsite := orderFrom(t, h, database, ws, productID, from("203.0.113.18:5000"))

	for name, rec := range map[string]*httptest.ResponseRecorder{
		"recipient cap": byRecipient, "website ceiling": byWebsite,
	} {
		if rec.Code != byNetwork.Code || rec.Code != http.StatusTooManyRequests {
			t.Errorf("%s: status %d, network budget %d; want 429 for both", name, rec.Code, byNetwork.Code)
		}
		if got, want := rec.Header().Get("Retry-After"), byNetwork.Header().Get("Retry-After"); got != want || got != "3600" {
			t.Errorf("%s: Retry-After %q, network budget %q; want 3600 for both", name, got, want)
		}
		if rec.Body.String() != byNetwork.Body.String() {
			t.Errorf("%s answers differently from the network budget:\n%s\n%s", name, rec.Body, byNetwork.Body)
		}
	}
	if !strings.Contains(byNetwork.Body.String(), refusalInGerman) {
		t.Errorf("the form does not say %q:\n%s", refusalInGerman, byNetwork.Body)
	}
}
