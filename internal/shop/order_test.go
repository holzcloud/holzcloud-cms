// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/money"
)

func newOrders(t *testing.T) (*OrderStore, *CartStore, *Store, int64) {
	t.Helper()
	products, ws := newTestStore(t)
	carts := NewCartStore(products)
	return NewOrderStore(carts), carts, products, ws
}

func customer() Customer {
	return Customer{
		Email: "kundin@example.ch", Name: "Anna Meier",
		Street: "Seestrasse 4", PostalCode: "8002", City: "Zürich", Country: "CH",
	}
}

func filled(t *testing.T, carts *CartStore, ws int64, p *Product, qty int) *Cart {
	t.Helper()
	ctx := context.Background()
	cart, _, err := carts.Ensure(ctx, ws, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := carts.Add(ctx, cart.ID, p.ID, qty); err != nil {
		t.Fatal(err)
	}
	got, err := carts.Get(ctx, ws, cart.Token)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// An order is a snapshot. Renaming or repricing the product afterwards must not
// change what was ordered — an invoice that rewrites itself is not an invoice.
func TestOrderKeepsWhatWasSoldWhenTheProductChanges(t *testing.T) {
	orders, carts, products, ws := newOrders(t)
	ctx := context.Background()
	p := seedProduct(t, products, ws, "hocker", StatusPublished, nil) // 49.00
	p.Title = "Hocker Brunni"
	p.SKU = "HO-1"
	if err := products.Update(ctx, ws, p); err != nil {
		t.Fatal(err)
	}

	cart := filled(t, carts, ws, p, 2)
	order, err := orders.Place(ctx, ws, settings(), Private, cart, customer(), PayInvoice)
	if err != nil {
		t.Fatalf("Place: %v", err)
	}

	// Now change the product beyond recognition, and delete nothing.
	p.Title = "Ganz anderer Hocker"
	p.PriceGross = 999900
	p.SKU = "XX-9"
	if err := products.Update(ctx, ws, p); err != nil {
		t.Fatal(err)
	}

	got, err := orders.ByNumber(ctx, ws, order.Number)
	if err != nil {
		t.Fatalf("ByNumber: %v", err)
	}
	if len(got.Items) != 1 {
		t.Fatalf("%d lines, want 1", len(got.Items))
	}
	it := got.Items[0]
	if it.Title != "Hocker Brunni" || it.SKU != "HO-1" {
		t.Errorf("the line followed the product: %q / %q", it.Title, it.SKU)
	}
	if it.UnitGross != 4900 || it.LineGross != 9800 {
		t.Errorf("the price followed the product: unit %d, line %d", it.UnitGross, it.LineGross)
	}
	if got.Totals.TotalGross != order.Totals.TotalGross {
		t.Errorf("the total changed: %d, was %d", got.Totals.TotalGross, order.Totals.TotalGross)
	}
}

// A deleted product must leave the order intact: what was sold does not stop
// having been sold.
func TestOrderSurvivesTheProductBeingDeleted(t *testing.T) {
	orders, carts, products, ws := newOrders(t)
	ctx := context.Background()
	p := seedProduct(t, products, ws, "hocker", StatusPublished, nil)

	cart := filled(t, carts, ws, p, 1)
	order, err := orders.Place(ctx, ws, settings(), Private, cart, customer(), PayInvoice)
	if err != nil {
		t.Fatal(err)
	}
	if err := products.Delete(ctx, ws, p.ID); err != nil {
		t.Fatal(err)
	}

	got, err := orders.ByNumber(ctx, ws, order.Number)
	if err != nil || got == nil {
		t.Fatalf("the order vanished with its product: %v", err)
	}
	if len(got.Items) != 1 || got.Items[0].Title != "hocker" {
		t.Errorf("the line vanished with its product: %+v", got.Items)
	}
	if got.Items[0].ProductID != nil {
		t.Error("the line still points at a product that no longer exists")
	}
}

// Placing an order takes the goods out of stock, and it happens in the same
// transaction as the order itself.
func TestPlacingAnOrderReservesTheStock(t *testing.T) {
	orders, carts, products, ws := newOrders(t)
	ctx := context.Background()
	p := seedProduct(t, products, ws, "hocker", StatusPublished, intp(5))

	cart := filled(t, carts, ws, p, 2)
	if _, err := orders.Place(ctx, ws, settings(), Private, cart, customer(), PayInvoice); err != nil {
		t.Fatalf("Place: %v", err)
	}

	after, _ := products.Get(ctx, p.ID)
	if after.Stock == nil || *after.Stock != 3 {
		t.Errorf("stock is %v, want 3", after.Stock)
	}

	// And the basket is empty afterwards, so a reload does not order twice.
	again, _ := carts.Get(ctx, ws, cart.Token)
	if !again.Empty() {
		t.Errorf("the basket still holds %d lines after the order", len(again.Items))
	}
}

// Two people buying the last piece at the same moment: exactly one order may
// succeed, and the loser has to be told which article.
func TestOnlyOneOrderGetsTheLastPiece(t *testing.T) {
	orders, carts, products, ws := newOrders(t)
	ctx := context.Background()
	p := seedProduct(t, products, ws, "letztes", StatusPublished, intp(1))
	p.Title = "Letztes Stück"
	if err := products.Update(ctx, ws, p); err != nil {
		t.Fatal(err)
	}

	const buyers = 6
	baskets := make([]*Cart, buyers)
	for i := range baskets {
		baskets[i] = filled(t, carts, ws, p, 1)
	}

	start := make(chan struct{})
	var ready, done sync.WaitGroup
	ready.Add(buyers)
	done.Add(buyers)
	errs := make([]error, buyers)

	for i := 0; i < buyers; i++ {
		go func(i int) {
			defer done.Done()
			ready.Done()
			<-start
			_, errs[i] = orders.Place(ctx, ws, settings(), Private, baskets[i], customer(), PayInvoice)
		}(i)
	}
	ready.Wait()
	close(start)
	done.Wait()

	won, named := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case strings.Contains(err.Error(), "Letztes Stück"):
			named++
		default:
			t.Errorf("unexpected failure: %v", err)
		}
	}
	if won != 1 {
		t.Errorf("%d of %d orders got the last piece; exactly one may", won, buyers)
	}
	if named != buyers-1 {
		t.Errorf("%d refusals named the article; all %d should", named, buyers-1)
	}

	after, _ := products.Get(ctx, p.ID)
	if after.Stock == nil || *after.Stock != 0 {
		t.Errorf("stock ended at %v, want 0", after.Stock)
	}
}

