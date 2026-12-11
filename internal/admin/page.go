// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/activity"
	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/field"
	"github.com/holzcloud/holzcloud-cms/internal/kind"
	"github.com/holzcloud/holzcloud-cms/internal/locale"
	"github.com/holzcloud/holzcloud-cms/internal/media"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/snippet"
	"github.com/holzcloud/holzcloud-cms/internal/term"
	"github.com/holzcloud/holzcloud-cms/internal/value"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// pageListData extends LayoutData for the page list.
type pageListData struct {
	web.LayoutData
	WebsiteID int64
	Rows      []pageRowData
	Pagination
	// Filter and Query are echoed back so the controls keep their state and the
	// pager keeps the filter.
	Filter page.ListFilter
	Query  string
	// ResultCount is the total for a listing and the hit count for a search.
	ResultCount int
	// PendingReview drives the "waiting for review" filter chip.
	PendingReview int
	// Languages drives the language filter. Empty on a website with one
	// language, which hides the control entirely.
	Languages []languageChoice
	// MayPublish is false for somebody who writes and submits. Then the bulk
	// menu offers no publishing.
	MayPublish bool
	// Types are the website's own content kinds, for the "Art" filter.
	Types []kind.Type
	// Columns are the chosen columns, Choices the chooser above the table.
	Columns columnSet
	Choices []Column
	// Views are this person's remembered filter combinations, and Filterpart
	// is what a new one would remember.
	Views      []savedView
	Filterpart string
}

// pageFormData extends LayoutData for the page create/edit form.
//
// Values, not Page, is what the template renders. A rejected submit re-renders
// this struct with the values that were posted, so a long article survives a
// missing title instead of being replaced by an empty form and a flash message.
type pageFormData struct {
	web.LayoutData
	web.FormState
	WebsiteID int64
	PageID    int64
	Values    pageValues
	IsEdit    bool

	// PublishedAt is display-only metadata that has no form field.
	PublishedAt *time.Time
	// RevisionCount drives the link to the history, which is hidden when a page
	// has never been edited.
	RevisionCount int
	// PreviewHTML is the initial content of the live preview pane, so the pane
	// is not empty before the first keystroke and stays useful without htmx.
	PreviewHTML template.HTML
	// Media is the image pool the preview image is chosen from.
	Media []media.Media
	// RefPages is the choice a reference field offers: the pages of this
	// website.
	RefPages []pageChoice
	// RefTerms is the choice a label field offers: the labels of this website.
	RefTerms []termChoice
	// Videos is the film pool of the video block.
	Videos []media.Media
	// Albums is the choice a gallery block's album select offers.
	Albums []albumChoice
	// KindChoices is the "Art" dropdown: the two built-in kinds and the
	// website's own.
	KindChoices []kindChoice
	// Snippets lists the reusable blocks, so an editor can see which markers
	// exist without leaving the page.
	Snippets []snippet.Snippet
	// SiteValues lists the website's values with their texts, so an editor sees
	// which [[wert:key]] exist and what each one shows.
	SiteValues []value.Value
	// ReviewPending flips the review button between submit and withdraw.
	ReviewPending bool

	// BlockViews is the block editor's markup model, built in Go so a renamed
	// field is a compile error rather than a surprise in a browser.
	BlockViews []blockView
	// BlockAction is the address the editor's buttons post to. It differs
	// between creating and editing, and the template should not have to know.
	BlockAction string

	// FieldViews are the website's own fields, already narrowed to the ones
	// that apply to this kind of page and divided into blocks by their
	// headings.
	FieldViews []fieldBlock

	// Languages is the language dropdown, empty on a website with one
	// language — which is every website until somebody adds a second.
	Languages []languageChoice
	// Translations is the page's translation group, missing languages included.
	Translations []translationView
	// MayPublish is false for somebody who writes and submits. Then the status
	// chooser is a plain label and the form says who puts it online.
	MayPublish bool
	// LockedNotice is set when this page is online and this person may not
	// publish: the form says so at the top and its save buttons are disabled,
	// on the GET and on a refused POST alike. Empty otherwise.
	LockedNotice string

	// SEO is the check of the page as it is SAVED, shown in the editor's SEO
	// tab. Nil on a new page, and when the check could not be made.
	SEO *seoPanel
}

// pageRowData holds data for rendering a single page row partial.
// It is deliberately flat (not embedding LayoutData) so the same value can be
// used both inside the page list and as a standalone htmx fragment.
type pageRowData struct {
	WebsiteID int64
	Page      page.Page
	CSRFToken string
	// Snippet is set on search results: the matching passage with the terms
	// marked. Empty in the ordinary listing.
	Snippet template.HTML
	// Language is the page's language, and empty on a website that has only
	// one — a column that says "Deutsch" on every row of a German site is a
	// column that costs space and says nothing.
	Language string
	// MayPublish is false for somebody who writes and submits. Then the row
	// menu leaves the publish entry out instead of offering a button that
	// answers with a refusal.
	MayPublish bool
	// KindName is the name of an own kind, for the "Art" column. Empty for the
	// built-in two, which the row names itself.
	KindName string
	// Columns are the cells this row draws. Carried on every row rather than
	// read from the page around it, because a row is also an htmx swap target
	// and has to draw the same cells on its own.
	Columns columnSet
}

