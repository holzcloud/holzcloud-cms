// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// redirectListData is the redirect overview.
type redirectListData struct {
	web.LayoutData
	web.FormState
	WebsiteID int64
	Redirects []page.Redirect
	// Broken are the internal links that point nowhere. They sit on this screen
	// because a redirect is one of the two ways to fix one, and the other —
	// editing the page — is one click from here either way.
	Broken []brokenLink
	From   string
	To     string
	// ReadOnly is true for somebody without the publishing right: the list
	// opens but offers no change. Set where the data is built, so the
	// list and the re-render of a refused add agree.
	ReadOnly bool
	// Offsite marks the stored rows whose target leaves the site; the public
	// side does not follow them. OffsiteAny is true when there is one.
	Offsite    map[int64]bool
	OffsiteAny bool
}

// HandleRedirectList shows the redirects of a website and the form to add one.
//
// The hit counts are the useful part: they show which old address still brings
// traffic, which is exactly what someone migrating an existing site needs.
func (h *Handler) HandleRedirectList(w http.ResponseWriter, r *http.Request) error {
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
		// Asked before handleRedirectAdd, which builds the list data before it
		// writes: the refusal stands in front of all of it.
		if h.refuseReadOnly(w, r, fmt.Sprintf("/admin/websites/%d/redirects", websiteID)) {
			return nil
		}
		return h.handleRedirectAdd(w, r, websiteID, ws.Name)
	}

	data, err := h.redirectListData(r, websiteID, ws.Name)
	if err != nil {
		return err
	}
	// A broken link fills the form rather than submitting anything: the target
	// is a judgement call, so the operator sees the address filled in and
	// chooses where it should go.
	data.From = normalizeRedirectPath(r.URL.Query().Get("from"))
	data.CurrentWebsite = ws
	return web.RenderAdmin(w, h.templates, r, "redirect_list", data)
}

func (h *Handler) redirectListData(r *http.Request, websiteID int64, websiteName string) (redirectListData, error) {
	data := redirectListData{
		LayoutData: web.NewLayoutData(r, h.sm, web.Titlef(r, "Redirects – %s", websiteName)),
		FormState:  web.NewFormState(),
		WebsiteID:  websiteID,
		ReadOnly:   h.readOnly(r),
	}
	data.ActiveNav = "redirects"

	list, err := h.pages.ListRedirects(r.Context(), websiteID)
	if err != nil {
		return data, err
	}
	data.Redirects = list
	data.Offsite = map[int64]bool{}
	for _, rd := range list {
		if _, ok := web.RedirectTarget(rd.ToPath); !ok {
			data.Offsite[rd.ID] = true
			data.OffsiteAny = true
		}
	}

	broken, err := h.checkInternalLinks(r.Context(), websiteID)
	if err != nil {
		return data, err
	}
	data.Broken = broken
	return data, nil
}

// normalizeRedirectPath makes a hand-typed address comparable with r.URL.Path.
//
// Someone migrating a site will paste "https://alt.de/kontakt.html" or
// "kontakt.html"; both have to end up as "/kontakt.html", or the lookup on the
// 404 path silently never matches.
func normalizeRedirectPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			raw = rest[j:]
		} else {
			raw = "/"
		}
	}
	if !strings.HasPrefix(raw, "/") {
		raw = "/" + raw
	}
	// Query and fragment are not part of what the router matches on.
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	if len(raw) > 1 {
		raw = strings.TrimSuffix(raw, "/")
	}
	return raw
}

func (h *Handler) handleRedirectAdd(w http.ResponseWriter, r *http.Request, websiteID int64, websiteName string) error {
	if err := r.ParseForm(); err != nil {
		return err
	}

	from := normalizeRedirectPath(r.FormValue("from_path"))
	to := normalizeRedirectPath(r.FormValue("to_path"))

	data, err := h.redirectListData(r, websiteID, websiteName)
	if err != nil {
		return err
	}
	data.From, data.To = from, to
	ws, err := h.domains.GetWebsite(r.Context(), websiteID)
	if err != nil {
		return err
	}
	data.CurrentWebsite = ws

	for _, p := range redirectProblems(from, to) {
		data.Errors.Add(p.field, p.message)
	}
	if data.Errors.Any() {
		return web.RenderFormError(w, h.templates, r, "redirect_list", data)
	}

	code := 301
	if r.FormValue("code") == "302" {
		code = 302
	}
	if err := h.pages.AddRedirect(r.Context(), websiteID, from, to, code); err != nil {
		return err
	}

	web.SetFlashSuccess(h.sm, r.Context(), "Redirect saved")
	return h.redirect(w, r, fmt.Sprintf("/admin/websites/%d/redirects", websiteID))
}

// redirectProblem is one reason a redirect is refused, with the form field it
// belongs to.
type redirectProblem struct{ field, message string }

// redirectProblems checks two normalised addresses. The screen and the
// assistant connection both ask it, so the two refuse the same things.
func redirectProblems(from, to string) []redirectProblem {
	var out []redirectProblem
	if from == "" || from == "/" {
		out = append(out, redirectProblem{"from_path", i18n.N("Please give the old address.")})
	}
	if to == "" {
		out = append(out, redirectProblem{"to_path", i18n.N("Please give the target.")})
	}
	if from != "" && from == to {
		// Otherwise the browser follows the redirect back to itself forever.
		out = append(out, redirectProblem{"to_path", i18n.N("Target and source must not be the same.")})
	}
	if to != "" {
		// "//host" and "/\host" read as a path and are another server: the
		// same rule as the price switch and the plugin redirects.
		if _, ok := web.LocalPath(to); !ok {
			out = append(out, redirectProblem{"to_path", i18n.N("This target leads to another server. Give an address on this website that starts with a single slash.")})
		}
	}
	return out
}

// HandleRedirectDelete removes one redirect.
func (h *Handler) HandleRedirectDelete(w http.ResponseWriter, r *http.Request) error {
	websiteID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	id, err := strconv.ParseInt(r.PathValue("redirectID"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}
	// The scope check before the read-only guard: another website's redirect,
	// or one that does not exist, answers 404 for everybody.
	found, err := h.pages.RedirectExists(r.Context(), websiteID, id)
	if err != nil {
		return err
	}
	if !found {
		http.NotFound(w, r)
		return nil
	}
	if h.refuseReadOnly(w, r, fmt.Sprintf("/admin/websites/%d/redirects", websiteID)) {
		return nil
	}

	if err := h.pages.DeleteRedirect(r.Context(), websiteID, id); err != nil {
		return err
	}
	web.SetFlashSuccess(h.sm, r.Context(), "Redirect deleted")
	return h.redirect(w, r, fmt.Sprintf("/admin/websites/%d/redirects", websiteID))
}
