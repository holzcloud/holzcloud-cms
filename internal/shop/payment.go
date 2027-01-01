// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package shop

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/payrexx"
)

// How long an unpaid online order keeps its goods.
const (
	// PaymentHold is how long an online order waits for its money before the
	// job asks the provider and cancels it.
	PaymentHold = 24 * time.Hour
	// PaymentHoldUnchecked is how long it waits when the provider cannot be
	// asked: an outage must not cancel what may be paid, and no order may hold
	// stock for ever.
	PaymentHoldUnchecked = 7 * 24 * time.Hour
)

// CheckGatewayMoney says whether the money a gateway names is the money the
// order asks for, amount and currency. Everything that records a payment as
// made asks here first.
//
// The amount is checked, not assumed. A gateway confirmed over one franc must
// never settle an order of five thousand — and that is not a hypothetical, it
// is what an attacker who can create gateways on their own account would try
// first. An answer that names no currency is judged by its amount.
func CheckGatewayMoney(order *Order, gw *payrexx.Gateway) error {
	if gw.Amount != int64(order.Totals.TotalGross) {
		return errors.New("payment amount does not match the order")
	}
	if gw.Currency != "" && !strings.EqualFold(gw.Currency, order.Currency) {
		return errors.New("payment currency does not match the order")
	}
	return nil
}

// ApplyGateway writes a provider's verdict onto an order. The webhook, the
// return page and the expiry job all come through here.
func (s *OrderStore) ApplyGateway(ctx context.Context, order *Order, gw *payrexx.Gateway) error {
	// Only an order that is still waiting for money, or whose attempt failed
	// and may be retried, takes a verdict. A refund recorded by hand, or a
	// payment already settled, must not be rewritten by a late or replayed
	// notification.
	if order.PaymentStatus != PaymentOpen && order.PaymentStatus != PaymentFailed {
		slog.Warn("payment verdict for an order that is not awaiting payment",
			"order", order.Number, "status", order.PaymentStatus)
		return nil
	}
	// The gateway must be the one this order was sent to. The webhook finds the
	// order by the reference the gateway carries, and anyone who can create a
	// gateway on their own account can put any order number there.
	if strconv.FormatInt(gw.ID, 10) != order.PaymentReference {
		slog.Error("payment gateway is not the one recorded for the order",
			"order", order.Number, "gateway", gw.ID, "recorded", order.PaymentReference)
		return nil
	}

	switch {
	case gw.Paid():
		if err := CheckGatewayMoney(order, gw); err != nil {
			slog.Error(err.Error(), "order", order.Number,
				"paid", gw.Amount, "paid_currency", gw.Currency,
				"due", int64(order.Totals.TotalGross), "due_currency", order.Currency)
			return nil
		}
		return s.SetPayment(ctx, order.ID, PaymentPaid, order.PaymentReference)

	case gw.Failed():
		// The order stays. A failed payment is a customer who may try again,
		// and deleting their order is the one thing that makes that impossible.
		// Only its goods go back into stock.
		return s.SetPayment(ctx, order.ID, PaymentFailed, order.PaymentReference)
	}

	// Waiting, authorised, reserved: nothing has arrived yet.
	return nil
}

// ExpireUnpaid cancels the online orders nobody paid within PaymentHold, puts
// their goods back into stock and says how many it cancelled.
//
// The provider is asked first. Money that arrived is recorded instead, money it
// holds leaves the order alone, and when it cannot be asked the order waits
// until PaymentHoldUnchecked. The payment stays open, so the return page, the
// webhook and the operator's check can still settle it later.
//
// Invoice and prepayment orders, orders that are paid, dispatched or whose
// payment failed, and orders written before their stock was recorded are never
// touched.
func (s *OrderStore) ExpireUnpaid(ctx context.Context, payments *payrexx.Client) (int, error) {
	now := s.clock()
	due, err := s.unpaid(ctx, now.Add(-PaymentHold))
	if err != nil {
		return 0, fmt.Errorf("list unpaid orders: %w", err)
	}

	var expired int
	var failed []error
	for _, order := range due {
		if ctx.Err() != nil {
			break
		}
		done, err := s.settleUnpaid(ctx, payments, order, now)
		if err != nil {
			failed = append(failed, fmt.Errorf("order %s: %w", order.Number, err))
		}
		if done {
			expired++
		}
	}
	return expired, errors.Join(append(failed, ctx.Err())...)
}

// unpaid reads the online orders still waiting for money that nothing has
// changed since before, oldest first and without their lines. The rows are
// closed before the caller asks the provider about any of them.
func (s *OrderStore) unpaid(ctx context.Context, before time.Time) ([]*Order, error) {
	rows, err := s.carts.DB.Read.QueryContext(ctx,
		`SELECT `+orderColumns+` FROM orders
		 WHERE payment_method = $1 AND status = $2 AND payment_status = $3 AND updated_at < $4
		   AND stock_recorded = 1
		 ORDER BY updated_at, id`,
		PayPayrexx, OrderNew, PaymentOpen, before.Format(timeLayout))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Order
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// settleUnpaid decides about one order that is due, and reports whether it
// cancelled it. No transaction is open while the provider is asked.
func (s *OrderStore) settleUnpaid(ctx context.Context, payments *payrexx.Client,
	order *Order, now time.Time) (bool, error) {

	// No gateway was ever created, so there is nothing to ask about.
	if order.PaymentReference == "" {
		return s.expire(ctx, order.ID, now)
	}

	gw, err := askGateway(ctx, payments, order.PaymentReference)
	if err != nil {
		if ctx.Err() != nil || order.UpdatedAt.After(now.Add(-PaymentHoldUnchecked)) {
			return false, nil
		}
		slog.Warn("cancelling an unpaid order the provider could not be asked about",
			"order", order.Number, "err", err)
		return s.expire(ctx, order.ID, now)
	}

	switch {
	case gw.Paid(), gw.Failed():
		return false, s.ApplyGateway(ctx, order, gw)
	case gw.Status == payrexx.StatusWaiting:
		return s.expire(ctx, order.ID, now)
	}
	slog.Warn("unpaid order left as it is, the provider reports neither waiting nor paid",
		"order", order.Number, "state", gw.Status)
	return false, nil
}

// askGateway reads the gateway a payment reference names.
func askGateway(ctx context.Context, payments *payrexx.Client, reference string) (*payrexx.Gateway, error) {
	if !payments.Configured() {
		return nil, errors.New("no payment provider is set up")
	}
	id, err := strconv.ParseInt(reference, 10, 64)
	if err != nil {
		return nil, errors.New("the payment reference is unreadable")
	}
	return payments.GetGateway(ctx, id)
}

// expire cancels one unpaid order and returns its goods. The conditions stand
// in the UPDATE, so an order somebody paid, moved or reopened since it was read
// is not touched and not counted.
func (s *OrderStore) expire(ctx context.Context, orderID int64, now time.Time) (bool, error) {
	tx, err := s.carts.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin expiry: %w", err)
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx,
		`UPDATE orders SET status = $1, expired_at = $2, updated_at = $2
		 WHERE id = $3 AND status = $4 AND payment_status = $5 AND payment_method = $6
		   AND updated_at < $7 AND stock_recorded = 1`,
		OrderCancelled, now.Format(timeLayout), orderID, OrderNew, PaymentOpen, PayPayrexx,
		now.Add(-PaymentHold).Format(timeLayout))
	if err != nil {
		return false, fmt.Errorf("expire order: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if err := returnStock(ctx, tx, orderID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit expiry: %w", err)
	}
	return true, nil
}