// HandlePageList renders the paginated page list for a website.
func (h *Handler) HandlePageList(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	ws, err := h.domains.GetWebsite(r.Context(), websiteID)
	if err != nil {
		return err
	}
	if ws == nil {
		http.NotFound(w, r)
		return nil
	}

	const perPage = 20
	pageNum := pageParam(r)
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	// Every language unless one is asked for. Defaulting to the main language
	// would hide every translation from the list that is supposed to be the
	// place you find your pages.
	loc := "*"
	if r.URL.Query().Has("sprache") {
		loc = r.URL.Query().Get("sprache")
		if loc != "*" {
			loc = locale.Pick(loc, ws.Locales())
		}
	}
	// The kind out of the address can be a built-in one or one of the site's own.
	types := h.kindsOf(r, websiteID)
	wantKind := r.URL.Query().Get("kind")
	filter := page.ListFilter{
		Status:  r.URL.Query().Get("status"),
		Review:  r.URL.Query().Get("review"),
		Sort:    r.URL.Query().Get("sort"),
		Locale:  loc,
		Page:    pageNum,
		PerPage: perPage,
	}
	if _, own := kind.Find(types, wantKind); own {
		filter.TypeKey = wantKind
	} else {
		filter.Kind = wantKind
	}

	csrfToken := web.CSRFTokenFromRequest(r)
	data := pageListData{
		LayoutData: web.NewLayoutData(r, h.sm, web.Titlef(r, "Pages – %s", ws.Name)),
		WebsiteID:  websiteID,
		Filter:     filter,
		Query:      query,
		Languages:  languageChoices(ws, loc),
	}

	darfVeroeffentlichen := h.mayPublish(r)
	data.MayPublish = darfVeroeffentlichen
	data.Types = types

	// This person's columns and their remembered views. Both belong to them and
	// not to the website — see listview.go.
	mehrsprachig := len(ws.Locales()) > 0
	data.Columns = h.pageColumns(r, mehrsprachig)
	data.Choices = columnChoices(data.Columns, mehrsprachig)
	data.Filterpart = filterQuery(r.URL.Query())
	data.Views = h.savedViews(r.Context(), h.sm.GetInt64(r.Context(), auth.SessionKeyUserID),
		websiteID, data.Filterpart)
	if query != "" {
		// A search replaces the listing rather than filtering it: ranking by
		// relevance and paginating by date at the same time would be a lie
		// about the order.
		results, err := h.pages.SearchPages(r.Context(), websiteID, query, true, 50)
		if err != nil {
			return err
		}
		for _, res := range results {
			data.Rows = append(data.Rows, pageRowData{
				MayPublish: darfVeroeffentlichen,
				Columns:    data.Columns,
				KindName:   ownKindName(types, res.Page),
				WebsiteID:  websiteID, Page: res.Page, CSRFToken: csrfToken, Snippet: res.Snippet,
				Language: rowLanguage(ws, res.Page.Locale),
			})
		}
		data.ResultCount = len(results)
	} else {
		pages, total, err := h.pages.ListPages(r.Context(), websiteID, filter)
		if err != nil {
			return err
		}
		for _, p := range pages {
			data.Rows = append(data.Rows, pageRowData{
				MayPublish: darfVeroeffentlichen,
				Columns:    data.Columns,
				KindName:   ownKindName(types, p),
				WebsiteID:  websiteID, Page: p, CSRFToken: csrfToken,
				Language: rowLanguage(ws, p.Locale),
			})
		}
		data.ResultCount = total
		data.Pagination = newPagination(pageNum, perPage, total).
			WithTarget(fmt.Sprintf("/admin/websites/%d/pages", websiteID), "#page-list")
	}

	pending, err := h.pages.CountPendingReview(r.Context(), websiteID)
	if err != nil {
		return err
	}
	data.PendingReview = pending

	data.ActiveNav = "pages"
	data.CurrentWebsite = ws
	return web.RenderAdmin(w, h.templates, r, "page_list", data)
}

// HandlePageCreate handles GET (form) and POST (submit) for creating a page.
func (h *Handler) HandlePageCreate(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	ws, err := h.domains.GetWebsite(r.Context(), websiteID)
	if err != nil {
		return err
	}
	if ws == nil {
		http.NotFound(w, r)
		return nil
	}

	if r.Method == http.MethodPost {
		return h.handlePageCreatePost(w, r, websiteID, ws.Name)
	}

	// From the overview page one arrives with a language and a template in the
	// address: that is where the gap stands that one wants to close, and the
	// form should not ask for it a second time.
	values := pageValues{Status: "draft"}
	if q := r.URL.Query(); q.Has("sprache") || q.Has("uebersetzung_von") {
		values.Locale = locale.Pick(q.Get("sprache"), ws.Locales())
		values.TranslationOf = strings.TrimSpace(q.Get("uebersetzung_von"))
		if src, err := h.sourcePageFor(r, websiteID, values.TranslationOf); err == nil && src != nil {
			values.Title = src.Title
			values.Slug = src.Slug
		}
	}

	data, err := h.newPageFormData(r, websiteID, web.Titlef(r, "New page – %s", ws.Name), values)
	if err != nil {
		return err
	}
	data.CurrentWebsite = ws
	return web.RenderAdmin(w, h.templates, r, "page_form", data)
}

