// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/plugin"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// pluginListData is the plugin screen.
type pluginListData struct {
	web.LayoutData
	Plugins  []pluginRow
	Websites []domain.Website
	// Counts for the line above the list: how many are installed, how many
	// actually run, and how many the operator switched on that did not come up.
	Installed, Running, NeedAttention int
}

// pluginRow is one plugin with the websites it acts on resolved.
type pluginRow struct {
	plugin.Status
	OnWebsite map[int64]bool
	// Hooks and Permissions are shown as plain words: an operator installing
	// something that runs on their server should be able to see what it asked
	// for without opening the archive.
	Hooks       []string
	Permissions []string
	// DisplayName, DisplayDescription and DisplayLabel are the three strings
	// the plugin declared, in the operator's language.
	//
	// Resolved here rather than in the template, so that the template asks for
	// a word and never for a language: the one place that knows which language
	// an admin request is in is the request, and a {{...}} that reached for it
	// would be the beginning of locale logic in markup.
	DisplayName        string
	DisplayDescription string
	DisplayLabel       string
	// Initial is the first letter of the name, for the tile beside it.
	Initial string
}

// pluginScreenData wraps a plugin's own admin screen.
type pluginScreenData struct {
	web.LayoutData
	PluginID   string
	PluginName string
	Screen     web.SafeHTML
	Action     string
	// Locked is a screen of a plugin that has not declared respects_read_only,
	// shown to somebody without the publishing right: the read-only notice
	// above it, and every control of the plugin disabled. The host refuses
	// that person's POSTs to it; a disabled control says so before the click.
	Locked bool
}

// HandlePluginList renders the plugin screen.
func (h *Handler) HandlePluginList(w http.ResponseWriter, r *http.Request) error {
	if h.plugins == nil {
		return h.notFound(w, r)
	}
	list, err := h.plugins.List(r.Context())
	if err != nil {
		return err
	}
	websites, err := h.domains.ListWebsites(r.Context())
	if err != nil {
		return err
	}

	rows := make([]pluginRow, 0, len(list))
	for _, p := range list {
		row := pluginRow{Status: p, OnWebsite: map[int64]bool{}}
		for _, id := range p.Websites {
			row.OnWebsite[id] = true
		}
		row.DisplayName = p.Name
		if p.Manifest != nil {
			row.Hooks = p.Manifest.Hooks
			row.Permissions = p.Manifest.Permissions
			lang := i18n.Lang(r.Context())
			row.DisplayName = p.Manifest.NameIn(lang)
			row.DisplayDescription = p.Manifest.DescriptionIn(lang)
			row.DisplayLabel = p.Manifest.AdminLabelIn(lang)
		}
		row.Initial = "?"
		for _, c := range row.DisplayName {
			row.Initial = string(c)
			break
		}
		rows = append(rows, row)
	}

	var running, attention int
	for _, row := range rows {
		switch {
		case row.Enabled && row.Running:
			running++
		case row.Enabled:
			attention++
		}
	}

	data := pluginListData{
		Installed:     len(rows),
		Running:       running,
		NeedAttention: attention,
		LayoutData:    web.NewLayoutData(r, h.sm, "Plugins"),
		Plugins:       rows,
		Websites:      websites,
	}
	data.ActiveNav = "plugins"
	return web.RenderAdmin(w, h.templates, r, "plugin_list", data)
}

// HandlePluginUpload takes an archive and installs it.
func (h *Handler) HandlePluginUpload(w http.ResponseWriter, r *http.Request) error {
	if h.plugins == nil {
		return h.notFound(w, r)
	}
	// A plugin package is a module plus assets; the template limit is the
	// closest existing bound and generous enough for a Go guest.
	r.Body = http.MaxBytesReader(w, r.Body, plugin.MaxTotalBytes)

	file, _, err := r.FormFile("plugin")
	if err != nil {
		web.SetFlashError(h.sm, r.Context(), "File too large or not selected")
		return h.redirect(w, r, "/admin/plugins")
	}
	defer file.Close()

	// zip needs to seek, so the archive is read into memory. Bounded by the
	// reader above, which is what keeps the server out of swap.
	data, err := io.ReadAll(file)
	if err != nil {
		web.SetFlashError(h.sm, r.Context(), "The file could not be read")
		return h.redirect(w, r, "/admin/plugins")
	}

	m, err := h.plugins.Install(r.Context(), bytes.NewReader(data), int64(len(data)))
	if err != nil {
		web.SetFlashError(h.sm, r.Context(), web.Titlef(r, "Installing failed: %s", err))
		return h.redirect(w, r, "/admin/plugins")
	}
	web.SetFlashSuccess(h.sm, r.Context(), web.Titlef(r, "%s %s installed. It is still switched off — switch it on and choose the websites.", m.NameIn(i18n.Lang(r.Context())), m.Version))
	return h.redirect(w, r, "/admin/plugins")
}