// The basket a caller holds may already have been ordered. Placing it again
// writes nothing.
func TestASecondPlaceOfTheSameCartFindsItEmpty(t *testing.T) {
	orders, carts, products, ws := newOrders(t)
	ctx := context.Background()
	p := seedProduct(t, products, ws, "hocker", StatusPublished, intp(5))
	cart := filled(t, carts, ws, p, 2)

	if _, err := orders.Place(ctx, ws, settings(), Private, cart, customer(), PayInvoice); err != nil {
		t.Fatalf("Place: %v", err)
	}
	// The same *Cart, which still lists its line.
	again, err := orders.Place(ctx, ws, settings(), Private, cart, customer(), PayInvoice)
	if !errors.Is(err, ErrCartEmpty) {
		t.Errorf("second Place = %v, %v; want ErrCartEmpty", again, err)
	}

	list, err := orders.List(ctx, ws, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Errorf("%d orders, want 1", len(list))
	}
	after, _ := products.Get(ctx, p.ID)
	if after.Stock == nil {
		t.Fatal("the stock is no longer counted")
	}
	if *after.Stock != 3 {
		t.Errorf("stock is %d, want 3", *after.Stock)
	}
}

// Several submits of one basket that all read it before any of them wrote: one
// order, and the stock goes down once.
func TestTwoPlacesOfOneCartAtOnceMakeOneOrder(t *testing.T) {
	orders, carts, products, ws := newOrders(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := seedProduct(t, products, ws, "hocker", StatusPublished, intp(20))
	cart := filled(t, carts, ws, p, 2)

	const submits = 6
	type result struct {
		submit int
		order  *Order
		err    error
	}
	results := make(chan result, submits)
	start := make(chan struct{})
	var ready sync.WaitGroup
	ready.Add(submits)
	for i := range submits {
		go func() {
			ready.Done()
			<-start
			order, err := orders.Place(ctx, ws, settings(), Private, cart, customer(), PayInvoice)
			results <- result{i, order, err}
		}()
	}
	ready.Wait()
	close(start)

	// A little past the context's deadline, so that a submit that honours it
	// still reports its error.
	deadline := time.After(12 * time.Second)
	pending := []int{0, 1, 2, 3, 4, 5}
	won, empty := 0, 0
	for range submits {
		select {
		case r := <-results:
			pending = slices.DeleteFunc(pending, func(i int) bool { return i == r.submit })
			switch {
			case r.err == nil && r.order != nil:
				won++
			case errors.Is(r.err, ErrCartEmpty):
				empty++
			default:
				t.Errorf("submit %d: unexpected result %v, %v", r.submit, r.order, r.err)
			}
		case <-deadline:
			t.Fatalf("submits %v did not return before the deadline", pending)
		}
	}
	if won != 1 || empty != submits-1 {
		t.Errorf("%d orders and %d ErrCartEmpty from %d submits; want 1 and %d", won, empty, submits, submits-1)
	}

	after, _ := products.Get(context.Background(), p.ID)
	if after.Stock == nil {
		t.Fatal("the stock is no longer counted")
	}
	if *after.Stock != 18 {
		t.Errorf("stock is %d, want 18", *after.Stock)
	}
	var mails int
	if err := products.DB.Read.QueryRow(`SELECT COUNT(*) FROM outbox`).Scan(&mails); err != nil {
		t.Fatal(err)
	}
	if mails != 0 {
		t.Errorf("Place queued %d mails; it queues none", mails)
	}
}

// What is ordered is what the basket holds when the order is written, not what
// it held when the caller read it.
func TestPlaceTakesTheBasketAsItIsInsideTheTransaction(t *testing.T) {
	orders, carts, products, ws := newOrders(t)
	ctx := context.Background()
	p := seedProduct(t, products, ws, "hocker", StatusPublished, intp(5)) // 49.00
	stale := filled(t, carts, ws, p, 1)
	if err := carts.SetQuantity(ctx, stale.ID, p.ID, 3); err != nil {
		t.Fatal(err)
	}

	set := settings()
	set.ShippingGross = 0
	order, err := orders.Place(ctx, ws, set, Private, stale, customer(), PayInvoice)
	if err != nil {
		t.Fatalf("Place: %v", err)
	}
	got, err := orders.ByNumber(ctx, ws, order.Number)
	if err != nil || got == nil {
		t.Fatalf("ByNumber: %v %v", got, err)
	}

	if len(got.Items) != 1 || got.Items[0].Quantity != 3 {
		t.Errorf("stored lines = %+v, want one line of 3", got.Items)
	}
	if len(order.Items) != 1 || order.Items[0].Quantity != 3 {
		t.Errorf("returned lines = %+v, want one line of 3", order.Items)
	}
	if got.Totals.TotalGross != 3*4900 || order.Totals.TotalGross != 3*4900 {
		t.Errorf("total is %d stored and %d returned, want %d", got.Totals.TotalGross, order.Totals.TotalGross, 3*4900)
	}
	after, _ := products.Get(ctx, p.ID)
	if after.Stock == nil {
		t.Fatal("the stock is no longer counted")
	}
	if *after.Stock != 2 {
		t.Errorf("stock is %d, want 2", *after.Stock)
	}
}

// A failed order must leave nothing behind — no number, no lines, no emptied
// basket.
func TestAFailedOrderLeavesNothingBehind(t *testing.T) {
	orders, carts, products, ws := newOrders(t)
	ctx := context.Background()
	ok := seedProduct(t, products, ws, "vorraetig", StatusPublished, intp(10))
	short := seedProduct(t, products, ws, "knapp", StatusPublished, intp(1))

	cart, _, _ := carts.Ensure(ctx, ws, "")
	if err := carts.Add(ctx, cart.ID, ok.ID, 2); err != nil {
		t.Fatal(err)
	}
	if err := carts.Add(ctx, cart.ID, short.ID, 1); err != nil {
		t.Fatal(err)
	}
	full, _ := carts.Get(ctx, ws, cart.Token)

	// Someone else takes the last one first.
	if _, err := products.AdjustStock(ctx, short.ID, -1); err != nil {
		t.Fatal(err)
	}

	if _, err := orders.Place(ctx, ws, settings(), Private, full, customer(), PayInvoice); err == nil {
		t.Fatal("the order went through although an article had run out")
	}

	list, _ := orders.List(ctx, ws, 10)
	if len(list) != 0 {
		t.Errorf("%d orders were written despite the failure", len(list))
	}
	// The available article must not have been reserved for an order that
	// never happened.
	after, _ := products.Get(ctx, ok.ID)
	if *after.Stock != 10 {
		t.Errorf("stock of the available article is %d, want 10 — it was reserved for nothing", *after.Stock)
	}
	again, _ := carts.Get(ctx, ws, cart.Token)
	if again.Empty() {
		t.Error("the basket was emptied although the order failed")
	}
}

// Order numbers count within the calendar year and never repeat.
func TestOrderNumbersCountWithinTheYear(t *testing.T) {
	orders, carts, products, ws := newOrders(t)
	ctx := context.Background()
	p := seedProduct(t, products, ws, "hocker", StatusPublished, nil)

	fixed := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	orders.now = func() time.Time { return fixed }

	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		o, err := orders.Place(ctx, ws, settings(), Private, filled(t, carts, ws, p, 1),
			customer(), PayInvoice)
		if err != nil {
			t.Fatalf("Place: %v", err)
		}
		if seen[o.Number] {
			t.Fatalf("order number %s was issued twice", o.Number)
		}
		seen[o.Number] = true
	}
	for _, want := range []string{"2026-0001", "2026-0002", "2026-0003"} {
		if !seen[want] {
			t.Errorf("missing order number %s; got %v", want, seen)
		}
	}

	// A new year starts at one again.
	orders.now = func() time.Time { return fixed.AddDate(1, 0, 0) }
	o, err := orders.Place(ctx, ws, settings(), Private, filled(t, carts, ws, p, 1),
		customer(), PayInvoice)
	if err != nil {
		t.Fatal(err)
	}
	if o.Number != "2027-0001" {
		t.Errorf("first order of the new year is %s, want 2027-0001", o.Number)
	}
}

