// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package privacy

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
)

func allFeatures() Features {
	return Features{Shop: true, PriceChoice: true, Payment: true, ProtectedPages: true, Forms: true}
}

func TestCookieRegisterReadsTheCodesConstants(t *testing.T) {
	got := Cookies(allFeatures())
	if len(got) != 4 {
		t.Fatalf("want 4 cookies, got %d: %+v", len(got), got)
	}
	// The order is part of the contract: the text prints rows in it.
	wantConst := []Cookie{
		{Name: shop.CartCookieName, Lifetime: shop.CartLifetime, Trigger: TriggerBasket},
		{Name: shop.CheckoutStampCookieName, Lifetime: shop.CheckoutStampLifetime, Trigger: TriggerCheckout},
		{Name: shop.AudienceCookieName, Lifetime: shop.AudienceLifetime, Trigger: TriggerPriceView},
		{Name: page.UnlockCookiePrefix + "N", Lifetime: page.UnlockLifetime, Trigger: TriggerUnlock},
	}
	// Pinned literals as well: a constant that moves must be noticed here, not
	// only followed.
	wantLiteral := []Cookie{
		{Name: "hc_warenkorb", Lifetime: 30 * 24 * time.Hour, Trigger: TriggerBasket},
		{Name: "hc_kasse", Lifetime: 2 * time.Hour, Trigger: TriggerCheckout},
		{Name: "hc_preise", Lifetime: 30 * 24 * time.Hour, Trigger: TriggerPriceView},
		{Name: "hc_frei_N", Lifetime: 12 * time.Hour, Trigger: TriggerUnlock},
	}
	for i := range got {
		if got[i] != wantConst[i] {
			t.Errorf("entry %d reads %+v, the constants say %+v", i, got[i], wantConst[i])
		}
		if got[i] != wantLiteral[i] {
			t.Errorf("entry %d is %+v, the pinned literal is %+v: if the cookie was meant to change, change the literal and review the privacy text together", i, got[i], wantLiteral[i])
		}
	}
}

func TestRegisterFollowsTheFeatures(t *testing.T) {
	names := func(f Features) string {
		var n []string
		for _, c := range Cookies(f) {
			n = append(n, c.Name)
		}
		return strings.Join(n, ",")
	}
	cases := []struct {
		name string
		f    Features
		want string
	}{
		{"none", Features{}, ""},
		{"shop", Features{Shop: true}, "hc_warenkorb,hc_kasse"},
		{"shop and price choice", Features{Shop: true, PriceChoice: true}, "hc_warenkorb,hc_kasse,hc_preise"},
		{"price choice without shop", Features{PriceChoice: true}, ""},
		{"protected pages", Features{ProtectedPages: true}, "hc_frei_N"},
		{"payment and forms add none", Features{Shop: true, Payment: true, Forms: true}, "hc_warenkorb,hc_kasse"},
		{"payment without shop", Features{Payment: true, Forms: true}, ""},
	}
	for _, c := range cases {
		if got := names(c.f); got != c.want {
			t.Errorf("%s: cookies %q, want %q", c.name, got, c.want)
		}
	}
}

// writerFiles are the only non-test files that write a cookie. The session
// cookie of the admin is named through the scs configuration in
// internal/auth/session.go and not through SetCookie, and it is not a public
// cookie, so it is not in the register. internal/admin/oidc.go sets short-lived
// sign-in cookies for the admin only. internal/public/plugins.go used to name
// Set-Cookie on the deny list of headers a plugin may not set; since the
// allow list replaced it, it names no cookie at all, and plugin_response_test.go
// holds that a plugin's Set-Cookie is still dropped.
var writerFiles = map[string]bool{
	"internal/shop/cart.go":             true,
	"internal/shop/pricing.go":          true,
	"internal/public/access.go":         true,
	"internal/public/checkout_guard.go": true,
	"internal/admin/oidc.go":            true,
}

// cookieWriting reports whether Go source writes a cookie: a call of a function
// named SetCookie, a composite literal of http.Cookie, or a string literal
// equal to set-cookie in any case.
func cookieWriting(name string, src any) (bool, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		return false, err
	}
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			switch fn := x.Fun.(type) {
			case *ast.SelectorExpr:
				if fn.Sel.Name == "SetCookie" {
					found = true
				}
			case *ast.Ident:
				if fn.Name == "SetCookie" {
					found = true
				}
			}
		case *ast.CompositeLit:
			if sel, ok := x.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Cookie" {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == "http" {
					found = true
				}
			}
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				if s, err := strconv.Unquote(x.Value); err == nil && strings.EqualFold(s, "set-cookie") {
					found = true
				}
			}
		}
		return true
	})
	return found, nil
}

func TestEveryCookieWriterIsAccountedFor(t *testing.T) {
	root := filepath.Join("..", "..")
	// Hidden directories (.git, worktrees, local tooling) are skipped below;
	// a worktree holds a whole copy of the tree.
	skip := map[string]bool{"build": true, "node_modules": true, "vendor": true, "data": true}
	var parsed int
	writers := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if (skip[d.Name()] || strings.HasPrefix(d.Name(), ".")) && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		parsed++
		ok, err := cookieWriting(path, src)
		if err != nil {
			return err
		}
		if ok {
			rel, _ := filepath.Rel(root, path)
			writers[filepath.ToSlash(rel)] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if parsed < 150 {
		t.Fatalf("only %d Go files parsed: the walk no longer sees the tree", parsed)
	}
	var unknown []string
	for w := range writers {
		if !writerFiles[w] {
			unknown = append(unknown, w)
		}
	}
	sort.Strings(unknown)
	for _, w := range unknown {
		t.Errorf("%s writes a cookie and is not a known writer: a new cookie must be added to the register in cookies.go, to the privacy page in privacy_page.go and texts/, and to this list", w)
	}
	for w := range writerFiles {
		if !writers[w] {
			t.Errorf("%s is listed as a cookie writer but no longer contains one: update the list", w)
		}
	}
}

func TestCookieWriterDetectionSeesACall(t *testing.T) {
	sources := map[string]string{
		"call":    "package x\nimport \"net/http\"\nfunc f(w http.ResponseWriter){ http.SetCookie(w, nil) }\n",
		"literal": "package x\nimport \"net/http\"\nvar c = &http.Cookie{Name: \"a\"}\n",
		"header":  "package x\nvar h = \"Set-Cookie\"\n",
	}
	for name, src := range sources {
		ok, err := cookieWriting(name+".go", src)
		if err != nil || !ok {
			t.Errorf("%s: writer not detected (found=%v err=%v)", name, ok, err)
		}
	}
	without := "package x\nimport \"net/http\"\nfunc f(w http.ResponseWriter){ w.WriteHeader(200) }\n"
	ok, err := cookieWriting("without.go", without)
	if err != nil || ok {
		t.Errorf("source without a cookie writer reported as one (found=%v err=%v)", ok, err)
	}
}
