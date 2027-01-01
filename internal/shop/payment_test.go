// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/payrexx"
)

// placedAt is when the orders of these tests are placed.
var placedAt = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

// standIn answers Gateway reads the way the provider would.
type standIn struct {
	status   string
	amount   int64
	calls    int
	failing  map[int64]bool // gateway ids it answers 500 for
	whenRead func()         // runs before the answer goes out
}

func (p *standIn) client(t *testing.T) *payrexx.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.calls++
		var id int64
		for _, part := range strings.Split(r.URL.Path, "/") {
			if n, err := strconv.ParseInt(part, 10, 64); err == nil {
				id = n
			}
		}
		if p.whenRead != nil {
			p.whenRead()
		}
		if p.failing[id] {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"status":"success","data":[{"id":%d,"status":%q,"amount":%d,"currency":"CHF"}]}`,
			id, p.status, p.amount)
	}))
	t.Cleanup(srv.Close)
	return &payrexx.Client{Instance: "example", Secret: "geheim", BaseURL: srv.URL}
}

// onlineOrder is an order of two, placed at placedAt and sent to the gateway
// with the given reference.
func (s *stockShop) onlineOrder(reference string) *Order {
	s.t.Helper()
	s.orders.now = func() time.Time { return placedAt }
	o := s.place(s.p, 2)
	if reference != "" {
		if err := s.orders.SetPayment(context.Background(), o.ID, PaymentOpen, reference); err != nil {
			s.t.Fatal(err)
		}
	}
	return o
}

func (s *stockShop) expire(ctx context.Context, age time.Duration, c *payrexx.Client) int {
	s.t.Helper()
	s.orders.now = func() time.Time { return placedAt.Add(age) }
	n, err := s.orders.ExpireUnpaid(ctx, c)
	if err != nil && ctx.Err() == nil {
		s.t.Fatalf("ExpireUnpaid: %v", err)
	}
	return n
}

func (s *stockShop) read(o *Order) *Order {
	s.t.Helper()
	got, err := s.orders.ByNumber(context.Background(), s.ws, o.Number)
	if err != nil || got == nil {
		s.t.Fatalf("read order: %v", err)
	}
	return got
}

const day = 24 * time.Hour

func TestAnUnpaidOnlineOrderExpiresAfterADay(t *testing.T) {
	s := newStockShop(t)
	o := s.onlineOrder("4711")
	p := &standIn{status: payrexx.StatusWaiting}
	c := p.client(t)

	if n := s.expire(context.Background(), 25*time.Hour, c); n != 1 {
		t.Fatalf("%d orders cancelled, want 1", n)
	}
	s.wantStock(s.p, 5, "expired")
	s.wantOrder(o, OrderCancelled, PaymentOpen, "expired")
	if got := s.read(o); got.ExpiredAt == nil || !got.ExpiredAt.Equal(placedAt.Add(25*time.Hour)) {
		t.Errorf("expired_at = %v", got.ExpiredAt)
	}
	if n := s.expire(context.Background(), 26*time.Hour, c); n != 0 {
		t.Errorf("a second run cancelled %d orders", n)
	}
	s.wantStock(s.p, 5, "second run")
}

func TestAYoungOrderIsNotAskedAbout(t *testing.T) {
	s := newStockShop(t)
	o := s.onlineOrder("4711")
	p := &standIn{status: payrexx.StatusWaiting}

	if n := s.expire(context.Background(), 23*time.Hour, p.client(t)); n != 0 || p.calls != 0 {
		t.Errorf("cancelled %d, asked %d times; want neither", n, p.calls)
	}
	s.wantStock(s.p, 3, "23 hours")
	s.wantOrder(o, OrderNew, PaymentOpen, "23 hours")
}

func TestTheProviderIsAskedBeforeExpiring(t *testing.T) {
	cases := []struct {
		name, answer  string
		amountOff     int64
		status, money string
		stock         int
	}{
		{"confirmed", payrexx.StatusConfirmed, 0, OrderPaid, PaymentPaid, 3},
		{"confirmed over another amount", payrexx.StatusConfirmed, -100, OrderNew, PaymentOpen, 3},
		{"authorized", payrexx.StatusAuthorized, 0, OrderNew, PaymentOpen, 3},
		{"reserved", payrexx.StatusReserved, 0, OrderNew, PaymentOpen, 3},
		{"unknown state", "something-new", 0, OrderNew, PaymentOpen, 3},
		{"cancelled", payrexx.StatusCancelled, 0, OrderNew, PaymentFailed, 5},
		{"declined", payrexx.StatusDeclined, 0, OrderNew, PaymentFailed, 5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newStockShop(t)
			o := s.onlineOrder("4711")
			p := &standIn{status: c.answer, amount: int64(o.Totals.TotalGross) + c.amountOff}

			if n := s.expire(context.Background(), 8*day, p.client(t)); n != 0 {
				t.Errorf("%d orders cancelled, want 0", n)
			}
			s.wantStock(s.p, c.stock, c.name)
			s.wantOrder(o, c.status, c.money, c.name)
		})
	}
}

func TestAProviderThatCannotBeAskedIsWaitedForSevenDays(t *testing.T) {
	clients := map[string]func(t *testing.T) *payrexx.Client{
		"answers 500": func(t *testing.T) *payrexx.Client {
			return (&standIn{failing: map[int64]bool{4711: true}}).client(t)
		},
		"not configured": func(*testing.T) *payrexx.Client { return &payrexx.Client{} },
		"absent":         func(*testing.T) *payrexx.Client { return nil },
	}
	for name, client := range clients {
		t.Run(name, func(t *testing.T) {
			s := newStockShop(t)
			o := s.onlineOrder("4711")
			c := client(t)

			if n := s.expire(context.Background(), 25*time.Hour, c); n != 0 {
				t.Errorf("at 25 hours %d orders cancelled, want 0", n)
			}
			s.wantOrder(o, OrderNew, PaymentOpen, "25 hours")
			if n := s.expire(context.Background(), 8*day, c); n != 1 {
				t.Errorf("at 8 days %d orders cancelled, want 1", n)
			}
			s.wantOrder(o, OrderCancelled, PaymentOpen, "8 days")
			s.wantStock(s.p, 5, "8 days")
		})
	}
}

func TestAnOrderWithoutAGatewayExpiresUnasked(t *testing.T) {
	s := newStockShop(t)
	o := s.onlineOrder("")
	p := &standIn{status: payrexx.StatusConfirmed}

	if n := s.expire(context.Background(), 25*time.Hour, p.client(t)); n != 1 || p.calls != 0 {
		t.Errorf("cancelled %d, asked %d times; want 1 and 0", n, p.calls)
	}
	s.wantOrder(o, OrderCancelled, PaymentOpen, "no reference")
	s.wantStock(s.p, 5, "no reference")
}

func TestOrdersThatAreOrMayBePaidNeverExpire(t *testing.T) {
	cases := []struct {
		name, method, move, status string
	}{
		{"invoice", PayInvoice, "", OrderNew},
		{"prepayment", PayPrepay, "", OrderNew},
		{"online, marked paid", PayPayrexx, OrderPaid, OrderPaid},
		{"online, dispatched", PayPayrexx, OrderShipped, OrderShipped},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newStockShop(t)
			s.orders.now = func() time.Time { return placedAt }
			o, err := s.orders.Place(context.Background(), s.ws, settings(), Private,
				filled(t, s.carts, s.ws, s.p, 2), customer(), c.method)
			if err != nil {
				t.Fatal(err)
			}
			if c.move != "" {
				s.status(o, c.move)
			}
			p := &standIn{status: payrexx.StatusWaiting}

			if n := s.expire(context.Background(), 30*day, p.client(t)); n != 0 || p.calls != 0 {
				t.Errorf("cancelled %d, asked %d times; want neither", n, p.calls)
			}
			s.wantOrder(o, c.status, PaymentOpen, c.name)
			s.wantStock(s.p, 3, c.name)
		})
	}
}

// The webhook may record the money between the question and the answer.
func TestAPaymentRecordedWhileAskingKeepsTheOrder(t *testing.T) {
	s := newStockShop(t)
	o := s.onlineOrder("4711")
	p := &standIn{status: payrexx.StatusWaiting, whenRead: func() {
		if err := s.orders.SetPayment(context.Background(), o.ID, PaymentPaid, "4711"); err != nil {
			t.Error(err)
		}
	}}

	if n := s.expire(context.Background(), 8*day, p.client(t)); n != 0 {
		t.Errorf("%d orders cancelled, want 0", n)
	}
	s.wantOrder(o, OrderPaid, PaymentPaid, "paid while asking")
	s.wantStock(s.p, 3, "paid while asking")
}

func TestAShutdownExpiresNothing(t *testing.T) {
	t.Run("before the run", func(t *testing.T) {
		s := newStockShop(t)
		o := s.onlineOrder("4711")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if n := s.expire(ctx, 8*day, (&standIn{status: payrexx.StatusWaiting}).client(t)); n != 0 {
			t.Errorf("%d orders cancelled", n)
		}
		s.wantOrder(o, OrderNew, PaymentOpen, "cancelled context")
	})
	t.Run("while asking", func(t *testing.T) {
		s := newStockShop(t)
		o := s.onlineOrder("4711")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		p := &standIn{status: payrexx.StatusWaiting, whenRead: func() {
			cancel()
			// Long enough for the client to give up before an answer is there.
			time.Sleep(100 * time.Millisecond)
		}}
		if n := s.expire(ctx, 8*day, p.client(t)); n != 0 {
			t.Errorf("%d orders cancelled", n)
		}
		s.wantOrder(o, OrderNew, PaymentOpen, "cancelled while asking")
		s.wantStock(s.p, 3, "cancelled while asking")
	})
}

func TestOneFailingOrderDoesNotStopTheNext(t *testing.T) {
	s := newStockShop(t)
	first := s.onlineOrder("1")
	second := s.onlineOrder("2")
	p := &standIn{status: payrexx.StatusWaiting, failing: map[int64]bool{1: true}}

	if n := s.expire(context.Background(), 25*time.Hour, p.client(t)); n != 1 {
		t.Errorf("%d orders cancelled, want 1", n)
	}
	s.wantOrder(first, OrderNew, PaymentOpen, "the one the provider fails on")
	s.wantOrder(second, OrderCancelled, PaymentOpen, "the next one")
	s.wantStock(s.p, 3, "one of two expired")
}

// An order a person took up again gets a new period.
func TestAReopenedOrderGetsANewPeriod(t *testing.T) {
	s := newStockShop(t)
	o := s.onlineOrder("4711")
	p := &standIn{status: payrexx.StatusWaiting}
	c := p.client(t)
	s.expire(context.Background(), 25*time.Hour, c)
	s.status(o, OrderNew)
	s.wantStock(s.p, 3, "reopened")

	if n := s.expire(context.Background(), 48*time.Hour, c); n != 0 {
		t.Errorf("%d orders cancelled 23 hours after it was reopened", n)
	}
	if n := s.expire(context.Background(), 50*time.Hour, c); n != 1 {
		t.Errorf("%d orders cancelled a day after it was reopened, want 1", n)
	}
}

// Money for an expired order brings it back, and the note that the job
// cancelled it goes away.
func TestMoneyForAnExpiredOrderBringsItBack(t *testing.T) {
	for _, soldOut := range []bool{false, true} {
		t.Run(fmt.Sprintf("sold out %v", soldOut), func(t *testing.T) {
			s := newStockShop(t)
			o := s.onlineOrder("4711")
			s.expire(context.Background(), 25*time.Hour, (&standIn{status: payrexx.StatusWaiting}).client(t))

			want, stock := OrderPaid, 3
			if soldOut {
				s.setStock(s.p, intp(1))
				want, stock = OrderNew, 1
			}
			gw := &payrexx.Gateway{ID: 4711, Status: payrexx.StatusConfirmed,
				Amount: int64(o.Totals.TotalGross), Currency: o.Currency}
			if err := s.orders.ApplyGateway(context.Background(), s.read(o), gw); err != nil {
				t.Fatalf("ApplyGateway: %v", err)
			}
			s.wantOrder(o, want, PaymentPaid, "money arrived")
			s.wantStock(s.p, stock, "money arrived")
			if got := s.read(o); got.ExpiredAt != nil {
				t.Errorf("expired_at = %v, want none", got.ExpiredAt)
			}
		})
	}
}

// An order written before its stock was recorded is left to the operator,
// however old it is: its money may have arrived without the order saying so.
func TestAnOrderFromBeforeNeverExpires(t *testing.T) {
	s := newStockShop(t)
	o := s.onlineOrder("4711")
	for _, q := range []string{
		`UPDATE orders SET stock_held = 0, stock_recorded = 0 WHERE id = $1`,
		`UPDATE order_items SET stock_taken = 0 WHERE order_id = $1`,
	} {
		if _, err := s.products.DB.Write.Exec(q, o.ID); err != nil {
			t.Fatal(err)
		}
	}
	p := &standIn{status: payrexx.StatusWaiting}

	if n := s.expire(context.Background(), 365*day, p.client(t)); n != 0 || p.calls != 0 {
		t.Errorf("cancelled %d, asked %d times; want neither", n, p.calls)
	}
	// The UPDATE refuses it too, should a caller come by another road.
	done, err := s.orders.expire(context.Background(), o.ID, placedAt.Add(365*day))
	if err != nil || done {
		t.Errorf("expire = %v, %v; want the order left alone", done, err)
	}
	s.status(o, OrderCancelled)
	s.wantStock(s.p, 3, "cancelled by hand")
}
