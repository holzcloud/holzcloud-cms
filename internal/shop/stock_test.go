// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// stockShop is one shop with an article of which five are in stock.
type stockShop struct {
	t        *testing.T
	orders   *OrderStore
	carts    *CartStore
	products *Store
	ws       int64
	p        *Product
}

func newStockShop(t *testing.T) *stockShop {
	t.Helper()
	orders, carts, products, ws := newOrders(t)
	return &stockShop{t: t, orders: orders, carts: carts, products: products, ws: ws,
		p: seedProduct(t, products, ws, "hocker", StatusPublished, intp(5))}
}

// place orders qty of the article.
func (s *stockShop) place(p *Product, qty int) *Order {
	s.t.Helper()
	order, err := s.orders.Place(context.Background(), s.ws, settings(), Private,
		filled(s.t, s.carts, s.ws, p, qty), customer(), PayPayrexx)
	if err != nil {
		s.t.Fatalf("Place: %v", err)
	}
	return order
}

func (s *stockShop) stock(p *Product) *int {
	s.t.Helper()
	got, err := s.products.Get(context.Background(), p.ID)
	if err != nil || got == nil {
		s.t.Fatalf("read product: %v", err)
	}
	return got.Stock
}

func (s *stockShop) wantStock(p *Product, want int, when string) {
	s.t.Helper()
	got := s.stock(p)
	if got == nil {
		s.t.Fatalf("%s: stock is not tracked, want %d", when, want)
	}
	if *got != want {
		s.t.Errorf("%s: stock = %d, want %d", when, *got, want)
	}
}

// setStock changes the stock as the operator does on the product screen.
func (s *stockShop) setStock(p *Product, stock *int) {
	s.t.Helper()
	p.Stock = stock
	if err := s.products.Update(context.Background(), s.ws, p); err != nil {
		s.t.Fatalf("Update: %v", err)
	}
}

func (s *stockShop) status(o *Order, status string) {
	s.t.Helper()
	if err := s.orders.SetStatus(context.Background(), s.ws, o.ID, status); err != nil {
		s.t.Fatalf("SetStatus(%s): %v", status, err)
	}
}

func (s *stockShop) payment(o *Order, state string) {
	s.t.Helper()
	if err := s.orders.SetPayment(context.Background(), o.ID, state, "4711"); err != nil {
		s.t.Fatalf("SetPayment(%s): %v", state, err)
	}
}

func (s *stockShop) wantOrder(o *Order, status, payment, when string) {
	s.t.Helper()
	got, err := s.orders.ByNumber(context.Background(), s.ws, o.Number)
	if err != nil || got == nil {
		s.t.Fatalf("%s: read order: %v", when, err)
	}
	if got.Status != status || got.PaymentStatus != payment {
		s.t.Errorf("%s: status %q and payment %q, want %q and %q",
			when, got.Status, got.PaymentStatus, status, payment)
	}
}

func TestCancellingReturnsTheStockOnce(t *testing.T) {
	s := newStockShop(t)
	o := s.place(s.p, 2)
	s.wantStock(s.p, 3, "placed")

	s.status(o, OrderCancelled)
	s.wantStock(s.p, 5, "cancelled")
	s.status(o, OrderCancelled)
	s.wantStock(s.p, 5, "cancelled twice")
}

func TestParallelCancelsReturnTheStockOnce(t *testing.T) {
	s := newStockShop(t)
	o := s.place(s.p, 2)

	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = s.orders.SetStatus(context.Background(), s.ws, o.ID, OrderCancelled)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("SetStatus: %v", err)
		}
	}
	s.wantStock(s.p, 5, "eight cancels at once")
}

