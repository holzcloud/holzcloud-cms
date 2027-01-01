// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/money"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
)

// stockOrder places an order of two of an article with five in stock on the
// fixture's own website.
func stockOrder(t *testing.T, f *orderScopeFixture) (*shop.Order, int64) {
	t.Helper()
	ctx := context.Background()
	products := shop.NewStore(f.db)
	carts := shop.NewCartStore(products)
	p := seedProduct(t, products, f.siteA.ID, "bank", "Bank", 4900)
	if _, err := f.db.Write.Exec(`UPDATE products SET stock = 5 WHERE id = $1`, p.ID); err != nil {
		t.Fatal(err)
	}
	cart, token, err := carts.Ensure(ctx, f.siteA.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := carts.Add(ctx, cart.ID, p.ID, 2); err != nil {
		t.Fatal(err)
	}
	if cart, err = carts.Get(ctx, f.siteA.ID, token); err != nil {
		t.Fatal(err)
	}
	order, err := shop.NewOrderStore(carts).Place(ctx, f.siteA.ID,
		shop.Settings{Currency: money.CurrencyFor("CHF")}, shop.Private, cart,
		shop.Customer{Email: "kundin@example.ch", Name: "Anna Meier"}, shop.PayPayrexx)
	if err != nil {
		t.Fatal(err)
	}
	return order, p.ID
}

// orderScreen runs the order screen, with a posted status when one is given,
// and returns the page and the flashes.
func orderScreen(t *testing.T, f *orderScopeFixture, number, status string) (string, string) {
	t.Helper()
	id := strconv.FormatInt(f.siteA.ID, 10)
	target := "/admin/websites/" + id + "/bestellungen/" + number
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if status != "" {
		req = httptest.NewRequest(http.MethodPost, target,
			strings.NewReader(url.Values{"status": {status}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.SetPathValue("id", id)
	req.SetPathValue("number", number)
	rec, flashes := f.as(t, f.handler.HandleOrderDetail, req)
	return rec.Body.String(), flashes
}

func stockOf(t *testing.T, f *orderScopeFixture, product int64) int {
	t.Helper()
	var n int
	if err := f.db.Read.QueryRow(`SELECT stock FROM products WHERE id = $1`, product).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTheOrderScreenReturnsAndRetakesStock(t *testing.T) {
	f := newOrderScopeFixture(t)
	order, product := stockOrder(t, f)

	orderScreen(t, f, order.Number, shop.OrderCancelled)
	if got := stockOf(t, f, product); got != 5 {
		t.Fatalf("stock after cancelling = %d, want 5", got)
	}

	if _, err := f.db.Write.Exec(`UPDATE products SET stock = 1 WHERE id = $1`, product); err != nil {
		t.Fatal(err)
	}
	_, flashes := orderScreen(t, f, order.Number, shop.OrderPaid)
	if !strings.Contains(flashes, "Bank: not enough in stock for this order. Correct the stock first.") {
		t.Errorf("flashes = %q; the article is not named", flashes)
	}
	var status string
	if err := f.db.Read.QueryRow(`SELECT status FROM orders WHERE id = $1`, order.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != shop.OrderCancelled || stockOf(t, f, product) != 1 {
		t.Errorf("status %q, stock %d; want nothing changed", status, stockOf(t, f, product))
	}
}

func TestTheOrderScreenSaysWhatHappenedToTheOrder(t *testing.T) {
	const (
		expired  = "Cancelled automatically: no online payment came in. The goods went back into stock."
		paid     = "This order is cancelled but paid. Refund the amount, or set the status to Paid to deliver it after all."
		returned = "The goods of this order are not reserved: they went back into stock. Setting the status to Paid or Dispatched reserves them again."
		hint     = "Cancelling an order puts its goods back into stock."
	)
	cases := []struct {
		name, change string
		want         []string
	}{
		{"ordinary", ``, nil},
		{"expired", `UPDATE orders SET status = 'cancelled', stock_held = 0,
			expired_at = '2026-03-02T12:00:00Z' WHERE id = $1`, []string{expired}},
		{"cancelled but paid", `UPDATE orders SET status = 'cancelled', stock_held = 0,
			payment_status = 'paid' WHERE id = $1`, []string{paid}},
		{"goods went back", `UPDATE orders SET stock_held = 0, payment_status = 'failed' WHERE id = $1`,
			[]string{returned}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newOrderScopeFixture(t)
			order, _ := stockOrder(t, f)
			if c.change != "" {
				if _, err := f.db.Write.Exec(c.change, order.ID); err != nil {
					t.Fatal(err)
				}
			}
			body, _ := orderScreen(t, f, order.Number, "")
			for _, notice := range []string{expired, paid, returned} {
				wanted := false
				for _, w := range c.want {
					wanted = wanted || w == notice
				}
				if got := strings.Contains(body, notice); got != wanted {
					t.Errorf("notice %q shown = %v, want %v", notice, got, wanted)
				}
			}
			if !strings.Contains(body, hint) {
				t.Errorf("the hint under the status is missing")
			}
		})
	}
}

// An order written before its stock was recorded gives nothing back, and its
// screen must not promise that it does.
func TestAnOrderFromBeforeDoesNotPromiseARestock(t *testing.T) {
	f := newOrderScopeFixture(t)
	order, product := stockOrder(t, f)
	for _, q := range []string{
		`UPDATE orders SET stock_held = 0, stock_recorded = 0 WHERE id = $1`,
		`UPDATE order_items SET stock_taken = 0 WHERE order_id = $1`,
	} {
		if _, err := f.db.Write.Exec(q, order.ID); err != nil {
			t.Fatal(err)
		}
	}

	body, _ := orderScreen(t, f, order.Number, "")
	if !strings.Contains(body, "cancelling it does not change the stock") ||
		strings.Contains(body, "Cancelling an order puts its goods back into stock.") {
		t.Error("the hint under the status promises a restock")
	}
	orderScreen(t, f, order.Number, shop.OrderCancelled)
	if got := stockOf(t, f, product); got != 3 {
		t.Errorf("stock after cancelling = %d, want 3 as before", got)
	}
}