// HandlePluginEnable switches a plugin on or off.
func (h *Handler) HandlePluginEnable(w http.ResponseWriter, r *http.Request) error {
	if h.plugins == nil {
		return h.notFound(w, r)
	}
	id := r.PathValue("id")
	on := r.FormValue("an") == "1"

	var err error
	if on {
		err = h.plugins.Enable(r.Context(), id)
	} else {
		err = h.plugins.Disable(r.Context(), id)
	}
	switch {
	case errors.Is(err, plugin.ErrNotFound):
		return h.notFound(w, r)
	case err != nil && on:
		// Enable reports the reason the module did not come up. Showing a
		// green tick for something that is not running would be the one
		// outcome worse than the failure.
		web.SetFlashError(h.sm, r.Context(), web.Titlef(r, "Switching on failed: %s", err))
	case err != nil:
		return err
	case on:
		web.SetFlashSuccess(h.sm, r.Context(), "Switched on.")
	default:
		web.SetFlashSuccess(h.sm, r.Context(), "Switched off.")
	}
	return h.redirect(w, r, "/admin/plugins")
}

// HandlePluginWebsites changes which sites a plugin acts on.
func (h *Handler) HandlePluginWebsites(w http.ResponseWriter, r *http.Request) error {
	if h.plugins == nil {
		return h.notFound(w, r)
	}
	if err := r.ParseForm(); err != nil {
		return err
	}
	var sites []int64
	for _, v := range r.Form["website"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			sites = append(sites, id)
		}
	}
	if err := h.plugins.SetWebsites(r.Context(), r.PathValue("id"), sites); err != nil {
		if errors.Is(err, plugin.ErrNotFound) {
			return h.notFound(w, r)
		}
		return err
	}
	web.SetFlashSuccess(h.sm, r.Context(), "Assignment saved.")
	return h.redirect(w, r, "/admin/plugins")
}

// HandlePluginRemove deletes a plugin and everything belonging to it.
func (h *Handler) HandlePluginRemove(w http.ResponseWriter, r *http.Request) error {
	if h.plugins == nil {
		return h.notFound(w, r)
	}
	id := r.PathValue("id")
	// Typing the name is the confirmation. A plugin takes its stored data with
	// it, and that is not something to undo with the back button.
	if r.FormValue("bestaetigung") != id {
		web.SetFlashError(h.sm, r.Context(),
			"Type the plugin's key to remove it.")
		return h.redirect(w, r, "/admin/plugins")
	}
	if err := h.plugins.Remove(r.Context(), id); err != nil {
		if errors.Is(err, plugin.ErrNotFound) {
			return h.notFound(w, r)
		}
		return err
	}
	web.SetFlashSuccess(h.sm, r.Context(), "Removed, together with its data.")
	return h.redirect(w, r, "/admin/plugins")
}

