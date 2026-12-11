// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/media"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/snippet"
	tmpl "github.com/holzcloud/holzcloud-cms/internal/template"
)

func TestRewritePreviewURLs(t *testing.T) {
	const base = "/admin/websites/7/preview"

	cases := map[string]struct {
		in   string
		want string
	}{
		"template asset": {
			`<link rel="stylesheet" href="/t/style.css">`,
			`<link rel="stylesheet" href="/admin/websites/7/preview/t/style.css">`,
		},
		"internal page link": {
			`<a href="/about">About</a>`,
			`<a href="/admin/websites/7/preview/about">About</a>`,
		},
		"home link": {
			`<a href="/">Home</a>`,
			`<a href="/admin/websites/7/preview/">Home</a>`,
		},
		"template image": {
			`<img src="/t/img/logo.png">`,
			`<img src="/admin/websites/7/preview/t/img/logo.png">`,
		},
		// /media/ is a public route in the same origin — rewriting it would
		// break every image and download link in the preview.
		"media src is preserved": {
			`<img src="/media/7/abc.png">`,
			`<img src="/media/7/abc.png">`,
		},
		"media href is preserved": {
			`<a href="/media/7/handbook.pdf">PDF</a>`,
			`<a href="/media/7/handbook.pdf">PDF</a>`,
		},
		"admin link is preserved": {
			`<a href="/admin/websites/7/pages">Back</a>`,
			`<a href="/admin/websites/7/pages">Back</a>`,
		},
		"protocol-relative url is preserved": {
			`<a href="//cdn.example.com/x.css">CDN</a>`,
			`<a href="//cdn.example.com/x.css">CDN</a>`,
		},
		"absolute url is untouched": {
			`<a href="https://example.com/">External</a>`,
			`<a href="https://example.com/">External</a>`,
		},
		"relative url is untouched": {
			`<a href="about.html">About</a>`,
			`<a href="about.html">About</a>`,
		},
		"multiple occurrences": {
			`<a href="/a">A</a><a href="/b">B</a><img src="/t/c.png">`,
			`<a href="/admin/websites/7/preview/a">A</a>` +
				`<a href="/admin/websites/7/preview/b">B</a>` +
				`<img src="/admin/websites/7/preview/t/c.png">`,
		},
		"no matches": {
			`<p>nothing to rewrite</p>`,
			`<p>nothing to rewrite</p>`,
		},
		// An uploaded theme may carry inline styles, and the same /t/ address
		// stands there as in a stylesheet.
		"inline style element": {
			`<style>@font-face { src: url("/t/fonts/a.woff2"); }</style>`,
			`<style>@font-face { src: url("/admin/websites/7/preview/t/fonts/a.woff2"); }</style>`,
		},
		"style attribute": {
			`<div style="background: url('/t/img/b.png')"></div>`,
			`<div style="background: url('/admin/websites/7/preview/t/img/b.png')"></div>`,
		},
	}

	for label, tc := range cases {
		got := string(rewritePreviewURLs([]byte(tc.in), base))
		if got != tc.want {
			t.Errorf("%s:\n got: %s\nwant: %s", label, got, tc.want)
		}
	}
}

func TestRewritePreviewCSSURLs(t *testing.T) {
	const base = "/admin/websites/7/preview"

	cases := map[string]struct {
		in   string
		want string
	}{
		"unquoted url": {
			`src: url(/t/fonts/a.woff2);`,
			`src: url(/admin/websites/7/preview/t/fonts/a.woff2);`,
		},
		"double-quoted url": {
			`src: url("/t/fonts/a.woff2");`,
			`src: url("/admin/websites/7/preview/t/fonts/a.woff2");`,
		},
		"single-quoted url": {
			`src: url('/t/fonts/a.woff2');`,
			`src: url('/admin/websites/7/preview/t/fonts/a.woff2');`,
		},
		"double-quoted import": {
			`@import "/t/print.css";`,
			`@import "/admin/websites/7/preview/t/print.css";`,
		},
		"single-quoted import": {
			`@import '/t/print.css';`,
			`@import '/admin/websites/7/preview/t/print.css';`,
		},
		"media is preserved": {
			`background: url("/media/7/abc.png");`,
			`background: url("/media/7/abc.png");`,
		},
		"assets are preserved": {
			`src: url("/assets/fonts/a.woff2");`,
			`src: url("/assets/fonts/a.woff2");`,
		},
		"absolute url is untouched": {
			`background: url("https://example.com/t/a.png");`,
			`background: url("https://example.com/t/a.png");`,
		},
		"relative url is untouched": {
			`src: url("fonts/a.woff2");`,
			`src: url("fonts/a.woff2");`,
		},
		"data url is untouched": {
			`background: url("data:image/svg+xml,<svg/>");`,
			`background: url("data:image/svg+xml,<svg/>");`,
		},
		"several in one stylesheet": {
			`@import "/t/a.css"; a { background: url(/t/b.png) } p { src: url("/t/c.woff2"), url('/t/d.woff2') }`,
			`@import "/admin/websites/7/preview/t/a.css"; a { background: url(/admin/websites/7/preview/t/b.png) } p { src: url("/admin/websites/7/preview/t/c.woff2"), url('/admin/websites/7/preview/t/d.woff2') }`,
		},
	}

	for label, tc := range cases {
		got := rewritePreviewCSSURLs([]byte(tc.in), base)
		if string(got) != tc.want {
			t.Errorf("%s:\n got: %s\nwant: %s", label, got, tc.want)
		}
		if twice := rewritePreviewCSSURLs(got, base); string(twice) != tc.want {
			t.Errorf("%s: a second pass changed the result:\n got: %s\nwant: %s", label, twice, tc.want)
		}
	}
}

