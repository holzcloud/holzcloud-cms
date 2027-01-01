// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/album"
	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/dsr"
	"github.com/holzcloud/holzcloud-cms/internal/field"
	"github.com/holzcloud/holzcloud-cms/internal/kind"
	"github.com/holzcloud/holzcloud-cms/internal/mail"
	"github.com/holzcloud/holzcloud-cms/internal/media"
	"github.com/holzcloud/holzcloud-cms/internal/menu"
	"github.com/holzcloud/holzcloud-cms/internal/outbox"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/payrexx"
	"github.com/holzcloud/holzcloud-cms/internal/plugin"
	"github.com/holzcloud/holzcloud-cms/internal/sharelink"
	"github.com/holzcloud/holzcloud-cms/internal/shop"
	"github.com/holzcloud/holzcloud-cms/internal/snippet"
	tmpl "github.com/holzcloud/holzcloud-cms/internal/template"
	"github.com/holzcloud/holzcloud-cms/internal/term"
	"github.com/holzcloud/holzcloud-cms/internal/value"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// Handler serves public website pages.
type Handler struct {
	pageStore    *page.Store
	menuStore    *menu.Store
	mediaStore   *media.Store
	snippetStore *snippet.Store
	// albumStore expands the album markers a page's stored HTML carries. Nil
	// means no album expansion happens and a page's body passes through
	// untouched, which is what a build without the feature looks like.
	albumStore *album.Store
	// valueStore supplies the website's values, which a page names as
	// [[wert:key]]. Nil means every value marker renders as nothing — never as
	// the marker itself.
	valueStore *value.Store
	// termStore supplies the labels. It may be nil, in which case /tag/ 404s
	// and no labels are rendered.
	termStore *term.Store
	// kindStore supplies the website's own content kinds. Nil means a website
	// has pages and posts and nothing else, which is what every installation
	// looked like before they existed.
	kindStore *kind.Store
	// fieldStore supplies the website's own page fields. Nil means a theme sees
	// an empty .Page.Fields, which is what every theme saw before they existed.
	fieldStore *field.Store
	// plugins may be nil, in which case no hook is ever dispatched and the
	// public side behaves exactly as it did before there were plugins.
	plugins *plugin.Manager
	// products backs the shop. It may be nil, in which case every shop route
	// 404s and no shop data reaches a template.
	products *shop.Store
	// carts backs the basket, on the same terms.
	carts *shop.CartStore
	// orders backs the checkout, on the same terms.
	orders *shop.OrderStore
	// outbox takes the order confirmations. It may be nil, in which case no
	// mail is written and the shop works exactly as it did before.
	outbox *outbox.Store
	// payments talks to the payment provider. It may be nil or unconfigured,
	// in which case the checkout offers invoice and prepayment only.
	payments *payrexx.Client
	// share signs the links that show an unpublished page; unlock signs the
	// cookie that remembers a protected page was opened. Distinct keys, so one
	// token can never stand in for the other.
	share  *sharelink.Signer
	unlock *sharelink.Signer
	// requests stores what a visitor asks about their data — the opt-out of
	// the [[widerspruch]] widget. Nil means the widget renders as nothing and
	// POST /widerspruch answers 404: an opt-out form that cannot store what it
	// takes must not be offered.
	requests *dsr.Store
	// optoutSigner signs the time stamp the opt-out form carries. Its own
	// label, so a stamp minted for this form never validates as a preview link
	// or an unlock cookie. Nil has the same effect as a nil request store.
	optoutSigner *sharelink.Signer
	// optoutNets is the opt-out form's per-network budget (optout_limit.go),
	// and clientIP names the network a request comes from. A nil clientIP
	// means the peer address, which is right without a reverse proxy.
	optoutNets *netBudget
	clientIP   *web.ClientIPResolver
	loader     *tmpl.Loader
	// unlockThrottle limits the password form of a protected page, per client
	// and page and per page (access.go).
	unlockThrottle *auth.Throttle
	// uploads bounds the submissions with files that are inside at once, on
	// the server and from one network (upload_gate.go).
	uploads *uploadGate
	// uploadNets is one network's hourly budget of submissions with files. It
	// lives in memory only: a restart clears it, as it does every throttle.
	// Its keys are bounded by the throttle, and there is no account axis, so
	// only the network counts; when it holds as many networks as it may, it
	// forgets the one spent from longest ago rather than refuse a new one
	// (auth.NewEvictingThrottle).
	uploadNets *auth.Throttle
	// checkoutNets is one network's hourly budget of orders, cartNets its
	// budget of new baskets and cartSites a website's (shop_budget.go). Keys
	// and eviction as for uploadNets.
	checkoutNets *auth.Throttle
	cartNets     *auth.Throttle
	cartSites    *auth.Throttle
	// receiptNets is one network's hourly budget of receipts to senders
	// (NotifyForPlugin), keyed like the budgets above.
	receiptNets *auth.Throttle
	// resolver supplies the canonical host. It may be nil, in which case the
	// requested host is used.
	resolver *domain.Resolver
	// domains and mail back the notification a plugin may send. Either being
	// nil means nothing is sent, which is the ordinary state of an installation
	// that has not set up a mail server.
	domains *domain.Store
	mail    *mail.Queue
	dataDir string
	// maxMediaSize and maxVideoSize bound an attachment on a plugin's form.
	// They are the operator's own limits, the same two the administration's
	// upload uses: a file a stranger sends must not be allowed to be larger
	// than one the operator sends.
	maxMediaSize int64
	maxVideoSize int64
	// minFreeBytes is the free-space floor of the data directory, the one
	// /readyz reports against. Public form attachments need it and more:
	// AttachmentFloor.
	minFreeBytes uint64
	// freeBytes is the test seam for the free space of the data directory. Nil
	// means web.FreeBytes(h.dataDir), looked up at call time.
	freeBytes func() (uint64, error)
	defaultFS fs.FS // embedded default template FS for static assets
	secure    bool  // site is served over TLS; decides the scheme in absolute URLs
}

