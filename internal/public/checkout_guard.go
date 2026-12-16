// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"net/http"
	"strconv"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/sharelink"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
)

// What a checkout POST has to show before it is taken as an order.
//
// The stamp is a signed time stamp in a cookie that opening the checkout sets.
// A cookie and not a form field, because the checkout is drawn by the theme: a
// new mandatory field would break every theme written before it, and with it
// the template contract.
//
// It is signed with the signer the opt-out form and the request form already
// use, under a label of its own that names the website. A stamp drawn for one
// form or one website is a forgery on every other.

// checkoutStampLabel is the checkout's derivation on one website: not the
// opt-out's and not the request form's.
func checkoutStampLabel(websiteID int64) string {
	return "kasse:website:" + strconv.FormatInt(websiteID, 10)
}

// CheckoutStamp is the time stamp the checkout of a website sets as a cookie,
// drawn at issued (formStamp).
func CheckoutStamp(signer *sharelink.Signer, websiteID int64, issued time.Time) string {
	return formStamp(signer, checkoutStampLabel(websiteID), issued)
}

// checkoutStampCookie is the stamp's cookie with that value and age. Its path
// is the checkout's address in the language being served, which is where the
// form posts to.
func (h *Handler) checkoutStampCookie(r *http.Request, website *domain.Website, value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     shop.CheckoutStampCookieName,
		Value:    value,
		Path:     h.localePath(r, website, checkoutPath),
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.secure,
		SameSite: http.SameSiteLaxMode,
	}
}

// setCheckoutStamp draws a new stamp for a visitor with a basket. Without a
// signer there is nothing to draw, and every POST is refused.
func (h *Handler) setCheckoutStamp(w http.ResponseWriter, r *http.Request, website *domain.Website) {
	if h.optoutSigner == nil {
		return
	}
	http.SetCookie(w, h.checkoutStampCookie(r, website,
		CheckoutStamp(h.optoutSigner, website.ID, time.Now()),
		int(shop.CheckoutStampLifetime.Seconds())))
}

// clearCheckoutStamp drops the stamp, after an order has been placed.
func (h *Handler) clearCheckoutStamp(w http.ResponseWriter, r *http.Request, website *domain.Website) {
	http.SetCookie(w, h.checkoutStampCookie(r, website, "", -1))
}

// checkoutStampValid reports whether the request carries a stamp this website's
// checkout drew, long enough and not too long ago. A handler without a signer
// accepts none.
func (h *Handler) checkoutStampValid(r *http.Request, website *domain.Website) bool {
	if h.optoutSigner == nil {
		return false
	}
	c, err := r.Cookie(shop.CheckoutStampCookieName)
	if err != nil {
		return false
	}
	return h.stampCheck(checkoutStampLabel(website.ID), c.Value, time.Now()) == stampFresh
}