// sourcePageFor is the page a new translation is made from, or nil.
//
// Title and slug are carried over as a starting point: a translator overwrites
// them, but an empty form makes them go and look the original up, and the
// address is the one thing that ought to stay recognisable across languages.
func (h *Handler) sourcePageFor(r *http.Request, websiteID int64, raw string) (*page.Page, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || id == 0 {
		return nil, nil
	}
	p, err := h.pages.GetPage(r.Context(), id)
	if err != nil || p == nil || p.WebsiteID != websiteID {
		return nil, err
	}
	return p, nil
}

// newPageFormData assembles the shared parts of the create and edit form.
func (h *Handler) newPageFormData(r *http.Request, websiteID int64, title string, values pageValues) (pageFormData, error) {
	data := pageFormData{
		LayoutData:  web.NewLayoutData(r, h.sm, title),
		FormState:   web.NewFormState(),
		WebsiteID:   websiteID,
		Values:      values,
		PreviewHTML: h.renderPreview(r, websiteID, values.Markdown),
	}
	data.ActiveNav = "pages"
	if h.snippets != nil {
		if list, err := h.snippets.List(r.Context(), websiteID); err == nil {
			data.Snippets = list
		}
	}
	if h.valueStore != nil {
		if list, err := h.valueStore.List(r.Context(), websiteID); err == nil {
			data.SiteValues = list
		}
	}
	if h.mediaStore != nil {
		if all, _, err := h.mediaStore.List(r.Context(), websiteID, media.Filter{MimePrefix: "image/"}, 1, 200); err == nil {
			data.Media = all
		}
	}
	if h.mediaStore != nil {
		if films, _, err := h.mediaStore.List(r.Context(), websiteID, media.Filter{MimePrefix: "video/"}, 1, 100); err == nil {
			data.Videos = films
		}
	}
	data.RefPages = h.refPages(r.Context(), websiteID)
	data.RefTerms = h.siteTerms(r.Context(), websiteID)
	data.MayPublish = h.mayPublish(r)
	data.KindChoices = kindChoices(h.kindsOf(r, websiteID), values.KindValue())
	// The language dropdown belongs to every rendering of the form, including
	// the one after a rejected save — a form that comes back having silently
	// dropped the language field would file the page under the main language on
	// the second attempt.
	if ws, err := h.domains.GetWebsite(r.Context(), websiteID); err == nil && ws != nil {
		data.Languages = languageChoices(ws, values.Locale)
	}
	// A read failure here is reported and not swallowed: an editor shown "this
	// website has no albums" when the truth is "I could not find out" is being
	// told something false about their own site, and the block editor is where
	// that used to cost a gallery.
	albums, err := h.siteAlbums(r.Context(), websiteID)
	if err != nil {
		return data, err
	}
	data.Albums = albums
	data.BlockViews = blockViews(values.BlockSet, values.Blocks, data.Media, data.Videos, data.Albums, websiteID)
	data.BlockAction = fmt.Sprintf("/admin/websites/%d/pages/new", websiteID)
	defs := h.fieldDefs(r.Context(), websiteID)
	data.FieldViews = fieldViews(field.For(defs, values.KindValue()), values.Fields, data.pool(), nil)
	return data, nil
}

// renderPreview turns Markdown into the HTML shown in the preview pane, with
// the website's values in place of their markers, as the public page shows
// them — a pane that showed [[wert:key]] would show something no visitor
// ever reads.
//
// The cast is only safe because RenderMarkdown ends in bluemonday and
// value.Resolve escapes everything it puts in; a render failure yields no
// HTML at all rather than the unsanitised source. The texts are loaded only
// when the Markdown names a value, and a failed load resolves against none,
// so every marker shows as nothing, the way the public page answers it.
//
// The opt-out marker becomes a box saying what goes there
// (expandOptOutPreview); the website is read only when the Markdown has one.
// The request form's marker becomes a box too (expandDataRequestPreview).
func (h *Handler) renderPreview(r *http.Request, websiteID int64, markdown string) template.HTML {
	ctx := r.Context()
	if strings.TrimSpace(markdown) == "" {
		return ""
	}
	out, err := page.RenderMarkdown(markdown)
	if err != nil {
		return ""
	}
	// The saved snippets, before the values so that theirs are resolved too.
	if strings.Contains(out, "[[snippet:") {
		ws, err := h.domains.GetWebsite(ctx, websiteID)
		if err != nil {
			slog.Error("preview: reading the website failed", "website_id", websiteID, "err", err)
			ws = nil
		}
		out = snippet.Expand(out, h.previewSnippets(r, ws).HTML)
	}
	if value.Has(out) {
		var texts map[string]string
		if h.valueStore != nil {
			texts, _, err = h.valueStore.Texts(ctx, websiteID)
			if err != nil {
				slog.Error("preview: loading the values failed", "website_id", websiteID, "err", err)
				texts = nil
			}
		}
		out = value.Resolve(out, texts)
	}
	if strings.Contains(out, optoutPreviewMarker) {
		ws, err := h.domains.GetWebsite(ctx, websiteID)
		if err != nil {
			slog.Error("preview: reading the website failed", "website_id", websiteID, "err", err)
			ws = nil
		}
		out = expandOptOutPreview(r, ws, out)
	}
	// The request form's box is the same on every website, so it needs no
	// website (expandDataRequestPreview).
	out = expandDataRequestPreview(r, out)
	return template.HTML(out)
}