// A late payment notice must not drag a shipped order backwards.
func TestPaymentNoticeDoesNotUndoAShippedOrder(t *testing.T) {
	orders, carts, products, ws := newOrders(t)
	ctx := context.Background()
	p := seedProduct(t, products, ws, "hocker", StatusPublished, nil)
	o, err := orders.Place(ctx, ws, settings(), Private, filled(t, carts, ws, p, 1),
		customer(), PayPayrexx)
	if err != nil {
		t.Fatal(err)
	}

	if err := orders.SetStatus(ctx, ws, o.ID, OrderShipped); err != nil {
		t.Fatal(err)
	}
	if err := orders.SetPayment(ctx, o.ID, PaymentPaid, "pr_123"); err != nil {
		t.Fatal(err)
	}

	got, _ := orders.ByNumber(ctx, ws, o.Number)
	if got.Status != OrderShipped {
		t.Errorf("status fell back to %q after a late payment notice", got.Status)
	}
	if got.PaymentStatus != PaymentPaid || got.PaymentReference != "pr_123" {
		t.Errorf("the payment was not recorded: %s / %s", got.PaymentStatus, got.PaymentReference)
	}
}

// The order's totals are the ones the customer was shown, and they add up.
func TestOrderTotalsMatchTheBasket(t *testing.T) {
	orders, carts, products, ws := newOrders(t)
	ctx := context.Background()
	p := seedProduct(t, products, ws, "hocker", StatusPublished, nil)
	cart := filled(t, carts, ws, p, 2)
	want := cart.Total(settings(), Private)

	o, err := orders.Place(ctx, ws, settings(), Private, cart, customer(), PayInvoice)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := orders.ByNumber(ctx, ws, o.Number)

	if got.Totals.TotalGross != want.TotalGross {
		t.Errorf("total %d, the basket said %d", got.Totals.TotalGross, want.TotalGross)
	}
	if got.Totals.TotalNet+got.Totals.TotalTax != got.Totals.TotalGross {
		t.Errorf("the stored total does not add up: %d + %d != %d",
			got.Totals.TotalNet, got.Totals.TotalTax, got.Totals.TotalGross)
	}
	var lines money.Amount
	for _, it := range got.Items {
		lines += it.LineGross
	}
	if lines != got.Totals.ItemsGross {
		t.Errorf("the lines sum to %d, the order says %d", lines, got.Totals.ItemsGross)
	}
}

