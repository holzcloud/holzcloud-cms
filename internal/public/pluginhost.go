// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"errors"
	"fmt"
	"html"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/album"
	"github.com/holzcloud/holzcloud-cms/internal/block"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/field"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/localpath"
	"github.com/holzcloud/holzcloud-cms/internal/mail"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/plugin"
	"github.com/holzcloud/holzcloud-cms/internal/snippet"
	tmpl "github.com/holzcloud/holzcloud-cms/internal/template"
	"github.com/holzcloud/holzcloud-cms/internal/value"
)

// The host operations a public plugin may call.
//
// They live here rather than in internal/plugin because they need the page
// store and the theme loader, and the plugin package must not depend on either:
// a sandbox that imported half the application would be a sandbox in name only.
// The runtime takes them as functions, so what a plugin can reach is exactly
// what is handed over here and nothing that is added elsewhere later.

// requestKey carries the request into a plugin call.
//
// The theme needs it: which host the site answers on decides the canonical URL,
// and that is a property of the request, not of the website row.
type requestKey struct{}

func withRequest(ctx context.Context, r *http.Request) context.Context {
	return context.WithValue(ctx, requestKey{}, r)
}

func requestFrom(ctx context.Context) *http.Request {
	r, _ := ctx.Value(requestKey{}).(*http.Request)
	return r
}

// SearchPath is the address the search answers on. A theme links to it and the
// search plugin claims it; the constant is here so the two cannot drift apart.
const SearchPath = "/suche"

// hasSearch reports whether anything answers the search address on this site.
func (h *Handler) hasSearch(websiteID int64) bool {
	if h.plugins == nil {
		return false
	}
	_, ok := h.plugins.RouteOwner(SearchPath, websiteID)
	return ok
}

// expandForPlugin resolves the markers a plugin must never see.
//
// All four kinds: a snippet's, an album's, the words this program mints, and
// the website's values. A plugin filters what a visitor will read, so it has
// to be handed what a visitor would read — a module that received [[w:next]]
// or [[wert:version]] and searched it, or rewrote around it, would be working
// on this program's internal syntax.
//
// The values come last in both branches, as on the page: after the snippets,
// so a footer naming the version is resolved with the page's own text.
//
// It takes a context rather than a request because that is what the plugin
// host is handed; the request is fetched back out of it for the page's
// language, exactly as RenderForPlugin does, and its absence is survivable — a
// gallery whose lightbox controls fall back to the source language is a page,
// where a raw marker is not.
func (h *Handler) expandForPlugin(ctx context.Context, websiteID int64, body string) string {
	if !strings.Contains(body, "[[") {
		return body
	}
	// A plugin reads the page's text — a search index, a summary — and gets
	// neither form marker nor a form: nothing it does with the body
	// posts back to /widerspruch or /datenanfrage. Removed after the snippets are expanded, as
	// the feed does it, because a snippet can carry the marker too.
	return withoutDataRequest(withoutOptOut(h.expandMarkersForPlugin(ctx, websiteID, body)))
}

// expandMarkersForPlugin is expandForPlugin's expansion, before the opt-out
// marker is taken out of its result.
func (h *Handler) expandMarkersForPlugin(ctx context.Context, websiteID int64, body string) string {
	r := requestFrom(ctx)
	if r == nil {
		// No request means no locale and no album lookup. Expanding the
		// snippets alone is still strictly better than handing both markers
		// over, and album.Expand on a zero Set removes what it cannot resolve.
		if h.snippetStore != nil {
			if rendered, err := h.snippetStore.LoadRendered(ctx, websiteID); err == nil {
				body = snippet.Expand(body, rendered.HTML)
			}
		}
		body = block.ResolveWords(album.Expand(body, album.Set{}), pageWords(ctx))
		// The values need no request, only the website: the store is asked
		// directly, and a nil store or a failed load renders every marker as
		// nothing rather than handing it over.
		if !value.Has(body) {
			return body
		}
		texts, _ := h.valueTexts(ctx, websiteID)
		return value.Resolve(body, texts)
	}
	body = snippet.Expand(body, h.loadSnippets(r, websiteID).HTML)
	body = album.Expand(body, h.albumsFor(r, websiteID, body))
	body = block.ResolveWords(body, pageWords(r.Context()))
	body, _ = h.resolveValues(r, websiteID, body)
	return body
}