// HandlePluginScreen renders a plugin's own admin screen.
//
// The plugin gets the form and the method and returns HTML. It never sees the
// session, the CSRF token or the operator's address — the host has already
// checked all three, and handing them over would make every plugin a place
// where they could leak.
func (h *Handler) HandlePluginScreen(w http.ResponseWriter, r *http.Request) error {
	if h.plugins == nil {
		return h.notFound(w, r)
	}
	id := r.PathValue("id")
	st, err := h.plugins.Get(r.Context(), id)
	if err != nil || st.Manifest == nil || st.Manifest.Admin == nil {
		return h.notFound(w, r)
	}
	if !st.Running {
		web.SetFlashError(h.sm, r.Context(), web.Titlef(r, "The plugin is not running: %s", firstLine(st.LastError)))
		return h.redirect(w, r, "/admin/plugins")
	}
	if st.Manifest.Admin.AdminOnly && h.sm.GetString(r.Context(), "user_role") != "admin" {
		return h.notFound(w, r)
	}

	var websiteID int64
	if raw := r.PathValue("websiteID"); raw != "" {
		websiteID, _ = strconv.ParseInt(raw, 10, 64)
	}
	action := web.PluginScreenURL(id, websiteID)

	// Without the publishing right, nothing that is online at once may change
	// — and a plugin screen is where the host cannot see what a POST
	// does: the same address takes a setting that shapes the public form and a
	// tick beside a private order. Only the plugin knows, so the plugin
	// decides, but only one that declared it will.
	readOnly := h.readOnly(r)
	locked := readOnly && !st.Manifest.Admin.RespectsReadOnly
	if locked && r.Method == http.MethodPost {
		// Undeclared: fail closed. Refused before the form is read and before
		// the plugin is called, so a plugin that never heard of the rule
		// cannot be the way around it.
		if h.refuseReadOnly(w, r, action) {
			return nil
		}
	}

	in := plugin.AdminIn{
		WebsiteID: websiteID, Method: r.Method,
		Path: r.URL.Path, Query: r.URL.RawQuery,
		// Declared: the plugin is told on every call, GET and POST, and
		// refuses its public writes itself. Undeclared: it is told nothing and
		// gets the payload it always got — the host has already refused its
		// POSTs and draws its screen inside the disabled fieldset, and a
		// plugin that also drew its own notice would say the sentence twice.
		ReadOnly: readOnly && st.Manifest.Admin.RespectsReadOnly,
	}
	if r.Method == http.MethodPost {
		if err := r.ParseForm(); err != nil {
			return err
		}
		in.Form = map[string][]string{}
		for k, v := range r.Form {
			// The CSRF token is the host's business and no plugin needs it.
			if strings.HasPrefix(k, "gorilla.") {
				continue
			}
			in.Form[k] = v
		}
	}

	// Undeclared, and a GET: the call reaches the plugin, because reading
	// stays open, but against a host that refuses its writes — a
	// simple screen's "delete" link is a GET, and the refused POST alone would
	// leave it working. An action refused that way answers with the
	// read-only sentence and goes back to the plain screen. The plain screen
	// itself is shown even if it tried to write: nothing was written, its
	// notice already says why, and sending it to itself would never end.
	callCtx := r.Context()
	var triedToWrite func() bool
	if locked {
		callCtx, triedToWrite = plugin.ReadOnly(callCtx)
	}
	out, err := h.plugins.Admin(callCtx, id, in)
	if triedToWrite != nil && triedToWrite() && (r.URL.RawQuery != "" || err != nil) {
		back := action
		if r.URL.RawQuery == "" {
			back = "/admin/plugins"
		}
		web.SetFlashError(h.sm, r.Context(), readOnlySentence())
		return h.redirect(w, r, back)
	}
	if err != nil {
		web.SetFlashError(h.sm, r.Context(), web.Titlef(r, "The plugin reported an error: %s", err))
		return h.redirect(w, r, "/admin/plugins")
	}
	if out.Flash != "" {
		if out.FlashError {
			web.SetFlashError(h.sm, r.Context(), out.Flash)
		} else {
			web.SetFlashSuccess(h.sm, r.Context(), out.Flash)
		}
	}
	if out.Redirect != "" {
		// Only within this plugin's own screen: a plugin that could send the
		// operator anywhere could send them to a form on another site that
		// looks like this one. A query is allowed through, because that is how
		// a screen with more than one view says which one to show — and a query
		// cannot change which page is reached.
		target := action
		if strings.HasPrefix(out.Redirect, "?") && len(out.Redirect) < 300 {
			target += out.Redirect
		}
		return h.redirect(w, r, target)
	}

	if d := out.Download; d != nil && d.Body != "" {
		return writePluginDownload(w, *d)
	}

	// The plugin's own name, in the operator's language, for the two places the
	// screen says it. out.Title is the plugin's own sentence for this view and
	// it already came back through sdk.T, so it is left alone.
	name := st.Name
	if st.Manifest != nil {
		name = st.Manifest.NameIn(i18n.Lang(r.Context()))
	}
	title := out.Title
	if title == "" {
		title = name
	}
	base := ""
	if websiteID > 0 {
		base = h.siteBase(r, websiteID)
	}
	data := pluginScreenData{
		LayoutData: web.NewLayoutData(r, h.sm, title),
		PluginID:   id,
		PluginName: name,
		// Sanitised, not trusted: the same policy as page content, so a plugin
		// cannot put a script into the admin of the person who installed it.
		// The session token goes in afterwards, so a plugin's form posts back
		// without the plugin ever seeing it. A root-relative link on a
		// per-website screen is pointed at the website's own address first:
		// the order plugin writes its product link that way, and with an
		// admin host of its own that path would lead nowhere. Doing it here
		// means no plugin is rebuilt for it.
		Screen: web.WithCSRFToken(web.WithSiteBase(web.SanitizeAdminHTML(out.HTML), base), web.CSRFTokenFromRequest(r)),
		Action: action,
		Locked: locked,
	}
	// The rail marks the plugin's own entry, not the settings list: "plugin:"
	// plus the address of the rail link, which is exactly `action`. With
	// "plugins" here NavSection folded the screen into Settings and opened the
	// installation list with "Plugins" highlighted.
	data.ActiveNav = web.PluginNav(action)
	if websiteID > 0 {
		if ws, err := h.domains.GetWebsite(r.Context(), websiteID); err == nil && ws != nil {
			data.CurrentWebsite = ws
		}
	}
	return web.RenderAdmin(w, h.templates, r, "plugin_screen", data)
}

