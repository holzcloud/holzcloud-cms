// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package tmplmgr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTemplateDir materialises a template directory from name -> content.
func writeTemplateDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// refsContain reports whether any finding mentions the given URL.
func refsContain(refs []ExternalRef, url string) bool {
	for _, ref := range refs {
		if ref.URL == url {
			return true
		}
	}
	return false
}

func TestCheckNoExternalRefsFindsRemoteSubresources(t *testing.T) {
	cases := map[string]struct {
		files map[string]string
		url   string
	}{
		"remote stylesheet": {
			map[string]string{"layout.html": `<link rel="stylesheet" href="https://cdn.example.com/a.css">`},
			"https://cdn.example.com/a.css",
		},
		"google font": {
			map[string]string{"layout.html": `<link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=Inter">`},
			"https://fonts.googleapis.com/css2?family=Inter",
		},
		"remote script": {
			map[string]string{"page.html": `<script src="https://cdn.example.com/x.js"></script>`},
			"https://cdn.example.com/x.js",
		},
		"protocol-relative": {
			map[string]string{"page.html": `<script src="//cdn.example.com/x.js"></script>`},
			"//cdn.example.com/x.js",
		},
		"remote image": {
			map[string]string{"home.html": `<img src="http://example.com/logo.png">`},
			"http://example.com/logo.png",
		},
		"iframe": {
			map[string]string{"home.html": `<iframe src="https://www.youtube.com/embed/x"></iframe>`},
			"https://www.youtube.com/embed/x",
		},
		"css font-face": {
			map[string]string{"style.css": `@font-face{src:url(https://fonts.gstatic.com/s/inter.woff2)}`},
			"https://fonts.gstatic.com/s/inter.woff2",
		},
		"css import": {
			map[string]string{"style.css": `@import "https://cdn.example.com/reset.css";`},
			"https://cdn.example.com/reset.css",
		},
		"inline style block": {
			map[string]string{"layout.html": `<style>body{background:url("https://example.com/bg.jpg")}</style>`},
			"https://example.com/bg.jpg",
		},
		"style attribute": {
			map[string]string{"page.html": `<div style="background:url(https://example.com/bg.jpg)"></div>`},
			"https://example.com/bg.jpg",
		},
		"srcset": {
			map[string]string{"home.html": `<img srcset="/a.png 1x, https://cdn.example.com/b.png 2x">`},
			"https://cdn.example.com/b.png",
		},
		"preconnect": {
			map[string]string{"layout.html": `<link rel="preconnect" href="https://fonts.gstatic.com">`},
			"https://fonts.gstatic.com",
		},
		"svg external image": {
			map[string]string{"icon.svg": `<svg><image href="https://example.com/x.png"/></svg>`},
			"https://example.com/x.png",
		},
		"svg prefixed image": {
			map[string]string{"icon.svg": `<svg:svg xmlns:svg="http://www.w3.org/2000/svg"><svg:image href="https://evil.example/i.png"/></svg:svg>`},
			"https://evil.example/i.png",
		},
		"stylesheet preload rel": {
			map[string]string{"layout.html": `<link rel="stylesheet preload" href="https://cdn.example.com/a.css">`},
			"https://cdn.example.com/a.css",
		},
		"alternate stylesheet rel": {
			map[string]string{"layout.html": `<link rel="alternate stylesheet" href="https://cdn.example.com/b.css">`},
			"https://cdn.example.com/b.css",
		},
		"body background": {
			map[string]string{"page.html": `<body background="https://evil.example/b.png">`},
			"https://evil.example/b.png",
		},
		"table background protocol-relative": {
			map[string]string{"page.html": `<table background="//evil.example/b.png"><tr><td>x</td></tr></table>`},
			"//evil.example/b.png",
		},
		"slash backslash host": {
			map[string]string{"page.html": `<img src="/\evil.example/e.png">`},
			`/\evil.example/e.png`,
		},
		"double backslash host": {
			map[string]string{"page.html": `<img src="\\evil.example/e.png">`},
			`\\evil.example/e.png`,
		},
		"slash tab slash host": {
			map[string]string{"page.html": "<img src=\"/\t/evil.example/e.png\">"},
			"/\t/evil.example/e.png",
		},
		"meta refresh": {
			map[string]string{"page.html": `<meta http-equiv="refresh" content="0;url=https://evil.example/">`},
			"https://evil.example/",
		},
		"meta refresh quoted upper-case URL": {
			map[string]string{"page.html": `<meta http-equiv="refresh" content="5; URL='https://evil.example/q'">`},
			"https://evil.example/q",
		},
		"meta refresh comma separator": {
			map[string]string{"page.html": `<meta http-equiv="refresh" content="0,https://evil.example/c">`},
			"https://evil.example/c",
		},
		"meta refresh upper-case attribute": {
			map[string]string{"page.html": `<META HTTP-EQUIV="Refresh" CONTENT="0; url=//evil.example/u">`},
			"//evil.example/u",
		},
		"base href": {
			map[string]string{"layout.html": `<base href="https://evil.example/">`},
			"https://evil.example/",
		},
		"link imagesrcset": {
			map[string]string{"layout.html": `<link rel="preload" as="image" imagesrcset="https://evil.example/i.png 1x, /t/i2.png 2x">`},
			"https://evil.example/i.png",
		},
		"template action after the host": {
			map[string]string{"page.html": `<img src="https://evil.example/x.png?v={{.Site.Name}}">`},
			"https://evil.example/x.png?v={{.Site.Name}}",
		},
	}

	for label, tc := range cases {
		refs := CheckNoExternalRefs(writeTemplateDir(t, tc.files))
		if len(refs) == 0 {
			t.Errorf("%s: no external reference detected", label)
			continue
		}
		if !refsContain(refs, tc.url) {
			t.Errorf("%s: expected %q among %v", label, tc.url, refs)
		}
	}
}