// PagesForPlugin answers the page operations.
//
// Published pages only, in every case. A plugin asking for a draft gets the
// same answer as a plugin asking for a page that does not exist, because the
// rule that an unfinished page is not public has to hold in the host: a module
// is written by someone else, and a check inside it is a promise, not a
// guarantee.
func (h *Handler) PagesForPlugin(ctx context.Context, websiteID int64, q plugin.PagesQuery) (plugin.PagesResult, error) {
	if h.pageStore == nil {
		return plugin.PagesResult{}, errors.New("the pages are not available")
	}

	// A page's summary is its excerpt, which keeps a value marker for
	// delivery (page.Excerpt). A plugin is a reader like the feed, and gets
	// the value, not the marker; the values are loaded once, and only when a
	// summary names one.
	sum := h.summaries(ctx, websiteID)
	switch q.Op {
	case plugin.OpPagesGet:
		p, err := h.pageStore.GetPublishedPage(ctx, websiteID, strings.TrimPrefix(q.Slug, "/"))
		if err != nil {
			return plugin.PagesResult{}, err
		}
		// A protected page gets the same answer as one that does not exist.
		// GetPublishedPage is right for the page's own route, where the gate
		// stands in front of the body and the unlock cookie decides — and this
		// path has neither. Asking the plugin to check would be the promise the
		// doc comment above says is not a guarantee.
		if p == nil || p.Protected() {
			return plugin.PagesResult{}, nil
		}
		info := pageInfo(*p)
		info.Excerpt = sum.resolve(info.Excerpt)
		// Expanded, not handed over as it stands. `content_html` is the
		// FROZEN body and not what a visitor is served: a snippet marker has
		// survived into it since snippets exist and an album marker since albums do,
		// and both are resolved per request. A plugin that printed this column
		// would show `[[album:sommer:0]]` in the middle of an article — and
		// leak the album's internal address with it.
		//
		// The same order and the same reason as pageContent and the feed:
		// snippets first, because a snippet's body may itself carry a gallery
		// marker; then the albums over the result.
		//
		// The feed's own comment already made this argument for a subscriber —
		// "so a subscriber sees the same text as a visitor rather than the raw
		// marker". A plugin is a reader too, and it was the last one left.
		info.HTML = h.expandForPlugin(ctx, websiteID, p.ContentHTML)
		h.addFields(&info, *p, q.WithFields)
		return plugin.PagesResult{Pages: []plugin.PageInfo{info}, Total: 1}, nil

	case plugin.OpPagesSearch:
		// A visitor's search keeps to the language being served, so /fr/suche
		// lists French pages and nothing else. The language is part of the
		// store's query, not something the plugin or this loop filters out
		// afterwards. Without a visitor request (the admin hook) there is no
		// language to keep to, and every language is searched as before.
		var results []page.SearchResult
		var err error
		if r := requestFrom(ctx); r != nil {
			results, err = h.pageStore.SearchPagesIn(ctx, websiteID, LocaleFrom(r.Context()), q.Query, false, q.Limit)
		} else {
			results, err = h.pageStore.SearchPages(ctx, websiteID, q.Query, false, q.Limit)
		}
		if err != nil {
			return plugin.PagesResult{}, err
		}
		out := plugin.PagesResult{Pages: make([]plugin.PageInfo, 0, len(results))}
		// The values go into the passage the way HandleSearch puts them in, and
		// for its reason: the passage is the page's visible text with a value's
		// marker still in it, and a marker, whole or cut in half, is this
		// program's syntax and not text. No request is needed for that, only
		// the website.
		var texts map[string]string
		textsLoaded := false
		for _, res := range results {
			info := pageInfo(res.Page)
			info.Excerpt = sum.resolve(info.Excerpt)
			// The snippet is built from escaped text in internal/page, with
			// <mark> around the terms. It is passed on as it is; what the
			// plugin does with it goes through the sanitiser on the way back.
			info.Snippet = string(res.Snippet)
			if strings.Contains(res.Raw, "[[") || strings.Contains(res.Raw, "]]") {
				if !textsLoaded {
					textsLoaded = true
					texts, _ = h.valueTexts(ctx, websiteID)
				}
				// Resolved first and escaped after, by the same function that
				// built res.Snippet.
				info.Snippet = string(page.Highlight(value.ResolvePlain(res.Raw, texts)))
			}
			out.Pages = append(out.Pages, info)
		}
		out.Total = len(out.Pages)
		return out, nil

	case plugin.OpPagesList:
		// ListPublic and not ListPages: the admin list filters on the status
		// column and on nothing else, so a page whose publication date is still
		// ahead of it, whose window has closed, or which sits behind a password
		// came back as published. See page.ListPublic.
		pages, total, err := h.pageStore.ListPublic(ctx, websiteID, q.PostsOnly, q.Limit, q.Offset)
		if err != nil {
			return plugin.PagesResult{}, err
		}
		out := plugin.PagesResult{Pages: make([]plugin.PageInfo, 0, len(pages)), Total: total}
		for _, p := range pages {
			info := pageInfo(p)
			info.Excerpt = sum.resolve(info.Excerpt)
			h.addFields(&info, p, q.WithFields)
			out.Pages = append(out.Pages, info)
		}
		return out, nil
	}
	return plugin.PagesResult{}, fmt.Errorf("unbekannte Operation %q", q.Op)
}