// The preview shows what will be published, the featured image included — and,
// as the public page, never another website's.
func TestThePreviewCarriesTheFeaturedImage(t *testing.T) {
	h, _, database, ws := newTestAdmin(t)
	ctx := context.Background()
	store := media.NewStore(database)
	own, err := store.Create(ctx, ws.ID, "hof.jpg", "hof.jpg", "image/jpeg", 10, "h-hof")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	other, err := h.domains.CreateWebsite(ctx, "Andere", "")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	foreign, err := store.Create(ctx, other.ID, "fremd.jpg", "fremd.jpg", "image/jpeg", 10, "h-fremd")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/admin/websites/"+id64(ws.ID)+"/preview/", nil)
	imageOf := func(featured *int64) string {
		return h.previewPageContent(req, ws, &page.Page{Title: "Start", Slug: "home", FeaturedMediaID: featured}, snippet.Rendered{}).ImageURL
	}
	if got := imageOf(&own.ID); got != own.Path() {
		t.Errorf("ImageURL = %q, want %q", got, own.Path())
	}
	if got := imageOf(&foreign.ID); got != "" {
		t.Errorf("another website's picture reached the preview: %q", got)
	}
	if got := imageOf(nil); got != "" {
		t.Errorf("a page without a featured image got %q", got)
	}
}

// TestThePreviewServesTheThemeFontOnAHostThatIsNoWebsite follows the whole way a
// browser takes in the design preview: the stylesheet, the font addresses in
// it, the font files. The admin host belongs to no website here, so an address
// under /t/ would answer 404 there.
func TestThePreviewServesTheThemeFontOnAHostThatIsNoWebsite(t *testing.T) {
	const theme = "../../cmd/holzcloud/templates/public/weide"
	h, _, _, ws := newTestAdmin(t)
	// The harness's loader knows only the default theme, which has no font.
	h.loader = tmpl.NewLoader(t.TempDir(), os.DirFS(theme), nil, nil)

	get := func(websiteID int64, asset string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/admin/websites/"+id64(websiteID)+"/preview/t/"+asset, nil)
		req.Host = "admin.example:8080"
		req.SetPathValue("id", id64(websiteID))
		req.SetPathValue("path", asset)
		rec := httptest.NewRecorder()
		if err := h.HandlePreviewAsset(rec, req); err != nil {
			t.Fatalf("HandlePreviewAsset(%s): %v", asset, err)
		}
		return rec
	}

	css := get(ws.ID, "style.css")
	if css.Code != http.StatusOK {
		t.Fatalf("style.css: status %d", css.Code)
	}
	body := css.Body.String()
	if left := regexp.MustCompile(`url\(["']?/t/`).FindString(body); left != "" {
		t.Errorf("the stylesheet still asks the host for a theme file: %q", left)
	}

	prefix := "/admin/websites/" + id64(ws.ID) + "/preview/t/"
	fonts := regexp.MustCompile(`url\("(`+regexp.QuoteMeta(prefix)+`fonts/[^"]+)"\)`).FindAllStringSubmatch(body, -1)
	if len(fonts) != 2 {
		t.Fatalf("want both Manrope addresses under %sfonts/, got %v", prefix, fonts)
	}
	for _, m := range fonts {
		asset := strings.TrimPrefix(m[1], prefix)
		rec := get(ws.ID, asset)
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d", asset, rec.Code)
			continue
		}
		if ct := rec.Header().Get("Content-Type"); ct != "font/woff2" {
			t.Errorf("%s: Content-Type %q, want font/woff2", asset, ct)
		}
		want, err := os.ReadFile(theme + "/" + asset)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(rec.Body.Bytes(), want) {
			t.Errorf("%s: the bytes served are not the bytes of the file", asset)
		}
	}

	// A second website's stylesheet names its own preview, never the first's.
	other, err := h.domains.CreateWebsite(context.Background(), "Andere", "")
	if err != nil {
		t.Fatalf("CreateWebsite: %v", err)
	}
	otherCSS := get(other.ID, "style.css").Body.String()
	if want := "/admin/websites/" + id64(other.ID) + "/preview/t/fonts/"; !strings.Contains(otherCSS, want) {
		t.Errorf("the second website's stylesheet does not name %s", want)
	}
	if strings.Contains(otherCSS, prefix) {
		t.Errorf("the second website's stylesheet names the first website's preview")
	}
}