func TestAFailedPaymentReturnsTheStockOnce(t *testing.T) {
	s := newStockShop(t)
	o := s.place(s.p, 2)

	s.payment(o, PaymentFailed)
	s.wantStock(s.p, 5, "payment failed")
	s.wantOrder(o, OrderNew, PaymentFailed, "payment failed")
	s.payment(o, PaymentFailed)
	s.wantStock(s.p, 5, "failed twice")
	s.status(o, OrderCancelled)
	s.wantStock(s.p, 5, "cancelled afterwards")
}

func TestAFailedPaymentKeepsTheStockOfAnOrderAPersonMoved(t *testing.T) {
	for _, status := range []string{OrderPaid, OrderShipped} {
		t.Run(status, func(t *testing.T) {
			s := newStockShop(t)
			o := s.place(s.p, 2)
			s.status(o, status)
			s.payment(o, PaymentFailed)
			s.wantStock(s.p, 3, "failed after "+status)
			s.wantOrder(o, status, PaymentFailed, "failed after "+status)
		})
	}
}

func TestAnUntrackedLineNeverReturnsAnything(t *testing.T) {
	s := newStockShop(t)
	free := seedProduct(t, s.products, s.ws, "tisch", StatusPublished, nil)

	o := s.place(free, 2)
	s.status(o, OrderCancelled)
	if got := s.stock(free); got != nil {
		t.Errorf("an untracked product got a stock of %d", *got)
	}

	later := s.place(free, 2)
	s.setStock(free, intp(4))
	s.status(later, OrderCancelled)
	s.wantStock(free, 4, "tracked only after the order")
}

func TestCancellingAfterTheProductWasDeletedSucceeds(t *testing.T) {
	s := newStockShop(t)
	o := s.place(s.p, 2)
	if err := s.products.Delete(context.Background(), s.ws, s.p.ID); err != nil {
		t.Fatal(err)
	}
	s.status(o, OrderCancelled)
	s.wantOrder(o, OrderCancelled, PaymentOpen, "product deleted")
	// And taking it up again has nothing left to take.
	s.status(o, OrderNew)
	s.wantOrder(o, OrderNew, PaymentOpen, "product deleted, reopened")
}

func TestLeavingCancelledTakesTheStockAgain(t *testing.T) {
	for _, status := range []string{OrderNew, OrderPaid, OrderShipped} {
		t.Run(status, func(t *testing.T) {
			s := newStockShop(t)
			o := s.place(s.p, 2)
			s.status(o, OrderCancelled)
			s.status(o, status)
			s.wantStock(s.p, 3, "cancelled, then "+status)
			s.status(o, status)
			s.wantStock(s.p, 3, status+" saved twice")
		})
		t.Run(status+" sold out", func(t *testing.T) {
			s := newStockShop(t)
			o := s.place(s.p, 2)
			s.status(o, OrderCancelled)
			s.setStock(s.p, intp(1))

			err := s.orders.SetStatus(context.Background(), s.ws, o.ID, status)
			var out ErrOutOfStock
			if !errors.As(err, &out) || out.Title != "hocker" {
				t.Fatalf("SetStatus(%s) = %v, want ErrOutOfStock naming the article", status, err)
			}
			s.wantStock(s.p, 1, "refused")
			s.wantOrder(o, OrderCancelled, PaymentOpen, "refused")
		})
	}
}

// Saving "new" on an order that is new already is no move, so it takes nothing,
// not even from an order whose goods went back with a failed payment.
func TestSavingNewAgainTakesNothing(t *testing.T) {
	s := newStockShop(t)
	o := s.place(s.p, 2)
	s.payment(o, PaymentFailed)
	s.status(o, OrderNew)
	s.wantStock(s.p, 5, "new saved again")
}