// pageInfo is the part of a page a plugin sees. The body is left out on
// purpose: a list of a hundred pages with their HTML would be the whole site in
// one payload, copied into a sandbox that has sixteen megabytes in total.
func pageInfo(p page.Page) plugin.PageInfo {
	info := plugin.PageInfo{
		ID: p.ID, Slug: p.Slug, Title: p.Title,
		Excerpt: p.Excerpt, IsPost: p.IsPost(),
	}
	if p.PublishedAt != nil {
		info.PublishedAt = p.PublishedAt.UTC().Format("2006-01-02T15:04:05Z")
	}
	return info
}

// addFields attaches the website's own fields, when they were asked for.
//
// As stored, not resolved: a plugin gets the media id and the typed number,
// because turning them into pictures and floats is what a theme does and a
// plugin has no theme.
func (h *Handler) addFields(info *plugin.PageInfo, p page.Page, want bool) {
	if !want || p.Fields == "" {
		return
	}
	data := field.Decode(p.Fields)
	if len(data.Values) > 0 {
		info.Fields = data.Values
	}
	if len(data.Rows) > 0 {
		info.Groups = make(map[string][]map[string]string, len(data.Rows))
		for key, rows := range data.Rows {
			out := make([]map[string]string, 0, len(rows))
			for _, row := range rows {
				out = append(out, row)
			}
			info.Groups[key] = out
		}
	}
}

// RenderForPlugin draws a plugin's page in the website's own theme.
//
// This is what keeps a plugin from looking like a foreign body: the plugin
// supplies a title and a piece of markup, and gets back a page with the site's
// header, menus, stylesheet and footer. It never sees the theme, so a plugin
// cannot break one, and a theme needs to know nothing about plugins.
func (h *Handler) RenderForPlugin(ctx context.Context, websiteID int64, a plugin.RenderArg) (string, error) {
	r := requestFrom(ctx)
	if r == nil {
		// Reachable from the admin hook, where there is no visitor and no site
		// to draw. Saying so beats returning a page nobody asked for.
		return "", errors.New("no public page is being served just now")
	}
	website := domain.WebsiteFromContext(r.Context())
	if website == nil || website.ID != websiteID {
		return "", errors.New("the website is not known")
	}

	site := h.siteData(r, website)
	snippets := h.loadSnippets(r, websiteID)
	h.fillSnippets(r, &site, websiteID, snippets)

	data := tmpl.PageData{
		Site: site,
		Page: tmpl.PageContent{
			Title: a.Title,
			Slug:  strings.TrimPrefix(a.Slug, "/"),
			// Sanitised with the same policy as page content. A plugin runs on
			// the operator's server, but its output is read by visitors, and a
			// script there would run in the site's own origin.
			ContentHTML: template.HTML(page.SanitizeHTML(a.HTML)),
		},
		Menus: h.loadMenus(r, websiteID),
		Meta: tmpl.MetaData{
			CanonicalURL: site.URL + r.URL.Path,
			Description:  a.Description,
			NoIndex:      a.NoIndex,
		},
	}
	if a.View == plugin.ViewSearch && a.Search != nil {
		data.Search = searchData(*a.Search, func(u string) string {
			return h.localePath(r, website, u)
		})
	}

	view := a.View
	if view == "" {
		view = plugin.ViewPage
	}
	out, err := h.loader.RenderPage(ctx, websiteID, view, data)
	if err != nil {
		return "", fmt.Errorf("the view %q cannot be rendered: %w", view, err)
	}
	return string(out), nil
}

