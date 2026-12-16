// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/dsr"
	"github.com/holzcloud/holzcloud-cms/internal/sharelink"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
)

// What a checkout POST has to show, and how much it may bring, before it is
// taken as an order.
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

// checkoutBodyLimit bounds what the order form may send. Every field at its cap
// is far below it, whatever the encoding.
const checkoutBodyLimit = 64 << 10

// checkoutCaps is how many characters each free-text field takes, by its name in
// the form. Generous for any real address and note, and the bound on what a
// stranger can have stored and put into the shop's notification. The payment
// method is one of a list.
var checkoutCaps = []struct {
	field string
	max   int
}{
	// dsr.ValidEmail checks no length, and the privacy search takes no longer
	// address than this.
	{"email", dsr.MaxEmail},
	{"name", 200},
	{"firma", 200},
	{"uid", 50},
	{"telefon", 50},
	{"strasse", 200},
	{"plz", 20},
	{"ort", 100},
	{"land", 60},
	{"bemerkung", 2000},
}

// overlongField names the first field over its cap, or "". Characters and not
// bytes: an umlaut is one.
func overlongField(v checkoutValues) string {
	values := v.byField()
	for _, c := range checkoutCaps {
		if utf8.RuneCountInString(values[c.field]) > c.max {
			return c.field
		}
	}
	return ""
}

// brokenLine reports whether a field of one line holds a line break or another
// control character. The note takes several lines; the address has its own
// check in validate.
func brokenLine(v checkoutValues) bool {
	for field, value := range v.byField() {
		if field != "bemerkung" && field != "email" && strings.ContainsFunc(value, controlOrBreak) {
			return true
		}
	}
	return false
}

// controlOrBreak also takes the line and paragraph separators, which break a
// line without being control characters.
func controlOrBreak(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp)
}