// NewHandler creates a public site handler.
func NewHandler(pageStore *page.Store, menuStore *menu.Store, mediaStore *media.Store, snippetStore *snippet.Store, loader *tmpl.Loader, resolver *domain.Resolver, dataDir string, defaultFS fs.FS, secure bool) *Handler {
	return &Handler{
		pageStore:    pageStore,
		menuStore:    menuStore,
		mediaStore:   mediaStore,
		snippetStore: snippetStore,
		loader:       loader,
		resolver:     resolver,
		dataDir:      dataDir,
		defaultFS:    defaultFS,
		secure:       secure,
		optoutNets:   newNetBudget(optoutNetsMax, time.Hour),

		unlockThrottle: auth.NewThrottle(gateClientMax, gatePageMax, gateWindow),
		uploads:        newUploadGate(uploadSlots, uploadNetworkSlots),
		uploadNets:     auth.NewEvictingThrottle(uploadNetworkPerHour, time.Hour),
		checkoutNets:   auth.NewEvictingThrottle(checkoutNetworkPerHour, shopBudgetWindow),
		cartNets:       auth.NewEvictingThrottle(cartNetworkPerHour, shopBudgetWindow),
		cartSites:      auth.NewEvictingThrottle(cartWebsitePerHour, shopBudgetWindow),
		receiptNets:    auth.NewEvictingThrottle(receiptNetworkPerHour, time.Hour),
	}
}

// SetClientIP attaches the resolver that reads a visitor's address behind
// the trusted reverse proxies — the one the admin's login throttle uses.
func (h *Handler) SetClientIP(r *web.ClientIPResolver) { h.clientIP = r }

// SetNotify attaches what a plugin needs to notify the operator: the website
// settings, for the address, and the outbox, for the sending.
func (h *Handler) SetNotify(domains *domain.Store, q *mail.Queue) {
	h.domains, h.mail = domains, q
}

