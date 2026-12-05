// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/locale"
	"github.com/holzcloud/holzcloud-cms/internal/snippet"
	"github.com/holzcloud/holzcloud-cms/internal/value"
)

// atomFeed and atomEntry model Atom 1.0 (RFC 4287), through encoding/xml with
// struct tags — the same mechanism sitemap.xml already uses.
type atomFeed struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	Title   string      `xml:"title"`
	ID      string      `xml:"id"`
	Updated string      `xml:"updated"`
	Links   []atomLink  `xml:"link"`
	Author  *atomAuthor `xml:"author,omitempty"`
	Entries []atomEntry `xml:"entry"`
}

type atomLink struct {
	Rel  string `xml:"rel,attr,omitempty"`
	Type string `xml:"type,attr,omitempty"`
	Href string `xml:"href,attr"`
}

type atomAuthor struct {
	Name string `xml:"name"`
}

type atomEntry struct {
	Title     string      `xml:"title"`
	ID        string      `xml:"id"`
	Updated   string      `xml:"updated"`
	Published string      `xml:"published,omitempty"`
	Links     []atomLink  `xml:"link"`
	Summary   string      `xml:"summary,omitempty"`
	Content   atomContent `xml:"content"`
}

type atomContent struct {
	Type string `xml:"type,attr"`
	Body string `xml:",chardata"`
}

// feedLimit is how many entries a feed carries.
const feedLimit = 20

// HandleFeed serves /feed.xml for the resolved website.
//
// A feed is outgoing content, not a subresource, so it does not conflict with
// the rule that nothing may be loaded from a third party at runtime.
func (h *Handler) HandleFeed(w http.ResponseWriter, r *http.Request) error {
	website := domain.WebsiteFromContext(r.Context())
	if website == nil {
		http.NotFound(w, r)
		return nil
	}

	// One feed per language, reached at /fr/feed.xml. A reader who subscribed
	// to the French feed did not ask for German articles in among them.
	loc := LocaleFrom(r.Context())
	pages, err := h.pageStore.ListRecentPublishedIn(r.Context(), website.ID, loc, feedLimit)
	if err != nil {
		return fmt.Errorf("list feed entries: %w", err)
	}

	base := h.baseURL(r)
	prefix := base + locale.Prefix(loc, website.Locale)
	snippets := h.loadSnippets(r, website.ID)

	// The albums of the whole feed in one load, not one per entry: the slugs
	// are read out of every entry together and asked for once, which is
	// album.Store.LoadFor's own rule applied to twenty documents instead of
	// one.
	//
	// Scanned over the SNIPPET-EXPANDED bodies, because a snippet may itself
	// carry a gallery marker — the same argument pageContent makes for
	// expanding the snippets first.
	var scan strings.Builder
	for _, p := range pages {
		scan.WriteString(snippet.Expand(p.ContentHTML, snippets.HTML))
	}
	albums := h.albumsFor(r, website.ID, scan.String())
	// The values of the whole feed in one load too, and only when an entry
	// names one: a feed that uses no value costs one strings.Contains over the
	// scan and no query. The snippets' own values are already in the scan,
	// resolved by loadSnippets, so what is looked for here is the pages'.
	var texts map[string]string
	var valuesAt time.Time
	// An entry's <summary> is its excerpt, which keeps a value marker for
	// delivery (page.Excerpt), so a summary that names a value asks too.
	if value.Has(scan.String()) || anySummaryNamesAValue(pages) {
		texts, valuesAt = h.valueTexts(r.Context(), website.ID)
	}

	feed := atomFeed{
		Title: website.Name,
		ID:    prefix + "/",
		Links: []atomLink{
			{Rel: "self", Type: "application/atom+xml", Href: prefix + "/feed.xml"},
			{Rel: "alternate", Type: "text/html", Href: prefix + "/"},
		},
	}
	if website.Name != "" {
		feed.Author = &atomAuthor{Name: website.Name}
	}

	newest := website.UpdatedAt
	for _, p := range pages {
		url := prefix + "/" + p.Slug
		entry := atomEntry{
			Title:   p.Title,
			ID:      url,
			Updated: p.UpdatedAt.UTC().Format(time.RFC3339),
			Links:   []atomLink{{Rel: "alternate", Type: "text/html", Href: url}},
			Summary: value.ResolveSummary(p.Excerpt, texts),
			// content_html is already sanitised; encoding/xml escapes it into
			// the element, which is what type="html" means.
			Content: atomContent{Type: "html", Body: expandForFeed(p.ContentHTML, snippets, albums, pageWords(r.Context()), texts)},
		}
		if p.PublishedAt != nil {
			entry.Published = p.PublishedAt.UTC().Format(time.RFC3339)
		}
		feed.Entries = append(feed.Entries, entry)
		if p.UpdatedAt.After(newest) {
			newest = p.UpdatedAt
		}
	}
	if snippets.LatestUpdate.After(newest) {
		newest = snippets.LatestUpdate
	}
	// And the albums, for the reason contentModTime has them on the page path:
	// an album that changed changes every entry carrying it without touching
	// the page. Without this the ETag moved and both dates kept the old moment,
	// so a reader trusting <updated>, or a cache sending only a date, kept the
	// old gallery.
	if latest := albums.Latest(); latest.After(newest) {
		newest = latest
	}
	// And the values, for the same reason a third time: changing the version
	// number changes every entry that names it without touching a page.
	// Without this the ETag moved and both dates kept the old
	// moment, and a reader trusting <updated> kept the old version.
	if valuesAt.After(newest) {
		newest = valuesAt
	}
	feed.Updated = newest.UTC().Format(time.RFC3339)

	body, err := xml.MarshalIndent(feed, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal feed: %w", err)
	}
	body = append([]byte(xml.Header), body...)

	// Same conditional-request handling as the HTML path, so a reader polling
	// every few minutes mostly gets 304s.
	hash := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(hash[:16]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Last-Modified", newest.UTC().Format(http.TimeFormat))
	w.Header().Set("Cache-Control", "public, max-age=600")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return nil
	}

	w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
	w.Write(body)
	return nil
}
