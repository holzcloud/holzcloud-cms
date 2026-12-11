// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/snippet"
	"github.com/holzcloud/holzcloud-cms/internal/value"
)

// previewSnippetFixture is a website with one snippet that names a value.
func previewSnippetFixture(t *testing.T) (*albumFixture, *http.Request) {
	t.Helper()
	f := newAlbumFixture(t)
	ctx := context.Background()
	values := value.NewStore(f.db)
	f.h.SetValueStore(values)
	if _, _, err := values.Set(ctx, f.siteA.ID, "tag", "Montag"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if _, err := snippet.NewStore(f.db).Create(ctx, f.siteA.ID, "zeiten", "Zeiten",
		"Offen am [[wert:tag]]", "<p>Offen am [[wert:tag]]</p>"); err != nil {
		t.Fatalf("Create: %v", err)
	}
	return f, httptest.NewRequest(http.MethodGet, "/", nil)
}

func TestThePreviewShowsTheSnippetAndNotTheMarker(t *testing.T) {
	f, _ := previewSnippetFixture(t)
	if _, err := f.h.pages.CreatePage(context.Background(), page.PageCreate{
		WebsiteID: f.siteA.ID, Title: "Kontakt", Slug: "kontakt",
		Markdown: "[[snippet:zeiten]]", HTML: "<p>[[snippet:zeiten]]</p>", Status: "published",
	}); err != nil {
		t.Fatalf("CreatePage: %v", err)
	}

	body := f.preview(t, "kontakt")
	if !strings.Contains(body, "Offen am Montag") || strings.Contains(body, "[[snippet:") {
		t.Errorf("the preview does not show the snippet:\n%s", body)
	}
}

func TestTheLivePaneShowsTheSnippetAndNotTheMarker(t *testing.T) {
	f, r := previewSnippetFixture(t)

	got := string(f.h.renderPreview(r, f.siteA.ID, "[[snippet:zeiten]]"))
	if !strings.Contains(got, "Offen am Montag") || strings.Contains(got, "[[snippet:") {
		t.Errorf("the live pane does not show the snippet: %q", got)
	}
}

// A theme prints snippets of its own accord, in a footer say, so the preview
// has to hand it the same three site members as the public side.
func TestThePreviewSiteCarriesTheSnippets(t *testing.T) {
	f, r := previewSnippetFixture(t)

	site := f.h.previewSite(r, f.siteA, nil, f.h.previewSnippets(r, f.siteA))
	if got := string(site.Snippets["zeiten"]); got != "<p>Offen am Montag</p>" {
		t.Errorf("Site.Snippets = %q", got)
	}
	if _, ok := site.SnippetFields["zeiten"]; !ok {
		t.Errorf("Site.SnippetFields has no entry for the snippet: %v", site.SnippetFields)
	}
}