// SetTermStore attaches the label store. It is a setter rather than a
// constructor argument because it is wired after the handler exists.
func (h *Handler) SetTermStore(s *term.Store) { h.termStore = s }

// SetAlbumStore attaches the album store, so a gallery block naming an album
// resolves its pictures at request time.
func (h *Handler) SetAlbumStore(s *album.Store) { h.albumStore = s }

// SetValueStore attaches the value store, so a [[wert:key]] in a page's body
// reads the website's text at request time. Without it every value marker
// renders as nothing, which is what a page shows for a key nobody defined.
func (h *Handler) SetValueStore(s *value.Store) { h.valueStore = s }

// SetFieldStore supplies the website's own page fields.
func (h *Handler) SetFieldStore(s *field.Store) { h.fieldStore = s }

// SetKindStore attaches the website's own content kinds.
func (h *Handler) SetKindStore(s *kind.Store) { h.kindStore = s }

// SetShareSigners attaches the two link signers.
func (h *Handler) SetShareSigners(share, unlock *sharelink.Signer) {
	h.share, h.unlock = share, unlock
}

// SetRequestStore attaches the store the opt-out form writes to.
func (h *Handler) SetRequestStore(s *dsr.Store) { h.requests = s }

// SetOptOutSigner attaches the signer of the opt-out form's time stamp.
func (h *Handler) SetOptOutSigner(s *sharelink.Signer) { h.optoutSigner = s }

// ErrHandler wraps a handler function that returns an error.
func (h *Handler) ErrHandler(fn func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			slog.Error("public handler error", "err", err, "path", web.LogPath(r.URL.Path), "method", r.Method)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		}
	}
}

// loadMenus loads the menus for a website as a map[locationKey][]MenuNode, in
// the language being served.
//
// A location the current language has no menu for falls back to the main
// language: a site that has just switched French on would otherwise lose its
// navigation entirely until every menu had been built a second time. The
// fallback is per location, so translating the main menu first and the footer
// later works exactly as an operator would expect.
func (h *Handler) loadMenus(r *http.Request, websiteID int64) map[string][]menu.MenuNode {
	menus := make(map[string][]menu.MenuNode)
	menuList, err := h.menuStore.ListMenus(r.Context(), websiteID)
	if err != nil {
		slog.Error("load menus for public", "err", err, "website", websiteID)
		return menus
	}

	loc := LocaleFrom(r.Context())
	// Own language first, so a fallback can never overwrite a real translation
	// no matter what order ListMenus returns.
	for _, wanted := range []string{loc, ""} {
		for _, m := range menuList {
			if m.Locale != wanted {
				continue
			}
			if _, done := menus[m.LocationKey]; done {
				continue
			}
			tree, err := h.menuStore.GetMenuTreeIn(r.Context(), websiteID, m.LocationKey, m.Locale)
			if err != nil {
				slog.Error("load menu tree", "err", err, "location", m.LocationKey)
				continue
			}
			menus[m.LocationKey] = tree
		}
		if loc == "" {
			break
		}
	}
	return menus
}