// NotifyForPlugin queues one notification to the operator of a website, and
// where it is asked and allowed, one message to the person who wrote: either a
// receipt or, from a plugin's admin screen, the operator's answer.
//
// The recipient comes from the website's settings and never from the plugin. A
// plugin that could name an address would be a mail relay reachable from the
// public internet, and the first thing that found it would use it to send other
// people's spam.
//
// Nowhere to send is not a failure. An installation with no mail server, or a
// website whose operator left the notification field empty, has said what it
// wants; a plugin that treated that as an error would fill the log with a
// complaint about a decision somebody made on purpose.
func (h *Handler) NotifyForPlugin(ctx context.Context, websiteID int64, a plugin.NotifyArg) (queued, confirmed bool, reason string, err error) {
	if h.mail == nil || !h.mail.EnabledFor(ctx, websiteID) {
		return false, false, "no mail server is set up", nil
	}
	if h.domains == nil {
		return false, false, "the website is not known", nil
	}
	ws, err := h.domains.GetWebsite(ctx, websiteID)
	if err != nil {
		return false, false, "", err
	}
	if ws == nil {
		return false, false, "the website is not known", nil
	}
	if ws.NotifyEmail == "" {
		return false, false, "no notification address is stored for this website", nil
	}

	subject := strings.TrimSpace(a.Subject)
	if subject == "" {
		// One whole sentence in the catalogue, the site's name inside it. Built
		// with + until v2.1, which is the shape tools/i18n cannot see.
		subject = i18n.Tf(i18n.Lang(ctx), "New message from %s", ws.Name)
	}
	msg := mail.Message{
		To: ws.NotifyEmail,
		// The site's name goes in front, because an operator running four
		// websites gets four kinds of notification into one inbox.
		Subject: "[" + ws.Name + "] " + subject,
		Body:    a.Body,
		ReplyTo: a.ReplyTo,
	}
	if err := h.mail.Enqueue(ctx, websiteID, msg); err != nil {
		return false, false, "", err
	}

	// The message to the person who wrote. Four things have to be true, and the
	// order they are checked in is the order they are decided in: the plugin
	// asked, the plugin declared the permission (checked by the runtime before
	// this is called), the OPERATOR switched it on for this website, and there
	// is an address to send it to that is not the operator's own.
	//
	// The last of those is not pedantry: without it a form whose notification
	// address is also the sender's address sends the operator two copies of the
	// same message, one of them addressed as a confirmation of their own
	// enquiry.
	if a.Confirm && ws.ConfirmSenders && plausibleRecipient(a.ReplyTo) &&
		!strings.EqualFold(a.ReplyTo, ws.NotifyEmail) {
		if plugin.ByOperator(ctx) && strings.TrimSpace(a.ConfirmBody) != "" {
			confirmed = h.queueAnswer(ctx, ws, a)
		} else {
			confirmed = h.queueReceipt(ctx, ws, a.ReplyTo)
		}
	}
	return true, confirmed, "", nil
}

// toSender is a message to the person who wrote.
//
// No "[Site]" prefix. That prefix exists to sort an operator's four inboxes;
// the person who wrote has one, and a bracket in front of a confirmation reads
// like machinery. The reply address is the operator's, so that an answer to it
// reaches them and not the queue.
func toSender(ws *domain.Website, to, subject, body string) mail.Message {
	return mail.Message{To: to, Subject: subject, Body: body, ReplyTo: ws.NotifyEmail}
}

func receiptSubject(ctx context.Context, ws *domain.Website) string {
	return i18n.Tf(i18n.Lang(ctx), "Your message to %s has arrived", ws.Name)
}

// queueAnswer sends what the operator wrote on a plugin's admin screen, as
// written. No receipt limit applies: a signed-in person answers the person who
// wrote to them.
func (h *Handler) queueAnswer(ctx context.Context, ws *domain.Website, a plugin.NotifyArg) bool {
	subject := strings.TrimSpace(a.ConfirmSubject)
	if subject == "" {
		subject = receiptSubject(ctx, ws)
	}
	if err := h.mail.Enqueue(ctx, ws.ID, toSender(ws, a.ReplyTo, subject, a.ConfirmBody)); err != nil {
		slog.Warn("the answer to the sender could not be queued",
			"website_id", ws.ID, "error", err)
		return false
	}
	return true
}

