// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"go/ast"
	"go/token"
	"go/types"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/ai"
	"github.com/holzcloud/holzcloud-cms/internal/config"
	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// everyHostRoutes are the registrations outside publicMux that answer on every
// host: the probes, the shared assets, media and plugin files, and the
// website itself. Everything else registered outside publicMux is the
// administration's and must be an admin path.
var everyHostRoutes = []string{
	"/healthz", "/readyz", "/assets/", "/media/{websiteID}/{filename}",
	"/plugin-assets/{id}/{path...}", "/",
}

// routeReceivers are the muxes newRouter registers patterns on.
var routeReceivers = map[string]bool{
	"mux": true, "adminPublicMux": true, "adminProtectedMux": true,
	"oidcCallbackMux": true, "publicMux": true,
}

type registration struct{ receiver, pattern string }

// routesInNewRouter reads every Handle and HandleFunc call of newRouter and
// resolves its pattern. A pattern it cannot resolve fails the test, so that a
// new way of writing one is a decision and not a silent hole.
func routesInNewRouter(t *testing.T) []registration {
	t.Helper()
	_, file := parseMainFile(t)
	fn := topLevelFunc(t, file, "newRouter")

	var out []registration
	var stack []ast.Node
	ast.Inspect(fn, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc") {
			return true
		}
		recv, ok := sel.X.(*ast.Ident)
		if !ok || !routeReceivers[recv.Name] || len(call.Args) == 0 {
			return true
		}
		for _, p := range resolvePattern(t, call.Args[0], stack) {
			for _, m := range []string{"GET ", "POST ", "PUT ", "DELETE "} {
				p = strings.TrimPrefix(p, m)
			}
			out = append(out, registration{recv.Name, p})
		}
		return true
	})
	return out
}

func resolvePattern(t *testing.T, e ast.Expr, stack []ast.Node) []string {
	t.Helper()
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			s, err := strconv.Unquote(x.Value)
			if err != nil {
				t.Fatalf("unquote %s: %v", x.Value, err)
			}
			return []string{s}
		}
	case *ast.BinaryExpr:
		if x.Op == token.ADD {
			var out []string
			for _, l := range resolvePattern(t, x.X, stack) {
				for _, r := range resolvePattern(t, x.Y, stack) {
					out = append(out, l+r)
				}
			}
			return out
		}
	case *ast.SelectorExpr:
		id, ok := x.X.(*ast.Ident)
		if !ok {
			break
		}
		switch id.Name + "." + x.Sel.Name {
		case "ai.UploadPath":
			return []string{ai.UploadPath}
		case "config.OIDCCallbackPath":
			return []string{config.OIDCCallbackPath}
		}
		// purpose.path inside a range over a composite literal of structs
		// whose first field is the path.
		for i := len(stack) - 1; i >= 0; i-- {
			rs, ok := stack[i].(*ast.RangeStmt)
			if !ok {
				continue
			}
			if v, ok := rs.Value.(*ast.Ident); !ok || v.Name != id.Name {
				continue
			}
			lit, ok := rs.X.(*ast.CompositeLit)
			if !ok {
				break
			}
			var out []string
			for _, el := range lit.Elts {
				if c, ok := el.(*ast.CompositeLit); ok && len(c.Elts) > 0 {
					if b, ok := c.Elts[0].(*ast.BasicLit); ok && b.Kind == token.STRING {
						s, _ := strconv.Unquote(b.Value)
						out = append(out, s)
					}
				}
			}
			if len(out) >= 2 {
				return out
			}
		}
	}
	t.Fatalf("a route pattern newRouter registers is written in a form this test cannot resolve: %s", types.ExprString(e))
	return nil
}

func TestEveryRouteHasAHostClass(t *testing.T) {
	regs := routesInNewRouter(t)

	perReceiver := map[string]int{}
	found := map[string]bool{}
	for _, r := range regs {
		perReceiver[r.receiver]++
		if r.receiver == "publicMux" {
			if web.AdminPath(r.pattern) {
				t.Errorf("publicMux serves %q, which is an admin path: it would answer on every website host", r.pattern)
			}
			continue
		}
		listed := false
		for _, p := range everyHostRoutes {
			if r.pattern == p {
				listed, found[p] = true, true
			}
		}
		if !listed && !web.AdminPath(r.pattern) {
			t.Errorf("%s registers %q, which is neither an admin path (web.AdminPath) nor on the every-host list: "+
				"give it a host class", r.receiver, r.pattern)
		}
	}

	if len(regs) < 250 || perReceiver["adminProtectedMux"] < 190 || perReceiver["mux"] < 25 || perReceiver["publicMux"] < 20 {
		t.Errorf("only %d registrations were read (%v); the walk has stopped matching and this test would pass vacuously",
			len(regs), perReceiver)
	}
	for _, p := range everyHostRoutes {
		if !found[p] {
			t.Errorf("the every-host list names %q, which newRouter no longer registers", p)
		}
	}
	if !web.AdminPath(ai.UploadPath) || !web.AdminPath(ai.UploadPath+"x") {
		t.Errorf("web.AdminPath does not hold ai.UploadPath (%q): the literal in internal/web has drifted", ai.UploadPath)
	}
}

