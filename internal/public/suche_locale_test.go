// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/plugin"
	"github.com/holzcloud/holzcloud-cms/internal/plugin/wasmtest"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// The shipped search plugin builds a bare "/slug" for every hit inside a wasm
// guest the operator uploaded, so the guest cannot know the language prefix and
// changing it would only reach an installation after a re-upload. The host has
// the request: it filters the search to the language being served and puts the
// prefix on the link. This runs the real module through the server's chain.
func TestSucheUnderALanguagePrefixLinksIntoThatLanguage(t *testing.T) {
	module := wasmtest.Module(t, "../../plugins/suche/plugin.wasm")
	raw, err := os.ReadFile("../../plugins/suche/plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := plugin.ParseManifest(raw)
	if err != nil {
		t.Fatalf("the shipped manifest is invalid: %v", err)
	}

	h, database := newTestHandler(t)
	ws := multilingualSite(t, database, "fr")
	de := seedPageIn(t, database, ws.ID, "Hofladen", "hofladen", "Zyklopenwolle vom Hof.", "published", "", 0)
	seedPageIn(t, database, ws.ID, "Boutique", "boutique", "Zyklopenwolle de la ferme.", "published", "fr", de.ID)

	h.SetPlugins(loadPlugin(t, h, database, manifest, module, ws.ID))

	search := func(target string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "http://zweisprachig.test"+target, nil)
		req = req.WithContext(domain.WebsiteToContext(req.Context(), ws))
		// As main.go wires it: the language prefix is taken off first, the
		// plugin answers on what is left.
		LocaleMiddleware(web.SecureHeaders(h.PluginMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("%s ran past the plugin to the core", target)
		})))).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d, body: %s", target, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}

	fr := search("/fr/suche?q=Zyklopenwolle")
	if !strings.Contains(fr, `href="/fr/boutique"`) {
		t.Errorf("/fr/suche does not link the French page as /fr/boutique:\n%s", fr)
	}
	if strings.Contains(fr, "hofladen") {
		t.Errorf("/fr/suche lists the German page:\n%s", fr)
	}
	if strings.Contains(fr, `href="/boutique"`) {
		t.Errorf("/fr/suche links a hit without the language prefix:\n%s", fr)
	}

	main := search("/suche?q=Zyklopenwolle")
	if !strings.Contains(main, `href="/hofladen"`) {
		t.Errorf("/suche does not link the German page as /hofladen:\n%s", main)
	}
	if strings.Contains(main, "boutique") {
		t.Errorf("/suche lists the French page:\n%s", main)
	}
}

// Only a path on this server gets the prefix. A plugin's absolute address, or
// one that merely starts with two slashes, is somebody else's and is printed as
// it came — prefixing it would turn it into an address on this site.
func TestSearchDataPrefixesLocalPathsOnly(t *testing.T) {
	prefix := func(u string) string { return "/fr" + u }
	got := searchData(plugin.RenderSearch{Results: []plugin.RenderHit{
		{Title: "a", URL: "/seite"},
		{Title: "b", URL: "https://example.org/x"},
		{Title: "c", URL: "//example.org/x"},
	}}, prefix)

	want := []string{"/fr/seite", "https://example.org/x", "//example.org/x"}
	for i, w := range want {
		if got.Results[i].URL != w {
			t.Errorf("hit %d: URL = %q, want %q", i, got.Results[i].URL, w)
		}
	}
}