// HandlePluginAsset serves a file a plugin shipped.
func (h *Handler) HandlePluginAsset(w http.ResponseWriter, r *http.Request) error {
	if h.plugins == nil {
		return h.notFound(w, r)
	}
	path := h.plugins.AssetPath(r.PathValue("id"), r.PathValue("path"))
	if path == "" {
		return h.notFound(w, r)
	}
	// The table is the one ReadPackage applies at install. It is asked again
	// here because a plugin installed before the table existed may still have a
	// script or a page on disk, and a file the table does not know is not
	// there as far as the web is concerned.
	contentType, download, ok := plugin.AssetType(path)
	if !ok {
		return h.notFound(w, r)
	}
	// A file, and only a file. An archive entry assets/a.css/b.png makes a
	// directory with an asset's extension, and ServeFile would answer it with
	// a redirect and then a listing as text/html, over the type set below.
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
		return h.notFound(w, r)
	}
	// Long-lived: a plugin's assets change only when the plugin is replaced,
	// and a replacement writes a new directory.
	w.Header().Set("Cache-Control", "public, max-age=3600")
	// A plugin's files come out of an uploaded archive and are served from the
	// administration's own origin. So: the type comes from the table and is
	// never sniffed out of the bytes (a type set beforehand is kept by
	// ServeFile), a sandbox for anything that is navigated to, and a download
	// for an image that can carry script. The plugin screen is sanitised
	// (internal/web/pluginhtml.go) and never loads a script asset, so a
	// stylesheet, an image or a font is all that is ever a subresource here.
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	if download {
		w.Header().Set("Content-Disposition", "attachment")
	}
	http.ServeFile(w, r, path)
	return nil
}

// notFound answers a request for something that is not there.
//
// A plugin screen that does not exist and one the operator may not see give the
// same answer on purpose: telling an editor that an admin-only screen exists is
// telling them something they were not meant to know.
func (h *Handler) notFound(w http.ResponseWriter, r *http.Request) error {
	http.Error(w, web.T(r, "Page not found"), http.StatusNotFound)
	return nil
}

// firstLine keeps a flash message to one line.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	if s == "" {
		return "kein Grund vermerkt"
	}
	return s
}

// pluginDownloadTypes are the content types a plugin may hand over.
//
// The list is short on purpose. A plugin that could answer with text/html from
// the administration's own address could put a page there that looks like the
// administration — same origin, same padlock, and a form asking for the
// password. Anything not on the list is served as bytes to save, which is
// harmless whatever is in it.
var pluginDownloadTypes = map[string]bool{
	"text/csv":         true,
	"text/plain":       true,
	"text/markdown":    true,
	"application/json": true,
}

// maxPluginDownload bounds what a plugin may hand over in one go. A plugin runs
// inside a memory limit of its own, but the answer is assembled here, and an
// export that grew without anyone deciding it should is better refused than
// held in memory.
const maxPluginDownload = 8 << 20

// writePluginDownload serves a plugin's file as an attachment.
//
// Always an attachment, never inline: the point of the content-type list above
// is that nothing a plugin produces gets rendered by the browser on this
// origin, and Content-Disposition is what makes that hold even for a type that
// is on the list.
func writePluginDownload(w http.ResponseWriter, d plugin.Download) error {
	if len(d.Body) > maxPluginDownload {
		return fmt.Errorf("the plugin wanted to pass %d bytes, %d are allowed", len(d.Body), maxPluginDownload)
	}

	contentType := "application/octet-stream"
	if pluginDownloadTypes[strings.ToLower(strings.TrimSpace(d.ContentType))] {
		contentType = strings.ToLower(strings.TrimSpace(d.ContentType)) + "; charset=utf-8"
	}

	w.Header().Set("Content-Type", contentType)
	// Without nosniff a browser could read the content differently from what the
	// header says, and the list above would be a recommendation rather than a
	// bar.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", `attachment; filename="`+safeDownloadName(d.Filename)+`"`)
	w.WriteHeader(http.StatusOK)
	_, err := io.WriteString(w, d.Body)
	return err
}

// safeDownloadName reduces a plugin's filename to a plain one.
//
// Path separators, quotes and control characters go: the name lands inside a
// quoted header value and, on the other end, in somebody's download folder.
// An empty result becomes a name rather than nothing, because a download with
// no name is saved as the last segment of the address, which here is the
// plugin's screen.
func safeDownloadName(name string) string {
	name = strings.TrimSpace(name)
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7f:
		case r == '/' || r == '\\' || r == '"' || r == ';':
		default:
			b.WriteRune(r)
		}
		if b.Len() >= 100 {
			break
		}
	}
	out := strings.TrimLeft(b.String(), ".")
	if out == "" {
		return "export.txt"
	}
	return out
}