// hostSeed seeds a website on site.test with a home page, a second website on
// other.test, and optionally a website that owns ownHost (deactivated or not).
func hostSeed(ownHost string, active bool) func(*testing.T, *db.DB, string) {
	return func(t *testing.T, database *db.DB, _ string) {
		t.Helper()
		ctx := context.Background()
		domains := domain.NewStore(database)
		pages := page.NewStore(database)
		sites := []struct{ name, host string }{{"Site", "site.test"}, {"Other", "other.test"}}
		if ownHost != "" {
			sites = append(sites, struct{ name, host string }{"Admin site", ownHost})
		}
		for _, s := range sites {
			ws, err := domains.CreateWebsite(ctx, s.name, "")
			if err != nil {
				t.Fatalf("CreateWebsite: %v", err)
			}
			if _, err := domains.AddDomain(ctx, ws.ID, s.host, true); err != nil {
				t.Fatalf("AddDomain: %v", err)
			}
			if _, err := pages.CreatePage(ctx, page.PageCreate{
				WebsiteID: ws.ID, Title: "Home", Slug: "home", Kind: "page", Status: "published",
				Markdown: "Text", HTML: "<p>Text</p>",
			}); err != nil {
				t.Fatalf("CreatePage: %v", err)
			}
			if !active && s.host == ownHost {
				if err := domains.UpdateWebsite(ctx, ws.ID, s.name, "", false); err != nil {
					t.Fatalf("UpdateWebsite: %v", err)
				}
			}
		}
	}
}

// hostProbes are the admin, OAuth, AI and upload paths, in every spelling the
// gate has to know about. Escaped ones are built from the escaped string so
// that they reach the router as a server hands them on.
var hostProbes = []string{
	"/admin", "/admin/", "/admin/login", "/admin/2fa", "/admin/setup", "/admin/activate/x", "/admin/reset/x",
	"/admin/reset/..%2F..%2F..", "/admin/oidc/start", "/admin/oidc/callback", "/admin/marke/logo",
	"/admin/websites/1/preview", "/admin/websites/%2F..%2F..%2F..%2Fz/pages",
	"//admin/login", "/x/../admin/", "/%61dmin/",
	"/oauth/authorize", "/oauth/register", "/oauth/token",
	"/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource/ai",
	"/ai", "/ai/upload", "/ai/upload/abc", "/ai/upload/..%2F..%2F..",
}

type answer struct {
	code       int
	location   string
	setCookies []string
}

func ask(h http.Handler, method, target, host string, hdr map[string]string) answer {
	req := httptest.NewRequest(method, target, nil)
	req.Host = host
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return answer{code: rec.Code, location: rec.Header().Get("Location"), setCookies: rec.Header().Values("Set-Cookie")}
}

func TestAdminRoutesAreRefusedOnAWebsiteHost(t *testing.T) {
	h, _, _ := testRouterWith(t, routerTweaks{adminHost: "admin.test", oauth: true, mcp: true, seed: hostSeed("", true)})
	for _, hdr := range []map[string]string{nil, {"X-Forwarded-Host": "admin.test"}} {
		for _, target := range hostProbes {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				a := ask(h, method, target, "site.test", hdr)
				if a.code != http.StatusNotFound || a.location != "" || len(a.setCookies) != 0 {
					t.Errorf("%s %s on site.test (headers %v): %d, Location %q, cookies %v; want a bare 404",
						method, target, hdr, a.code, a.location, a.setCookies)
				}
			}
		}
	}
}

func TestAdminRoutesAnswerOnTheAdminHost(t *testing.T) {
	gated, _, _ := testRouterWith(t, routerTweaks{adminHost: "admin.test", oauth: true, mcp: true, seed: hostSeed("", true)})
	open, _, _ := testRouterWith(t, routerTweaks{oauth: true, mcp: true, seed: hostSeed("", true)})
	for _, target := range hostProbes {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			want := ask(open, method, target, "admin.test", nil)
			for _, host := range []string{"admin.test", "admin.test:8080", "ADMIN.test."} {
				got := ask(gated, method, target, host, nil)
				if got.code != want.code || got.location != want.location {
					t.Errorf("%s %s on %s: %d %q; the same router with the variable unset answers %d %q",
						method, target, host, got.code, got.location, want.code, want.location)
				}
			}
		}
	}
}

func TestEveryHostPathsStayOnWebsiteHosts(t *testing.T) {
	gated, _, _ := testRouterWith(t, routerTweaks{adminHost: "admin.test", seed: hostSeed("", true)})
	open, _, _ := testRouterWith(t, routerTweaks{seed: hostSeed("", true)})
	for _, target := range []string{
		"/healthz", "/readyz", "/assets/admin.css", "/media/1/x.png", "/t/x.css",
		"/plugin-assets/p/a.css", "/.well-known/gpc.json", "/", "/ueber-uns",
	} {
		got := ask(gated, http.MethodGet, target, "site.test", nil)
		want := ask(open, http.MethodGet, target, "site.test", nil)
		if got.code != want.code || got.location != want.location {
			t.Errorf("GET %s on site.test: %d %q; unset answers %d %q", target, got.code, got.location, want.code, want.location)
		}
	}
}