// HandleHome serves the homepage for the resolved website.
func (h *Handler) HandleHome(w http.ResponseWriter, r *http.Request) error {
	website := domain.WebsiteFromContext(r.Context())
	if website == nil {
		http.NotFound(w, r)
		return nil
	}

	loc := LocaleFrom(r.Context())
	pg, err := h.pageStore.GetHomePageIn(r.Context(), website.ID, loc)
	if err != nil {
		return fmt.Errorf("get home page: %w", err)
	}
	if pg == nil {
		return h.serve404(w, r, website)
	}

	// The home page can be protected like any other. HandlePage has always
	// asked; this handler did not, and served the whole page to anyone.
	if pg.Protected() && !h.hasAccess(r, pg) {
		return h.serveGate(w, r, website, pg, false)
	}

	site := h.siteData(r, website)
	snippets := h.loadSnippets(r, website.ID)
	h.fillSnippets(r, &site, website.ID, snippets)
	inhalt, albumsAt := h.pageContent(r, website.ID, pg, snippets)
	inhalt.Translations = h.translationLinks(r, website, pg)
	site.Languages = h.switcher(inhalt.Translations, site.Languages)
	data := tmpl.PageData{
		Site:  site,
		Page:  inhalt,
		Menus: h.loadMenus(r, website.ID),
		Meta: h.homeStructuredData(website, site,
			h.withOGImage(r, website, h.metaIn(r, website, site, pg, "/"), pg), pg),
	}

	content, err := h.loader.RenderPage(r.Context(), website.ID, "home.html", data)
	if err != nil {
		return fmt.Errorf("render home: %w", err)
	}

	if pg.Protected() {
		h.servePrivate(w, content)
		return nil
	}
	h.serveCached(w, r, content, h.optoutModTime(content, contentModTime(pg, snippets, albumsAt)), h.optoutVary(content)...)
	return nil
}

// HandlePage serves a published page by slug for the resolved website.
func (h *Handler) HandlePage(w http.ResponseWriter, r *http.Request) error {
	website := domain.WebsiteFromContext(r.Context())
	if website == nil {
		http.NotFound(w, r)
		return nil
	}

	slug := r.PathValue("slug")
	if slug == "" {
		return h.serve404(w, r, website)
	}

	// The archive has no route of its own — its address is a per-website
	// setting, which a mux registered once at startup cannot express. A real
	// page at the same slug would shadow it, so the archive is checked first
	// and the slug is reserved in the editor.
	if website.HasArchive() && slug == website.BlogBase {
		return h.HandleArchive(w, r, website)
	}
	// And the same for the overview page of a content type of one's own.
	// Checked first, for the same reason: a page with the same address would
	// cover it, and the editor therefore refuses one.
	if t, ok := kind.ByArchive(h.typesOf(r, website.ID), slug); ok {
		return h.HandleTypeArchive(w, r, website, t)
	}
	// The catalogue's address is a per-website setting too.
	if website.HasShop() && slug == website.ShopBase {
		return h.HandleShop(w, r, website, "")
	}

	// GetPublishedPageIn enforces status='published' -- drafts never served
	// -- and the language, so /fr/kontakt never serves the German page.
	pg, err := h.pageStore.GetPublishedPageIn(r.Context(), website.ID, LocaleFrom(r.Context()), slug)
	if err != nil {
		return fmt.Errorf("get published page: %w", err)
	}
	if pg == nil {
		return h.serve404(w, r, website)
	}

	// The start page has one address and not two.
	//
	// It lies in the database as a page with the address "home", and the root
	// of the language points at exactly that one (GetHomePageIn looks for this
	// address first). Without this redirect the same page was to be had under /
	// and under /home, both with themselves as the canonical address and both
	// in the sitemap — for a search engine two pages with the same text, and
	// with five languages ten addresses for five pages.
	//
	// 301 and not 302: the address /home was never the right one, and whoever
	// did link to it should be able to rewrite the reference.
	if slug == page.HomeSlug {
		http.Redirect(w, r, h.localePath(r, website, "/"), http.StatusMovedPermanently)
		return nil
	}

	// A protected page delivers nothing until the password has been entered —
	// checked before the content is even loaded into the template data.
	if pg.Protected() && !h.hasAccess(r, pg) {
		return h.serveGate(w, r, website, pg, false)
	}

	site := h.siteData(r, website)
	snippets := h.loadSnippets(r, website.ID)
	h.fillSnippets(r, &site, website.ID, snippets)
	inhalt, albumsAt := h.pageContent(r, website.ID, pg, snippets)
	inhalt = h.withArchiveNav(r, website, inhalt, pg)
	inhalt.Translations = h.translationLinks(r, website, pg)
	site.Languages = h.switcher(inhalt.Translations, site.Languages)
	data := tmpl.PageData{
		Site:  site,
		Page:  inhalt,
		Menus: h.loadMenus(r, website.ID),
		Meta: h.withStructuredData(r, website, site,
			h.withOGImage(r, website, h.metaIn(r, website, site, pg, "/"+pg.Slug), pg), pg),
	}

	content, err := h.loader.RenderPage(r.Context(), website.ID, "page.html", data)
	if err != nil {
		return fmt.Errorf("render page: %w", err)
	}

	if pg.Protected() {
		h.servePrivate(w, content)
		return nil
	}
	h.serveCached(w, r, content, h.optoutModTime(content, contentModTime(pg, snippets, albumsAt)), h.optoutVary(content)...)
	return nil
}

