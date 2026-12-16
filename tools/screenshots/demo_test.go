// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/shop"
)

// The tool runs once per release. This holds in between that the demo still
// fits the schema and the importer, so it does not break unnoticed.
func TestSeed(t *testing.T) {
	d, err := seed(context.Background(), filepath.Join("..", "..", "sites", "beispiel"), t.TempDir(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer d.db.Close()
	if err := d.prepareWebsiteShots(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// What the shop overview shows must not depend on the day the tool is run.
func TestDemoOrders(t *testing.T) {
	start := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	for day := range 400 {
		now := start.AddDate(0, 0, day)
		var orders []*shop.Order
		for _, o := range demoOrders(now) {
			if o.at.After(now) {
				t.Fatalf("%s: an order lies in the future: %s", now, o.at)
			}
			so := &shop.Order{CreatedAt: o.at, Status: o.status, PaymentStatus: shop.PaymentOpen}
			so.Totals.TotalGross = 1
			orders = append(orders, so)
		}
		ov := shop.OverviewOf(orders, nil, now)
		var weeks []int
		for _, w := range ov.Weeks {
			weeks = append(weeks, int(w.Amount))
		}
		want := []int{1, 1, 2, 0, 1, 1, 0, 3}
		for i := range want {
			if weeks[i] != want[i] {
				t.Fatalf("%s: orders per week %v, want %v", now, weeks, want)
			}
		}
		if ov.OpenOrders != 5 || ov.AwaitPayment != 3 {
			t.Fatalf("%s: %d open, %d awaiting payment", now, ov.OpenOrders, ov.AwaitPayment)
		}
	}
}