// HandlePagePreview renders Markdown for the live preview pane.
//
// It stores nothing: the pane is a rendering of what is currently in the
// textarea, which may never be saved.
func (h *Handler) HandlePagePreview(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	ws, err := h.domains.GetWebsite(r.Context(), websiteID)
	if err != nil {
		return err
	}
	if ws == nil {
		http.NotFound(w, r)
		return nil
	}
	if err := r.ParseForm(); err != nil {
		return err
	}
	return web.RenderPartial(w, h.templates, r, "preview_pane", h.renderPreview(r, websiteID, r.FormValue("content_markdown")))
}

func (h *Handler) handlePageCreatePost(w http.ResponseWriter, r *http.Request, websiteID int64, websiteName string) error {
	if err := r.ParseForm(); err != nil {
		return err
	}

	values := pageValuesFromRequest(r, h.blockSet(r.Context(), websiteID))
	values.setKind(h.kindsOf(r, websiteID))
	if !h.mayPublish(r) {
		// New and without the right to publish: a draft somebody is looking at.
		values.Status = "draft"
		// And without a schedule: when a page appears is a publishing decision,
		// and on a draft it would take effect unseen the moment a publisher
		// uses the list toggle.
		values.PublishAt, values.UnpublishAt = "", ""
	}
	// A structural change in the block editor is not a save: apply it and draw
	// the form again, with everything the editor has typed so far still in it.
	if blockAction(r, &values) {
		data, err := h.newPageFormData(r, websiteID, web.Titlef(r, "New page – %s", websiteName), values)
		if err != nil {
			return err
		}
		if ws, err := h.domains.GetWebsite(r.Context(), websiteID); err == nil {
			data.CurrentWebsite = ws
		}
		return h.renderBlockList(w, r, data)
	}
	// Adding or removing a row of a group is not a save either.
	if groupAction(r, &values.Fields) {
		data, err := h.newPageFormData(r, websiteID, web.Titlef(r, "New page – %s", websiteName), values)
		if err != nil {
			return err
		}
		if ws, err := h.domains.GetWebsite(r.Context(), websiteID); err == nil {
			data.CurrentWebsite = ws
		}
		return web.RenderAdmin(w, h.templates, r, "page_form", data)
	}

	data, err := h.newPageFormData(r, websiteID, web.Titlef(r, "New page – %s", websiteName), values)
	if err != nil {
		return err
	}
	ws, err := h.domains.GetWebsite(r.Context(), websiteID)
	if err != nil {
		return err
	}
	data.CurrentWebsite = ws

	slug := values.validateOn(r, data.Errors, ws.BlogBase, ws.Locales())
	schedule := values.schedule(data.Errors)
	values.checkAccess(r, data.Errors, false)
	defs := h.fieldDefs(r.Context(), websiteID)
	fieldErrs := reasonTexts(r.Context(), checkFields(defs, values.KindValue(), values.Fields))
	if len(fieldErrs) > 0 {
		data.FieldViews = fieldViews(field.For(defs, values.KindValue()), values.Fields, data.pool(), fieldErrs)
		for _, reason := range fieldErrs {
			data.Errors.Add("felder", reason)
		}
	}
	if data.Errors.Any() {
		return web.RenderFormError(w, h.templates, r, "page_form", data)
	}
	access, err := h.prepareAccess(values)
	if err != nil {
		return err
	}
	// The same selection as in checkFields one line above. If Clean ran over the
	// unfiltered definitions while CheckAll saw only those of this page kind, a
	// value nobody had checked was left lying unchecked — a form built by hand
	// could put it in there.
	storedFields, err := field.Encode(field.Clean(field.For(defs, values.KindValue()), values.Fields))
	if err != nil {
		return err
	}

	markdown, html, blocks, err := h.blockContent(r.Context(), websiteID, values)
	if err != nil {
		return err
	}

	created, err := h.pages.CreatePage(r.Context(), page.PageCreate{
		WebsiteID: websiteID,
		Title:     values.Title,
		Slug:      slug,
		Markdown:  markdown,
		HTML:      html,
		Blocks:    blocks,
		Fields:    storedFields,
		Status:    values.Status,
		Meta:      values.meta(),
		Schedule:  schedule,
		Kind:      values.Kind,
		TypeKey:   values.TypeKey,
		UserID:    h.currentUserID(r),
	})
	if err != nil {
		return err
	}
	h.emitPageSaved(r, websiteID, created, true)
	h.setLanguage(r, ws, created.ID, values)
	h.recordMediaUsage(r, websiteID, created.ID, html)
	h.recordTerms(r, websiteID, created.ID, values.Tags)
	if msg := h.recordAccess(r, created.ID, access); msg != "" {
		web.SetFlashError(h.sm, r.Context(), msg)
	}

	h.LogActivity(r, activity.Entry{
		Action:     activity.ActionPageCreate,
		EntityType: "page",
		EntityID:   created.ID,
		WebsiteID:  &websiteID,
		Metadata:   map[string]any{"slug": created.Slug, "titel": created.Title},
	})
	web.SetFlashSuccess(h.sm, r.Context(), "Page created")
	return h.redirect(w, r, fmt.Sprintf("/admin/websites/%d/pages", websiteID))
}

