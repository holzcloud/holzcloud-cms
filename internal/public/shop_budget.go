// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
)

// How much one network may do in the shop, and how many baskets strangers may
// make. Fixed here and not settings; docs/configuration.md and deploy/DEPLOY.md
// name the numbers. Each is counted over the hour before the request, in memory
// only: a restart clears them, as it does every throttle.
const (
	// checkoutNetworkPerHour is how many orders one network (an IPv4 address,
	// an IPv6 /64) places.
	checkoutNetworkPerHour = 10
	// cartNetworkPerHour is how many new baskets one network starts.
	cartNetworkPerHour = 30
	// cartWebsitePerHour is how many new baskets one website starts, whatever
	// networks ask: the bound that holds when the network one does not apply.
	cartWebsitePerHour = 1000
	// shopBudgetWindow is the time the three are counted over.
	shopBudgetWindow = time.Hour
)

// errNetworkBudget is what the checkout's order hook returns when the network
// has placed its orders for now.
var errNetworkBudget = errors.New("the network has reached its hourly number of orders")

// reserveCheckout counts one order against the request's network, and reports
// false when that network's budget is full.
//
// The attempt is settled once the order is written or not: Fail keeps it,
// Refund gives it back. A request whose address names no visitor has no network
// to count, and gets a nil attempt and true.
//
// It touches memory only, so it may be called inside the order's transaction.
func (h *Handler) reserveCheckout(r *http.Request) (*auth.Attempt, bool) {
	network := h.visitorNetwork(r)
	if network == "" {
		return nil, true
	}
	attempt, _ := h.checkoutNets.Reserve(network, "")
	return attempt, attempt != nil
}

// reserveBasket counts one new basket against the request's network and against
// the website. When either is full it counts nothing and reports false with how
// long to wait, the longer of the two. A request whose address names no visitor
// meets the website's bound alone.
//
// When ok, the caller settles with release: kept once the basket is written,
// not kept when it could not be.
func (h *Handler) reserveBasket(r *http.Request, websiteID int64) (release func(kept bool), wait time.Duration, ok bool) {
	network := h.visitorNetwork(r)
	site := strconv.FormatInt(websiteID, 10)

	// The network first, so that one past its own budget does not hold a place
	// of the website's even for a moment.
	fromNetwork, wait := h.cartNets.Reserve(network, "")
	if fromNetwork == nil {
		return nil, max(wait, h.cartSites.RetryAfter(site, "")), false
	}
	fromSite, wait := h.cartSites.Reserve(site, "")
	if fromSite == nil {
		fromNetwork.Refund()
		return nil, wait, false
	}
	return func(kept bool) {
		for _, attempt := range []*auth.Attempt{fromNetwork, fromSite} {
			if kept {
				attempt.Fail()
			} else {
				attempt.Refund()
			}
		}
	}, 0, true
}
