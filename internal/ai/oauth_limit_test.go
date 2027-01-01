// SPDX-FileCopyrightText: 2027 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// newProxiedRig is the server behind a proxy on the same machine, which is the
// documented set-up: the visitor's address arrives in X-Forwarded-For.
func newProxiedRig(t *testing.T) *oauthRig {
	t.Helper()
	return newOAuthRigWith(t, web.NewClientIPResolver([]netip.Prefix{
		netip.MustParsePrefix("127.0.0.1/32"), netip.MustParsePrefix("::1/128"),
	}))
}

// register sends one registration as the proxy would pass it on.
func (g *oauthRig) register(t *testing.T, forwarded, body string) (int, http.Header) {
	t.Helper()
	if body == "" {
		body = `{"client_name":"x","redirect_uris":["` + testRedirect + `"],"token_endpoint_auth_method":"none"}`
	}
	req, _ := http.NewRequest(http.MethodPost, g.ts.URL+"/oauth/register", strings.NewReader(body))
	if forwarded != "" {
		req.Header.Set("X-Forwarded-For", forwarded)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode, res.Header
}

// A full list of waiting registrations does not close the door: the oldest one
// nobody ever agreed to makes room.
func TestRegistrationStaysOpenWhenManyWait(t *testing.T) {
	g := newProxiedRig(t)
	now := time.Now().UTC()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := g.db.Write.Exec(query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	client := func(id string, age time.Duration) {
		exec(`INSERT INTO oauth_clients (client_id, name, redirect_uris, created_at) VALUES ($1, $1, $2, $3)`,
			id, testRedirect, now.Add(-age).Format(timeLayout))
	}
	count := func(where string, args ...any) int {
		t.Helper()
		var n int
		if err := g.db.Read.QueryRow(`SELECT COUNT(*) FROM oauth_clients WHERE `+where, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	client("connected", 2*time.Hour)
	exec(`INSERT INTO ai_tokens (name, token_hash, client_id) VALUES ('k', 'h', 'connected')`)
	client("agreeing", 2*time.Hour)
	exec(`INSERT INTO oauth_codes (code_hash, client_id, redirect_uri, challenge, can_write, user_id, expires_at)
		VALUES ('c', 'agreeing', $1, 'x', 0, $2, $3)`, testRedirect, g.userID, now.Add(time.Minute).Format(timeLayout))
	// All in the same second: the order they came in decides.
	for i := range pendingClientLimit {
		client(fmt.Sprintf("waiting-%03d", i), time.Hour)
	}

	if status, _ := g.register(t, "203.0.113.9", ""); status != http.StatusCreated {
		t.Fatalf("registration with %d waiting: %d", pendingClientLimit, status)
	}
	if count(`client_id = 'waiting-000'`) != 0 {
		t.Error("the oldest waiting registration is still there")
	}
	if count(`client_id = 'waiting-001'`) != 1 {
		t.Error("more than the oldest was removed")
	}
	if count(`client_id IN ('connected', 'agreeing')`) != 2 {
		t.Error("a registration somebody agreed to was removed")
	}
	if n := count(`client_id NOT IN ('connected', 'agreeing')`); n > pendingClientLimit {
		t.Errorf("%d registrations wait, more than %d", n, pendingClientLimit)
	}
}

func TestRegistrationIsLimitedPerNetwork(t *testing.T) {
	g := newProxiedRig(t)
	allowed := func(n int, forwarded func(int) string) {
		t.Helper()
		for i := range n {
			if status, _ := g.register(t, forwarded(i), ""); status != http.StatusCreated {
				t.Fatalf("registration %d from %s: %d", i+1, forwarded(i), status)
			}
		}
	}
	refused := func(forwarded string) {
		t.Helper()
		status, h := g.register(t, forwarded, "")
		if status != http.StatusTooManyRequests {
			t.Errorf("%s: %d, want 429", forwarded, status)
			return
		}
		if wait, err := strconv.Atoi(h.Get("Retry-After")); err != nil || wait < 1 {
			t.Errorf("%s: Retry-After %q", forwarded, h.Get("Retry-After"))
		}
	}
	from := func(a string) func(int) string { return func(int) string { return a } }

	// A registration that is not accepted spends nothing.
	for range 20 {
		if status, _ := g.register(t, "203.0.113.5", `{"redirect_uris":["/x"]}`); status != http.StatusBadRequest {
			t.Fatalf("invalid registration: %d", status)
		}
	}
	allowed(registrationNetworkLimit, from("203.0.113.5"))
	refused("203.0.113.5")
	// What stands left of the address the proxy added is the sender's own word.
	refused("192.0.2.1, 203.0.113.5")
	refused("192.0.2.2, 203.0.113.5")
	allowed(1, from("198.51.100.7"))

	// An IPv6 /64 is one network, and a /48 has a budget of its own.
	allowed(registrationNetworkLimit, func(i int) string { return fmt.Sprintf("2001:db8:1:1::%x", i%2+1) })
	refused("2001:db8:1:1::3")
	allowed(registrationBlockLimit, func(i int) string { return fmt.Sprintf("2001:db8:2:%x::1", i+1) })
	refused("2001:db8:2:ffff::1")
	allowed(1, from("2001:db8:3::1"))

	// So has an IPv4 /24.
	allowed(registrationBlockLimit, func(i int) string { return fmt.Sprintf("192.0.2.%d", i/registrationNetworkLimit+1) })
	refused("192.0.2.200")

	// A forwarded value that is no address shares one budget.
	allowed(registrationNetworkLimit, func(i int) string { return fmt.Sprintf("nonsense-%d", i) })
	refused("other-nonsense")
}

// An address that names no visitor is not counted: behind a proxy that is not
// listed everybody would share one budget, and one stranger would close
// registration for all of them.
func TestRegistrationFromNoVisitorIsNotLimited(t *testing.T) {
	g := newProxiedRig(t)
	for i := range registrationBlockLimit + 5 {
		if status, _ := g.register(t, "", ""); status != http.StatusCreated {
			t.Fatalf("registration %d: %d", i+1, status)
		}
	}
}