// HandlePageEdit handles GET (form) and POST (submit) for editing a page.
func (h *Handler) HandlePageEdit(w http.ResponseWriter, r *http.Request) error {
	websiteID, pageID, ok := pageIDs(r)
	if !ok {
		http.NotFound(w, r)
		return nil
	}

	ws, err := h.domains.GetWebsite(r.Context(), websiteID)
	if err != nil {
		return err
	}
	if ws == nil {
		http.NotFound(w, r)
		return nil
	}

	p, err := h.pages.GetPage(r.Context(), pageID)
	if err != nil {
		return err
	}
	if p == nil || p.WebsiteID != websiteID || p.InTrash() {
		http.NotFound(w, r)
		return nil
	}

	if r.Method == http.MethodPost {
		return h.handlePageEditPost(w, r, ws.Name, p)
	}

	values := pageValuesFromPage(p, h.blockSet(r.Context(), websiteID))
	values.Tags = h.tagsFor(r, p.ID)
	data, err := h.editFormData(r, ws.Name, p, values)
	if err != nil {
		return err
	}
	data.CurrentWebsite = ws
	data.Translations = h.translationViews(r, ws, p)
	return web.RenderAdmin(w, h.templates, r, "page_form", data)
}

// editFormData builds the edit form for a stored page with the given values.
func (h *Handler) editFormData(r *http.Request, websiteName string, p *page.Page, values pageValues) (pageFormData, error) {
	data, err := h.newPageFormData(r, p.WebsiteID, web.Titlef(r, "Edit page – %s", websiteName), values)
	if err != nil {
		return data, err
	}
	data.PageID = p.ID
	data.IsEdit = true
	data.BlockAction = fmt.Sprintf("/admin/websites/%d/pages/%d/edit", p.WebsiteID, p.ID)
	data.PublishedAt = p.PublishedAt
	data.ReviewPending = p.ReviewState == "pending"
	if h.liveLocked(r, p) {
		data.LockedNotice = web.T(r, liveLockedSentence())
	}

	revisions, err := h.pages.ListRevisions(r.Context(), p.ID)
	if err != nil {
		return data, err
	}
	data.RevisionCount = len(revisions)
	// The saved page, not the posted values: the tab says so, and a rejected
	// save must not make it describe text that was never stored.
	data.SEO = h.seoPanelFor(r, p)
	return data, nil
}

