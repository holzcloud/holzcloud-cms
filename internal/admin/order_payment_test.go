// SPDX-FileCopyrightText: 2027 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/payrexx"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
)

// Asking the provider again records a payment only for the order's own money:
// the same figure in another currency is not it.
func TestTheRecheckComparesTheCurrencyToo(t *testing.T) {
	for currency, want := range map[string]string{
		"EUR": shop.PaymentOpen,
		"chf": shop.PaymentPaid,
	} {
		t.Run(currency, func(t *testing.T) {
			f := newOrderScopeFixture(t)
			ctx := context.Background()
			order, _ := stockOrder(t, f)
			orders := shop.NewOrderStore(shop.NewCartStore(shop.NewStore(f.db)))
			if err := orders.SetPayment(ctx, order.ID, shop.PaymentOpen, "4711"); err != nil {
				t.Fatal(err)
			}
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, fmt.Sprintf(
					`{"status":"success","data":[{"id":4711,"status":"confirmed","amount":%d,"currency":%q}]}`,
					int64(order.Totals.TotalGross), currency))
			}))
			defer provider.Close()
			f.handler.SetPayments(&payrexx.Client{Instance: "example", Secret: "geheim", BaseURL: provider.URL})

			_, err := f.handler.OpRecheckPayment(ctx, f.siteA.ID, order.Number)
			if (err == nil) != (want == shop.PaymentPaid) {
				t.Errorf("OpRecheckPayment: %v", err)
			}

			var state string
			if err := f.db.Read.QueryRow(`SELECT payment_status FROM orders WHERE id = $1`, order.ID).Scan(&state); err != nil {
				t.Fatal(err)
			}
			if state != want {
				t.Errorf("payment status = %q, want %q", state, want)
			}
		})
	}
}