// servePrivate writes a page that belongs to whoever unlocked it.
//
// No validators and no shared caching. access.go's serveGate already says why,
// about the form in front of this page: "a shared proxy holding this would hand
// the form to someone who has already unlocked, or worse, the page to someone
// who has not." The form was guarded and the page behind it was not — it went
// out as public, max-age=300, and the Vary that would at least have keyed the
// cache on the unlock cookie had been overwritten with HX-Request.
//
// A reload now costs a re-render. That is the right price for a page whose
// whole point is that not everyone may read it.
// servePersonal writes an answer the visitor's own browser may keep and a
// shared cache may not.
//
// For a shop that offers both price modes: which figures stand on the page
// depends on a cookie, so a shared cache keyed on the address alone would hand
// trade prices to a consumer. Not no-store — there is nothing secret about a
// price list, and a visitor paging through a catalogue should not re-render
// every product — but private, and saying what it turns on.
func (h *Handler) servePersonal(w http.ResponseWriter, content []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=300")
	web.AddVary(w, "Cookie", hxRequest)
	w.Write(content)
}

func (h *Handler) servePrivate(w http.ResponseWriter, content []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	web.AddVary(w, "Cookie", hxRequest)
	w.Write(content)
}

// HandleTemplateAsset serves static files from the template directory (CSS, images).
//
// The theme assets were once served with `max-age=31536000, immutable`, on a fixed
// address. `immutable` is a promise that the address changes when the content
// does; here it never did. A theme change therefore reached nobody who had once
// opened the site — for up to a year, and a reload did not help, because
// `immutable` tells the browser not even to ask. That was found the day a
// corrected stylesheet did not arrive.
//
// The long cache is kept for a caller that keeps the promise by putting a
// version in the address. Everything else gets an hour and a strong ETag: the
// second request is a conditional one and comes back 304 with no body, which
// costs a few hundred bytes and is always right.
func (h *Handler) HandleTemplateAsset(w http.ResponseWriter, r *http.Request) error {
	assetPath, ok := tmpl.SafeAssetPath(r.PathValue("path"))
	if !ok {
		http.NotFound(w, r)
		return nil
	}

	// Resolve through the shared loader: disk (active template slug) -> built-in
	// slug -> embedded default. Falls back to the default template when the
	// request has no website context (unknown Host).
	if website := domain.WebsiteFromContext(r.Context()); website != nil {
		content, err := h.loader.Asset(r.Context(), website.ID, assetPath)
		if err != nil {
			return fmt.Errorf("load template asset: %w", err)
		}
		if content == nil {
			http.NotFound(w, r)
			return nil
		}
		serveAssetContent(w, r, assetPath, content)
		return nil
	}

	content, err := fs.ReadFile(h.defaultFS, assetPath)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	serveAssetContent(w, r, assetPath, content)
	return nil
}

// serveAssetContent writes asset bytes with the correct Content-Type, the
// caching rule and an ETag.
func serveAssetContent(w http.ResponseWriter, r *http.Request, assetPath string, content []byte) {
	w.Header().Set("Cache-Control", assetCacheControl(r))
	web.WriteAsset(w, r, assetPath, content)
}

