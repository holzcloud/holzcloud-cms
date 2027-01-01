// SPDX-FileCopyrightText: 2027 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"net/http"
	"net/netip"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// How many assistants may introduce themselves.
//
// Registration is open, so without a bound one sender could fill the list of
// waiting registrations over and over and push out an assistant somebody is
// about to agree to. A network has a budget of its own, and so has the block
// around it: a home connection is commonly handed many IPv6 /64s, and a budget
// per /64 alone would be a fresh one for each. A person connecting an assistant
// needs one or two.
//
// In memory only: a restart forgets the budgets.
const (
	registrationNetworkLimit = 10
	registrationBlockLimit   = 30
	registrationWindow       = time.Hour
)

// unreadableForwarded is the network of every request whose forwarded address
// does not read as one.
const unreadableForwarded = "unreadable-forwarded-address"

type registrationLimit struct {
	clientIP *web.ClientIPResolver
	network  *auth.Throttle
	block    *auth.Throttle
}

func newRegistrationLimit(clientIP *web.ClientIPResolver) *registrationLimit {
	return &registrationLimit{
		clientIP: clientIP,
		network:  auth.NewEvictingThrottle(registrationNetworkLimit, registrationWindow),
		block:    auth.NewEvictingThrottle(registrationBlockLimit, registrationWindow),
	}
}

// networks are the keys a request is counted under; an empty one is not
// counted.
//
// An address that names no visitor (loopback, private, link-local) is not
// counted at all: it is what a proxy looks like when HOLZCLOUD_TRUSTED_PROXIES
// does not name it, and then every visitor would share one budget, so that one
// stranger could close registration for everybody. Making room for a new
// registration still covers those.
func (l *registrationLimit) networks(r *http.Request) (network, block string) {
	key, public := l.clientIP.ThrottleKey(r)
	addr, addrErr := netip.ParseAddr(key)
	prefix, prefixErr := netip.ParsePrefix(key)
	switch {
	case !public:
		// A trusted proxy that passed on something that is no address: what
		// the sender wrote there shares one budget rather than none.
		if addrErr != nil && prefixErr != nil && l.clientIP != nil && l.clientIP.IsTrustedPeer(r) {
			return unreadableForwarded, ""
		}
		return "", ""
	case addrErr == nil:
		return key, netip.PrefixFrom(addr, 24).Masked().String()
	case prefixErr == nil:
		return key, netip.PrefixFrom(prefix.Addr(), 48).Masked().String()
	}
	return key, ""
}

// reserve counts one registration against the request's network and block. ok
// is false when either is used up, with how long to wait, and then nothing is
// counted. The caller refunds what it did not use, and marks the rest failed to
// keep it counted.
func (l *registrationLimit) reserve(r *http.Request) (taken []*auth.Attempt, wait time.Duration, ok bool) {
	network, block := l.networks(r)
	for _, axis := range []struct {
		throttle *auth.Throttle
		key      string
	}{{l.network, network}, {l.block, block}} {
		if axis.key == "" {
			continue
		}
		attempt, wait := axis.throttle.Reserve(axis.key, "")
		if attempt == nil {
			for _, a := range taken {
				a.Refund()
			}
			return nil, wait, false
		}
		taken = append(taken, attempt)
	}
	return taken, 0, true
}
