// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"errors"
	"net/http"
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