func (h *Handler) handlePageEditPost(w http.ResponseWriter, r *http.Request, websiteName string, existing *page.Page) error {
	if err := r.ParseForm(); err != nil {
		return err
	}

	values := pageValuesFromRequest(r, h.blockSet(r.Context(), existing.WebsiteID))
	values.setKind(h.kindsOf(r, existing.WebsiteID))
	// Whoever may not publish does not change the status — neither up nor down.
	// A silent demotion would be worse than a refused button: a live page would
	// vanish while somebody corrected a typo.
	//
	// The schedule is pinned to the stored one for the same reason, on every
	// page: when a page appears is a publishing decision. Shown as stored, so
	// the re-rendered form tells the truth and no posted date can raise a
	// validation error the person could not act on.
	mayPublish := h.mayPublish(r)
	if !mayPublish {
		values.Status = existing.Status
		values.PublishAt = formatLocalInput(existing.PublishAt)
		values.UnpublishAt = formatLocalInput(existing.UnpublishAt)
	}

	// Re-rendering the form needs the website for the sidebar, and the stored
	// page for the metadata that has no form field.
	ws, err := h.domains.GetWebsite(r.Context(), existing.WebsiteID)
	if err != nil {
		return err
	}

	rerender := func(data pageFormData) error {
		data.CurrentWebsite = ws
		return web.RenderFormError(w, h.templates, r, "page_form", data)
	}

	data, err := h.editFormData(r, websiteName, existing, values)
	if err != nil {
		return err
	}
	// A structural change in the block editor is not a save.
	if blockAction(r, &values) {
		data.Values = values
		data.BlockViews = blockViews(values.BlockSet, values.Blocks, data.Media, data.Videos, data.Albums, existing.WebsiteID)
		data.CurrentWebsite = ws
		return h.renderBlockList(w, r, data)
	}
	if groupAction(r, &values.Fields) {
		data.Values = values
		data.FieldViews = fieldViews(field.For(h.fieldDefs(r.Context(), existing.WebsiteID), values.KindValue()),
			values.Fields, data.pool(), nil)
		data.CurrentWebsite = ws
		return web.RenderAdmin(w, h.templates, r, "page_form", data)
	}
	// A live page is not this person's to change (rights.go, liveLocked). The
	// two branches above only redraw the form and write nothing; from here on
	// everything writes — the page, then its labels, protection and language —
	// so the refusal stands before all of it, with the typed text handed back
	// and the notice editFormData already put at the top of the form.
	if h.liveLocked(r, existing) {
		return rerender(data)
	}

	slug := values.validateOn(r, data.Errors, ws.BlogBase, ws.Locales())
	schedule := values.schedule(data.Errors)
	if !mayPublish {
		// The stored pointers and not a parse of the formatted text above,
		// which has no seconds.
		schedule = page.PageSchedule{PublishAt: existing.PublishAt, UnpublishAt: existing.UnpublishAt}
	}
	values.checkAccess(r, data.Errors, existing.AccessPassword != "")
	defs := h.fieldDefs(r.Context(), existing.WebsiteID)
	fieldErrs := reasonTexts(r.Context(), checkFields(defs, values.KindValue(), values.Fields))
	if len(fieldErrs) > 0 {
		data.FieldViews = fieldViews(field.For(defs, values.KindValue()), values.Fields, data.pool(), fieldErrs)
		for _, reason := range fieldErrs {
			data.Errors.Add("felder", reason)
		}
	}
	if data.Errors.Any() {
		return rerender(data)
	}
	access, err := h.prepareAccess(values)
	if err != nil {
		return err
	}
	// The same selection as in checkFields one line above. If Clean ran over the
	// unfiltered definitions while CheckAll saw only those of this page kind, a
	// value nobody had checked was left lying unchecked — a form built by hand
	// could put it in there.
	storedFields, err := field.Encode(field.Clean(field.For(defs, values.KindValue()), values.Fields))
	if err != nil {
		return err
	}

	markdown, html, blocks, err := h.blockContent(r.Context(), existing.WebsiteID, values)
	if err != nil {
		return err
	}

	err = h.pages.UpdatePage(r.Context(), existing.ID, page.PageUpdate{
		Title:           values.Title,
		Slug:            slug,
		Markdown:        markdown,
		HTML:            html,
		Blocks:          blocks,
		Fields:          storedFields,
		Status:          values.Status,
		Meta:            values.meta(),
		Schedule:        schedule,
		Kind:            values.Kind,
		TypeKey:         values.TypeKey,
		ExpectedVersion: values.Version,
		UserID:          h.currentUserID(r),
	})
	switch {
	case errors.Is(err, page.ErrConflict):
		// The typed Markdown is handed straight back — it is the only copy that
		// exists. The stored version is one click away rather than in its place.
		data.Conflict = web.T(r, "Somebody else has saved this page in the meantime. Your text stands unchanged below – compare it with the current version before you save again.")
		return rerender(data)
	case errors.Is(err, page.ErrSlugTaken):
		data.Errors.Add("slug", "That address is already used by another page.")
		return rerender(data)
	case errors.Is(err, page.ErrNotFound):
		http.NotFound(w, r)
		return nil
	case err != nil:
		return err
	}

	h.setLanguage(r, ws, existing.ID, values)
	h.recordMediaUsage(r, existing.WebsiteID, existing.ID, html)
	h.recordTerms(r, existing.WebsiteID, existing.ID, values.Tags)
	if msg := h.recordAccess(r, existing.ID, access); msg != "" {
		web.SetFlashError(h.sm, r.Context(), msg)
	}

	// Built from the values that were just written and not from `existing`,
	// which is the page as it stood BEFORE the save: an editor who changed the
	// address would otherwise have the old one announced.
	h.emitPageSaved(r, existing.WebsiteID, &page.Page{
		ID: existing.ID, Slug: slug, Status: values.Status,
	}, false)

	h.LogActivity(r, activity.Entry{
		Action:     activity.ActionPageUpdate,
		EntityType: "page",
		EntityID:   existing.ID,
		WebsiteID:  &existing.WebsiteID,
		Metadata:   map[string]any{"slug": existing.Slug, "titel": values.Title},
	})
	web.SetFlashSuccess(h.sm, r.Context(), "Page saved")
	return h.redirect(w, r, fmt.Sprintf("/admin/websites/%d/pages/%d/edit", existing.WebsiteID, existing.ID))
}

// HandlePageDelete moves a page to the trash.
func (h *Handler) HandlePageDelete(w http.ResponseWriter, r *http.Request) error {
	websiteID, pageID, ok := pageIDs(r)
	if !ok {
		http.NotFound(w, r)
		return nil
	}

	// Verify page belongs to website
	existing, err := h.pages.GetPage(r.Context(), pageID)
	if err != nil {
		return err
	}
	if existing == nil || existing.WebsiteID != websiteID {
		http.NotFound(w, r)
		return nil
	}
	if h.liveLocked(r, existing) {
		web.SetFlashError(h.sm, r.Context(), liveLockedSentence())
		return h.redirect(w, r, fmt.Sprintf("/admin/websites/%d/pages", websiteID))
	}

	if err := h.trashPage(r.Context(), websiteID, existing); err != nil {
		return err
	}

	h.LogActivity(r, activity.Entry{
		Action:     activity.ActionPageDelete,
		EntityType: "page",
		EntityID:   pageID,
		WebsiteID:  &websiteID,
		Metadata:   map[string]any{"slug": existing.Slug, "titel": existing.Title},
	})
	web.SetFlashSuccess(h.sm, r.Context(), "Page moved to the wastebasket")
	return h.redirect(w, r, fmt.Sprintf("/admin/websites/%d/pages", websiteID))
}

