// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
)

// foreignPosts are the headers of a POST another website sends.
var foreignPosts = []http.Header{
	{"Sec-Fetch-Site": {"cross-site"}},
	{"Origin": {"https://evil.example"}},
	{"Origin": {"null"}},
	{"Origin": {"https://demo.test.evil.example"}},
	{"Referer": {"https://evil.example/forms"}},
	{"Origin": {"https://evil.example"}, "Referer": {"https://demo.test/warenkorb"}},
	{"Sec-Fetch-Site": {"same-site"}, "Origin": {"https://shop.demo.test"}},
	{"Sec-Fetch-Site": {"same-site"}},
}

// ownPosts are the headers of a POST from the website's own page, and of a
// client that sends none of the three.
var ownPosts = []http.Header{
	{"Sec-Fetch-Site": {"same-origin"}},
	nil,
	{"Origin": {"https://demo.test"}},
	{"Origin": {"https://DEMO.test:443"}},
	{"Referer": {"https://demo.test/warenkorb"}},
	{"Sec-Fetch-Site": {"same-site"}, "Origin": {"https://demo.test"}},
}

type originShop struct {
	t        *testing.T
	h        *Handler
	database *db.DB
	ws       *domain.Website
	product  int64
}

func newOriginShop(t *testing.T) *originShop {
	t.Helper()
	h, database := newTestHandler(t)
	ws := seedWebsite(t, database, "Laden")
	shopSite(t, h, database, ws)
	ws.PriceDisplay = string(shop.DisplayBoth)
	return &originShop{t: t, h: h, database: database, ws: ws,
		product: stockedProduct(t, database, ws)}
}

func (s *originShop) post(fn func(http.ResponseWriter, *http.Request) error,
	path, token string, form url.Values, hdr http.Header) *httptest.ResponseRecorder {
	s.t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Host = "demo.test"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range hdr {
		req.Header[k] = v
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: shop.CartCookieName, Value: token})
	}
	req = req.WithContext(domain.WebsiteToContext(req.Context(), s.ws))
	rec := httptest.NewRecorder()
	if err := fn(rec, req); err != nil {
		s.t.Fatalf("POST %s: %v", path, err)
	}
	return rec
}

// baskets is how many baskets exist, and pieces how many of the article the
// basket behind token holds.
func (s *originShop) baskets() (n int) {
	s.t.Helper()
	if err := s.database.Read.QueryRow(`SELECT COUNT(*) FROM carts`).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n
}

func (s *originShop) pieces(token string) (n int) {
	s.t.Helper()
	if err := s.database.Read.QueryRow(
		`SELECT COALESCE(SUM(i.quantity), 0) FROM cart_items i JOIN carts c ON c.id = i.cart_id
		 WHERE c.token = $1`, token).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n
}

func TestABasketPostFromAnotherWebsiteIsRefused(t *testing.T) {
	s := newOriginShop(t)
	cases := []struct {
		name, path string
		fn         func(http.ResponseWriter, *http.Request) error
		form       url.Values
		after      int // pieces in a basket that held one
	}{
		{"add", cartAddPath, s.h.HandleCartAdd, url.Values{"artikel": {"bank"}, "menge": {"2"}}, 3},
		{"change quantity", cartSetPath, s.h.HandleCartUpdate, url.Values{"artikel": {"bank"}, "menge": {"5"}}, 5},
		{"remove", cartDropPath, s.h.HandleCartRemove, url.Values{"artikel": {"bank"}}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s.t = t
			token := freshBasket(t, s.database, s.ws, s.product)
			before := s.baskets()
			for _, hdr := range foreignPosts {
				for _, cookie := range []string{token, ""} {
					rec := s.post(c.fn, c.path, cookie, c.form, hdr)
					if rec.Code != http.StatusForbidden {
						t.Errorf("%v: %d, want 403", hdr, rec.Code)
					}
					if got := rec.Result().Cookies(); len(got) != 0 {
						t.Errorf("%v: a cookie was set: %v", hdr, got)
					}
				}
			}
			if got := s.baskets(); got != before {
				t.Errorf("%d baskets, want %d", got, before)
			}
			if got := s.pieces(token); got != 1 {
				t.Errorf("the basket holds %d, want the 1 it held", got)
			}
			for _, hdr := range ownPosts {
				token := freshBasket(t, s.database, s.ws, s.product)
				rec := s.post(c.fn, c.path, token, c.form, hdr)
				if rec.Code != http.StatusSeeOther {
					t.Errorf("%v: %d, want 303", hdr, rec.Code)
				}
				if got := s.pieces(token); got != c.after {
					t.Errorf("%v: the basket holds %d, want %d", hdr, got, c.after)
				}
			}
		})
	}
}

func TestAPriceSwitchFromAnotherWebsiteIsRefused(t *testing.T) {
	s := newOriginShop(t)
	form := url.Values{"ansicht": {"business"}}
	for _, hdr := range foreignPosts {
		rec := s.post(s.h.HandlePriceSwitch, "/preise", "", form, hdr)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%v: %d, want 403", hdr, rec.Code)
		}
		if got := rec.Result().Cookies(); len(got) != 0 {
			t.Errorf("%v: a cookie was set: %v", hdr, got)
		}
	}
	for _, hdr := range ownPosts {
		rec := s.post(s.h.HandlePriceSwitch, "/preise", "", form, hdr)
		if rec.Code != http.StatusSeeOther || len(rec.Result().Cookies()) != 1 {
			t.Errorf("%v: %d with %d cookies, want 303 with the choice", hdr, rec.Code, len(rec.Result().Cookies()))
		}
	}
}
