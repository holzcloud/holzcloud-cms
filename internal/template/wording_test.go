// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package template

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubWords is a WordResolver that answers from a map, or fails.
type stubWords struct {
	words map[string]map[string]string
	fail  bool
}

func (s stubWords) ThemeWords(_ context.Context, _ int64, locale string) (map[string]string, error) {
	if s.fail {
		return nil, errors.New("the database is busy")
	}
	return s.words[locale], nil
}

// installTheme writes a theme the way an upload would.
func installTheme(t *testing.T, files map[string]string) (dir, slug string) {
	t.Helper()
	dir, slug = t.TempDir(), "eigen"
	themeDir := filepath.Join(dir, "templates", slug)
	if err := os.MkdirAll(filepath.Join(themeDir, "lang"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(themeDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, slug
}

var wordingTheme = map[string]string{
	"layout.html":  `<html><body><nav>{{t "Cart"}}|{{t "Search"}}</nav>{{template "content" .}}</body></html>`,
	"page.html":    `{{define "content"}}x{{end}}`,
	"lang/de.json": `{"Cart":"Warenkorb","Search":"Suche"}`,
}

// Precedence: the operator's word, then the theme's, then the key.
//
// All three have to be reachable from one render, because the mistake this
// guards against is a merge that drops the theme's words for every key the
// operator did not touch — which would leave a page with one right word and
// twenty English ones.
func TestTheOperatorsWordWinsAndTheRestStay(t *testing.T) {
	dir, slug := installTheme(t, wordingTheme)
	loader := NewLoader(dir, testTemplateFS(), nil, stubResolver{slug: slug})
	loader.SetWording(stubWords{words: map[string]map[string]string{
		"de": {"Cart": "Korb"},
	}})

	data := testData()
	data.Site.Locale = "de"
	out, err := loader.RenderPage(context.Background(), 1, "page.html", data)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	body := string(out)
	if !strings.Contains(body, "Korb|Suche") {
		t.Fatalf("want the operator's word and the theme's beside it, got:\n%s", body)
	}
}

// A language the operator has said nothing about is the theme's, untouched.
func TestALanguageWithNoOwnWordsIsTheThemesEntirely(t *testing.T) {
	dir, slug := installTheme(t, wordingTheme)
	loader := NewLoader(dir, testTemplateFS(), nil, stubResolver{slug: slug})
	loader.SetWording(stubWords{words: map[string]map[string]string{
		"fr": {"Cart": "Panier"},
	}})

	data := testData()
	data.Site.Locale = "de"
	out, err := loader.RenderPage(context.Background(), 1, "page.html", data)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !strings.Contains(string(out), "Warenkorb|Suche") {
		t.Errorf("French overrides reached a German page:\n%s", out)
	}
}

// A resolver that fails renders the theme's words rather than an error page.
//
// The wording is a convenience; the site is not. A settings table that is busy
// for a moment must not be able to answer a visitor with a 500.
func TestAFailingResolverFallsBackToTheThemeRatherThanFailing(t *testing.T) {
	dir, slug := installTheme(t, wordingTheme)
	loader := NewLoader(dir, testTemplateFS(), nil, stubResolver{slug: slug})
	loader.SetWording(stubWords{fail: true})

	data := testData()
	data.Site.Locale = "de"
	out, err := loader.RenderPage(context.Background(), 1, "page.html", data)
	if err != nil {
		t.Fatalf("a failing wording store took the page down: %v", err)
	}
	if !strings.Contains(string(out), "Warenkorb|Suche") {
		t.Errorf("the theme's own words are not on the page:\n%s", out)
	}
}

// A changed word reaches the page only once the cache is invalidated, and the
// test says so both ways round — the stale render is the bug that would
// otherwise be found by an operator saving and seeing nothing happen.
func TestAChangedWordNeedsTheCacheInvalidated(t *testing.T) {
	dir, slug := installTheme(t, wordingTheme)
	loader := NewLoader(dir, testTemplateFS(), nil, stubResolver{slug: slug})
	live := map[string]map[string]string{"de": {"Cart": "Korb"}}
	loader.SetWording(stubWords{words: live})

	data := testData()
	data.Site.Locale = "de"
	render := func() string {
		t.Helper()
		out, err := loader.RenderPage(context.Background(), 1, "page.html", data)
		if err != nil {
			t.Fatalf("render: %v", err)
		}
		return string(out)
	}

	if !strings.Contains(render(), "Korb") {
		t.Fatal("the first render does not carry the operator's word")
	}

	live["de"]["Cart"] = "Merkliste"
	if !strings.Contains(render(), "Korb") {
		t.Error("the cache is not holding the parsed set; this test no longer proves anything")
	}

	loader.InvalidateTemplateCache(1)
	if !strings.Contains(render(), "Merkliste") {
		t.Error("after invalidating, the new word does not reach the page — an operator saves and sees nothing")
	}
}

// An empty override is not a word.
//
// The store deletes an emptied entry rather than storing "", but a row from an
// older build or a hand-edited database must not be able to blank a button.
func TestAnEmptyOverrideDoesNotBlankTheWord(t *testing.T) {
	dir, slug := installTheme(t, wordingTheme)
	loader := NewLoader(dir, testTemplateFS(), nil, stubResolver{slug: slug})
	loader.SetWording(stubWords{words: map[string]map[string]string{
		"de": {"Cart": ""},
	}})

	data := testData()
	data.Site.Locale = "de"
	out, err := loader.RenderPage(context.Background(), 1, "page.html", data)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if !strings.Contains(string(out), "Warenkorb|Suche") {
		t.Errorf("an empty override blanked a word:\n%s", out)
	}
}

// An override for a word the theme does not mint changes nothing and breaks
// nothing. That is the ordinary state after switching themes.
func TestAnOverrideForAWordTheThemeDoesNotMintIsHarmless(t *testing.T) {
	dir, slug := installTheme(t, wordingTheme)
	loader := NewLoader(dir, testTemplateFS(), nil, stubResolver{slug: slug})
	loader.SetWording(stubWords{words: map[string]map[string]string{
		"de": {"Checkout": "Zur Kasse", "Cart": "Korb"},
	}})

	data := testData()
	data.Site.Locale = "de"
	out, err := loader.RenderPage(context.Background(), 1, "page.html", data)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	body := string(out)
	if !strings.Contains(body, "Korb|Suche") {
		t.Errorf("the words that do exist are wrong:\n%s", body)
	}
	if strings.Contains(body, "Zur Kasse") {
		t.Errorf("a word no template asks for reached the page:\n%s", body)
	}
}

// The operator types wording in the admin and it overrides the theme's word for
// the same key, so what th prints may be HTML from a person. It passes the one
// policy every user HTML passes: inline markup stays, script does not.
func TestOperatorWordingThroughThIsSanitised(t *testing.T) {
	theme := map[string]string{
		"layout.html":  `<html><body><p class="s">{{th "Read the <em>whole</em> post"}}</p>{{template "content" .}}</body></html>`,
		"page.html":    `{{define "content"}}x{{end}}`,
		"lang/de.json": `{"Read the <em>whole</em> post":"Den <em>ganzen</em> Beitrag lesen"}`,
	}
	dir, slug := installTheme(t, theme)
	loader := NewLoader(dir, testTemplateFS(), nil, stubResolver{slug: slug})
	loader.SetWording(stubWords{words: map[string]map[string]string{
		"de": {"Read the <em>whole</em> post": `<em>neu</em><script>alert(1)</script>` +
			`<img src="/x.png" onerror="alert(2)">` +
			`<a href="javascript:alert(3)">klick</a><a href="/kontakt">Kontakt</a>`},
	}})

	data := testData()
	data.Site.Locale = "de"
	out, err := loader.RenderPage(context.Background(), 1, "page.html", data)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	body := string(out)
	if !strings.Contains(body, "<em>neu</em>") {
		t.Errorf("inline markup of the operator's word was removed:\n%s", body)
	}
	if !strings.Contains(body, `<a href="/kontakt"`) {
		t.Errorf("a plain link was removed:\n%s", body)
	}
	for _, bad := range []string{"<script", "alert(1)", "onerror", "javascript:"} {
		if strings.Contains(body, bad) {
			t.Errorf("%q reached the page through th:\n%s", bad, body)
		}
	}
}

// What the policy does to a theme author's own markup inside a th sentence.
// TEMPLATE-SPEC §2.5 states exactly this, so the two are held together here.
func TestThKeepsInlineMarkupAndLinksAndDropsClassAndStyle(t *testing.T) {
	theme := map[string]string{
		"layout.html": `<html><body>{{th "Hello <em class=\"x\" style=\"color:red\">there</em> <a href=\"/a\" class=\"y\">link</a> <b>bold</b>"}}{{template "content" .}}</body></html>`,
		"page.html":   `{{define "content"}}x{{end}}`,
	}
	dir, slug := installTheme(t, theme)
	loader := NewLoader(dir, testTemplateFS(), nil, stubResolver{slug: slug})

	out, err := loader.RenderPage(context.Background(), 1, "page.html", testData())
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	body := string(out)
	t.Logf("rendered: %s", body)
	for _, want := range []string{"<em>there</em>", `<a href="/a"`, "<b>bold</b>"} {
		if !strings.Contains(body, want) {
			t.Errorf("want %q kept:\n%s", want, body)
		}
	}
	for _, gone := range []string{"class=", "style="} {
		if strings.Contains(body, gone) {
			t.Errorf("%q survived the policy:\n%s", gone, body)
		}
	}
}
