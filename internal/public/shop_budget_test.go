// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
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

// cartRefusal is the catalogue's sentence for a basket that cannot be started.
const cartRefusal = "The shop cannot start a new basket just now. Please try again later."

// addToBasket presses the "add to basket" button of one article, as a German
// visitor does who carries that basket cookie, or none when token is empty.
func addToBasket(h *Handler, ws *domain.Website, slug, token string,
	prepare func(*http.Request)) (*httptest.ResponseRecorder, error) {
	form := url.Values{"artikel": {slug}, "menge": {"1"}}
	req := httptest.NewRequest(http.MethodPost, cartAddPath, strings.NewReader(form.Encode()))
	req.Host = "demo.test"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if token != "" {
		req.AddCookie(&http.Cookie{Name: shop.CartCookieName, Value: token})
	}
	req = req.WithContext(domain.WebsiteToContext(i18n.WithLang(req.Context(), "de"), ws))
	if prepare != nil {
		prepare(req)
	}
	rec := httptest.NewRecorder()
	err := h.HandleCartAdd(rec, req)
	return rec, err
}

// mustAdd is addToBasket on the test's own goroutine.
func mustAdd(t *testing.T, h *Handler, ws *domain.Website, slug, token string,
	prepare func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	rec, err := addToBasket(h, ws, slug, token, prepare)
	if err != nil {
		t.Fatalf("add to basket: %v", err)
	}
	return rec
}

// added reports whether the answer is the redirect to the basket.
func added(rec *httptest.ResponseRecorder) bool {
	return rec.Code == http.StatusSeeOther && rec.Header().Get("Location") == cartPath
}

// startBaskets starts n baskets without a cookie from one client address and
// requires each to be taken.
func startBaskets(t *testing.T, h *Handler, ws *domain.Website, n int, prepare func(*http.Request)) {
	t.Helper()
	for i := 1; i <= n; i++ {
		if rec := mustAdd(t, h, ws, "bank", "", prepare); !added(rec) {
			t.Fatalf("basket %d of %d = %d %s; want 303 to %s", i, n, rec.Code, rec.Body, cartPath)
		}
	}
}

// cartRows is how many baskets the website has stored.
func cartRows(t *testing.T, database *db.DB, ws *domain.Website) int {
	t.Helper()
	var n int
	if err := database.Read.QueryRowContext(context.Background(),
		`SELECT COUNT(*) FROM carts WHERE website_id = $1`, ws.ID).Scan(&n); err != nil {
		t.Fatalf("count baskets: %v", err)
	}
	return n
}

// refusedBasket requires the answer to a basket that was not started.
func refusedBasket(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d %q; want 429", rec.Code, rec.Header().Get("Location"))
	}
	if secs, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || secs < 3500 || secs > 3600 {
		t.Errorf("Retry-After = %q; want about an hour", rec.Header().Get("Retry-After"))
	}
	want := i18n.T("de", cartRefusal)
	if want == cartRefusal {
		t.Error("the German catalogue does not translate the refusal")
	}
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body = %q; want %q", got, want)
	}
	if c := rec.Header().Values("Set-Cookie"); len(c) != 0 {
		t.Errorf("the refusal set cookies: %q", c)
	}
}

// A request without a basket writes one, so a network starts only so many an
// hour.
func TestANetworkStartsAtMostThirtyBasketsAnHour(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	stockedProduct(t, database, ws)

	startBaskets(t, h, ws, 30, from("203.0.113.30:5000"))
	refusedBasket(t, mustAdd(t, h, ws, "bank", "", from("203.0.113.30:5001")))
	if n := cartRows(t, database, ws); n != 30 {
		t.Errorf("%d baskets stored, want 30", n)
	}

	startBaskets(t, h, ws, 1, from("203.0.113.31:5000"))
}

// The budget is for starting a basket. Whoever has one keeps using it.
func TestABasketCookieNeverSpendsTheBudget(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	productID := stockedProduct(t, database, ws)
	token := freshBasket(t, database, ws, productID)
	network := from("203.0.113.30:5000")

	// An unknown article spends nothing, and neither does a basket that is
	// there.
	for range 3 {
		if rec := mustAdd(t, h, ws, "gibt-es-nicht", "", network); rec.Code != http.StatusNotFound {
			t.Fatalf("unknown article = %d; want 404", rec.Code)
		}
		if rec := mustAdd(t, h, ws, "bank", token, network); !added(rec) {
			t.Fatalf("adding to a basket that is there = %d", rec.Code)
		}
	}
	startBaskets(t, h, ws, 30, network)

	before := cartRows(t, database, ws)
	if rec := mustAdd(t, h, ws, "bank", token, network); !added(rec) {
		t.Errorf("a basket that is there, past the budget = %d; want 303", rec.Code)
	}
	if rec := mustAdd(t, h, ws, "bank", "a-basket-that-was-swept", network); rec.Code != http.StatusTooManyRequests {
		t.Errorf("a cookie naming no basket = %d; want 429", rec.Code)
	}
	if n := cartRows(t, database, ws); n != before {
		t.Errorf("%d baskets stored, want the %d from before", n, before)
	}
}