// Self-hosted assets and ordinary content must not be flagged; a false positive
// would block a perfectly valid template.
func TestCheckNoExternalRefsAllowsSelfHostedAndContent(t *testing.T) {
	files := map[string]string{
		"layout.html": `<!DOCTYPE html><html><head>
			<link rel="stylesheet" href="/t/style.css">
			<link rel="icon" href="favicon.ico">
			<link rel="canonical" href="https://example.com/page">
			<link rel="alternate" hreflang="en" href="https://example.com/en/">
			<style>@font-face{font-family:Inter;src:url("/t/fonts/inter.woff2") format("woff2")}</style>
			</head><body>
			<a href="https://github.com/holzcloud">Ein ganz normaler Link</a>
			<a href="mailto:info@example.com">Mail</a>
			<img src="/media/1/foto.png" srcset="/media/1/foto.png 1x, /media/1/foto@2x.png 2x">
			<img src="{{.Site.Logo}}">
			<img src="data:image/gif;base64,R0lGODlhAQABAAAAACw=">
			<link rel="stylesheet" href="/t/a.css">
			<link rel="alternate" href="https://other.example/feed">
			<link rel="alternate" type="application/rss+xml" href="https://other.example/rss.xml">
			<link rel="preload" as="image" imagesrcset="/t/p.png 1x, /t/p2.png 2x">
			<meta http-equiv="refresh" content="300">
			<meta http-equiv="refresh" content="0;url=/neu">
			<meta http-equiv="refresh" content="0;url={{.Site.URL}}/neu">
			<meta http-equiv="content-type" content="text/html; charset=utf-8">
			<base href="/t/">
			<img src="{{.Site.URL}}/x.png">
			<img src="{{.Site.Logo}}?v=2">
			<script src="/assets/htmx.min.js"></script>
			<div style="background:url(/t/bg.png)"></div>
			<svg><use href="#icon"/></svg>
			<table background="/t/b.png"><tr><td>x</td></tr></table>
			</body></html>`,
		"page.html":  `{{define "content"}}<article>{{.Page.ContentHTML}}</article>{{end}}`,
		"style.css":  `body{background:url("../img/bg.png")} @import "reset.css";`,
		"reset.css":  `*{margin:0}`,
		"readme.txt": `https://example.com is mentioned in prose only`,
	}

	if refs := CheckNoExternalRefs(writeTemplateDir(t, files)); len(refs) != 0 {
		t.Errorf("false positives on a self-hosted template: %v", refs)
	}
}