// assetCacheControl decides how long the answer may be kept.
//
// A version in the query is the caller saying the address changes with the
// content, which is exactly what `immutable` requires. Without one the file
// stays cheap to check rather than impossible to update.
func assetCacheControl(r *http.Request) string {
	if v := r.URL.Query().Get("v"); v != "" {
		return "public, max-age=31536000, immutable"
	}
	return "public, max-age=3600, must-revalidate"
}

// lookupRedirect finds where an address that matched nothing has gone.
//
// LocaleMiddleware has already taken the language prefix off r.URL.Path, so a
// request for /fr/ancien arrives here as /ancien. Two things follow from that.
// A redirect the operator wrote for the prefixed address (/fr/ancien) is looked
// up first, under the address the visitor actually asked for. And a redirect
// for the bare address (/ancien, which is what a rename writes, because a slug
// is the same in every language) keeps the visitor in their language: its
// target gets the prefix back. Without that, renaming a page sent every
// visitor of /fr/ancien to the main language's /nouveau.
//
// A stored target is followed only when web.RedirectTarget accepts it: a path
// on this site or an explicit http(s) address. A row that reads as a path but
// leaves the site (//host, /\host) is treated as absent, so the visitor gets
// the 404 page; the rows themselves are left for the operator to correct.
func (h *Handler) lookupRedirect(r *http.Request, website *domain.Website) (string, int, bool) {
	tag := LocaleFrom(r.Context())
	if tag != "" {
		prefixed := "/" + tag + r.URL.Path
		if redirect, err := h.pageStore.FindRedirect(r.Context(), website.ID, prefixed); err != nil {
			slog.Error("redirect lookup failed", "err", err, "path", web.LogPath(prefixed))
		} else if redirect != nil && redirect.ToPath != prefixed {
			if to, ok := web.RedirectTarget(redirect.ToPath); ok {
				h.pageStore.CountRedirectHit(r.Context(), redirect.ID)
				return to, redirect.Code, true
			}
			logOffsiteRedirect(redirect, website.ID, prefixed)
		}
	}

	redirect, err := h.pageStore.FindRedirect(r.Context(), website.ID, r.URL.Path)
	if err != nil {
		slog.Error("redirect lookup failed", "err", err, "path", web.LogPath(r.URL.Path))
		return "", 0, false
	}
	if redirect == nil || redirect.ToPath == r.URL.Path {
		return "", 0, false
	}
	// The stored target is checked as it was written and again once the
	// language prefix is on it: a row that leaves the site is not followed,
	// whatever an earlier version let into the table.
	if _, ok := web.RedirectTarget(redirect.ToPath); !ok {
		logOffsiteRedirect(redirect, website.ID, r.URL.Path)
		return "", 0, false
	}
	to, ok := web.RedirectTarget(withLanguagePrefix(tag, redirect.ToPath))
	if !ok {
		logOffsiteRedirect(redirect, website.ID, r.URL.Path)
		return "", 0, false
	}
	// Counted only now that the row is followed: a refused one brings nobody
	// anywhere, and the operator's counter is about traffic that arrives.
	h.pageStore.CountRedirectHit(r.Context(), redirect.ID)
	return to, redirect.Code, true
}

// logOffsiteRedirect records that a stored redirect was not followed. The
// redirect screen marks the same rows for the operator.
func logOffsiteRedirect(redirect *page.Redirect, websiteID int64, from string) {
	slog.Warn("redirect not followed: its target leads to another server",
		"redirect", redirect.ID, "website", websiteID, "from", web.LogPath(from))
}

// withLanguagePrefix puts a language prefix in front of an address on this
// site. A full URL, a protocol-relative one and an address that already
// carries the prefix are left as they are.
func withLanguagePrefix(tag, to string) string {
	if tag == "" || !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") {
		return to
	}
	if to == "/"+tag || strings.HasPrefix(to, "/"+tag+"/") {
		return to
	}
	if to == "/" {
		return "/" + tag
	}
	return "/" + tag + to
}

