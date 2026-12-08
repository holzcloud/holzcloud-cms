// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"bytes"
	"fmt"
	"github.com/holzcloud/holzcloud-cms/internal/design"
	"html/template"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/holzcloud/holzcloud-cms/internal/album"
	"github.com/holzcloud/holzcloud-cms/internal/block"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/menu"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	tmpl "github.com/holzcloud/holzcloud-cms/internal/template"
	"github.com/holzcloud/holzcloud-cms/internal/value"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// HandlePreview renders the public homepage for a website without requiring domain resolution.
func (h *Handler) HandlePreview(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	ws, err := h.domains.GetWebsite(r.Context(), id)
	if err != nil {
		return err
	}
	if ws == nil {
		http.NotFound(w, r)
		return nil
	}

	pg, err := h.pages.GetHomePage(r.Context(), ws.ID)
	if err != nil {
		return fmt.Errorf("preview home: %w", err)
	}
	if pg == nil {
		return h.renderPreview404(w, r, ws)
	}

	// The design screen asks with its unsaved values: "probe" carries the
	// whole design form, read by the same function saving uses.
	if r.URL.Query().Get("probe") == "1" {
		t := tokensFromForm(r.URL.Query().Get)
		probe := *ws
		probe.TokenInk, probe.TokenPaper, probe.TokenBrand = t.Ink, t.Paper, t.Brand
		probe.TokenFont, probe.TokenMeasure, probe.TokenRadius = t.Font, t.Measure, t.Radius
		ws = &probe
	}
	site := previewSiteData(ws)
	inhalt := h.previewPageContent(r, ws, pg)
	data := tmpl.PageData{
		Site:  site,
		Page:  inhalt,
		Menus: h.loadPreviewMenus(r, ws.ID),
		Meta:  previewMeta(site, pg, inhalt.Excerpt, "/"),
	}

	content, err := h.loader.RenderPage(r.Context(), ws.ID, "home.html", data)
	if err != nil {
		return fmt.Errorf("render preview home: %w", err)
	}

	web.AllowSameOriginFrame(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(rewritePreviewURLs(content, previewBase(id)))
	return nil
}

// HandlePreviewPage renders a specific page by slug (including drafts) without domain resolution.
func (h *Handler) HandlePreviewPage(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	slug := r.PathValue("slug")
	if slug == "" {
		http.NotFound(w, r)
		return nil
	}

	ws, err := h.domains.GetWebsite(r.Context(), id)
	if err != nil {
		return err
	}
	if ws == nil {
		http.NotFound(w, r)
		return nil
	}

	pg, err := h.pages.GetPageBySlug(r.Context(), ws.ID, slug)
	if err != nil {
		return fmt.Errorf("preview page: %w", err)
	}
	if pg == nil {
		return h.renderPreview404(w, r, ws)
	}

	site := previewSiteData(ws)
	inhalt := h.previewPageContent(r, ws, pg)
	data := tmpl.PageData{
		Site:  site,
		Page:  inhalt,
		Menus: h.loadPreviewMenus(r, ws.ID),
		Meta:  previewMeta(site, pg, inhalt.Excerpt, "/"+pg.Slug),
	}

	content, err := h.loader.RenderPage(r.Context(), ws.ID, "page.html", data)
	if err != nil {
		return fmt.Errorf("render preview page: %w", err)
	}

	web.AllowSameOriginFrame(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(rewritePreviewURLs(content, previewBase(id)))
	return nil
}

// HandlePreviewAsset serves template static assets (CSS, images) for preview mode.
func (h *Handler) HandlePreviewAsset(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	assetPath, ok := tmpl.SafeAssetPath(r.PathValue("path"))
	if !ok {
		http.NotFound(w, r)
		return nil
	}

	ws, err := h.domains.GetWebsite(r.Context(), id)
	if err != nil {
		return err
	}
	if ws == nil {
		http.NotFound(w, r)
		return nil
	}

	content, err := h.loader.Asset(r.Context(), ws.ID, assetPath)
	if err != nil || content == nil {
		http.NotFound(w, r)
		return nil
	}

	// Only a stylesheet is rewritten: the bytes of a font or a picture may
	// happen to contain the same sequence and must arrive as they are.
	if strings.EqualFold(path.Ext(assetPath), ".css") {
		content = rewritePreviewCSSURLs(content, previewBase(ws.ID))
	}

	w.Header().Set("Cache-Control", "no-cache")
	web.WriteAsset(w, r, assetPath, content)
	return nil
}

// previewBase is the address one website's preview lives under.
func previewBase(websiteID int64) string {
	return fmt.Sprintf("/admin/websites/%d/preview", websiteID)
}

// rewritePreviewURLs rewrites absolute paths in rendered HTML so they resolve
// under the admin preview route instead of requiring domain-based routing.
//
// Site-relative href/src values are prefixed with the preview base. Routes that
// are already absolute in the admin origin — /media/ (public media) and /admin/
// — are left untouched, as are protocol-relative URLs ("//host/...").
//
// Inline styles go through rewritePreviewCSSURLs as a stylesheet does.
func rewritePreviewURLs(content []byte, previewBase string) []byte {
	for _, attr := range []string{`href="/`, `src="/`} {
		content = rewriteAttr(content, attr, previewBase)
	}
	return rewritePreviewCSSURLs(content, previewBase)
}

// previewCSSOpeners are the ways CSS opens an address: url() bare or quoted,
// and @import with a string.
var previewCSSOpeners = []string{`url(`, `url("`, `url('`, `@import "`, `@import '`}

// rewritePreviewCSSURLs moves the theme's own files (/t/…) named in CSS under
// the preview base.
//
// An absolute /t/ address in CSS resolves against the origin, not against the
// stylesheet that names it. In the preview that origin is the admin host, where
// public.Handler.HandleTemplateAsset answers /t/ for whichever website owns the
// host: a 404 on a host that is no website's, and another website's font on a
// host that is. The rewritten address is the route that serves the preview's
// assets anyway — HandlePreviewAsset, with the same SafeAssetPath check, behind
// the same login, for the same website — so no new route is needed.
//
// Only /t/ moves. A relative address already resolves against the stylesheet's
// preview address, and /media/, /assets/ and /admin/ are right in the admin
// origin, as preservedPreviewPrefixes says. The result starts with /admin/ and
// so matches nothing a second time.
func rewritePreviewCSSURLs(content []byte, previewBase string) []byte {
	for _, opener := range previewCSSOpeners {
		content = bytes.ReplaceAll(content, []byte(opener+"/t/"), []byte(opener+previewBase+"/t/"))
	}
	return content
}

// preservedPreviewPrefixes are path prefixes that already resolve correctly in
// the admin origin and must not be moved under the preview base.
var preservedPreviewPrefixes = []string{"media/", "admin/", "assets/", "/"}

func rewriteAttr(content []byte, attr, previewBase string) []byte {
	needle := []byte(attr)
	var out bytes.Buffer
	out.Grow(len(content))

	for {
		i := bytes.Index(content, needle)
		if i < 0 {
			out.Write(content)
			return out.Bytes()
		}
		// Write everything up to and including the attribute name and quote.
		end := i + len(needle)
		out.Write(content[:end-1]) // without the leading slash of the path

		rest := content[end:]
		if hasAnyPrefix(rest, preservedPreviewPrefixes) {
			out.WriteByte('/')
		} else {
			out.WriteString(previewBase + "/")
		}
		content = rest
	}
}

func hasAnyPrefix(b []byte, prefixes []string) bool {
	for _, p := range prefixes {
		if bytes.HasPrefix(b, []byte(p)) {
			return true
		}
	}
	return false
}

// loadPreviewMenus loads all menus for a website (mirrors public handler's loadMenus).
func (h *Handler) loadPreviewMenus(r *http.Request, websiteID int64) map[string][]menu.MenuNode {
	menus := make(map[string][]menu.MenuNode)
	menuList, err := h.menuStore.ListMenus(r.Context(), websiteID)
	if err != nil {
		return menus
	}
	for _, m := range menuList {
		tree, err := h.menuStore.GetMenuTree(r.Context(), websiteID, m.LocationKey)
		if err != nil {
			continue
		}
		menus[m.LocationKey] = tree
	}
	return menus
}

// previewSiteData mirrors what the public handler hands a theme, so the preview
// shows the same language, dates and metadata the visitor will get.
func previewSiteData(ws *domain.Website) tmpl.SiteData {
	site := tmpl.SiteData{
		Name:            ws.Name,
		Description:     ws.Description,
		MetaDescription: ws.MetaDescription,
		Locale:          ws.Locale,
		TimeZone:        ws.TimeZone,
		// The website's own colours. The preview used to leave them out, and
		// so showed the theme as it ships rather than the website it is.
		Design: design.Tokens{
			Ink: ws.TokenInk, Paper: ws.TokenPaper, Brand: ws.TokenBrand,
			Font: ws.TokenFont, Measure: ws.TokenMeasure, Radius: ws.TokenRadius,
		}.CSS(),
	}
	if site.Locale == "" {
		site.Locale = tmpl.DefaultLocale
	}
	if site.TimeZone == "" {
		site.TimeZone = tmpl.DefaultTimeZone
	}
	return site
}

// previewPageContent maps a stored page onto what a theme sees in the preview.
//
// The album markers are expanded here, and that is the point of the method
// existing at all. A gallery bound to an album stores [[album:<slug>:<n>]] and
// nothing else — the pictures are looked up per request, so a change to the album shows at once — so
// writing pg.ContentHTML out unchanged showed an editor the internal syntax on
// the one screen that exists to show what will be published.
//
// The expansion is the public one, not a copy of it: album.Expand over an
// album.Set from the website's own store, with the website's locale for the
// lightbox's three control names, exactly as internal/public/pagedata.go and
// blockSet above both do. A second rendering of a tile would be a second place
// to get the fragment ids wrong.
//
// # What the preview still does NOT do, said out loud
//
// It does not expand snippet markers, and it did not before. That gap predates
// albums and is wider than one block: closing it means deciding what a
// preview shows for a snippet that is edited but not yet saved, which is a
// question about the preview and not about the album. A page with an
// unexpanded snippet is a page with one sentence missing; a page with an
// unexpanded album was a page with a bracketed token where a whole gallery
// belongs, which is why only the second is fixed here.
//
// It also does not run the plugin filter or the responsive rewrite, for the
// same reason internal/public/pagedata.go's expandForFeed does not: neither
// leaves anything unreadable behind.
//
// ws is never nil: both callers, HandlePreview and HandlePreviewPage, have
// read ws.ID before they get here, and what this calls relies on that.
func (h *Handler) previewPageContent(r *http.Request, ws *domain.Website, pg *page.Page) tmpl.PageContent {
	updated := pg.UpdatedAt
	body := block.ResolveWords(album.Expand(pg.ContentHTML, h.previewAlbums(r, ws, pg.ContentHTML)), previewWords(ws, pg))
	// The website's values last, as on the public page: a preview shows what a
	// visitor would read, and a visitor reads the version number, not the
	// marker that stands for it.
	//
	// The summary from the same load: the excerpt keeps a value marker for
	// delivery (page.Excerpt), and the preview's head and .Page.Excerpt say
	// what the public ones will. The typed meta description is not touched.
	texts := h.previewValueTexts(r, ws, body, pg.Excerpt)
	body = value.Resolve(body, texts)
	// After the values, the slots the public side gives the widgets too, in
	// its order: the opt-out first, then the request form.
	body = expandOptOutPreview(r, ws, body)
	body = expandDataRequestPreview(r, body)
	return tmpl.PageContent{
		Title:         pg.Title,
		ContentHTML:   template.HTML(body),
		Slug:          pg.Slug,
		PublishedAt:   pg.PublishedAt,
		UpdatedAt:     &updated,
		Excerpt:       value.ResolveSummary(pg.Excerpt, texts),
		ImageURL:      h.previewImageURL(r, ws, pg),
		HasOwnHeading: startsWithHeading(pg.ContentHTML),
		// The preview has to lay a product out as a product, or it is not a
		// preview of the page that will be published.
		Kind:   pg.TypeKey,
		IsPost: pg.IsPost(),
	}
}

// previewAlbums is the expansion set for one previewed page, and it never
// fails.
//
// The zero Set expands every marker to nothing, which is what a preview wants
// when the albums cannot be loaded or when no store is wired: a gallery that is
// not there is better than a bracketed token the editor then has to guess
// about. internal/public/pagedata.go's albumsFor is the same three lines for
// the same reason, and this is deliberately not a shared helper — internal/admin
// does not import internal/public, and one small function on each side is
// cheaper than the dependency.
// previewWords translates the words the renderer mints for a preview.
//
// In the PAGE's language, not the operator's, because a preview answers "what
// will a visitor see" and a visitor sees the page. A German operator previewing
// the French version of a page must read "Image suivante" there, or the preview
// is not one.
//
// The page's own locale wins over the website's, which is empty for the main
// language and is exactly what i18n.T then falls back on.
func previewWords(ws *domain.Website, pg *page.Page) func(string) string {
	lang := ""
	if ws != nil {
		lang = ws.Locale
	}
	if pg != nil && pg.Locale != "" {
		lang = pg.Locale
	}
	return func(word string) string { return i18n.T(lang, word) }
}

func (h *Handler) previewAlbums(r *http.Request, ws *domain.Website, html string) album.Set {
	if h.albumStore == nil || ws == nil {
		return album.Set{}
	}
	set, err := h.albumStore.LoadFor(r.Context(), ws.ID, html)
	if err != nil {
		slog.Error("load albums for preview", "err", err, "website", ws.ID)
		return album.Set{}
	}
	return set
}

// previewValueTexts loads the previewed website's values, only when one of the
// documents — the body, the excerpt — names one, and never fails.
//
// Without a store, or when the texts cannot be read, it answers nil, and
// value.Resolve renders every marker as nothing — what the public page does in
// the same case, so the preview does not promise a text the visitor would not
// get. Not shared with internal/public for the reason previewAlbums gives.
func (h *Handler) previewValueTexts(r *http.Request, ws *domain.Website, docs ...string) map[string]string {
	if h.valueStore == nil || !slices.ContainsFunc(docs, value.Has) {
		return nil
	}
	texts, _, err := h.valueStore.Texts(r.Context(), ws.ID)
	if err != nil {
		slog.Error("load values for preview", "err", err, "website", ws.ID)
		return nil
	}
	return texts
}

// previewImageURL is the previewed page's featured image as a same-origin path,
// and it never fails.
//
// The rule is the one public.Handler.mediaURL applies: another website's
// picture is no picture. Not shared with internal/public for the reason
// previewAlbums gives. rewritePreviewURLs leaves /media/ alone, and that route
// asks no host, so the picture loads in the preview as the pictures in the text
// do — and like them not on a deactivated website, which HandleMediaServe
// refuses.
func (h *Handler) previewImageURL(r *http.Request, ws *domain.Website, pg *page.Page) string {
	if h.mediaStore == nil || pg.FeaturedMediaID == nil {
		return ""
	}
	m, err := h.mediaStore.GetByID(r.Context(), *pg.FeaturedMediaID)
	if err != nil {
		slog.Error("load featured image for preview", "err", err, "website", ws.ID)
		return ""
	}
	if m == nil || m.WebsiteID != ws.ID {
		return ""
	}
	return m.Path()
}

// startsWithHeading mirrors the public handler: a page whose content already
// opens with an <h1> must not get a second one from the theme.
func startsWithHeading(html string) bool {
	trimmed := strings.TrimLeftFunc(html, unicode.IsSpace)
	return strings.HasPrefix(strings.ToLower(trimmed), "<h1")
}

// previewMeta is the preview's head. excerpt is the page's summary with its
// values in (previewPageContent), not pg.Excerpt, which keeps the marker.
func previewMeta(site tmpl.SiteData, pg *page.Page, excerpt, path string) tmpl.MetaData {
	description := pg.MetaDescription
	for _, fallback := range []string{excerpt, site.MetaDescription, site.Description} {
		if strings.TrimSpace(description) != "" {
			break
		}
		description = fallback
	}
	return tmpl.MetaData{
		CanonicalURL: path,
		Description:  description,
		// A preview must never be indexed even if it somehow leaks out.
		NoIndex: true,
	}
}

// renderPreview404 renders the site's styled 404 page for preview.
func (h *Handler) renderPreview404(w http.ResponseWriter, r *http.Request, ws *domain.Website) error {
	websiteID := ws.ID
	content, err := h.loader.Render404(r.Context(), websiteID, previewSiteData(ws))
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	web.AllowSameOriginFrame(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusNotFound)
	w.Write(rewritePreviewURLs(content, previewBase(websiteID)))
	return nil
}