// The shipped templates must satisfy the rule they enforce on uploads.
func TestBuiltinTemplatesLoadNothingExternal(t *testing.T) {
	root := filepath.Join("..", "..", "cmd", "holzcloud", "templates")
	for _, sub := range []string{"admin", "public"} {
		dir := filepath.Join(root, sub)
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("template directory %s missing: %v", dir, err)
		}
		if refs := CheckNoExternalRefs(dir); len(refs) != 0 {
			t.Errorf("%s templates load external resources: %v", sub, refs)
		}
	}
}

// The upload path must refuse such an archive outright.
func TestExtractTemplateRejectsExternalResources(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "theme")
	r := buildZip(t,
		zipEntry{name: "layout.html", body: []byte(
			`<html><head><link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=Inter"></head><body>{{template "content" .}}</body></html>`)},
		zipEntry{name: "page.html", body: []byte(`{{define "content"}}x{{end}}`)},
	)

	err := ExtractTemplate(r, int64(r.Len()), dest, 1<<20, nil)
	if err == nil {
		t.Fatal("expected the archive to be rejected")
	}
	if !strings.Contains(err.Error(), "external") {
		t.Errorf("unexpected error: %v", err)
	}
	if !strings.Contains(err.Error(), "fonts.googleapis.com") {
		t.Errorf("error should name the offending URL: %v", err)
	}
	if _, statErr := os.Stat(dest); statErr == nil {
		t.Error("the rejected template was installed anyway")
	}
}

// On a fresh install data/templates/ does not exist yet. Extraction places its
// temp directory next to the destination, so without creating that parent first
// the very first upload an operator ever makes fails.
func TestExtractTemplateCreatesMissingTemplatesDirectory(t *testing.T) {
	// Nothing below dataDir exists, exactly like a first run.
	dataDir := t.TempDir()
	dest := filepath.Join(dataDir, "templates", "theme")

	r := buildZip(t, validTemplate()...)
	if err := ExtractTemplate(r, int64(r.Len()), dest, 1<<20, nil); err != nil {
		t.Fatalf("first upload on a fresh install failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "layout.html")); err != nil {
		t.Errorf("template was not installed: %v", err)
	}
}

// A template that bundles its own font is exactly what the rule asks for.
func TestExtractTemplateAcceptsBundledFont(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "theme")
	r := buildZip(t,
		zipEntry{name: "layout.html", body: []byte(
			`<html><head><link rel="stylesheet" href="/t/style.css"></head><body>{{template "content" .}}</body></html>`)},
		zipEntry{name: "page.html", body: []byte(`{{define "content"}}x{{end}}`)},
		zipEntry{name: "style.css", body: []byte(
			`@font-face{font-family:Inter;src:url("/t/fonts/inter.woff2") format("woff2")}`)},
		zipEntry{name: "fonts/inter.woff2", body: []byte("wOF2fake")},
	)

	if err := ExtractTemplate(r, int64(r.Len()), dest, 1<<20, nil); err != nil {
		t.Fatalf("a template bundling its own font was rejected: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "fonts", "inter.woff2")); err != nil {
		t.Errorf("bundled font was not installed: %v", err)
	}
}

// The templates this binary ships have to pass the check an uploaded one has to
// pass. Nothing enforced that: the rule was applied at upload, and the built-in
// themes went in through the repository, past the gate rather than through it.
func TestBuiltinTemplatesHaveNoExternalRefs(t *testing.T) {
	const root = "../../cmd/holzcloud/templates/public"

	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("read shipped templates: %v", err)
	}

	var themes int
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		themes++
		for _, ref := range CheckNoExternalRefs(filepath.Join(root, e.Name())) {
			t.Errorf("shipped template %q loads something from a third party: %s", e.Name(), ref)
		}
	}

	// Without this the test passes just as loudly when the path is wrong.
	if themes == 0 {
		t.Fatalf("no shipped templates found under %s", root)
	}
}