func TestOneShortArticleTakesNothingFromTheOthers(t *testing.T) {
	s := newStockShop(t)
	ctx := context.Background()
	second := seedProduct(t, s.products, s.ws, "bank", StatusPublished, intp(5))

	cart := filled(t, s.carts, s.ws, s.p, 2)
	if err := s.carts.Add(ctx, cart.ID, second.ID, 2); err != nil {
		t.Fatal(err)
	}
	cart, err := s.carts.Get(ctx, s.ws, cart.Token)
	if err != nil {
		t.Fatal(err)
	}
	o, err := s.orders.Place(ctx, s.ws, settings(), Private, cart, customer(), PayInvoice)
	if err != nil {
		t.Fatal(err)
	}
	s.status(o, OrderCancelled)
	s.wantStock(s.p, 5, "cancelled")
	s.wantStock(second, 5, "cancelled")
	s.setStock(second, intp(1))

	var out ErrOutOfStock
	if err := s.orders.SetStatus(ctx, s.ws, o.ID, OrderPaid); !errors.As(err, &out) || out.Title != "bank" {
		t.Fatalf("SetStatus = %v, want ErrOutOfStock naming the short article", err)
	}
	s.wantStock(s.p, 5, "the article there is enough of")
	s.wantStock(second, 1, "the short article")
}

func TestPayingAfterAFailureTakesTheStockAgain(t *testing.T) {
	s := newStockShop(t)
	o := s.place(s.p, 2)
	s.payment(o, PaymentFailed)
	s.payment(o, PaymentPaid)
	s.wantStock(s.p, 3, "failed, then paid")
	s.wantOrder(o, OrderPaid, PaymentPaid, "failed, then paid")
}

func TestPayingAfterTheGoodsSoldOutRecordsTheMoney(t *testing.T) {
	s := newStockShop(t)
	o := s.place(s.p, 2)
	s.payment(o, PaymentFailed)
	s.setStock(s.p, intp(0))
	s.payment(o, PaymentPaid)
	s.wantStock(s.p, 0, "sold out meanwhile")
	s.wantOrder(o, OrderNew, PaymentPaid, "sold out meanwhile")
}

func TestPayingAnOrderAPersonCancelledTakesNothing(t *testing.T) {
	s := newStockShop(t)
	o := s.place(s.p, 2)
	s.status(o, OrderCancelled)
	s.payment(o, PaymentPaid)
	s.wantStock(s.p, 5, "cancelled, then paid")
	s.wantOrder(o, OrderCancelled, PaymentPaid, "cancelled, then paid")
}

func TestASettledPaymentIsNotOverwritten(t *testing.T) {
	cases := []struct {
		first, then, want string
		stock             int
		status            string
	}{
		{PaymentPaid, PaymentOpen, PaymentPaid, 3, OrderPaid},
		{PaymentPaid, PaymentFailed, PaymentPaid, 3, OrderPaid},
		{PaymentPaid, PaymentPaid, PaymentPaid, 3, OrderPaid},
		{PaymentRefunded, PaymentOpen, PaymentRefunded, 3, OrderNew},
		{PaymentRefunded, PaymentFailed, PaymentRefunded, 3, OrderNew},
		{PaymentRefunded, PaymentPaid, PaymentRefunded, 3, OrderNew},
		{PaymentPaid, PaymentRefunded, PaymentRefunded, 3, OrderPaid},
	}
	for _, c := range cases {
		t.Run(c.first+" then "+c.then, func(t *testing.T) {
			s := newStockShop(t)
			o := s.place(s.p, 2)
			s.payment(o, c.first)
			s.payment(o, c.then)
			s.wantStock(s.p, c.stock, "after "+c.then)
			s.wantOrder(o, c.status, c.want, "after "+c.then)
		})
	}
}

func TestAStatusFromAnotherWebsiteChangesNothing(t *testing.T) {
	s := newStockShop(t)
	o := s.place(s.p, 2)
	other := newSecondWebsite(t, s.products)
	if err := s.orders.SetStatus(context.Background(), other, o.ID, OrderCancelled); err != nil {
		t.Fatal(err)
	}
	s.wantStock(s.p, 3, "foreign website")
	s.wantOrder(o, OrderNew, PaymentOpen, "foreign website")
}