// serve404 renders the styled 404 page using the site's template.
//
// Before giving up it checks the redirect table. The lookup only runs once
// nothing else matched, so it costs nothing on the hot path and turns what
// would be a dead link into a 301.
func (h *Handler) serve404(w http.ResponseWriter, r *http.Request, website *domain.Website) error {
	if to, code, ok := h.lookupRedirect(r, website); ok {
		http.Redirect(w, r, to, code)
		return nil
	}

	// The last word before the 404 page. A plugin here pays a call only on a
	// miss, which is why it is a hook of its own and not the request hook: a
	// redirect table has no business being consulted on every page view.
	if h.plugins != nil && h.plugins.Active(plugin.HookNotFound, website.ID) {
		if out, ok := h.plugins.HandleNotFound(withRequest(r.Context(), r), website.ID, pluginRequest(r, website.ID)); ok {
			writePluginResponse(w, out)
			return nil
		}
	}

	// Nothing matched, no redirect covers it and no plugin claimed it, so this
	// is a genuinely broken inbound link.
	h.logMiss(r, website.ID)

	return h.renderNotFound(w, r, website)
}

// renderNotFound writes the themed 404 response.
//
// The snippet area is filled as on every other route: the theme's real template
// stands here, footer included, and this is one of the pages on which a visitor
// looks for the contact details — the address they found is wrong. Without this
// line the spot would stay empty, with no error and no entry in the log.
func (h *Handler) renderNotFound(w http.ResponseWriter, r *http.Request, website *domain.Website) error {
	site := h.siteData(r, website)
	h.fillSnippets(r, &site, website.ID, h.loadSnippets(r, website.ID))
	content, err := h.loader.Render404(r.Context(), website.ID, site)
	if err != nil {
		slog.Error("render 404 template failed", "err", err, "website", website.ID)
		http.NotFound(w, r)
		return nil
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	web.AddVary(w, hxRequest)
	// A 404 must never be indexed as a page in its own right.
	w.Header().Set("X-Robots-Tag", "noindex")
	w.WriteHeader(http.StatusNotFound)
	w.Write(content)
	return nil
}

// hxRequest is named rather than written out, for the same reason
// internal/admin/page.go names it: tools/i18n collects the second argument of
// every method called Add as a sentence an operator reads, so a literal there
// becomes a catalogue key.
const hxRequest = "HX-Request"

// serveCached writes content with HTTP caching headers (ETag, Last-Modified, Cache-Control).
// Handles conditional requests (If-None-Match, If-Modified-Since) with 304 responses.
//
// vary names request headers the content depends on beyond HX-Request — the
// opt-out widget's Sec-GPC (optoutVary). Most callers name none.
//
// A zero modTime means the answer has no date that describes it: no
// Last-Modified is sent and If-Modified-Since is never answered with 304, so
// only the ETag can revalidate it. The page carrying the opt-out widget is
// one (optoutModTime): its form carries a stamp drawn at this render.
func (h *Handler) serveCached(w http.ResponseWriter, r *http.Request, content []byte, modTime time.Time, vary ...string) {
	// Compute ETag from content hash
	hash := sha256.Sum256(content)
	etag := `"` + hex.EncodeToString(hash[:16]) + `"`

	w.Header().Set("ETag", etag)
	if !modTime.IsZero() {
		w.Header().Set("Last-Modified", modTime.UTC().Format(http.TimeFormat))
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	// Set and not Add, and that is a CLAIM about the content rather than a
	// convenience: the session middleware names Cookie on every request, and
	// leaving it here would make each of these answers a separate cache entry
	// per visitor, which is the same as not caching at all. Replacing it says
	// "this answer is the same for everybody", so only an answer that really is
	// may come through here.
	//
	// Two kinds are not, and they have their own way out rather than quietly
	// riding along: a page behind a password (servePrivate) and a shop page
	// whose prices depend on which price mode the visitor picked
	// (servePersonal). Until they had one, this line was silently promising
	// that a protected page could be handed to anybody, and the comment above
	// serveGate had already named exactly that danger about the form in front
	// of it.
	//
	// So the Set stays a claim that the answer is the same for everybody —
	// except for the request headers named in vary, which are added after it
	// and not erased by it. The one today is Sec-GPC, on the page that carries
	// the opt-out widget: its first line says whether this browser sent the
	// signal, and a shared cache keyed on the address alone would hand the
	// "honoured" line to a visitor who sent nothing.
	w.Header().Set("Vary", hxRequest)
	web.AddVary(w, vary...)

	// RFC 7232 §3.3: when If-None-Match is present it decides the conditional
	// request BY ITSELF, and If-Modified-Since must be ignored. This code used
	// to do the opposite — a mismatching ETag fell through to the date — and
	// that fall-through is how a warm browser kept an old gallery for ever.
	//
	// The shape of the failure is worth keeping written down, because it is the
	// shape of every source that changes a page without touching the page. The
	// browser sends both headers. The album has changed, so the body has
	// changed, so the ETag no longer matches: the strong validator says "this is
	// not what you have". The date validator said "nothing has changed" because
	// nothing about pages.updated_at had. The weaker of the two answers won, the
	// visitor got 304, and every later request got the same 304 — there is no
	// request the browser could have made that would have recovered.
	//
	// web.MatchesETag rather than an equality: If-None-Match is a LIST, and "*"
	// in it means "whatever I already have". The same comparison the asset
	// route has used since it was written.
	if match := r.Header.Get("If-None-Match"); match != "" {
		if web.MatchesETag(match, etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	} else if since := r.Header.Get("If-Modified-Since"); since != "" && !modTime.IsZero() {
		t, err := http.ParseTime(since)
		if err == nil && !modTime.Truncate(time.Second).After(t) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(content)
}

// SetPlugins supplies the plugin manager, or nil for a site without plugins.
func (h *Handler) SetPlugins(m *plugin.Manager) { h.plugins = m }

// SetUploadLimits gives the handler the operator's file limits.
//
// Separate from NewHandler because the configuration is read after the handler
// is built, and because a handler without them simply refuses every attachment
// rather than inventing a limit of its own.
func (h *Handler) SetUploadLimits(image, video int64) {
	h.maxMediaSize, h.maxVideoSize = image, video
}

// SetMinFreeBytes gives the handler the free-space floor of the data directory,
// the same one /readyz reports against. Below it, plus room for what the
// uploads already allowed could still bring in, a public form refuses files
// (AttachmentFloor) and still takes the message.
func (h *Handler) SetMinFreeBytes(n uint64) { h.minFreeBytes = n }

// AttachmentFloor is the free space the data directory must have for a public
// form to take a file: the floor itself plus twice the largest submission for
// every upload slot. All four could be spooling their largest submission at
// once, and while one is kept its stored copy lies beside its spool file until
// that is removed; the floor must still hold
// then. At the default limits that is 512 MiB plus about 595 MiB.
func (h *Handler) AttachmentFloor() uint64 {
	limits := media.Limits{Image: h.maxMediaSize, Video: h.maxVideoSize}
	// Saturated rather than wrapped: a floor that wrapped to a small
	// number would let files in on a full disk.
	room := uint64(attachmentBound(limits))
	if room > (math.MaxUint64-h.minFreeBytes)/(2*uploadSlots) {
		return math.MaxUint64
	}
	return h.minFreeBytes + 2*uploadSlots*room
}

// freeSpace is the free space of the data directory, read now.
func (h *Handler) freeSpace() (uint64, error) {
	if h.freeBytes != nil {
		return h.freeBytes()
	}
	return web.FreeBytes(h.dataDir)
}