// The confirmation link must not be countable: the token is random and the
// number opens nothing.
func TestOrderTokenIsUniqueAndTheNumberIsNotAToken(t *testing.T) {
	orders, carts, products, ws := newOrders(t)
	ctx := context.Background()
	p := seedProduct(t, products, ws, "hocker", StatusPublished, nil)

	a, err := orders.Place(ctx, ws, settings(), Private, filled(t, carts, ws, p, 1), customer(), PayInvoice)
	if err != nil {
		t.Fatalf("Place: %v", err)
	}
	b, err := orders.Place(ctx, ws, settings(), Private, filled(t, carts, ws, p, 1), customer(), PayInvoice)
	if err != nil {
		t.Fatalf("Place: %v", err)
	}
	if !validToken(a.Token) || !validToken(b.Token) {
		t.Fatalf("tokens %q, %q are not 32 hex characters", a.Token, b.Token)
	}
	if a.Token == b.Token {
		t.Error("two orders share a token")
	}

	got, err := orders.ByToken(ctx, ws, a.Token)
	if err != nil || got == nil || got.Number != a.Number || got.Token != a.Token {
		t.Fatalf("ByToken = %+v, %v", got, err)
	}
	if len(got.Items) != 1 {
		t.Errorf("%d lines, want 1", len(got.Items))
	}

	for _, bad := range []string{a.Number, "", strings.ToUpper(a.Token), a.Token + "0", "0123456789abcdef0123456789abcdef"} {
		if o, err := orders.ByToken(ctx, ws, bad); err != nil || o != nil {
			t.Errorf("ByToken(%q) = %v, %v; want nil", bad, o, err)
		}
	}
	if o, _ := orders.ByToken(ctx, ws+1000, a.Token); o != nil {
		t.Error("a token opened an order of another website")
	}
}

