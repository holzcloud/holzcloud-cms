// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminPath(t *testing.T) {
	for _, p := range []string{
		"/admin", "/admin/", "/admin/login", "//admin/login", "/x/../admin/",
		"/admin/oidc/callback", "/admin/marke/logo", "/oauth/token",
		"/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource/ai",
		"/ai", "/ai/upload", "/ai/upload/abc",
	} {
		if !AdminPath(p) {
			t.Errorf("AdminPath(%q) is false", p)
		}
	}
	for _, p := range []string{
		"/", "/administrator", "/adminx", "/ai2", "/aix/upload", "/media/1/a.png",
		"/assets/admin.css", "/plugin-assets/p/a.css", "/t/style.css",
		"/.well-known/gpc.json", "/healthz", "/oauthx", "/.well-known/security.txt",
		// No route owns the bare "/oauth", so a published page with that slug
		// must stay reachable on a website host.
		"/oauth", "/oauth/",
	} {
		if AdminPath(p) {
			t.Errorf("AdminPath(%q) is true", p)
		}
	}
}

func TestAdminRequestLooksAtBothViewsOfThePath(t *testing.T) {
	for _, target := range []string{
		"/admin/reset/..%2F..%2F..", "/admin/websites/%2F..%2F..%2F..%2Fz/pages",
		"/ai/upload/..%2F..%2F..", "/%61dmin/", "//admin/login", "/x/../admin/", "/admin%2Fsetup",
	} {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		if !AdminRequest(r) {
			t.Errorf("AdminRequest(%q) is false", target)
		}
	}
	for _, target := range []string{"/", "/ueber-uns", "/media/1/a.png", "/t/x.css", "/ueber-uns/..%2F..%2Fx"} {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		if AdminRequest(r) {
			t.Errorf("AdminRequest(%q) is true", target)
		}
	}
}

// reached records whether the handler behind the gate ran.
func reached(called *bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*called = true
		w.WriteHeader(http.StatusTeapot)
	})
}

func gateAnswer(gate func(http.Handler) http.Handler, method, target, host string) (code int, loc string, next bool) {
	var called bool
	r := httptest.NewRequest(method, target, nil)
	r.Host = host
	rec := httptest.NewRecorder()
	gate(reached(&called)).ServeHTTP(rec, r)
	return rec.Code, rec.Header().Get("Location"), called
}

func never(context.Context, string) (bool, error) { return true, nil }

func TestTheGateRefusesEveryMethodAndTheEscapedSpellings(t *testing.T) {
	gate := AdminHostGate("admin.test", never)
	for _, target := range []string{
		"/admin/login", "/admin/reset/..%2F..%2F..", "/admin/websites/%2F..%2F..%2F..%2Fz/pages", "/ai/upload/..%2F..%2F..",
	} {
		for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
			code, loc, next := gateAnswer(gate, m, target, "site.test")
			if code != http.StatusNotFound || loc != "" || next {
				t.Errorf("%s %s on site.test: %d %q next=%v", m, target, code, loc, next)
			}
		}
		if _, _, next := gateAnswer(gate, http.MethodGet, target, "admin.test"); !next {
			t.Errorf("%s on the admin host did not reach the handler", target)
		}
	}
	// An unset admin host is no gate at all.
	open := AdminHostGate("", never)
	if _, _, next := gateAnswer(open, http.MethodGet, "/admin/login", "site.test"); !next {
		t.Error("an empty admin host refused a request")
	}
}

func TestTheRootOfADedicatedAdminHostLeadsToTheAdmin(t *testing.T) {
	notSite := func(context.Context, string) (bool, error) { return false, nil }
	gate := AdminHostGate("admin.test", notSite)
	for _, m := range []string{http.MethodGet, http.MethodHead} {
		code, loc, next := gateAnswer(gate, m, "/", "admin.test")
		if code != http.StatusSeeOther || loc != "/admin/" || next {
			t.Errorf("%s /: %d %q next=%v", m, code, loc, next)
		}
	}
	for _, c := range []struct{ m, target string }{{http.MethodPost, "/"}, {http.MethodGet, "/impressum"}} {
		if _, _, next := gateAnswer(gate, c.m, c.target, "admin.test"); !next {
			t.Errorf("%s %s did not reach the handler", c.m, c.target)
		}
	}
	if _, _, next := gateAnswer(AdminHostGate("admin.test", never), http.MethodGet, "/", "admin.test"); !next {
		t.Error("the root of a website's domain did not reach the website")
	}
	failing := func(context.Context, string) (bool, error) { return false, errors.New("db down") }
	if _, _, next := gateAnswer(AdminHostGate("admin.test", failing), http.MethodGet, "/", "admin.test"); !next {
		t.Error("a lookup error locked the admin host's root")
	}
}

// captureAdminHostLog swaps slog's default handler for a buffer. The tests that use it
// do not run in parallel.
func captureAdminHostLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

func TestARefusedHostIsLoggedOnce(t *testing.T) {
	buf := captureAdminHostLog(t)
	gate := AdminHostGate("admin.test", never)
	for range 3 {
		gateAnswer(gate, http.MethodGet, "/admin/login", "site.test")
	}
	out := buf.String()
	if n := strings.Count(out, "HOLZCLOUD_ADMIN_HOST"); n != 1 {
		t.Fatalf("%d records, want 1:\n%s", n, out)
	}
	if !strings.Contains(out, "admin.test") || !strings.Contains(out, "site.test") {
		t.Errorf("the record names neither the setting's value nor the asking host:\n%s", out)
	}
}

func TestTheRememberedHostsAreBounded(t *testing.T) {
	buf := captureAdminHostLog(t)
	gate := AdminHostGate("admin.test", never)
	for i := range 40 {
		gateAnswer(gate, http.MethodGet, "/admin/login", fmt.Sprintf("h%d.test", i))
	}
	if n := strings.Count(buf.String(), "HOLZCLOUD_ADMIN_HOST"); n != 32 {
		t.Errorf("%d records for 40 hosts, want the cap of 32", n)
	}

	buf.Reset()
	gateAnswer(AdminHostGate("admin.test", never), http.MethodGet, "/admin/login", strings.Repeat("a", 300))
	if !strings.Contains(buf.String(), strings.Repeat("a", 253)) || strings.Contains(buf.String(), strings.Repeat("a", 254)) {
		t.Errorf("a 300-byte host was not logged truncated to 253 bytes:\n%s", buf.String())
	}
}