// HandlePageStatusToggle toggles a page between draft and published.
func (h *Handler) HandlePageStatusToggle(w http.ResponseWriter, r *http.Request) error {
	websiteID, pageID, ok := pageIDs(r)
	if !ok {
		http.NotFound(w, r)
		return nil
	}

	p, err := h.pages.GetPage(r.Context(), pageID)
	if err != nil {
		return err
	}
	if p == nil || p.WebsiteID != websiteID || p.InTrash() {
		http.NotFound(w, r)
		return nil
	}

	if !h.mayPublish(r) {
		web.SetFlashError(h.sm, r.Context(),
			"Publishing is not part of your account. Submit the page for review.")
		return h.redirect(w, r, fmt.Sprintf("/admin/websites/%d/pages", websiteID))
	}

	newStatus := "published"
	if p.Status == "published" {
		newStatus = "draft"
	}

	if err := h.pages.SetPageStatus(r.Context(), pageID, newStatus, h.currentUserID(r)); err != nil {
		if errors.Is(err, page.ErrNotFound) {
			http.NotFound(w, r)
			return nil
		}
		return err
	}

	// Re-read rather than patching the struct: published_at and version are set
	// by the statement, so a locally edited copy would render stale metadata.
	updated, err := h.pages.GetPage(r.Context(), pageID)
	if err != nil {
		return err
	}
	if updated == nil {
		http.NotFound(w, r)
		return nil
	}

	action := activity.ActionPageUnpublish
	if newStatus == "published" {
		action = activity.ActionPagePublish
	}
	h.LogActivity(r, activity.Entry{
		Action:     action,
		EntityType: "page",
		EntityID:   pageID,
		WebsiteID:  &websiteID,
		Metadata:   map[string]any{"slug": updated.Slug, "titel": updated.Title},
	})
	web.SetFlashSuccess(h.sm, r.Context(), "Status changed")

	// htmx: return updated row for in-place swap
	if r.Header.Get("HX-Request") == "true" {
		return h.renderPageRow(w, r, websiteID, *updated)
	}

	// Non-htmx: redirect back to page list
	http.Redirect(w, r, fmt.Sprintf("/admin/websites/%d/pages", websiteID), http.StatusSeeOther)
	return nil
}

// HandlePageInlineEditTitle returns the inline edit form for a page title.
func (h *Handler) HandlePageInlineEditTitle(w http.ResponseWriter, r *http.Request) error {
	websiteID, pageID, ok := pageIDs(r)
	if !ok {
		http.NotFound(w, r)
		return nil
	}

	p, err := h.pages.GetPage(r.Context(), pageID)
	if err != nil {
		return err
	}
	if p == nil || p.WebsiteID != websiteID || p.InTrash() {
		http.NotFound(w, r)
		return nil
	}

	// A live page is not this person's to rename. 204 is the answer htmx does
	// not swap, so a click on the title of such a row changes nothing.
	if h.liveLocked(r, p) {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}

	data := pageRowData{
		MayPublish: h.mayPublish(r),
		WebsiteID:  websiteID,
		Page:       *p,
		CSRFToken:  web.CSRFTokenFromRequest(r),
	}

	return web.RenderPartial(w, h.templates, r, "page_inline_edit", data)
}

// HandlePageInlineEditSave saves the inline edit for a page title.
func (h *Handler) HandlePageInlineEditSave(w http.ResponseWriter, r *http.Request) error {
	websiteID, pageID, ok := pageIDs(r)
	if !ok {
		http.NotFound(w, r)
		return nil
	}

	// Verify page belongs to website
	p, err := h.pages.GetPage(r.Context(), pageID)
	if err != nil {
		return err
	}
	if p == nil || p.WebsiteID != websiteID || p.InTrash() {
		http.NotFound(w, r)
		return nil
	}

	// Refused with the unchanged row, so the open input closes, and with the
	// reason in a flash.
	if h.liveLocked(r, p) {
		web.SetFlashError(h.sm, r.Context(), liveLockedSentence())
		return h.renderPageRow(w, r, websiteID, *p)
	}

	if err := r.ParseForm(); err != nil {
		return err
	}

	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		title = p.Title
	}

	slug := strings.TrimSpace(r.FormValue("slug"))
	if slug == "" {
		slug = page.Slugify(title)
	} else {
		slug = page.Slugify(slug)
	}
	if err := page.ValidateSlug(slug); err != nil {
		// Inline edit has nowhere to show a flash; keep the previous address.
		slug = p.Slug
	}

	switch err := h.pages.UpdatePageTitle(r.Context(), pageID, title, slug, h.currentUserID(r)); {
	case errors.Is(err, page.ErrSlugTaken):
		// Same reasoning as an invalid slug: the row has no place for a message,
		// so the rename is dropped rather than the edit being lost.
		title, slug = p.Title, p.Slug
	case errors.Is(err, page.ErrNotFound):
		http.NotFound(w, r)
		return nil
	case err != nil:
		return err
	}

	updated, err := h.pages.GetPage(r.Context(), pageID)
	if err != nil {
		return err
	}
	if updated == nil {
		http.NotFound(w, r)
		return nil
	}

	return h.renderPageRow(w, r, websiteID, *updated)
}

// tagsFor renders a page's stored labels back into the editor's field.
func (h *Handler) tagsFor(r *http.Request, pageID int64) string {
	if h.terms == nil {
		return ""
	}
	terms, err := h.terms.ForPage(r.Context(), pageID)
	if err != nil {
		slog.Error("load page terms", "err", err, "page", pageID)
		return ""
	}
	return term.Format(terms)
}