// An article that cannot be ordered starts no basket: no row, no cookie and
// nothing off the budget.
func TestASoldOutProductStartsNoBasket(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	stockedProduct(t, database, ws)
	_, soldOutID := basketWith(t, database, ws, 1)
	if _, err := database.Write.ExecContext(context.Background(),
		`UPDATE products SET stock = 0 WHERE id = $1`, soldOutID); err != nil {
		t.Fatal(err)
	}
	network := from("203.0.113.32:5000")
	before := cartRows(t, database, ws)

	for range 5 {
		rec := mustAdd(t, h, ws, "hocker", "", network)
		if to := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || to != "/shop/hocker" {
			t.Fatalf("sold out = %d %q; want 303 to /shop/hocker", rec.Code, to)
		}
		if c := rec.Header().Values("Set-Cookie"); len(c) != 0 {
			t.Fatalf("a sold-out article set cookies: %q", c)
		}
	}
	if n := cartRows(t, database, ws); n != before {
		t.Errorf("%d baskets stored, want the %d from before", n, before)
	}

	startBaskets(t, h, ws, 30, network)
	refusedBasket(t, mustAdd(t, h, ws, "bank", "", network))
}

// The website's own ceiling holds when the networks are many, and for a request
// that names no network at all.
func TestAWebsiteStartsAtMostItsBasketCeiling(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	stockedProduct(t, database, ws)
	h.cartSites = auth.NewEvictingThrottle(5, time.Hour)

	for i := 1; i <= 5; i++ {
		startBaskets(t, h, ws, 1, from(fmt.Sprintf("203.0.113.%d:5000", 40+i)))
	}
	refusedBasket(t, mustAdd(t, h, ws, "bank", "", from("203.0.113.46:5000")))
	refusedBasket(t, mustAdd(t, h, ws, "bank", "", from("10.0.0.5:5000")))
	if n := cartRows(t, database, ws); n != 5 {
		t.Errorf("%d baskets stored, want 5", n)
	}

	other := seedWebsite(t, database, "Zweiter Laden")
	shopSite(t, h, database, other)
	stockedProduct(t, database, other)
	startBaskets(t, h, other, 1, from("203.0.113.46:5000"))

	// The website refused the network's requests, so they are off its own
	// budget again.
	startBaskets(t, h, other, 4, from("203.0.113.46:5000"))
	h.cartSites = auth.NewEvictingThrottle(cartWebsitePerHour, time.Hour)
	startBaskets(t, h, ws, 30-5, from("203.0.113.46:5000"))
	refusedBasket(t, mustAdd(t, h, ws, "bank", "", from("203.0.113.46:5000")))
}

// A burst without a cookie from one network writes thirty baskets and not one
// more.
func TestParallelCookielessAddsStayWithinTheBudget(t *testing.T) {
	h, database, ws := newCheckoutHandler(t)
	stockedProduct(t, database, ws)
	const burst = 40

	type answer struct {
		rec *httptest.ResponseRecorder
		err error
	}
	answers := make(chan answer, burst)
	start := make(chan struct{})
	for range burst {
		go func() {
			<-start
			rec, err := addToBasket(h, ws, "bank", "", from("203.0.113.33:5000"))
			answers <- answer{rec, err}
		}()
	}
	close(start)

	var taken, refused int
	for range burst {
		a := <-answers
		switch {
		case a.err != nil:
			t.Errorf("add to basket: %v", a.err)
		case added(a.rec):
			taken++
		case a.rec.Code == http.StatusTooManyRequests:
			refused++
		}
	}
	if taken != 30 || refused != 10 {
		t.Errorf("%d taken and %d refused; want 30 and 10", taken, refused)
	}
	if n := cartRows(t, database, ws); n != 30 {
		t.Errorf("%d baskets stored, want 30", n)
	}
}

// The numbers docs/configuration.md and deploy/DEPLOY.md name.
func TestTheShopBudgetsAreTheDocumentedNumbers(t *testing.T) {
	if checkoutNetworkPerHour != 10 || cartNetworkPerHour != 30 || cartWebsitePerHour != 1000 {
		t.Errorf("budgets = %d orders, %d and %d baskets; want 10, 30 and 1000",
			checkoutNetworkPerHour, cartNetworkPerHour, cartWebsitePerHour)
	}
	if shopBudgetWindow != time.Hour {
		t.Errorf("window = %v; want one hour", shopBudgetWindow)
	}
}