func TestTheAdminHostMayBeAWebsiteDomain(t *testing.T) {
	gated, _, _ := testRouterWith(t, routerTweaks{adminHost: "site.test", seed: hostSeed("", true)})
	open, _, _ := testRouterWith(t, routerTweaks{seed: hostSeed("", true)})

	got, want := ask(gated, http.MethodGet, "/", "site.test", nil), ask(open, http.MethodGet, "/", "site.test", nil)
	if got.code != want.code || got.location != want.location {
		t.Errorf("GET / on the shared host: %d %q; unset answers %d %q", got.code, got.location, want.code, want.location)
	}
	if a := ask(gated, http.MethodGet, "/admin/login", "site.test", nil); a.code != http.StatusOK {
		t.Errorf("/admin/login on the shared host answered %d, want 200", a.code)
	}
	if a := ask(gated, http.MethodGet, "/admin/login", "other.test", nil); a.code != http.StatusNotFound {
		t.Errorf("/admin/login on another website's domain answered %d, want 404", a.code)
	}
}

func TestADedicatedAdminHostSendsTheRootToTheAdmin(t *testing.T) {
	gated, _, _ := testRouterWith(t, routerTweaks{adminHost: "admin.test", seed: hostSeed("", true)})
	open, _, _ := testRouterWith(t, routerTweaks{seed: hostSeed("", true)})
	for _, m := range []string{http.MethodGet, http.MethodHead} {
		a := ask(gated, m, "/", "admin.test", nil)
		if a.code != http.StatusSeeOther || a.location != "/admin/" {
			t.Errorf("%s / on a dedicated admin host: %d %q, want 303 /admin/", m, a.code, a.location)
		}
	}
	got, want := ask(gated, http.MethodGet, "/impressum", "admin.test", nil), ask(open, http.MethodGet, "/impressum", "admin.test", nil)
	if got.code != want.code || got.location != want.location {
		t.Errorf("GET /impressum: %d %q; unset answers %d %q", got.code, got.location, want.code, want.location)
	}

	// A deactivated website's domain still counts as a website's.
	gated, _, _ = testRouterWith(t, routerTweaks{adminHost: "admin.test", seed: hostSeed("admin.test", false)})
	open, _, _ = testRouterWith(t, routerTweaks{seed: hostSeed("admin.test", false)})
	got, want = ask(gated, http.MethodGet, "/", "admin.test", nil), ask(open, http.MethodGet, "/", "admin.test", nil)
	if got.code == http.StatusSeeOther && got.location == "/admin/" {
		t.Error("the root of a deactivated website's domain was taken for a dedicated admin host")
	}
	if got.code != want.code || got.location != want.location {
		t.Errorf("GET / on a deactivated website's domain: %d %q; unset answers %d %q", got.code, got.location, want.code, want.location)
	}
}

func TestAFreshInstallSetsUpOnTheAdminHost(t *testing.T) {
	h, _, database := testRouterWith(t, routerTweaks{adminHost: "admin.test"})
	if a := ask(h, http.MethodGet, "/admin/setup", "admin.test", nil); a.code != http.StatusOK {
		t.Errorf("GET /admin/setup on the admin host answered %d, want 200", a.code)
	}
	if a := ask(h, http.MethodGet, "/admin/setup", "site.test", nil); a.code != http.StatusNotFound {
		t.Errorf("GET /admin/setup on another host answered %d, want 404", a.code)
	}

	form := url.Values{"email": {"a@example.com"}, "password": {"a long enough password"}, "password_confirm": {"a long enough password"}}
	req := httptest.NewRequest(http.MethodPost, "/admin/setup", strings.NewReader(form.Encode()))
	req.Host = "site.test"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("POST /admin/setup on another host answered %d, want 404", rec.Code)
	}
	var n int
	if err := database.Read.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil || n != 0 {
		t.Errorf("users after a refused setup: %d (%v), want 0", n, err)
	}
}

func TestTheStartupWarnsWhileTheAdminHostIsUnset(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))

	logAdminHostState(log, config.Config{})
	if n := strings.Count(buf.String(), "level=WARN"); n != 1 || !strings.Contains(buf.String(), "HOLZCLOUD_ADMIN_HOST") {
		t.Errorf("unset: %d WARN records, want one naming HOLZCLOUD_ADMIN_HOST:\n%s", n, buf.String())
	}

	buf.Reset()
	logAdminHostState(log, config.Config{AdminHost: "admin.test"})
	if buf.Len() != 0 {
		t.Errorf("with the host set the startup wrote: %s", buf.String())
	}
}
