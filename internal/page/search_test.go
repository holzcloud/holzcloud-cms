// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package page

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The whole feature rests on FTS5 being compiled into the pure-Go driver and on
// remove_diacritics finding "Möbel" when a visitor types "mobel" — decisive for //nolint:german — the example word
// a German-language CMS.
func TestSearchFindsPagesIgnoringDiacritics(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()
	seed(t, s, ws, "Möbel aus Eiche", "moebel", "Wir bauen Schränke und Türen.", "published")
	seed(t, s, ws, "Kontakt", "kontakt", "Rufen Sie an.", "published")

	results, err := s.SearchPages(ctx, ws, "mobel", false, 20)
	if err != nil {
		t.Fatalf("SearchPages: %v", err)
	}
	if len(results) != 1 || results[0].Page.Slug != "moebel" {
		t.Fatalf("got %d results (%+v), want the Möbel page", len(results), results) //nolint:german — the message quotes the German fixture it is about
	}
}

func TestSearchHighlightsBodyMatches(t *testing.T) {
	s, ws := newTestStore(t)
	seed(t, s, ws, "Leistungen", "leistungen", "Wir bauen Schränke, Türen und Treppen aus Massivholz.", "published")

	results, err := s.SearchPages(context.Background(), ws, "Treppen", false, 20)
	if err != nil {
		t.Fatalf("SearchPages: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	if !strings.Contains(string(results[0].Snippet), "<mark>Treppen</mark>") {
		t.Errorf("body match not highlighted: %q", results[0].Snippet)
	}
}

// The snippet is built from page text, so it is user input reaching the admin's
// browser as HTML. Escaping has to happen before the sentinels become tags.
// Inline code is the way a page carries a tag as visible text: the rendered
// HTML holds it as entities, the index holds the literal characters, and the
// snippet has to show them escaped.
func TestSearchSnippetEscapesPageContent(t *testing.T) {
	s, ws := newTestStore(t)
	md := "Ein `<script>alert(1)</script>` und ein Treppengeländer."
	rendered, err := RenderMarkdown(md)
	if err != nil {
		t.Fatalf("RenderMarkdown: %v", err)
	}
	if _, err := s.CreatePage(context.Background(), PageCreate{
		WebsiteID: ws, Title: "Test", Slug: "test", Markdown: md, HTML: rendered, Status: "published",
	}); err != nil {
		t.Fatalf("CreatePage: %v", err)
	}

	results, err := s.SearchPages(context.Background(), ws, "Treppengeländer", false, 20)
	if err != nil {
		t.Fatalf("SearchPages: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	snippet := string(results[0].Snippet)
	if strings.Contains(snippet, "<script") {
		t.Errorf("script survived into the snippet: %q", snippet)
	}
	if !strings.Contains(snippet, "&lt;script") {
		t.Errorf("the tag was not escaped: %q", snippet)
	}
}

// A bare MATCH over user text is a syntax-error vector: a stray quote or a
// bare operator makes SQLite reject the statement, so the search 500s instead
// of returning nothing.
func TestSearchSurvivesFTSMetacharacters(t *testing.T) {
	s, ws := newTestStore(t)
	seed(t, s, ws, "Kontakt", "kontakt", "Rufen Sie an.", "published")

	for _, q := range []string{
		`"`, `O"Brien`, `AND`, `NOT OR`, `*`, `^foo`, `a:b`, `(unbalanced`, `-`, `""`,
	} {
		if _, err := s.SearchPages(context.Background(), ws, q, false, 20); err != nil {
			t.Errorf("query %q returned an error: %v", q, err)
		}
	}
}

func TestFTSQueryQuotesEveryTerm(t *testing.T) {
	cases := map[string]string{
		"":           "",
		"   ":        "",
		"moebel":     `"moebel"*`,
		"alte eiche": `"alte" AND "eiche"*`,
		`O"Brien`:    `"O""Brien"*`,
		"AND":        `"AND"*`,
	}
	for in, want := range cases {
		if got := FTSQuery(in); got != want {
			t.Errorf("FTSQuery(%q) = %q; want %q", in, got, want)
		}
	}
}

// The public search must obey exactly the same visibility rules as the page
// handler — a draft that turns up in search results is a draft leak.
func TestSearchHidesDraftsFromThePublic(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()
	seed(t, s, ws, "Geheim", "geheim", "streng geheimes Treppenprojekt", "draft")

	public, err := s.SearchPages(ctx, ws, "Treppenprojekt", false, 20)
	if err != nil {
		t.Fatalf("SearchPages: %v", err)
	}
	if len(public) != 0 {
		t.Errorf("a draft turned up in the public search: %+v", public)
	}

	admin, err := s.SearchPages(ctx, ws, "Treppenprojekt", true, 20)
	if err != nil {
		t.Fatalf("SearchPages (admin): %v", err)
	}
	if len(admin) != 1 {
		t.Errorf("the admin search does not find drafts: %+v", admin)
	}
}

// A trashed page's terms must leave the index, or search resurrects it.
func TestSearchDropsTrashedPages(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()
	p := seed(t, s, ws, "Weg", "weg", "Treppenhaus", "published")

	if err := s.TrashPage(ctx, p.ID); err != nil {
		t.Fatalf("TrashPage: %v", err)
	}
	results, err := s.SearchPages(ctx, ws, "Treppenhaus", false, 20)
	if err != nil {
		t.Fatalf("SearchPages: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("a trashed page is still searchable: %+v", results)
	}
}

// The index is kept in sync by triggers; an edit that did not reach it would
// leave the old text findable and the new text invisible.
func TestSearchIndexFollowsEdits(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()
	p := seed(t, s, ws, "Titel", "titel", "Wintergarten", "published")

	if err := s.UpdatePage(ctx, p.ID, PageUpdate{
		Title: "Titel", Slug: "titel", Markdown: "Dachstuhl", HTML: "<p>Dachstuhl</p>",
		Status: "published", ExpectedVersion: p.Version,
	}); err != nil {
		t.Fatalf("UpdatePage: %v", err)
	}

	if old, _ := s.SearchPages(ctx, ws, "Wintergarten", false, 20); len(old) != 0 {
		t.Errorf("the replaced text is still findable: %+v", old)
	}
	if fresh, _ := s.SearchPages(ctx, ws, "Dachstuhl", false, 20); len(fresh) != 1 {
		t.Errorf("the new text is not findable: %+v", fresh)
	}
}

// Scheduling is a read-time predicate, so a page with a future publish_at must
// be invisible everywhere a visitor can look.
func TestScheduledPageIsInvisibleUntilItsMoment(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()
	future := time.Now().UTC().Add(24 * time.Hour)

	p, err := s.CreatePage(ctx, PageCreate{
		WebsiteID: ws, Title: "Aktion", Slug: "aktion",
		Markdown: "Sommeraktion", HTML: "<p>Sommeraktion</p>", Status: "published",
		Schedule: PageSchedule{PublishAt: &future},
	})
	if err != nil {
		t.Fatalf("CreatePage: %v", err)
	}

	if got, _ := s.GetPublishedPage(ctx, ws, "aktion"); got != nil {
		t.Error("a scheduled page is already served")
	}
	if got, _ := s.GetHomePage(ctx, ws); got != nil {
		t.Error("a scheduled page stands in as the home page")
	}
	entries, _ := s.ListPublishedForSitemap(ctx, ws)
	if len(entries) != 0 {
		t.Errorf("a scheduled page is in the sitemap: %+v", entries)
	}
	if hits, _ := s.SearchPages(ctx, ws, "Sommeraktion", false, 20); len(hits) != 0 {
		t.Error("a scheduled page is findable through public search")
	}

	// It is still the operator's page: the admin list has to show it.
	pages, total, _ := s.ListPages(ctx, ws, ListFilter{Page: 1, PerPage: 20})
	if total != 1 || len(pages) != 1 || !pages[0].Scheduled() {
		t.Errorf("the admin list does not show the scheduled page: %+v", pages)
	}

	// Move the moment into the past and it appears.
	past := time.Now().UTC().Add(-time.Hour)
	if err := s.UpdatePage(ctx, p.ID, PageUpdate{
		Title: "Aktion", Slug: "aktion", Markdown: "Sommeraktion", HTML: "<p>Sommeraktion</p>",
		Status: "published", ExpectedVersion: p.Version,
		Schedule: PageSchedule{PublishAt: &past},
	}); err != nil {
		t.Fatalf("UpdatePage: %v", err)
	}
	if got, _ := s.GetPublishedPage(ctx, ws, "aktion"); got == nil {
		t.Error("the page did not appear after its publication moment")
	}
}

func TestExpiredPageDisappears(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()
	past := time.Now().UTC().Add(-time.Hour)

	if _, err := s.CreatePage(ctx, PageCreate{
		WebsiteID: ws, Title: "Aktion", Slug: "aktion",
		Markdown: "abgelaufen", HTML: "<p>abgelaufen</p>", Status: "published",
		Schedule: PageSchedule{UnpublishAt: &past},
	}); err != nil {
		t.Fatalf("CreatePage: %v", err)
	}

	if got, _ := s.GetPublishedPage(ctx, ws, "aktion"); got != nil {
		t.Error("an expired page is still served")
	}
}

func TestVisibleTextKeepsOnlyWhatAVisitorSees(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"comment", "<p>a<!-- zqxcomment -->b</p>", "ab"},
		{"script", "<p>x</p><script>zqxscript()</script><p>y</p>", "x y"},
		{"style", "<style>.zqx{color:red}</style><p>y</p>", "y"},
		{"template", "<template><p>zqxtemplate</p></template><p>y</p>", "y"},
		{"noscript", "<noscript>zqxnoscript</noscript><p>y</p>", "y"},
		{"textarea", "<textarea>zqxarea</textarea><p>y</p>", "y"},
		{"iframe", "<iframe>zqxframe</iframe><p>y</p>", "y"},
		{"head and title", "<head><title>zqxtitle</title></head><p>y</p>", "y"},
		{"svg title and script", "<p>y</p><svg><title>zqxsvg</title><script>zqxsvgscript</script></svg>", "y"},
		{"self-closing script", "<p>y</p><script/>zqxbody()</script>", "y"},
		{"attributes", `<a href="/zqxhref" title="zqxtitle">Link</a><img alt="zqxalt" src="/zqxsrc">`, "Link"},
		{"hidden", "<p hidden>zqxhidden</p><p>y</p>", "y"},
		{"hidden nested", "<div hidden><div>x</div>z</div>y", "y"},
		{"hidden void", "<img hidden src=a>y", "y"},
		{"entities", "<p>a&nbsp;b &amp; c</p>", "a b & c"},
		{"block boundary", "<p>Eins</p><p>Zwei</p>", "Eins Zwei"},
		{"br", "Eins<br>Zwei", "Eins Zwei"},
		{"inline stays a word", "Möbel<em>haus</em>", "Möbelhaus"},
		{"whitespace", "<p>  a \n\t b  </p>", "a b"},
		{"word marker", "<p>A [[w:next]] B</p>", "A B"},
		{"album marker", "<p>A [[album:galerie:3]] B</p>", "A B"},
		{"snippet marker", "<p>A [[snippet:zeiten]] B</p>", "A B"},
		{"form marker", "<p>A [[formular]] B</p>", "A B"},
		{"value marker stays", "<p>Version [[wert:version]]</p>", "Version [[wert:version]]"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := VisibleText(c.in); got != c.want {
				t.Errorf("VisibleText(%q) = %q; want %q", c.in, got, c.want)
			}
		})
	}
}

// A page is found by the words on it, not by what only its source holds.
func TestSearchFindsOnlyVisibleText(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()
	find := func(q string) int {
		t.Helper()
		r, err := s.SearchPages(ctx, ws, q, false, 20)
		if err != nil {
			t.Fatalf("SearchPages(%q): %v", q, err)
		}
		return len(r)
	}

	md := "Sichtbar zqxvisible [Ziel](/zqxaddress \"zqxlinktitle\")\n\n<!-- zqxcomment -->\n"
	html, err := RenderMarkdown(md)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.CreatePage(ctx, PageCreate{
		WebsiteID: ws, Title: "Seite", Slug: "seite", Markdown: md, HTML: html, Status: "published",
	})
	if err != nil {
		t.Fatalf("CreatePage: %v", err)
	}
	if find("zqxvisible") != 1 {
		t.Error("the visible word is not found")
	}
	for _, hidden := range []string{"zqxcomment", "zqxlinktitle", "zqxaddress"} {
		if find(hidden) != 0 {
			t.Errorf("%q is found, and a visitor cannot see it", hidden)
		}
	}
	assertSearchRev(t, s, p.ID)

	md2 := "Neu zqxnewword"
	html2, _ := RenderMarkdown(md2)
	if err := s.UpdatePage(ctx, p.ID, PageUpdate{
		Title: "Seite", Slug: "seite", Markdown: md2, HTML: html2, Status: "published",
	}); err != nil {
		t.Fatalf("UpdatePage: %v", err)
	}
	if find("zqxvisible") != 0 {
		t.Error("the old word is still found after the update")
	}
	if find("zqxnewword") != 1 {
		t.Error("the new word is not found after the update")
	}
	assertSearchRev(t, s, p.ID)

	// No HTML given: the Markdown is rendered for the index.
	if _, err := s.CreatePage(ctx, PageCreate{
		WebsiteID: ws, Title: "Ohne", Slug: "ohne", Markdown: "Wort zqxfallback", Status: "published",
	}); err != nil {
		t.Fatalf("CreatePage: %v", err)
	}
	if find("zqxfallback") != 1 {
		t.Error("a page created without HTML is not found by its Markdown words")
	}
}

func assertSearchRev(t *testing.T, s *Store, id int64) {
	t.Helper()
	var rev int
	if err := s.DB.Read.QueryRow(`SELECT search_rev FROM pages WHERE id = $1`, id).Scan(&rev); err != nil {
		t.Fatal(err)
	}
	if rev != SearchRev {
		t.Errorf("search_rev = %d; want %d", rev, SearchRev)
	}
}
