// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package template

import (
	"context"
	"strings"
	"testing"
)

// renderSafeHTML renders a theme whose page view is body, the way a visitor
// would receive it, and returns the page.
func renderSafeHTML(t *testing.T, body string) string {
	t.Helper()
	dir, slug := installTheme(t, map[string]string{
		"layout.html": `<html><body>{{template "content" .}}</body></html>`,
		"page.html":   `{{define "content"}}` + body + `{{end}}`,
	})
	loader := NewLoader(dir, testTemplateFS(), nil, stubResolver{slug: slug})
	out, err := loader.RenderPage(context.Background(), 1, "page.html", testData())
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	return string(out)
}

// What a theme prints through safeHTML is held to the policy page content is
// held to, whatever the string says.
func TestSafeHTMLIsSanitised(t *testing.T) {
	cases := []struct {
		name string
		body string
		// gone are the fragments of the value that must not reach the page.
		gone []string
	}{{
		name: "inline script",
		body: "{{safeHTML `<script>markerInline()</script>`}}",
		gone: []string{"<script", "markerInline"},
	}, {
		name: "script with a source, passed by pipe",
		body: "{{`<script src=\"/marker-source.js\"></script>` | safeHTML}}",
		gone: []string{"<script", "marker-source"},
	}, {
		name: "meta refresh",
		body: "{{safeHTML `<meta http-equiv=\"refresh\" content=\"0;url=/marker-refresh\">`}}",
		gone: []string{"<meta", "http-equiv", "marker-refresh"},
	}, {
		name: "link element",
		body: "{{safeHTML `<link rel=\"stylesheet\" href=\"/marker-sheet.css\">`}}",
		gone: []string{"<link", "marker-sheet"},
	}, {
		name: "base element",
		body: "{{safeHTML `<base href=\"/marker-base/\">`}}",
		gone: []string{"<base", "marker-base"},
	}, {
		name: "iframe element",
		body: "{{safeHTML `<iframe src=\"/marker-frame\"></iframe>`}}",
		gone: []string{"<iframe", "marker-frame"},
	}, {
		name: "style element",
		body: "{{safeHTML `<style>.marker-rule{display:none}</style>`}}",
		gone: []string{"<style", "marker-rule"},
	}, {
		name: "form element",
		body: "{{safeHTML `<form action=\"/marker-action\"><input name=\"marker-field\"></form>`}}",
		gone: []string{"<form", "<input", "marker-action", "marker-field"},
	}, {
		name: "event handler on an image",
		body: "{{safeHTML `<img src=\"/marker.png\" onerror=\"markerHandler()\">`}}",
		gone: []string{"onerror", "markerHandler"},
	}, {
		name: "javascript address",
		body: "{{safeHTML `<a href=\"javascript:markerAddress()\">go</a>`}}",
		gone: []string{"javascript:", "markerAddress"},
	}, {
		name: "opening tag split over two calls",
		body: "{{safeHTML `<scr`}}{{safeHTML `ipt>markerSplit()</script>`}}",
		gone: []string{"<script", "</script"},
	}}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := renderSafeHTML(t, tc.body)
			for _, gone := range tc.gone {
				if strings.Contains(out, gone) {
					t.Errorf("%q reached the page:\n%s", gone, out)
				}
			}
		})
	}
}

// The helper is still for printing markup: what page content may carry stays.
func TestSafeHTMLKeepsPlainMarkupAndDropsClassAndStyle(t *testing.T) {
	out := renderSafeHTML(t,
		"{{safeHTML `<p class=\"marker-class\" style=\"color:red\">One <em>two</em> <b>three</b> <a href=\"/a\">four</a></p>`}}")

	for _, want := range []string{"<p>One ", "<em>two</em>", "<b>three</b>", `<a href="/a"`, "four</a></p>"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing from the page:\n%s", want, out)
		}
	}
	for _, gone := range []string{"class=", "marker-class", "style=", "color:red"} {
		if strings.Contains(out, gone) {
			t.Errorf("%q reached the page:\n%s", gone, out)
		}
	}
}

// An older theme that calls safeHTML keeps loading: the helper is still there
// and the template check accepts it.
func TestAThemeCallingSafeHTMLStillPassesTheCheck(t *testing.T) {
	problems := Check(themeFS(map[string]string{
		"layout.html": goodLayout,
		"page.html":   `{{define "content"}}{{safeHTML "<p>legacy</p>"}}<h1>{{safeHTML .Page.Title}}</h1>{{end}}`,
	}), nil)
	for _, p := range problems {
		t.Errorf("unexpected problem: %v", p)
	}
}