// An erased order says so, and until when it is kept: the
// order screens read both from the row.
func TestAnErasedOrderReadsItsDates(t *testing.T) {
	orders, carts, products, ws := newOrders(t)
	ctx := context.Background()
	p := seedProduct(t, products, ws, "hocker", StatusPublished, nil)
	erased, err := orders.Place(ctx, ws, settings(), Private, filled(t, carts, ws, p, 1), customer(), PayInvoice)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := orders.Place(ctx, ws, settings(), Private, filled(t, carts, ws, p, 1), customer(), PayInvoice)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := products.DB.Write.Exec(`UPDATE orders SET erased_at = '2026-11-14T10:00:00Z',
		retain_until = '2035-01-01T00:00:00Z' WHERE id = $1`, erased.ID); err != nil {
		t.Fatal(err)
	}

	got, err := orders.ByNumber(ctx, ws, erased.Number)
	if err != nil || got == nil {
		t.Fatalf("ByNumber: %v %v", got, err)
	}
	if got.ErasedAt == nil || !got.ErasedAt.Equal(time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("ErasedAt = %v, want 2026-11-14 10:00 UTC", got.ErasedAt)
	}
	if got.RetainUntil == nil || !got.RetainUntil.Equal(time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("RetainUntil = %v, want 2035-01-01", got.RetainUntil)
	}

	list, err := orders.List(ctx, ws, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range list {
		if o.ID == kept.ID && (o.ErasedAt != nil || o.RetainUntil != nil) {
			t.Errorf("a normal order reads as erased: %v %v", o.ErasedAt, o.RetainUntil)
		}
	}
}

// A hook runs inside the order's transaction: what it refuses is not placed.
func TestAHookErrorLeavesNothingBehind(t *testing.T) {
	orders, carts, products, ws := newOrders(t)
	ctx := context.Background()
	p := seedProduct(t, products, ws, "hocker", StatusPublished, intp(5))
	cart := filled(t, carts, ws, p, 2)

	refused := errors.New("refused by the hook")
	var seen int
	hook := func(_ context.Context, _ *sql.Tx, o *Order) error {
		seen = len(o.Items)
		return refused
	}
	order, err := orders.Place(ctx, ws, settings(), Private, cart, customer(), PayInvoice, hook)
	if !errors.Is(err, refused) {
		t.Errorf("Place = %v, %v; want the hook's error", order, err)
	}
	if seen != 1 {
		t.Errorf("the hook saw %d lines, want the order's 1", seen)
	}

	list, err := orders.List(ctx, ws, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Errorf("%d orders, want none", len(list))
	}
	after, err := products.Get(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Stock == nil || *after.Stock != 5 {
		t.Errorf("stock is %v, want 5", after.Stock)
	}
	left, err := carts.Get(ctx, ws, cart.Token)
	if err != nil {
		t.Fatal(err)
	}
	if left == nil || len(left.Items) != 1 {
		t.Errorf("the basket lost its line: %+v", left)
	}
}