// recordTerms stores the labels typed into the form.
//
// A failure is logged rather than returned: the text is already saved, and
// refusing the whole save over a label would cost the editor their work.
func (h *Handler) recordTerms(r *http.Request, websiteID, pageID int64, raw string) {
	if h.terms == nil {
		return
	}
	if err := h.terms.SetForPage(r.Context(), websiteID, pageID, term.Parse(raw)); err != nil {
		slog.Error("store page terms", "err", err, "page", pageID)
	}
}

// prepareAccess hashes a new page password before the page is stored.
//
// Hashing is the one step of saving the protection that the server can refuse:
// every slot of the Argon2 gate may be taken (auth.ErrBusy). It used to run
// after the page was stored, so a busy gate left a page meant to be protected
// stored, and published if that was asked for, without its password, with a
// flash beside it. Now the error is returned before
// anything is written, ErrHandler answers it with 503 and Retry-After, and the
// editor saves again a moment later. checkAccess has already refused a missing
// or too short password, so a busy gate is what is left.
func (h *Handler) prepareAccess(values pageValues) (page.PreparedAccess, error) {
	return page.PrepareAccess(values.access(), h.argon2Params)
}

// recordAccess stores the page's protection, already prepared, and reports a
// problem in words the editor can act on.
//
// The form refuses a missing password before saving (checkAccess), so what
// remains here is the net for a refusal the store itself still raises. That
// one is a flash rather than a rejected save, because the text is already
// stored by then.
func (h *Handler) recordAccess(r *http.Request, pageID int64, access page.PreparedAccess) string {
	err := h.pages.ApplyAccess(r.Context(), pageID, access)
	switch {
	case errors.Is(err, page.ErrNoPagePassword):
		return web.T(r, "The page was saved but not protected: please set a password as well.")
	case err != nil:
		slog.Error("set page access", "err", err, "page", pageID)
		return web.T(r, "The access protection could not be saved.")
	}
	return ""
}

// recordMediaUsage notes which files this page shows, so deleting one can warn
// instead of silently breaking the page.
//
// A failure here is logged rather than returned: the page is already saved, and
// refusing the request would tell the editor their work was lost when it was
// not. The bookkeeping is rebuilt on the next save.
func (h *Handler) recordMediaUsage(r *http.Request, websiteID, pageID int64, html string) {
	h.recordMediaUsageCtx(r.Context(), websiteID, pageID, html)
}

// recordMediaUsageCtx is recordMediaUsage for a caller without a request — the
// MCP tools, which save pages through the same bookkeeping.
func (h *Handler) recordMediaUsageCtx(ctx context.Context, websiteID, pageID int64, html string) {
	if h.mediaStore == nil {
		return
	}
	ids, err := media.ExtractRefs(ctx, h.mediaStore, websiteID, html)
	if err != nil {
		slog.Error("extract media references", "err", err, "page", pageID)
		return
	}
	if err := h.mediaStore.ReplaceUsage(ctx, pageID, ids); err != nil {
		slog.Error("record media usage", "err", err, "page", pageID)
	}
}

// renderPageRow writes a single page table row as HTML.
//
// It looks the website up for the language marker: a row swapped in by htmx has
// to come back looking exactly like the one it replaced, and a badge that
// disappears the moment somebody toggles the status is worse than no badge.
func (h *Handler) renderPageRow(w http.ResponseWriter, r *http.Request, websiteID int64, p page.Page) error {
	row := pageRowData{
		MayPublish: h.mayPublish(r),
		WebsiteID:  websiteID,
		Page:       p,
		CSRFToken:  web.CSRFTokenFromRequest(r),
	}
	// The same columns as in the list the row comes from: a row that htmx
	// reloads has to look like the one it replaces — or the table has one cell
	// more than its head after a click.
	mehrsprachig := false
	if ws, err := h.domains.GetWebsite(r.Context(), websiteID); err == nil {
		row.Language = rowLanguage(ws, p.Locale)
		mehrsprachig = len(ws.Locales()) > 0
	}
	row.Columns = h.pageColumns(r, mehrsprachig)
	row.KindName = ownKindName(h.kindsOf(r, websiteID), p)
	return web.RenderPartial(w, h.templates, r, "page_row", row)
}

// pageIDs parses the website and page identifiers out of the route.
func pageIDs(r *http.Request) (websiteID, pageID int64, ok bool) {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, 0, false
	}
	pageID, err = strconv.ParseInt(r.PathValue("pageID"), 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return websiteID, pageID, true
}

// hxRequestHeader is named rather than written out where redirect adds it to
// Vary. tools/i18n collects the second argument of every method called Add as
// a sentence an operator reads — it matches by name, deliberately, and errs
// towards collecting too much — so a literal there became the catalogue key
// "HX-Request" and turned the gate to one open string on every catalogue.
const hxRequestHeader = "HX-Request"

// redirect navigates after a successful mutation, using HX-Redirect for htmx
// requests because a 303 would be swapped into the page instead of followed.
func (h *Handler) redirect(w http.ResponseWriter, r *http.Request, to string) error {
	// Both answers depend on HX-Request, so a cache must never hand one to the
	// other — the htmx rule asks for this on every handler that
	// branches on the header, and this helper is where every redirect in the
	// package branches.
	w.Header().Add("Vary", hxRequestHeader)
	if r.Header.Get(hxRequestHeader) == "true" {
		w.Header().Set("HX-Redirect", to)
		return nil
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
	return nil
}