// The limits on receipts. A receipt is the one message of this path that a
// stranger can have sent to an address of their choosing, so one mailbox gets
// only so many of them from a website, and one network causes only so many,
// whatever the addresses are.
const (
	receiptRecipientCap    = 3
	receiptRecipientWindow = 24 * time.Hour
	receiptNetworkPerHour  = 5
)

// queueReceipt tells the person who wrote that their message arrived, and
// reports whether it did.
//
// The host writes the text and takes nothing from the plugin or the
// submission: whatever stood in it would be a stranger's words in this
// server's mail. It is here and not in the plugin because an installed plugin
// is only replaced when the operator uploads a new archive, so a rule inside it
// would not reach existing installations.
//
// A refusal is a line in the log and nothing the visitor hears of: their
// message has arrived either way.
func (h *Handler) queueReceipt(ctx context.Context, ws *domain.Website, to string) bool {
	network := ""
	if r := requestFrom(ctx); r != nil {
		network = h.visitorNetwork(r)
	}
	if network == "" {
		// Unlike the shop, which then skips its network budget: here nothing
		// else would bound the receipts, and sharing costs nobody more than a
		// receipt.
		network = "website " + strconv.FormatInt(ws.ID, 10)
	}
	attempt, _ := h.receiptNets.Reserve(network, "")
	if attempt == nil {
		slog.Info("no receipt: the network has had its number for this hour",
			"website_id", ws.ID)
		return false
	}
	defer attempt.Refund()

	lang := i18n.Lang(ctx)
	msg := toSender(ws, to, receiptSubject(ctx, ws), i18n.T(lang,
		"Thank you — your message has arrived and we will be in touch.\n\nIf you did not write to us, somebody else entered your address in our form. You need not do anything.\n\n--\nThis is an automatic receipt. Replying to it reaches us.\n"))
	err := h.mail.EnqueueCapped(ctx, ws.ID, msg, receiptRecipientCap, receiptRecipientWindow)
	switch {
	case errors.Is(err, mail.ErrRecipientLimit):
		slog.Info("no receipt: the mailbox has had its number for a day",
			"website_id", ws.ID)
		return false
	case err != nil:
		// The enquiry is already in the queue and already in the admin. A
		// receipt that did not go out is worth a log line and is not worth
		// failing the visitor's request over.
		slog.Warn("the receipt to the sender could not be queued",
			"website_id", ws.ID, "error", err)
		return false
	}
	attempt.Fail()
	return true
}

// plausibleRecipient is the same shape check the plugins use, said again here
// because this is where an address becomes a recipient.
//
// Deliberately a check of shape and not of existence: anything stricter refuses
// real addresses, and what this has to stop is a header, a second recipient or
// an empty string — not an unusual domain.
func plausibleRecipient(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 254 || strings.ContainsAny(s, " \t\r\n,;<>\"") {
		return false
	}
	name, host, ok := strings.Cut(s, "@")
	return ok && name != "" && host != "" && strings.Contains(host, ".")
}

// searchData turns a plugin's result list into the theme's.
//
// link turns a hit's address into the one the theme prints. The guest builds a
// bare path ("/slug") and cannot know which language is being served, and
// changing the guest would reach an installation only after the operator
// uploads the new archive. The host has the request, so the language prefix is
// put on here, which reaches every installed copy. It is put on a path of this
// server only: anything else, such as a plugin's absolute address, is passed
// through as it came.
func searchData(s plugin.RenderSearch, link func(string) string) tmpl.SearchData {
	out := tmpl.SearchData{Query: s.Query, Submitted: s.Submitted}
	for _, hit := range s.Results {
		u := hit.URL
		if localpath.Is(u) {
			u = link(u)
		}
		out.Results = append(out.Results, tmpl.SearchHit{
			Title:   hit.Title,
			URL:     u,
			Snippet: markOnly(hit.Snippet),
		})
	}
	return out
}

// markOnly escapes a snippet and puts back only <mark>.
//
// A result row is the one place a plugin hands over a fragment of somebody
// else's text, and the only markup it needs there is the highlight. Escaping
// everything and restoring one element is the narrow way round: an allow list
// of one, rather than a sanitiser that has to be right about everything.
func markOnly(s string) template.HTML {
	escaped := html.EscapeString(s)
	escaped = strings.ReplaceAll(escaped, "&lt;mark&gt;", "<mark>")
	escaped = strings.ReplaceAll(escaped, "&lt;/mark&gt;", "</mark>")
	return template.HTML(escaped)
}
