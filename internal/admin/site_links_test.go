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

	"github.com/holzcloud/holzcloud-cms/internal/outbox"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
	"github.com/holzcloud/holzcloud-cms/internal/term"
)

// A link the admin builds for a visitor or a customer must lead to the
// website, not to the host the admin is being used on: with
// HOLZCLOUD_ADMIN_HOST that host is not the website. Every request here comes
// in on admin.example and no website owns that name.

const adminOnlyHost = "admin.example"

// shipOnAdminHost moves the fixture's order to shipped through the order
// screen, requested on admin.example, and returns the queued dispatch notice.
func shipOnAdminHost(t *testing.T, f *shopOpsFixture) string {
	t.Helper()
	id := strconv.FormatInt(f.siteA.ID, 10)
	target := "/admin/websites/" + id + "/bestellungen/" + f.order.Number
	req := postForm(target, url.Values{"status": {shop.OrderShipped}},
		map[string]string{"id": id, "number": f.order.Number})
	req.Host = adminOnlyHost
	sm := f.h.sm
	rec := httptest.NewRecorder()
	var handlerErr error
	sm.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerErr = f.h.HandleOrderDetail(w, r)
	})).ServeHTTP(rec, req)
	if handlerErr != nil {
		t.Fatalf("HandleOrderDetail: %v", handlerErr)
	}
	_, mails, _, err := f.h.OpOrder(context.Background(), f.siteA.ID, f.order.Number)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range mails {
		if m.Kind == outbox.KindOrderShipped {
			return m.Body
		}
	}
	return ""
}

func TestTheShipmentMailLinksToTheWebsiteNotTheAdmin(t *testing.T) {
	ctx := context.Background()

	t.Run("primary domain", func(t *testing.T) {
		f := newShopOpsFixture(t)
		if _, err := f.h.domains.AddDomain(ctx, f.siteA.ID, "shop.example", true); err != nil {
			t.Fatal(err)
		}
		body := shipOnAdminHost(t, f)
		if !strings.Contains(body, "http://shop.example\n") {
			t.Errorf("the mail does not link to shop.example:\n%s", body)
		}
		if strings.Contains(body, adminOnlyHost) {
			t.Errorf("the mail names the admin host:\n%s", body)
		}
	})

	t.Run("only a non-primary domain", func(t *testing.T) {
		f := newShopOpsFixture(t)
		if _, err := f.h.domains.AddDomain(ctx, f.siteA.ID, "shop2.example", false); err != nil {
			t.Fatal(err)
		}
		body := shipOnAdminHost(t, f)
		if !strings.Contains(body, "http://shop2.example\n") {
			t.Errorf("the mail does not link to shop2.example:\n%s", body)
		}
		if strings.Contains(body, adminOnlyHost) {
			t.Errorf("the mail names the admin host:\n%s", body)
		}
	})

	t.Run("no domain", func(t *testing.T) {
		f := newShopOpsFixture(t)
		body := shipOnAdminHost(t, f)
		if body == "" {
			t.Fatal("no dispatch notice was queued")
		}
		if strings.Contains(body, adminOnlyHost) || strings.Contains(body, "http://") {
			t.Errorf("a website without a domain got a link:\n%s", body)
		}
	})
}

func TestTheProductListViewLinkUsesTheWebsiteAddress(t *testing.T) {
	h, sm, database, ws := newTestAdmin(t)
	products := withShop(h)
	if _, err := database.Write.Exec(`UPDATE websites SET shop_base = 'laden' WHERE id = $1`, ws.ID); err != nil {
		t.Fatal(err)
	}
	seedShopProduct(t, h, products, ws.ID, "apfel", shop.StatusPublished)
	route := websiteRoute(ws.ID)

	list := func() string {
		req := httptest.NewRequest(http.MethodGet, productListAddress(ws.ID), nil)
		req.Host = adminOnlyHost
		for k, v := range route {
			req.SetPathValue(k, v)
		}
		return serve(t, h, sm, h.HandleProductList, req).Body.String()
	}

	if body := list(); strings.Contains(body, `class="btn btn--sm">View</a>`) || strings.Contains(body, `href="/laden/apfel"`) {
		t.Error("a website without a domain still shows a View button")
	}
	if _, err := h.domains.AddDomain(context.Background(), ws.ID, "shop.example", true); err != nil {
		t.Fatal(err)
	}
	body := list()
	if !strings.Contains(body, `href="http://shop.example/laden/apfel"`) {
		t.Errorf("the View link does not point at the website's address:\n%s", body)
	}
	if strings.Contains(body, `href="/laden/apfel"`) || strings.Contains(body, adminOnlyHost+"/laden") {
		t.Error("the View link is root-relative or names the admin host")
	}
}

func TestTheTagListLinksToTheWebsite(t *testing.T) {
	h, sm, database, ws := newTestAdmin(t)
	p := seedPage(t, database, ws.ID, "Äpfel", "aepfel", "x", "published")
	if err := term.NewStore(database).SetForPage(context.Background(), ws.ID, p.ID, []string{"obst"}); err != nil {
		t.Fatal(err)
	}
	list := func() string {
		req := httptest.NewRequest(http.MethodGet, "/admin/websites/1/tags", nil)
		req.Host = adminOnlyHost
		req.SetPathValue("id", strconv.FormatInt(ws.ID, 10))
		return serve(t, h, sm, h.HandleTermList, req).Body.String()
	}

	body := list()
	if strings.Contains(body, `href="/tag/obst"`) || strings.Contains(body, "/tag/obst</code></a>") {
		t.Errorf("a website without a domain gets a tag link:\n%s", body)
	}
	if !strings.Contains(body, "<code>/tag/obst</code>") {
		t.Error("the tag path is not shown as plain code")
	}

	if _, err := h.domains.AddDomain(context.Background(), ws.ID, "shop.example", true); err != nil {
		t.Fatal(err)
	}
	if body := list(); !strings.Contains(body, `href="http://shop.example/tag/obst"`) {
		t.Errorf("the tag does not link to the website:\n%s", body)
	}
}