// An off-site meta refresh is not a subresource the CSP stops: it sends the
// visitor away. The upload refuses it and the message names file and construct.
func TestExtractTemplateRejectsAnOffSiteMetaRefresh(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "theme")
	r := buildZip(t, validTemplate(zipEntry{
		name: "extra.html",
		body: []byte(`<html><head><meta http-equiv="refresh" content="0;url=https://evil.example/"></head><body>x</body></html>`),
	})...)

	err := ExtractTemplate(r, int64(r.Len()), dest, 1<<20, nil)
	if err == nil {
		t.Fatal("an archive with an off-site meta refresh was accepted")
	}
	for _, want := range []string{"extra.html", "meta refresh", "evil.example"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the message should contain %q: %v", want, err)
		}
	}
	if _, statErr := os.Stat(dest); statErr == nil {
		t.Error("the rejected template was installed anyway")
	}
}

// cssCarriers puts one piece of CSS where the three readers of CSS look: a
// stylesheet file, a <style> element and a style attribute. The attribute uses
// whichever quote the CSS does not.
func cssCarriers(css string) map[string]map[string]string {
	attr := `<div style="` + css + `">x</div>`
	if strings.Contains(css, `"`) {
		attr = `<div style='` + css + `'>x</div>`
	}
	return map[string]map[string]string{
		"css file":        {"style.css": css},
		"style element":   {"page.html": `<style>` + css + `</style>`},
		"style attribute": {"page.html": attr},
	}
}

// A browser reads CSS through comments and escapes and fetches through more
// functions than url(): each of these reaches another origin.
func TestCheckNoExternalRefsReadsCSSTheWayABrowserDoes(t *testing.T) {
	cases := map[string]struct{ css, url string }{
		"image-set string":         {`background:image-set("https://evil.example/c.png" 1x)`, "https://evil.example/c.png"},
		"webkit image-set":         {`background:-webkit-image-set('//evil.example/c.png' 1x)`, "//evil.example/c.png"},
		"escaped url function":     {`background:u\72l(https://evil.example/d.png)`, "https://evil.example/d.png"},
		"escaped slashes":          {`background:url(\2f \2f evil.example/d.png)`, "//evil.example/d.png"},
		"comment before string":    {`background:url(/* x */"https://evil.example/e.png")`, "https://evil.example/e.png"},
		"image() string":           {`background:image("https://evil.example/f.png")`, "https://evil.example/f.png"},
		"src() string":             {`background:src("https://evil.example/g.png")`, "https://evil.example/g.png"},
		"image-set with a url":     {`background:image-set(url(https://evil.example/h.png) 1x)`, "https://evil.example/h.png"},
		"second image-set string":  {`background:image-set("/t/a.png" 1x, "https://evil.example/i.png" 2x)`, "https://evil.example/i.png"},
		"escaped scheme in string": {`background:url("\68ttps://evil.example/j.png")`, "https://evil.example/j.png"},
	}
	for label, tc := range cases {
		for carrier, files := range cssCarriers(tc.css) {
			refs := CheckNoExternalRefs(writeTemplateDir(t, files))
			if !refsContain(refs, tc.url) {
				t.Errorf("%s in a %s: expected %q among %v", label, carrier, tc.url, refs)
			}
		}
	}
}

// Decoding must not turn a harmless value into a match: these are fine.
func TestCheckNoExternalRefsAllowsHarmlessCSS(t *testing.T) {
	for label, css := range map[string]string{
		"root-relative url":        `background:url(/t/a.png)`,
		"escaped space in string":  `background:url("/t/\2f x")`,
		"image-set self-hosted":    `background:image-set("/t/a.png" 1x, "/t/a@2x.png" 2x)`,
		"string that is only text": `content:"https://example.com"`,
		"font-face":                `@font-face{font-family:X;src:url(/t/fonts/x.woff2) format("woff2")}`,
		"comment holding an url":   `/* url(https://example.com/x.png) */ color:red`,
		"escaped text in string":   `content:"caf\e9 \"quoted\""`,
		"font-src like name":       `x:font-src("https://example.com")`,
		"data uri":                 `background:url(data:image/gif;base64,R0lGODlhAQABAAAAACw=)`,
	} {
		for carrier, files := range cssCarriers(css) {
			if refs := CheckNoExternalRefs(writeTemplateDir(t, files)); len(refs) != 0 {
				t.Errorf("%s in a %s: false positive %v", label, carrier, refs)
			}
		}
	}
}
