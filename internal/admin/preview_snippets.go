// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"html/template"
	"log/slog"
	"net/http"

	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/field"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/snippet"
	tmpl "github.com/holzcloud/holzcloud-cms/internal/template"
	"github.com/holzcloud/holzcloud-cms/internal/value"
)

// The snippets of a preview. A preview shows what a visitor would read, so
// these are the saved snippets, resolved as internal/public does it; not shared
// with that package for the reason previewAlbums gives.

// previewSnippets loads the website's snippets with its values put into them,
// and never fails: without them every marker renders as nothing, as in public.
func (h *Handler) previewSnippets(r *http.Request, ws *domain.Website) snippet.Rendered {
	if h.snippets == nil || ws == nil {
		return snippet.Rendered{}
	}
	rendered, err := h.snippets.LoadRendered(r.Context(), ws.ID)
	if err != nil {
		slog.Error("load snippets for preview", "err", err, "website", ws.ID)
		return snippet.Rendered{}
	}
	docs := make([]string, 0, len(rendered.HTML))
	for _, html := range rendered.HTML {
		docs = append(docs, string(html))
	}
	texts := h.previewValueTexts(r, ws, docs...)
	for key, html := range rendered.HTML {
		// value.Resolve escapes every text it puts in, so the cast keeps what
		// LoadRendered promises about this HTML.
		rendered.HTML[key] = template.HTML(value.Resolve(string(html), texts))
	}
	return rendered
}

// previewSite is previewSiteData with the three snippet members a theme may
// print on any page, a footer for one. pg is nil on the 404 preview.
func (h *Handler) previewSite(r *http.Request, ws *domain.Website, pg *page.Page, rendered snippet.Rendered) tmpl.SiteData {
	site := previewSiteData(ws)
	site.Snippets = rendered.HTML
	site.SnippetFields = map[string]map[string]any{}
	site.SnippetList = map[string][]field.Entry{}
	if h.fields == nil || len(rendered.IDs) == 0 {
		return site
	}
	defs, err := h.fields.OfSnippets(r.Context(), ws.ID)
	if err != nil {
		slog.Error("load snippet fields for preview", "err", err, "website", ws.ID)
		return site
	}
	prefix := ""
	if pg != nil && pg.Locale != "" {
		prefix = "/" + pg.Locale
	}
	links := field.Links{
		Image: h.fieldImages(r.Context(), ws.ID),
		Page:  h.previewRefs(r.Context(), ws.ID),
		Term:  h.previewTerms(r.Context(), ws.ID, prefix),
	}
	for key, id := range rendered.IDs {
		data := field.Decode(rendered.Fields[key])
		site.SnippetFields[key] = field.Resolve(defs[id], data, links)
		if list := field.List(defs[id], data, links); len(list) > 0 {
			site.SnippetList[key] = list
		}
	}
	return site
}

// previewRefs resolves a reference field as the public side does: only a page a
// visitor may see, and only one of this website.
func (h *Handler) previewRefs(ctx context.Context, websiteID int64) field.RefLookup {
	return func(id int64) (field.Ref, bool) {
		if id <= 0 {
			return field.Ref{}, false
		}
		target, err := h.pages.GetPage(ctx, id)
		if err != nil || target == nil || target.WebsiteID != websiteID ||
			!target.PubliclyVisible() || target.Protected() {
			return field.Ref{}, false
		}
		prefix := ""
		if target.Locale != "" {
			prefix = "/" + target.Locale
		}
		return field.Ref{Title: target.Title, URL: prefix + "/" + target.Slug, Kind: target.Kind}, true
	}
}

// previewTerms resolves a label field against this website's labels only.
func (h *Handler) previewTerms(ctx context.Context, websiteID int64, prefix string) field.TermLookup {
	var bySlug map[string]field.Term
	return func(slug string) (field.Term, bool) {
		if slug == "" || h.terms == nil {
			return field.Term{}, false
		}
		if bySlug == nil {
			bySlug = map[string]field.Term{}
			list, err := h.terms.ListAll(ctx, websiteID)
			if err != nil {
				slog.Error("load terms for preview", "err", err, "website", websiteID)
			}
			for _, t := range list {
				bySlug[t.Slug] = field.Term{Name: t.Name, Slug: t.Slug, URL: prefix + t.URL()}
			}
		}
		t, ok := bySlug[slug]
		return t, ok
	}
}
